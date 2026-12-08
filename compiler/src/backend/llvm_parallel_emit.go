//go:build cgo

package backend

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"unsafe"

	"elisacore/src/backend/llvm"
)

type partitionWorkerFailure struct {
	index   int
	startup bool
	err     error
}

// runPartitionWorkers cancels all still-running workers after the first start
// or execution failure, then waits for every worker that started before it
// returns. The workers run this compiler executable directly and do not spawn
// subprocesses, so CommandContext can stop each worker with a direct process kill.
func runPartitionWorkers(parent context.Context, count int, commandFor func(context.Context, int) *exec.Cmd) *partitionWorkerFailure {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()

	commands := make([]*exec.Cmd, count)
	for k := range commands {
		cmd := commandFor(ctx, k)
		if err := cmd.Start(); err != nil {
			cancel()
			for _, started := range commands[:k] {
				_ = started.Wait()
			}
			return &partitionWorkerFailure{index: k, startup: true, err: err}
		}
		commands[k] = cmd
	}

	type workerResult struct {
		index int
		err   error
	}
	results := make(chan workerResult, len(commands))
	for k, cmd := range commands {
		go func(index int, command *exec.Cmd) {
			results <- workerResult{index: index, err: command.Wait()}
		}(k, cmd)
	}

	errs := make([]error, len(commands))
	firstFailure := -1
	for range commands {
		result := <-results
		errs[result.index] = result.err
		if result.err != nil && firstFailure < 0 {
			firstFailure = result.index
			cancel()
		}
	}
	if firstFailure >= 0 {
		return &partitionWorkerFailure{index: firstFailure, err: errs[firstFailure]}
	}
	return nil
}

// parallelEmitMinWeight is the partitioned instruction count below which the serial
// path is used, so small programs do not pay for bitcode round-trips and `ld -r`.
const parallelEmitMinWeight = 2000

// codegenJobs reads ELISACORE_CODEGEN_JOBS (clamped to 1..64); the default is
// min(GOMAXPROCS, 16), so a caller that limits GOMAXPROCS limits code generation too.
func codegenJobs() int {
	if text := strings.TrimSpace(os.Getenv("ELISACORE_CODEGEN_JOBS")); text != "" {
		if jobs, err := strconv.Atoi(text); err == nil {
			if jobs < 1 {
				return 1
			}
			if jobs > 64 {
				return 64
			}
			return jobs
		}
	}
	jobs := runtime.GOMAXPROCS(0)
	if jobs > 16 {
		jobs = 16
	}
	if jobs < 1 {
		jobs = 1
	}
	return jobs
}

// parallelOptEnabled reports ELISACORE_PARALLEL_OPT=1: run the optimization pipeline
// per partition in the workers instead of once over the whole module. Off by default.
func parallelOptEnabled() bool {
	return strings.TrimSpace(os.Getenv("ELISACORE_PARALLEL_OPT")) == "1"
}

// parallelOptImportWeight reads ELISACORE_PARALLEL_OPT_IMPORT: under parallel
// optimization, foreign functions of at most this many instructions are kept as
// available_externally copies so they can still be inlined. 0 (default) disables it.
func parallelOptImportWeight() int64 {
	if text := strings.TrimSpace(os.Getenv("ELISACORE_PARALLEL_OPT_IMPORT")); text != "" {
		if weight, err := strconv.ParseInt(text, 10, 64); err == nil && weight > 0 {
			return weight
		}
	}
	return 0
}

// Worker-mode environment: the parent re-runs this executable once per partition with
// these set (see RunPartitionWorkerIfRequested).
const (
	partWorkerEnv         = "ELISACORE_PART_WORKER"
	partWorkerBitcodeEnv  = "ELISACORE_PART_BITCODE"
	partWorkerJobsEnv     = "ELISACORE_PART_JOBS"
	partWorkerIndexEnv    = "ELISACORE_PART_INDEX"
	partWorkerPipelineEnv = "ELISACORE_PART_PIPELINE"
	partWorkerImportEnv   = "ELISACORE_PART_IMPORT"
	partWorkerTripleEnv   = "ELISACORE_PART_TRIPLE"
	partWorkerCPUEnv      = "ELISACORE_PART_CPU"
	partWorkerFeaturesEnv = "ELISACORE_PART_FEATURES"
	partWorkerOutputEnv   = "ELISACORE_PART_OUTPUT"
)

// partitionWorkersAvailable is set once main has installed the worker entry point.
// Other executables embedding the backend (go test binaries) would not handle the
// worker environment when re-run, so they keep the serial path.
var partitionWorkersAvailable bool

// RunPartitionWorkerIfRequested runs one partition worker and exits the process when
// this executable was started as one; otherwise it returns. main calls it first.
func RunPartitionWorkerIfRequested() {
	if os.Getenv(partWorkerEnv) != "1" {
		partitionWorkersAvailable = true
		return
	}
	jobs, err1 := strconv.Atoi(os.Getenv(partWorkerJobsEnv))
	part, err2 := strconv.Atoi(os.Getenv(partWorkerIndexEnv))
	importWeight, err3 := strconv.ParseInt(os.Getenv(partWorkerImportEnv), 10, 64)
	if err1 != nil || err2 != nil || err3 != nil || jobs < 1 || part < 0 || part >= jobs {
		fmt.Fprintln(os.Stderr, "elisac partition worker: malformed worker environment")
		os.Exit(2)
	}
	if llvm.PartInitNativeTarget() != 0 || llvm.PartInitNativeAsmPrinter() != 0 {
		fmt.Fprintln(os.Stderr, "elisac partition worker: failed to initialize native LLVM target")
		os.Exit(1)
	}
	llvm.PartInitAllTargets()
	llvm.ConfigureSelectiveScheduler()
	strs := []string{partWorkerBitcodeEnv, partWorkerPipelineEnv, partWorkerTripleEnv, partWorkerCPUEnv, partWorkerFeaturesEnv, partWorkerOutputEnv}
	cs := make([]*llvm.Char, len(strs))
	for i, name := range strs {
		cs[i] = llvm.CString(os.Getenv(name))
	}
	if encoded := os.Getenv(partWorkerFragmentsEnv); encoded != "" {
		var request nativeFragmentRequest
		if err := json.Unmarshal([]byte(encoded), &request); err != nil || jobs != 1 || part != 0 || importWeight != 0 || os.Getenv(partWorkerPipelineEnv) == "" || request.Namespace == "" || request.Root == "" || request.MaxBytes <= 0 {
			fmt.Fprintln(os.Stderr, "elisac partition worker: malformed native fragment request")
			os.Exit(2)
		}
		optimized := filepath.Join(filepath.Dir(os.Getenv(partWorkerOutputEnv)), "optimized.bc")
		cpath := llvm.CString(optimized)
		var message *llvm.Char
		if llvm.OptimizePartitionToBitcode(cs[0], llvm.Int(jobs), llvm.Int(part), cs[1], llvm.LongLong(importWeight), cs[2], cs[3], cs[4], cpath, &message) == 0 {
			if message != nil {
				fmt.Fprintln(os.Stderr, llvm.GoString(message))
			}
			os.Exit(1)
		}
		stats, err := emitNativeFragments(optimized, os.Getenv(partWorkerOutputEnv), request, cs[2], cs[3], cs[4])
		if err == nil {
			var data []byte
			data, err = json.Marshal(stats)
			if err == nil {
				err = os.WriteFile(request.Report, data, 0600)
			}
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	var errMessage *llvm.Char
	ok := llvm.PartitionWorker(cs[0], llvm.Int(jobs), llvm.Int(part), cs[1], llvm.LongLong(importWeight), cs[2], cs[3], cs[4], cs[5], &errMessage)
	if ok == 0 {
		text := "unknown error"
		if errMessage != nil {
			text = llvm.GoString(errMessage)
		}
		fmt.Fprintf(os.Stderr, "elisac partition worker %d: %s\n", part, text)
		os.Exit(1)
	}
	os.Exit(0)
}

// emitObjectParallel writes the module to outputPath with `jobs` worker processes (see
// llvm/parallel_emit.c), each running `pipeline` (when non-empty) on its partition before
// code generation. It reports false, with no error, when the module is too small to
// partition and the caller should use the serial path.
func (g *llvmGenerator) emitObjectParallel(outputPath string, jobs int, pipeline string, importWeight int64) (bool, error) {
	if !partitionWorkersAvailable {
		return false, nil
	}
	self, err := os.Executable()
	if err != nil {
		return false, nil
	}
	bitcodePath := outputPath + ".parts.bc"
	partPaths := make([]string, jobs)
	for k := range partPaths {
		partPaths[k] = fmt.Sprintf("%s.part%d.o", outputPath, k)
	}
	defer func() {
		if os.Getenv("ELISACORE_PART_KEEP") == "1" {
			return
		}
		_ = os.Remove(bitcodePath)
		for _, p := range partPaths {
			_ = os.Remove(p)
		}
	}()
	bitcodeC := llvm.CString(bitcodePath)
	status := llvm.PartitionPrepare(g.module, llvm.Int(jobs), llvm.LongLong(parallelEmitMinWeight), bitcodeC)
	llvm.Free(unsafe.Pointer(bitcodeC))
	if status == 0 {
		return false, nil
	}
	if status < 0 {
		return true, fmt.Errorf("failed to write partition bitcode %s", bitcodePath)
	}
	triple := llvm.GetTargetMachineTriple(g.targetMachine)
	cpu := llvm.GetTargetMachineCPU(g.targetMachine)
	features := llvm.GetTargetMachineFeatureString(g.targetMachine)
	baseEnv := append(os.Environ(),
		partWorkerEnv+"=1",
		partWorkerBitcodeEnv+"="+bitcodePath,
		partWorkerJobsEnv+"="+strconv.Itoa(jobs),
		partWorkerPipelineEnv+"="+pipeline,
		"ELISACORE_PART_CODEGEN_MODE="+strconv.Itoa(machineCodegenMode(g.optLevel)),
		partWorkerImportEnv+"="+strconv.FormatInt(importWeight, 10),
		partWorkerTripleEnv+"="+llvm.GoString(triple),
		partWorkerCPUEnv+"="+llvm.GoString(cpu),
		partWorkerFeaturesEnv+"="+llvm.GoString(features),
	)
	llvm.DisposeMessage(triple)
	llvm.DisposeMessage(cpu)
	llvm.DisposeMessage(features)

	outputs := make([]bytes.Buffer, jobs)
	failure := runPartitionWorkers(context.Background(), jobs, func(ctx context.Context, k int) *exec.Cmd {
		cmd := exec.CommandContext(ctx, self)
		cmd.Env = append(append([]string{}, baseEnv...),
			partWorkerIndexEnv+"="+strconv.Itoa(k),
			partWorkerOutputEnv+"="+partPaths[k])
		cmd.Stdout = &outputs[k]
		cmd.Stderr = &outputs[k]
		return cmd
	})
	if failure != nil {
		if failure.startup {
			return true, fmt.Errorf("failed to start partition worker %d: %v", failure.index, failure.err)
		}
		return true, fmt.Errorf("failed to write LLVM object file to %s: partition worker %d: %v: %s", outputPath, failure.index, failure.err, strings.TrimSpace(outputs[failure.index].String()))
	}

	linker := strings.TrimSpace(os.Getenv("ELISA_LD"))
	if linker == "" {
		linker = "ld"
	}
	// Like stage1 (which runs it through the shell), $ELISA_LD may carry arguments.
	fields := strings.Fields(linker)
	args := append(append(fields[1:], "-r", "-o", outputPath), partPaths...)
	cmd := exec.Command(fields[0], args...)
	if output, err := cmd.CombinedOutput(); err != nil {
		return true, fmt.Errorf("failed to merge partition objects into %s with %s -r: %v: %s", outputPath, linker, err, strings.TrimSpace(string(output)))
	}
	return true, nil
}
