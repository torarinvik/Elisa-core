//go:build cgo

package backend

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"

	"elisacore/src/backend/llvm"
	"elisacore/src/semantic"
)

// WriteObject regenerates current IR and can reuse an exact optimized-module disk
// artifact. On the default disk path, whole-module O-level optimization runs
// before native partitions are reused by exact post-optimization bitcode and
// target-machine inputs. Explicit partitioned-O3 experiments use their own
// pre-optimization cache inputs. This avoids native code generation, not
// frontend analysis or LLVM lowering. The caller must exclusively own result
// during this call.
func (s *IncrementalObjectSession) WriteObject(result *semantic.Result, outputPath string, options LLVMObjectEmitOptions) error {
	s.recordStats(func(stats *IncrementalObjectStats) { stats.Builds++ })
	disposalScope := newLLVMDisposalScope(runtime.GOMAXPROCS(0))
	defer disposalScope.wait()
	if strings.TrimSpace(outputPath) == "" {
		return fmt.Errorf("output path cannot be empty")
	}
	if options.PackedProfile == (PackedLoweringProfile{}) {
		options.PackedProfile = DefaultPackedLoweringProfile()
	}
	// The merger is the host linker. Cross-target output keeps the ordinary path.
	native, err := ResolveTargetIdentity("")
	if err != nil {
		return err
	}
	target, err := ResolveTargetIdentity(strings.TrimSpace(options.TargetTriple))
	if err != nil {
		return err
	}
	filename := result.ActiveFile().Filename
	if s.partitionedIRApplies(result, options) && !options.Serial && native.Triple == target.Triple && !virtualObjectSource(result) {
		if done, err := s.tryPartitionedObject(result, outputPath, options, disposalScope); done {
			return err
		}
	}
	irStart := time.Now()
	var inputReads *irInputReadRecorder
	if s.irInputAudit != nil {
		inputReads = &irInputReadRecorder{}
		// -1 identifies the ordinary whole-module lowering unit, including
		// default O3. The audit never changes partition/import policy.
		defer func() { s.irInputAudit(-1, inputReads.snapshot()) }()
	}
	// Each request exclusively owns its Result through lowering and optimization.
	// Use the shared semantic view even for serial lowering so specializations
	// can reuse the canonical syntax index. The generator keeps its writes local.
	result.BeginSharedCodegen()
	sharedResultActive := true
	defer func() {
		if sharedResultActive {
			result.EndSharedCodegen()
		}
	}()
	sharedLookups := newSharedCodegenLookups(result, inputReads)
	g, err := compileLLVMModuleConfigured(result, options.OptLevel, options.PackedProfile, options.TargetTriple, options.DebugInfo, options.Trace, func(g *llvmGenerator) {
		g.inputReads = inputReads
		if !options.DebugInfo {
			llvm.DiscardLLVMValueNames(g.context)
		}
		g.sharedResult = true
	}, sharedLookups)
	if err != nil {
		return err
	}
	defer g.disposeInBackground(disposalScope)
	if err := g.ensureTargetMachine(); err != nil {
		return err
	}
	if inputReads != nil {
		inputReads.mu.Lock()
		inputReads.lowered = true
		inputReads.mu.Unlock()
	}
	// Explicit parallel-opt mode runs O-level passes inside isolated workers.
	// Cache input is then each exact *unoptimized* partition, so an unchanged
	// partition skips both optimization and native emission across processes.
	partitionPipeline := ""
	if s.diskCodegenFlag("ELISACORE_PARALLEL_OPT") && partitionWorkersAvailable && options.OptLevel != OptimizationLevel0 &&
		!options.Serial && !virtualObjectSource(result) && native.Triple == target.Triple &&
		int64(llvm.ObjectPartitionWeight(g.module)) >= s.minWeight && llvm.SelectiveCloneSupported(g.module) != 0 {
		partitionPipeline = optimizationPipeline(options.OptLevel)
	} else {
		optimized, err := s.optimizeObjectModule(g, options.OptLevel)
		if err != nil {
			return err
		}
		if optimized != g {
			defer optimized.disposeInBackground(disposalScope)
			g = optimized
		}
	}
	result.EndSharedCodegen()
	sharedResultActive = false
	irDuration := time.Since(irStart)
	s.recordStats(func(stats *IncrementalObjectStats) { stats.IRTime += irDuration })
	identity := strings.TrimSpace(filename)
	virtual := identity == "" || identity == "-" || identity == "/dev/stdin" || (strings.HasPrefix(identity, "<") && strings.HasSuffix(identity, ">"))
	if options.Serial || virtual || native.Triple != target.Triple || int64(llvm.ObjectPartitionWeight(g.module)) < s.minWeight {
		return s.emitDirectObject(g, outputPath)
	}
	// Fixed codegen/relocation/code-model settings are shared with writeObjectFile.
	// Actual resolved machine strings, rather than environment spellings, are keys.
	// An unoptimized build has no use for the optimizing instruction selector;
	// FastISel emits the same semantics several times faster.
	fastCodegen := options.OptLevel == OptimizationLevel0
	codegenLevel := "default-codegen"
	if options.OptLevel == OptimizationLevel3 {
		codegenLevel = "aggressive-codegen"
	}
	if fastCodegen {
		codegenLevel = "none-codegen"
	}
	triple := llvm.GetTargetMachineTriple(g.targetMachine)
	cpu := llvm.GetTargetMachineCPU(g.targetMachine)
	features := llvm.GetTargetMachineFeatureString(g.targetMachine)
	config, _ := json.Marshal([]string{"incremental-object-v4-validation-layout-v1", llvm.GoString(triple), llvm.GoString(cpu), llvm.GoString(features), codegenLevel, "default-reloc", "default-code-model", partitionPipeline})
	llvm.DisposeMessage(triple)
	llvm.DisposeMessage(cpu)
	llvm.DisposeMessage(features)
	configKey := string(config)
	targetID := sha256.Sum256(config)
	dir, err := os.MkdirTemp(filepath.Dir(outputPath), ".elisa-object-parts-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	// A stable logical unit identity prevents formerly private symbols from
	// colliding with private helpers in separately compiled objects. It excludes
	// bodies, so a body edit does not rename every partition's symbols.
	origin, err := filepath.Abs(filename)
	if err != nil {
		return err
	}
	unitID := sha256.Sum256([]byte(origin))
	namespace := llvm.CString(hex.EncodeToString(unitID[:]))
	defer llvm.Free(unsafe.Pointer(namespace))
	parts := make([]string, s.partitions)
	var ownerCount llvm.Size
	ownerMapStart := time.Now()
	owners := llvm.StableObjectOwners(g.module, llvm.Int(s.partitions), &ownerCount)
	ownerMapDuration := time.Since(ownerMapStart)
	s.recordStats(func(stats *IncrementalObjectStats) {
		stats.OwnerMapTime += ownerMapDuration
		stats.PartitionTime += ownerMapDuration
		if owners != nil {
			stats.OwnerMapBuilds++
		}
	})
	if owners == nil || llvm.SelectiveCloneSupported(g.module) == 0 {
		if owners != nil {
			llvm.Free(unsafe.Pointer(owners))
		}
		return s.emitDirectObject(g, outputPath)
	}
	// The C owner array is indexed by the optimized module's function order. Each
	// clone consumes it synchronously without retaining it; keep the source module
	// unchanged until all partitions have been cloned, then free it once here.
	defer llvm.Free(unsafe.Pointer(owners))
	// Per-partition optimization imports small foreign callees as available_externally
	// copies (ELISACORE_PARALLEL_OPT_IMPORT instructions or fewer), so inlining still
	// crosses partitions. Each partition's cache key is its exact bitcode, imported
	// bodies included, so editing an imported function invalidates its importers.
	var imports *llvm.UnsignedChar
	if weight := parallelOptImportWeight(); partitionPipeline != "" && weight > 0 {
		imports = llvm.ObjectImportSets(g.module, owners, ownerCount, llvm.Int(s.partitions), llvm.LongLong(weight))
		if imports != nil {
			defer llvm.Free(unsafe.Pointer(imports))
		}
	}
	// The module is serialized once; each worker loads only its partition's bodies
	// into a private LLVM context, so partitions are prepared, keyed and (on a
	// miss) compiled concurrently. Cache keys stay the exact partition bitcode.
	wholeStart := time.Now()
	whole := llvm.WriteBitcodeToMemoryBuffer(g.module)
	if whole == nil {
		return s.emitDirectObject(g, outputPath)
	}
	defer llvm.DisposeMemoryBuffer(whole)
	wholeData := llvm.GetBufferStart(whole)
	wholeSize := llvm.Size(llvm.GetBufferSize(whole))
	wholeDuration := time.Since(wholeStart)
	s.recordStats(func(stats *IncrementalObjectStats) {
		stats.BitcodeTime += wholeDuration
		stats.PartitionTime += wholeDuration
	})
	machineTriple := llvm.GetTargetMachineTriple(g.targetMachine)
	machineCPU := llvm.GetTargetMachineCPU(g.targetMachine)
	machineFeatures := llvm.GetTargetMachineFeatureString(g.targetMachine)
	defer llvm.DisposeMessage(machineTriple)
	defer llvm.DisposeMessage(machineCPU)
	defer llvm.DisposeMessage(machineFeatures)
	objects := make([][]byte, len(parts))
	errs := make([]error, len(parts))
	declined := make([]bool, len(parts))
	workers := runtime.GOMAXPROCS(0)
	if workers > len(parts) {
		workers = len(parts)
	}
	next := make(chan int, len(parts))
	for part := range parts {
		next <- part
	}
	close(next)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for part := range next {
				var row *llvm.UnsignedChar
				if imports != nil {
					row = (*llvm.UnsignedChar)(unsafe.Add(unsafe.Pointer(imports), uintptr(part)*uintptr(ownerCount)))
				}
				objects[part], declined[part], errs[part] = s.buildPartition(part, options.OptLevel, partitionPipeline, wholeData, wholeSize, namespace, owners, ownerCount, row, configKey, unitID, targetID, machineTriple, machineCPU, machineFeatures)
			}
		}()
	}
	wg.Wait()
	partitionsWall := time.Since(wholeStart)
	for part := range parts {
		if declined[part] {
			return s.emitDirectObject(g, outputPath)
		}
		if errs[part] != nil {
			return errs[part]
		}
	}
	for part := range parts {
		parts[part] = filepath.Join(dir, fmt.Sprintf("part%d.o", part))
		if err := os.WriteFile(parts[part], objects[part], 0600); err != nil {
			return err
		}
	}
	mergeStart := time.Now()
	err = s.mergeObjects(dir, parts, outputPath)
	mergeDuration := time.Since(mergeStart)
	if os.Getenv("ELISACORE_BUILD_TIMING") == "1" {
		fmt.Fprintf(os.Stderr, "[build-timing] incremental object: ir %v, bitcode+partitions %v (whole bitcode %v), merge %v\n", irDuration.Round(time.Millisecond), partitionsWall.Round(time.Millisecond), wholeDuration.Round(time.Millisecond), mergeDuration.Round(time.Millisecond))
	}
	s.recordStats(func(stats *IncrementalObjectStats) { stats.MergeTime += mergeDuration })
	return err
}

func (s *IncrementalObjectSession) emitDirectObject(g *llvmGenerator, outputPath string) error {
	// A pre-optimization split may decline; its serial fallback still needs O3.
	if err := g.optimizeModule(g.optLevel); err != nil {
		return err
	}
	start := time.Now()
	err := g.emitNativeObjectFile(outputPath)
	nativeDuration := time.Since(start)
	s.recordStats(func(stats *IncrementalObjectStats) {
		stats.NativeTime += nativeDuration
		stats.SerialFallbacks++
	})
	return err
}

// buildPartition loads one partition into a private context, looks its exact
// bitcode up in the session and compiles it on a miss. declined reports a
// partition the loader cannot split; the caller then emits the module directly.
func (s *IncrementalObjectSession) buildPartition(part int, level OptimizationLevel, pipeline string, wholeData *llvm.Char, wholeSize llvm.Size, namespace *llvm.Char, owners *llvm.LongLong, ownerCount llvm.Size, imports *llvm.UnsignedChar, configKey string, unitID, targetID [32]byte, triple, cpu, features *llvm.Char) (object []byte, declined bool, err error) {
	partitionStart := time.Now()
	context := llvm.ContextCreate()
	defer llvm.ContextDispose(context)
	var message *llvm.Char
	module := llvm.LoadObjectPartitionImporting(context, wholeData, wholeSize, llvm.Int(s.partitions), llvm.Int(part), namespace, owners, ownerCount, imports, &message)
	if module == nil {
		if message != nil {
			text := llvm.GoString(message)
			llvm.Free(unsafe.Pointer(message))
			return nil, false, fmt.Errorf("incremental object partition %d: %s", part, text)
		}
		return nil, true, nil
	}
	defer llvm.DisposeModule(module)
	cloneDuration := time.Since(partitionStart)
	bitcodeStart := time.Now()
	bitcode := llvm.WriteBitcodeToMemoryBuffer(module)
	if uint64(llvm.GetBufferSize(bitcode)) > 1<<31-1 {
		llvm.DisposeMemoryBuffer(bitcode)
		return nil, true, nil
	}
	inputData := llvm.GetBufferStart(bitcode)
	inputSize := int(llvm.GetBufferSize(bitcode))
	inputBytes := unsafe.Slice((*byte)(unsafe.Pointer(inputData)), inputSize)
	var objectKey [32]byte
	retainInput := inputSize <= s.maxBytes-len(configKey)
	if retainInput {
		objectKey = incrementalObjectKeyBytes(inputBytes, configKey)
		object = s.lookupObjectBytesWithKey(inputBytes, configKey, objectKey)
	}
	var retainedInput string
	if object == nil && retainInput {
		retainedInput = string(inputBytes)
	}
	defer llvm.DisposeMemoryBuffer(bitcode)
	bitcodeDuration := time.Since(bitcodeStart)
	s.recordStats(func(stats *IncrementalObjectStats) {
		stats.CloneTime += cloneDuration
		stats.BitcodeTime += bitcodeDuration
		stats.PartitionTime += cloneDuration + bitcodeDuration
	})
	if object != nil {
		return object, false, nil
	}
	nativeStart := time.Now()
	if pipeline != "" {
		object, err = emitPreoptimizedPartition(inputBytes, pipeline, triple, cpu, features)
		if err != nil {
			return nil, false, fmt.Errorf("incremental optimization partition %d: %w", part, err)
		}
	} else {
		var buffer llvm.MemoryBufferRef
		if llvm.EmitPartitionObject(module, triple, cpu, features, llvm.Int(machineCodegenMode(level)), &buffer, &message) == 0 {
			text := "native emission failed"
			if message != nil {
				text = llvm.GoString(message)
				llvm.Free(unsafe.Pointer(message))
			}
			return nil, false, fmt.Errorf("incremental object partition %d: %s", part, text)
		}
		if uint64(llvm.GetBufferSize(buffer)) > 1<<31-1 {
			llvm.DisposeMemoryBuffer(buffer)
			return nil, false, fmt.Errorf("incremental native partition exceeds buffer limit")
		}
		object = llvm.GoBytes(unsafe.Pointer(llvm.GetBufferStart(buffer)), llvm.Int(llvm.GetBufferSize(buffer)))
		llvm.DisposeMemoryBuffer(buffer)
	}
	nativeDuration := time.Since(nativeStart)
	s.recordStats(func(stats *IncrementalObjectStats) {
		stats.NativeTime += nativeDuration
		stats.PartitionsEmitted++
	})
	if retainInput {
		s.retainObjectForSlotWithKey(retainedInput, configKey, object, incrementalObjectSlot(unitID, targetID, part), objectKey)
	}
	return object, false, nil
}

// mergeObjects links the partition objects into one relocatable object.
func (s *IncrementalObjectSession) mergeObjects(dir string, parts []string, outputPath string) error {
	linker := s.objectMergerCommand()
	merged := filepath.Join(dir, "merged.o")
	args := append(append(append([]string{}, linker[1:]...), "-r", "-o", merged), parts...)
	if out, err := exec.Command(linker[0], args...).CombinedOutput(); err != nil {
		return fmt.Errorf("merge incremental objects: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return os.Rename(merged, outputPath)
}

func virtualObjectSource(result *semantic.Result) bool {
	identity := strings.TrimSpace(result.ActiveFile().Filename)
	return identity == "" || identity == "-" || identity == "/dev/stdin" || (strings.HasPrefix(identity, "<") && strings.HasSuffix(identity, ">"))
}

// tryPartitionedObject resolves the partition cache keys and runs the
// partitioned IR path. done is false when it does not apply.
func (s *IncrementalObjectSession) tryPartitionedObject(result *semantic.Result, outputPath string, options LLVMObjectEmitOptions, disposalScope *llvmDisposalScope) (done bool, err error) {
	probe, err := newLLVMGenerator(result)
	if err != nil {
		return false, nil
	}
	probe.optLevel = options.OptLevel
	probe.requestedTargetTriple = options.TargetTriple
	if err := probe.ensureTargetMachine(); err != nil {
		probe.dispose()
		return false, nil
	}
	codegenLevel := "default-codegen"
	if options.OptLevel == OptimizationLevel3 {
		codegenLevel = "aggressive-codegen"
	}
	if options.OptLevel == OptimizationLevel0 {
		codegenLevel = "none-codegen"
	}
	triple := llvm.GetTargetMachineTriple(probe.targetMachine)
	cpu := llvm.GetTargetMachineCPU(probe.targetMachine)
	features := llvm.GetTargetMachineFeatureString(probe.targetMachine)
	pipeline := ""
	if options.OptLevel != OptimizationLevel0 {
		pipeline = optimizationPipeline(options.OptLevel)
	}
	settings := []string{"partitioned-ir-object-v5-validation-layout-v1", llvm.GoString(triple), llvm.GoString(cpu), llvm.GoString(features), codegenLevel, "default-reloc", "default-code-model", pipeline}
	if s.diskCodegenFlag("ELISACORE_NATIVE_FRAGMENTS") && s.disk != nil && options.OptLevel != OptimizationLevel0 {
		merger, err := s.nativeFragmentMergeKey()
		if err != nil {
			return true, err
		}
		settings = append(settings, fmt.Sprintf("native-fragments-v1:%d", nativeFragmentCount), merger)
	}
	config, _ := json.Marshal(settings)
	llvm.DisposeMessage(triple)
	llvm.DisposeMessage(cpu)
	llvm.DisposeMessage(features)
	probe.dispose()
	origin, err := filepath.Abs(result.ActiveFile().Filename)
	if err != nil {
		return true, err
	}
	unitID := sha256.Sum256([]byte(origin))
	err = s.writePartitionedObject(result, outputPath, options, string(config), unitID, sha256.Sum256(config), disposalScope)
	if errors.Is(err, errPartitionDeclined) {
		return false, nil
	}
	return true, err
}
