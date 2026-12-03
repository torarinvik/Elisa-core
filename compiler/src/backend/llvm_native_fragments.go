//go:build cgo

package backend

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
	"unsafe"

	"elisacore/src/backend/llvm"
)

// Eight fragments reduce native re-emission for small edits without the extra
// cloning and cold-cache overhead measured with sixteen. Whole-unit O3 runs
// before splitting, preserving cross-fragment optimization opportunities.
const nativeFragmentCount = 8
const partWorkerFragmentsEnv = "ELISACORE_PART_NATIVE_FRAGMENTS"

type nativeFragmentRequest struct {
	Root, Namespace, Target, Report string
	Merger                          []string
	MaxBytes                        int64
	CodegenMode                     int
}
type nativeFragmentStats struct {
	Emitted, Reused int
	Declined        bool
}
type nativeFragmentContext struct {
	request nativeFragmentRequest
	record  func(nativeFragmentStats)
}

func nativeFragmentsEnabled() bool { return os.Getenv("ELISACORE_NATIVE_FRAGMENTS") == "1" }

// A merged unit depends on the merger as well as LLVM. Fragment objects are
// independently keyed, but the enclosing pre-optimization object cache must not
// retrieve a unit merged with a different command or executable.
func (s *IncrementalObjectSession) nativeFragmentMergeKey() (string, error) {
	command, path, err := s.ObjectMergerCacheInputs()
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(data)
	key, err := json.Marshal([]any{command, path, fmt.Sprintf("%x", digest)})
	return string(key), err
}

// This runs only in the isolated optimizer worker, after the entire unit has
// passed the unchanged optimization pipeline. Symbol ownership is stable across
// edits; exact fragment bitcode and target settings remain the cache authority.
func emitNativeFragments(input, output string, request nativeFragmentRequest, triple, cpu, features *llvm.Char) (stats nativeFragmentStats, err error) {
	ctx := llvm.ContextCreate()
	defer llvm.ContextDispose(ctx)
	var buffer llvm.MemoryBufferRef
	var message *llvm.Char
	path := llvm.CString(input)
	defer llvm.Free(unsafe.Pointer(path))
	if llvm.CreateMemoryBufferWithContentsOfFile(path, &buffer, &message) != 0 {
		if message != nil {
			defer llvm.DisposeMessage(message)
			return stats, fmt.Errorf("read optimized bitcode: %s", llvm.GoString(message))
		}
		return stats, fmt.Errorf("read optimized bitcode")
	}
	defer llvm.DisposeMemoryBuffer(buffer)
	var module llvm.ModuleRef
	if llvm.ParseBitcodeInContext2(ctx, buffer, &module) != 0 {
		return stats, fmt.Errorf("parse optimized bitcode")
	}
	defer llvm.DisposeModule(module)
	emit := func(m llvm.ModuleRef) ([]byte, error) {
		var object llvm.MemoryBufferRef
		var msg *llvm.Char
		if llvm.EmitPartitionObject(m, triple, cpu, features, llvm.Int(request.CodegenMode), &object, &msg) == 0 {
			if msg != nil {
				defer llvm.Free(unsafe.Pointer(msg))
				return nil, fmt.Errorf("native fragment: %s", llvm.GoString(msg))
			}
			return nil, fmt.Errorf("native fragment emission failed")
		}
		defer llvm.DisposeMemoryBuffer(object)
		size := uint64(llvm.GetBufferSize(object))
		if size > 1<<31-1 {
			return nil, fmt.Errorf("native fragment exceeds buffer limit")
		}
		return llvm.GoBytes(unsafe.Pointer(llvm.GetBufferStart(object)), llvm.Int(size)), nil
	}
	fallback := func() (nativeFragmentStats, error) {
		stats.Declined = true
		data, e := emit(module)
		if e != nil {
			return stats, e
		}
		return stats, os.WriteFile(output, data, 0600)
	}
	var count llvm.Size
	owners := llvm.NativeFragmentOwners(module, nativeFragmentCount, &count)
	if owners == nil {
		return fallback()
	}
	defer llvm.Free(unsafe.Pointer(owners))
	namespace := llvm.CString(request.Namespace)
	defer llvm.Free(unsafe.Pointer(namespace))
	// Prepare every clone before publishing anything or invoking native emission.
	// A conservative clone decline can then fall back to the untouched whole unit.
	modules := make([]llvm.ModuleRef, nativeFragmentCount)
	defer func() {
		for _, m := range modules {
			if m != nil {
				llvm.DisposeModule(m)
			}
		}
	}()
	for part := range modules {
		modules[part] = llvm.CloneObjectPartitionPrechecked(module, nativeFragmentCount, llvm.Int(part), namespace, owners, count)
		if modules[part] == nil {
			return fallback()
		}
	}
	disk := &incrementalObjectDisk{root: request.Root, maxBytes: request.MaxBytes}
	config, _ := json.Marshal([]string{"native-fragments-v1", request.Target, request.Namespace, fmt.Sprint(nativeFragmentCount), fmt.Sprint(request.CodegenMode), "default-reloc", "default-code-model"})
	dir, e := os.MkdirTemp(filepath.Dir(output), "fragments-")
	if e != nil {
		return stats, e
	}
	defer os.RemoveAll(dir)
	objects := make([]string, nativeFragmentCount)
	for part, m := range modules {
		bitcode := llvm.WriteBitcodeToMemoryBuffer(m)
		if bitcode == nil {
			return stats, fmt.Errorf("serialize native fragment %d", part)
		}
		size := uint64(llvm.GetBufferSize(bitcode))
		if size > 1<<31-1 {
			llvm.DisposeMemoryBuffer(bitcode)
			return stats, fmt.Errorf("native fragment input exceeds buffer limit")
		}
		bytes := unsafe.Slice((*byte)(unsafe.Pointer(llvm.GetBufferStart(bitcode))), int(size))
		object := disk.load(bytes, string(config))
		if object != nil {
			stats.Reused++
		} else {
			object, e = emit(m)
			if e != nil {
				llvm.DisposeMemoryBuffer(bitcode)
				return stats, e
			}
			stats.Emitted++
			disk.store(string(bytes), string(config), object)
		}
		llvm.DisposeMemoryBuffer(bitcode)
		objects[part] = filepath.Join(dir, fmt.Sprintf("%d.o", part))
		if e = os.WriteFile(objects[part], object, 0600); e != nil {
			return stats, e
		}
	}
	if len(request.Merger) == 0 {
		return stats, fmt.Errorf("native fragment merger missing")
	}
	args := append(append(append([]string{}, request.Merger[1:]...), "-r", "-o", output), objects...)
	deadline, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if out, e := exec.CommandContext(deadline, request.Merger[0], args...).CombinedOutput(); e != nil {
		return stats, fmt.Errorf("merge native fragments: %w: %s", e, out)
	}
	return stats, nil
}
