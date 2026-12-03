//go:build cgo

package backend

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"time"
	"unsafe"

	"elisacore/src/backend/llvm"
)

// optimizeObjectModule caches the complete O-level pipeline, before native
// partitioning. Inputs are exact lowered bitcode, actual target-machine settings
// and pipeline knobs, inside the caller's executable-content namespace. Changes
// which lower identically can reuse O3 without weakening whole-module inlining.
// A restored module owns a separate context; no generator handles cross contexts.
func (s *IncrementalObjectSession) optimizeObjectModule(g *llvmGenerator, level OptimizationLevel) (*llvmGenerator, error) {
	// Cache replay bypasses optimizeModule, but machine-code layout still needs
	// the same process-wide O3 options as a cache miss.
	if level == OptimizationLevel3 {
		llvmOptimizationMu.Lock()
		ensureO3UnrollThreshold(level)
		llvmOptimizationMu.Unlock()
	}

	if g.optimizedForCodegen {
		return g, nil
	}
	if s.disk == nil || level == OptimizationLevel0 || os.Getenv("ELISACORE_LLVM_PASS_DEBUG") == "1" {
		return g, g.optimizeModule(level)
	}
	start := time.Now()
	input := llvm.WriteBitcodeToMemoryBuffer(g.module)
	if input == nil {
		return g, g.optimizeModule(level)
	}
	defer llvm.DisposeMemoryBuffer(input)
	size := uint64(llvm.GetBufferSize(input))
	if size > uint64(s.disk.maxBytes) || size > uint64(^uint(0)>>1) {
		return g, g.optimizeModule(level)
	}
	bytes := unsafe.Slice((*byte)(unsafe.Pointer(llvm.GetBufferStart(input))), int(size))
	triple := llvm.GetTargetMachineTriple(g.targetMachine)
	cpu := llvm.GetTargetMachineCPU(g.targetMachine)
	features := llvm.GetTargetMachineFeatureString(g.targetMachine)
	defer llvm.DisposeMessage(triple)
	defer llvm.DisposeMessage(cpu)
	defer llvm.DisposeMessage(features)
	key := optimizedModuleCacheKey(g, level, llvm.GoString(triple), llvm.GoString(cpu), llvm.GoString(features))
	data, expectedDigest, validEnvelope := decodeOptimizedModuleEnvelope(s.disk.load(bytes, key))
	if validEnvelope {
		context := llvm.ContextCreate()
		buffer := llvm.OptimizedCacheBuffer((*llvm.Char)(unsafe.Pointer(unsafe.SliceData(data))), llvm.Size(len(data)))
		var module llvm.ModuleRef
		status := llvm.ParseBitcodeInContext2(context, buffer, &module)
		llvm.DisposeMemoryBuffer(buffer)
		if status == 0 && llvm.RestoreOptimizedIntrinsicProgress(module) != 0 {
			// The bitcode reader uses the buffer name as ModuleID; preserve the
			// original lowering identity rather than exposing the cache filename.
			var nameSize llvm.Size
			name := llvm.GetModuleIdentifier(g.module, &nameSize)
			llvm.SetModuleIdentifier(module, name, nameSize)
			cached := &llvmGenerator{context: context, module: module, result: g.result, optLevel: g.optLevel, requestedTargetTriple: g.requestedTargetTriple, optimizedForCodegen: true, emitDebugInfo: g.emitDebugInfo, emitTrace: g.emitTrace}
			if err := cached.ensureTargetMachine(); err == nil {
				if err := cached.verify(); err == nil && sha256.Sum256([]byte(cached.printModule())) == expectedDigest {
					cached.verifyAutovecExpectations()
					s.recordStats(func(stats *IncrementalObjectStats) { stats.OptimizedModulesReused++ })
					if os.Getenv("ELISACORE_BUILD_TIMING") == "1" {
						fmt.Fprintf(os.Stderr, "[build-timing] optimized module disk hit: %v\n", time.Since(start).Round(time.Millisecond))
					}
					return cached, nil
				}
			}
			cached.dispose()
		} else {
			if module != nil {
				llvm.DisposeModule(module)
			}
			llvm.ContextDispose(context)
		}
	}
	if err := g.optimizeModule(level); err != nil {
		return g, err
	}
	optimized := llvm.WriteOptimizedBitcodePreservingUses(g.module)
	if optimized != nil {
		defer llvm.DisposeMemoryBuffer(optimized)
		n := uint64(llvm.GetBufferSize(optimized))
		if n <= uint64(s.disk.maxBytes) && n <= uint64(^uint(0)>>1) {
			data := unsafe.Slice((*byte)(unsafe.Pointer(llvm.GetBufferStart(optimized))), int(n))
			// LLVM's reader may normalize intrinsic declarations and alter IR
			// attributes. Parsing and verification alone do not prove that the
			// cached module is the one the optimizer actually produced.
			if digest, exact := optimizedModuleRoundTripExact(g, data); exact {
				s.disk.store(string(bytes), key, encodeOptimizedModuleEnvelope(digest, data))
			}
		}
	}
	if os.Getenv("ELISACORE_BUILD_TIMING") == "1" {
		fmt.Fprintf(os.Stderr, "[build-timing] optimized module disk miss: %v\n", time.Since(start).Round(time.Millisecond))
	}
	return g, nil
}

func optimizedModuleCacheKey(g *llvmGenerator, level OptimizationLevel, triple, cpu, features string) string {
	values := []any{
		"optimized-module-v12-validation-layout-v1",
		int(level), triple, cpu, features,
		optimizationBasePipeline(level),
		map[string]int{"upper-bound-unroll": llvm.UpperBoundUnrollLimit()},
		optimizationAAPipeline, optimizationInlinerThreshold(level), optimizationUnrollThresholdO3,
		llvm.LateO3Pipeline,
		"constant-table-range-v2-late", "constant-table-unroll-v1", "zero-forward-v1", "split-half-u64-add-v1", "little-endian-byte-pack-load-v1",
		!g.emitDebugInfo, g.emitDebugInfo, g.emitTrace,
	}
	if level == OptimizationLevel3 && !g.emitDebugInfo {
		values = append(values, "validation-peel-unroll-v2", "remainder-tail-v3", "small-zero-fill-v1", "small-word-pattern-fill-v1", "private-bool-pack-v2", "short-trip-v4", "checkedmul-fast-v1", "bounded-unswitch-v1", "private-stack-init-sink-v1", "scratch-prefix-zero-v1", "covered-array-zero-v1", "reverse-array-coverage-v1", "apple-m5-running-extrema-v2", "nested-vector-recurrence-unroll-v1", "guarded-f64-reduction-unroll-v1", "covered-array-revisit-v1", "bounded-division-unroll-v2", "sqrt-nnan-proof-v2", "interleaved-halfword-stores-v1", "counted-prefix-init-elision-v6", "split-signed-guards-v1", "wide-vector-or-accumulators-v1", "related-aggregate-calls-v1", "recursive-argument-bounds-v2", "linear-recursive-inline-v2", "implied-exit-thread-v1", "trap-exit-edges-v3", "little-endian-word-stores-v1", "bit-test-operand-order-v1", "literal-specialize-frozen-arg-v1", "checked-accumulator-recursion-v1", "array-value-ranges-v3", "dead-trap-exits-v2", "indexed-prefix-fills-v22", "sentinel-index-bounds-v6", "validated-reads-v2", "bisection-check-versioning-v1", "bounded-trip-ranges-v2", "proven-index-checks-v4", "bounded-copies-v1")
	}
	config, _ := json.Marshal(values)
	return string(config)
}

const optimizedModuleEnvelopeMagic = "ELISACORE-OPTIMIZED-IR-v1\n"

// The disk artifact binds the restored module to the exact printed IR that
// was produced before serialization. The enclosing disk cache authenticates
// the whole artifact; the digest is checked again on every replay because
// reader behavior can vary between processes.
func encodeOptimizedModuleEnvelope(digest [sha256.Size]byte, bitcode []byte) []byte {
	result := make([]byte, 0, len(optimizedModuleEnvelopeMagic)+sha256.Size+len(bitcode))
	result = append(result, optimizedModuleEnvelopeMagic...)
	result = append(result, digest[:]...)
	return append(result, bitcode...)
}

func decodeOptimizedModuleEnvelope(data []byte) ([]byte, [sha256.Size]byte, bool) {
	var digest [sha256.Size]byte
	header := len(optimizedModuleEnvelopeMagic) + sha256.Size
	if len(data) <= header || !bytes.Equal(data[:len(optimizedModuleEnvelopeMagic)], []byte(optimizedModuleEnvelopeMagic)) {
		return nil, digest, false
	}
	copy(digest[:], data[len(optimizedModuleEnvelopeMagic):header])
	return data[header:], digest, true
}

// optimizedModuleRoundTripExact proves that a just-produced cache artifact
// restores to the same printed module, including metadata and attributes. It
// is intentionally fail-closed, including for reader failures and changes to
// textual use-list order. A rejected artifact is simply not cached.
func optimizedModuleRoundTripExact(g *llvmGenerator, data []byte) ([sha256.Size]byte, bool) {
	if g == nil || g.module == nil || len(data) == 0 {
		return [sha256.Size]byte{}, false
	}
	context := llvm.ContextCreate()
	if context == nil {
		return [sha256.Size]byte{}, false
	}
	defer llvm.ContextDispose(context)
	buffer := llvm.OptimizedCacheBuffer((*llvm.Char)(unsafe.Pointer(unsafe.SliceData(data))), llvm.Size(len(data)))
	if buffer == nil {
		return [sha256.Size]byte{}, false
	}
	var module llvm.ModuleRef
	status := llvm.ParseBitcodeInContext2(context, buffer, &module)
	llvm.DisposeMemoryBuffer(buffer)
	if status != 0 || module == nil {
		if module != nil {
			llvm.DisposeModule(module)
		}
		return [sha256.Size]byte{}, false
	}
	defer llvm.DisposeModule(module)
	if llvm.RestoreOptimizedIntrinsicProgress(module) == 0 {
		return [sha256.Size]byte{}, false
	}
	var nameSize llvm.Size
	name := llvm.GetModuleIdentifier(g.module, &nameSize)
	llvm.SetModuleIdentifier(module, name, nameSize)
	original := g.printModule()
	if original != (&llvmGenerator{module: module}).printModule() {
		return [sha256.Size]byte{}, false
	}
	return sha256.Sum256([]byte(original)), true
}

// optimizedModulePreservedBitcodeRoundTripExact is used by cache diagnostics
// and tests to distinguish LLVM reader normalization from cache failures.
func optimizedModulePreservedBitcodeRoundTripExact(g *llvmGenerator) (bool, error) {
	if g == nil || g.module == nil {
		return false, fmt.Errorf("missing LLVM module")
	}
	bitcode := llvm.WriteOptimizedBitcodePreservingUses(g.module)
	if bitcode == nil {
		return false, fmt.Errorf("failed to write optimized bitcode")
	}
	defer llvm.DisposeMemoryBuffer(bitcode)
	size := uint64(llvm.GetBufferSize(bitcode))
	if size == 0 || size > uint64(^uint(0)>>1) {
		return false, fmt.Errorf("invalid optimized bitcode size: %d", size)
	}
	data := unsafe.Slice((*byte)(unsafe.Pointer(llvm.GetBufferStart(bitcode))), int(size))
	_, exact := optimizedModuleRoundTripExact(g, data)
	return exact, nil
}
