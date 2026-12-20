package main

import (
	"elisacore/src/backend"
	"elisacore/src/frontendir"
	"elisacore/src/interpreter"
	"elisacore/src/semantic"
	"elisacore/src/unparse"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

// tryEarlyCachedTestRun checks the source-level test cache for an already-built
// executable matching this program + filter + build flags. On a hit it runs the
// cached binary directly and returns (exitCode, true), skipping parse + analysis.
// On any miss/uncertainty it returns (_, false) so the normal path proceeds.
func tryEarlyCachedTestRun(program *loadedProgram, options cliOptions, stdout io.Writer, stderr io.Writer) (int, bool) {
	if !earlyTestCacheEnabled() || program == nil || program.file != nil {
		return 0, false
	}
	keyStart := time.Now()
	key, err := earlyTestCacheKeyForProgram(program, options.filter, program.easm, options.foreignFiles, options.linkFlags, effectiveOptimizationLevel(options), options.packedProfile, options.targetTriple, options.debugInfo, options.recordTrace, options.enableSMT)
	frontendTimingLog("early-key", keyStart)
	if err != nil {
		return 0, false
	}
	meta, hit := locateEarlyTestCache(key)
	if !hit {
		return 0, false
	}
	writeTestPhaseLine(stderr, "emit_test", "early_cache_hit")
	// Honor ELISA_KEEP_TEST_BINARY on the early-cache fast path too. The cached binary is
	// already persistent (it lives in the cache dir, not a temp), but without printing its
	// path there is no way to map a (project) test run back to the exact executable it ran —
	// which is what you need to profile/lldb it. The full-compile path prints this; this fast
	// path silently skipped it, so a cached run gave no reliable handle on its binary.
	if os.Getenv("ELISA_KEEP_TEST_BINARY") != "" {
		fmt.Fprintf(stderr, "[ keep     ] test binary: %s\n", meta.Executable)
	}
	passed, skipped, failed, _ := runTestExecutableCases(meta.Executable, meta.Cases, options.targetTriple, stdout, stderr)
	fmt.Fprintf(stdout, "[ SUMMARY  ] %d test(s) selected; passed=%d skipped=%d failed=%d\n", len(meta.Cases), passed, skipped, failed)
	if failed > 0 {
		return 1, true
	}
	return 0, true
}

func runLoadedProgramWithOptions(options cliOptions, program *loadedProgram, stdout io.Writer, stderr io.Writer) int {
	if options.filter != "" && !emitSupportsFilter(options.emit) {
		fmt.Fprintf(stderr, "error: -filter is only supported for -emit %s\n", supportedFilterEmitModes())
		return 1
	}

	// Fast path: if an unchanged source already has a built test executable in the
	// early (source-level) cache, run it directly and skip the whole front-end
	// (parse + whole-program analysis), which otherwise re-runs on every invocation.
	if options.emit == emitTest {
		program.testScope = canonicalTestSources(options.testSources)
		if code, handled := tryEarlyCachedTestRun(program, options, stdout, stderr); handled {
			return code
		}
	}

	switch options.emit {
	case emitAST:
		file, ok := parseLoadedProgram(program, stderr)
		if !ok {
			return 1
		}
		emitSemanticWarningsIfNoErrors(file, stderr)
		if options.output != "" {
			fmt.Fprintf(stderr, "error: -o is not supported for -emit %s\n", emitAST)
			return 1
		}
		printFile(stdout, file)
		return 0
	case emitTokens:
		if options.output != "" {
			fmt.Fprintf(stderr, "error: -o is not supported for -emit %s\n", emitTokens)
			return 1
		}
		return runEmitTokens(program, stdout, stderr)
	case emitLowered:
		file, ok := parseLoadedProgram(program, stderr)
		if !ok {
			return 1
		}
		// LOWER before formatting. semantic.Analyze mutates the AST in place — it desugars
		// UFCS method calls into free calls, rewrites overloaded names to their mangled
		// `__ovl__` form, and inserts address-of nodes. That mutation IS the lowering this
		// mode exists to show, and skipping the pass made `-emit lowered` print the raw
		// parse tree: identical to what a correct `-emit fmt` prints, so the mode showed
		// nothing about lowering at all.
		emitSemanticWarningsIfNoErrors(file, stderr)
		lowered := unparse.FormatFile(file)
		// Without -o this writes to STDOUT, like every other TEXT emit mode. It used to
		// derive `<input>.lowered.elisa` via outputPathForEmit and write THERE — so
		// `elisac -emit lowered foo.elisa` printed nothing, exited 0, and silently
		// created a file next to the input. Running it over a fixture directory littered
		// 53 files into the source tree. The derived-path convention belongs to the
		// BINARY modes (.o/.bc/.a/IR), which cannot go to stdout; lowered is text.
		if options.output != "" {
			if err := writeOutputFile(options.output, []byte(lowered)); err != nil {
				fmt.Fprintf(stderr, "error: %s\n", err)
				return 1
			}
		} else {
			fmt.Fprint(stdout, lowered)
		}
		return 0
	case emitFmt:
		file, ok := parseLoadedProgram(program, stderr)
		if !ok {
			return 1
		}
		// The formatter prints the parsed program back and does not analyse it, like the
		// self-hosted compiler's formatter. Semantic analysis mutates the AST in place
		// (`b.add(7)` becomes `add(b, 7)`, overloaded calls get mangled names), so it could
		// only ever run after the text was captured, and its warnings belong to `check`
		// and the build modes. On a program that includes a large source tree the analysis
		// costs far more time and memory than formatting.
		formatted := unparse.FormatFile(file)
		if options.output != "" {
			if err := writeOutputFile(options.output, []byte(formatted)); err != nil {
				fmt.Fprintf(stderr, "error: %s\n", err)
				return 1
			}
		} else {
			fmt.Fprint(stdout, formatted)
		}
		return 0
	case emitDoc:
		file, ok := parseLoadedProgram(program, stderr)
		if !ok {
			return 1
		}
		emitSemanticWarningsIfNoErrors(file, stderr)
		documentation := generateReferenceDoc(program.filename, file)
		if options.output != "" {
			if err := writeOutputFile(options.output, []byte(documentation)); err != nil {
				fmt.Fprintf(stderr, "error: %s\n", err)
				return 1
			}
		} else {
			fmt.Fprint(stdout, documentation)
		}
		return 0
	case emitDeps, emitDepsJSON:
		report, err := buildSourceDependencyReport(program.filename, sourceExpandOptions{includeDirs: options.includeDirs})
		if err != nil {
			fmt.Fprintf(stderr, "error: %s\n", err)
			return 1
		}
		payload, err := formatSourceDependencyReport(report, options.emit == emitDepsJSON)
		if err != nil {
			fmt.Fprintf(stderr, "error: %s\n", err)
			return 1
		}
		if options.output != "" {
			if err := writeOutputFile(options.output, []byte(payload)); err != nil {
				fmt.Fprintf(stderr, "error: %s\n", err)
				return 1
			}
		} else {
			fmt.Fprint(stdout, payload)
		}
		return 0
	case emitIR:
		file, _, ok := analyzeLoadedProgramWithOptions(program, stderr, semanticOptionsForCLI(options))
		if !ok {
			return 1
		}
		encoded, err := frontendir.Encode(buildFrontendIRBundle(program, file))
		if err != nil {
			fmt.Fprintf(stderr, "error: %s\n", err)
			return 1
		}
		outputPath := outputPathForEmit(program.filename, options.output, frontendIRExtension)
		if err := writeOutputFile(outputPath, encoded); err != nil {
			fmt.Fprintf(stderr, "error: %s\n", err)
			return 1
		}
		return 0
	case emitUnsafe:
		file, ok := parseLoadedProgram(program, stderr)
		if !ok {
			return 1
		}
		// The audit describes a program the compiler accepts, so it analyzes with the same
		// proof and policy options as a build, and always enforces unsafe permissions.
		analysisOptions := semanticOptionsForCLI(options)
		analysisOptions.EnforceUnsafePermissions = true
		result := semantic.AnalyzeWithOptions(file, analysisOptions)
		if errs := result.Errors(); len(errs) > 0 {
			for _, e := range errs {
				fmt.Fprintf(stderr, "%s\n", e)
			}
			return 1
		}
		summary := collectUnsafeSummary(result)
		if err := checkUnsafeBudget(summary, options.unsafeBudget); err != nil {
			fmt.Fprintf(stderr, "error: %s\n", err)
			return 1
		}
		report := generateUnsafeReportFromSummary(summary)
		if options.output != "" {
			if err := writeOutputFile(options.output, []byte(report)); err != nil {
				fmt.Fprintf(stderr, "error: %s\n", err)
				return 1
			}
		} else {
			fmt.Fprint(stdout, report)
		}
		return 0
	case emitProgress:
		file, ok := parseLoadedProgram(program, stderr)
		if !ok {
			return 1
		}
		// Like the unsafe audit, the progress report describes a program the compiler
		// accepts: a build's proof and policy options, with progress safety enforced.
		analysisOptions := semanticOptionsForCLI(options)
		analysisOptions.EnforceProgressSafety = true
		result := semantic.AnalyzeWithOptions(file, analysisOptions)
		if errs := result.Errors(); len(errs) > 0 {
			for _, e := range errs {
				fmt.Fprintf(stderr, "%s\n", e)
			}
			return 1
		}
		report := generateProgressReport(result)
		if options.output != "" {
			if err := writeOutputFile(options.output, []byte(report)); err != nil {
				fmt.Fprintf(stderr, "error: %s\n", err)
				return 1
			}
		} else {
			fmt.Fprint(stdout, report)
		}
		return 0
	}

	program.proofReportRequested = options.explainProofs
	if options.emit == emitObject && activeRetained == nil && buildCacheEnabled() {
		// The partition cache keys on these digests when code generation starts.
		defer prewarmNativeCacheIdentities()()
	}
	analysisOptions := semanticOptionsForCLI(options)
	// Audit the original program before emitting any archive artifacts. Analysis
	// lowers static handlers in place, so a second pass sees generated calls.
	if options.emit == emitCArchive {
		analysisOptions.EnforceUnsafePermissions = true
	}
	_, result, ok := analyzeLoadedProgramWithOptions(program, stderr, analysisOptions)
	if !ok {
		if options.emit == emitCArchive {
			fmt.Fprintln(stderr, "error: archive analysis or unsafe permission audit failed")
		}
		return 1
	}
	defer func() {
		if result.HasUncacheableSMTOutcome() {
			program.objectCacheIneligible = true
		}
	}()
	if options.explainProofs {
		printProofReport(stderr, result.ProofReport, options.explainHole)
		printElisionSummary(stderr, result.ElisionSummary)
		if line := result.SMTProfile.String(); line != "" {
			fmt.Fprintf(stderr, "  %s\n", line)
		}
	}
	if options.requiresReport {
		printRequiresReport(stderr, result.RequiresReport)
	}

	switch options.emit {
	case emitSemantic:
		report := generateSemanticReport(result)
		if options.output != "" {
			if err := writeOutputFile(options.output, []byte(report)); err != nil {
				fmt.Fprintf(stderr, "error: %s\n", err)
				return 1
			}
		} else {
			fmt.Fprint(stdout, report)
		}
		return 0
	case emitFacts:
		report, err := generateFactTraceReport(result, options.filter)
		if err != nil {
			fmt.Fprintf(stderr, "error: %s\n", err)
			return 1
		}
		if options.output != "" {
			if err := writeOutputFile(options.output, []byte(report)); err != nil {
				fmt.Fprintf(stderr, "error: %s\n", err)
				return 1
			}
		} else {
			fmt.Fprint(stdout, report)
		}
		return 0
	case emitInterface:
		interfaceSource := generateModuleInterface(result.File)
		if options.output != "" {
			if err := writeOutputFile(options.output, []byte(interfaceSource)); err != nil {
				fmt.Fprintf(stderr, "error: %s\n", err)
				return 1
			}
		} else {
			fmt.Fprint(stdout, interfaceSource)
		}
		return 0
	case emitTests, emitBenches, emitFixtures:
		if options.output != "" {
			fmt.Fprintf(stderr, "error: -o is not supported for -emit %s\n", options.emit)
			return 1
		}
		printAnnotatedFunctions(stdout, result, options.emit, options.filter)
		return 0
	case emitTestRunner:
		runnerSource, err := generateTestRunnerSource(program, result, options.filter)
		if err != nil {
			fmt.Fprintf(stderr, "error: %s\n", err)
			return 1
		}
		if options.output != "" {
			if err := writeOutputFile(options.output, []byte(runnerSource)); err != nil {
				fmt.Fprintf(stderr, "error: %s\n", err)
				return 1
			}
		} else {
			fmt.Fprint(stdout, runnerSource)
		}
		return 0
	case emitTest:
		if options.output != "" {
			fmt.Fprintf(stderr, "error: -o is not supported for -emit %s\n", emitTest)
			return 1
		}
		scoped, ok := resultScopedToTestSources(program, result, options.testSources, stderr)
		if !ok {
			return 1
		}
		writeTestPhaseLine(stderr, "emit_test", "selected_test_execution")
		return executeSelectedTests(program, scoped, options.filter, options.foreignFiles, options.linkFlags, effectiveOptimizationLevel(options), options.packedProfile, options.targetTriple, options.debugInfo, options.recordTrace, stdout, stderr, options.enableSMT)
	case emitInterpret:
		if options.output != "" {
			fmt.Fprintf(stderr, "error: -o is not supported for -emit %s\n", emitInterpret)
			return 1
		}
		var debugger *interpreter.Debugger
		if options.debug {
			conditions := []interpreter.DebugCondition{}
			if strings.TrimSpace(options.debugBreak) != "" {
				conditions = append(conditions, interpreter.BreakWhenExpr(options.debugBreak))
			}
			session := interpreter.NewDebugSession(interpreter.DebuggerConfig{
				TraceLimit:   options.debugTraceLimit,
				FullTrace:    options.debugFullTrace,
				Context:      options.debugContext,
				BreakOnRaise: options.debugBreakRaise,
			}, conditions...)
			session.Run()
			debugger = session.Debugger
		}
		execResult, err := interpreter.Execute(result, interpreter.Options{Stdout: stdout, Debugger: debugger})
		if err != nil {
			if debugger != nil {
				var halt *interpreter.DebugHaltError
				if errors.As(err, &halt) {
					if options.debugRepl {
						if replErr := interpreter.RunDebugREPL(debugger.Session, os.Stdin, stdout, options.debugContext); replErr != nil {
							fmt.Fprintf(stderr, "error: %s\n", replErr)
						}
					}
					if saveErr := saveDebugTraceIfRequested(options, debugger); saveErr != nil {
						fmt.Fprintf(stderr, "error: %s\n", saveErr)
					}
					switch options.debugFormat {
					case "jsonl":
						if formatErr := interpreter.WriteDebugTraceJSONL(stdout, debugger); formatErr != nil {
							fmt.Fprintf(stderr, "error: %s\n", formatErr)
						}
					case "llm":
						fmt.Fprint(stdout, interpreter.FormatDebugContextForLLM(debugger, options.debugContext))
					default:
						fmt.Fprint(stderr, interpreter.FormatDebugHaltHuman(debugger))
					}
					return 1
				}
				if debugger.Session != nil {
					debugger.Session.MarkFailed(err, interpreter.DebugStopRuntimeError)
					if saveErr := saveDebugTraceIfRequested(options, debugger); saveErr != nil {
						fmt.Fprintf(stderr, "error: %s\n", saveErr)
					}
				}
			}
			fmt.Fprintf(stderr, "error: %s\n", err)
			return 1
		}
		if debugger != nil && debugger.Session != nil {
			if options.debugRepl {
				for index, snapshot := range debugger.Trace {
					if snapshot.Event == interpreter.DebugAfterStmt {
						debugger.Seek(index)
						break
					}
				}
				if replErr := interpreter.RunDebugREPL(debugger.Session, os.Stdin, stdout, options.debugContext); replErr != nil {
					fmt.Fprintf(stderr, "error: %s\n", replErr)
					return 1
				}
			}
			debugger.Session.MarkCompleted()
			if saveErr := saveDebugTraceIfRequested(options, debugger); saveErr != nil {
				fmt.Fprintf(stderr, "error: %s\n", saveErr)
				return 1
			}
			if options.debugFormat == "jsonl" {
				if err := interpreter.WriteDebugTraceJSONL(stdout, debugger); err != nil {
					fmt.Fprintf(stderr, "error: %s\n", err)
					return 1
				}
			} else if options.debugFormat == "llm" {
				fmt.Fprint(stdout, interpreter.FormatDebugContextForLLM(debugger, options.debugContext))
			}
		}
		if !execResult.Return.IsVoid() {
			if execResult.Stdout != "" && !strings.HasSuffix(execResult.Stdout, "\n") {
				fmt.Fprintln(stdout)
			}
			fmt.Fprintf(stdout, "[ result   ] %s\n", execResult.Return.String())
		}
		return 0
	case emitLLVM:
		// `-emit llvm` DROPPED the requested target triple (it passed ""), so cross-target
		// IR was emitted with the HOST triple and layout while `-emit obj` for the same
		// flags correctly produced a foreign object. Every other emit path here already
		// threads options.targetTriple.
		//
		// …and it dropped `-g` and `-ftrace` the same way, for the same reason: the two
		// trailing arguments were hardcoded false while `-emit obj` threaded both. So the
		// flags were accepted, reported no error, and produced IR with no !DISubprogram and
		// no trace hooks — which is worse than rejecting them. stage1 honours both here, so
		// this was also a two-compiler divergence (measured: stage1 2 DISubprogram / 6
		// DILocation on the same input where stage0 emitted none).
		output, perfWarnings, err := backend.GenerateLLVMIRWithWarnings(result, effectiveOptimizationLevel(options), options.packedProfile, options.targetTriple, options.debugInfo, options.recordTrace)
		if err != nil {
			fmt.Fprintf(stderr, "error: %s\n", err)
			return 1
		}
		printPerfWarnings(stderr, perfWarnings)
		// Under -Wperf the autovec verifier's findings are hard errors (the messages themselves
		// carry the "error" severity): a loop that was expected to vectorize stayed scalar and no
		// `can Scalar` grant acknowledged it.
		if result.EnforcePerfLints && len(perfWarnings) > 0 {
			return 1
		}
		if options.output != "" {
			if err := writeOutputFile(options.output, []byte(output)); err != nil {
				fmt.Fprintf(stderr, "error: %s\n", err)
				return 1
			}
		} else {
			fmt.Fprint(stdout, output)
		}
		return 0
	case emitPacked:
		output, err := backend.DescribePackedLowering(result, options.packedProfile)
		if err != nil {
			fmt.Fprintf(stderr, "error: %s\n", err)
			return 1
		}
		if options.output != "" {
			if err := writeOutputFile(options.output, []byte(output)); err != nil {
				fmt.Fprintf(stderr, "error: %s\n", err)
				return 1
			}
		} else {
			fmt.Fprint(stdout, output)
		}
		return 0
	case emitCBindCheck:
		if options.output != "" {
			fmt.Fprintf(stderr, "error: -o is not supported for -emit %s\n", emitCBindCheck)
			return 1
		}
		if err := runCBindLayoutCheck(result, options.targetTriple, stdout); err != nil {
			fmt.Fprintf(stderr, "error: %s\n", err)
			return 1
		}
		return 0
	case emitCBindJSON:
		if err := runCBindLayoutCheckJSON(result, options.targetTriple, stdout); err != nil {
			fmt.Fprintf(stderr, "error: %s\n", err)
			return 1
		}
		return 0
	case emitHeader:
		output, err := backend.GenerateCHeader(result)
		if err != nil {
			fmt.Fprintf(stderr, "error: %s\n", err)
			return 1
		}
		if options.output != "" {
			if err := writeOutputFile(options.output, []byte(output)); err != nil {
				fmt.Fprintf(stderr, "error: %s\n", err)
				return 1
			}
		} else {
			fmt.Fprint(stdout, output)
		}
		return 0
	case emitBitcode:
		if err := ensureOutputParentExists(outputPathForEmit(program.filename, options.output, ".bc")); err != nil {
			fmt.Fprintf(stderr, "error: %s\n", err)
			return 1
		}
		if err := backend.WriteLLVMBitcodeFileWithOptAndPackedLoweringProfile(result, outputPathForEmit(program.filename, options.output, ".bc"), effectiveOptimizationLevel(options), options.packedProfile); err != nil {
			fmt.Fprintf(stderr, "error: %s\n", err)
			return 1
		}
		return 0
	case emitObject:
		if options.linkNative || options.runNative {
			exeOutputPath := options.output
			if options.runNative {
				exeOutputPath = ""
			}
			exePath, cleanup, err := buildNativeExecutableWithLinkOptions(result, options.foreignFiles, options.linkFlags, exeOutputPath, effectiveOptimizationLevel(options), options.packedProfile, options.targetTriple, options.debugInfo, options.recordTrace, nativeLinkOptions{LTO: options.lto}, stderr)
			if err != nil {
				cleanup()
				fmt.Fprintf(stderr, "error: %s\n", err)
				return 1
			}
			defer cleanup()
			if options.runNative {
				if err := runNativeExecutable(exePath, options.targetTriple, stdout, stderr); err != nil {
					fmt.Fprintf(stderr, "error: %s\n", err)
					return 1
				}
			}
			return 0
		}
		if err := ensureOutputParentExists(outputPathForEmit(program.filename, options.output, ".o")); err != nil {
			fmt.Fprintf(stderr, "error: %s\n", err)
			return 1
		}
		if options.lto != backend.LTOOff {
			// `-emit obj -flto`: an LTO object (LLVM bitcode), as `clang -flto -c` writes.
			// Link it with an LLVM-LTO-capable linker driver of the same LLVM version
			// (e.g. Homebrew `clang -flto -O3 prog.o ...`).
			if err := writeLTOObjectFile(result, outputPathForEmit(program.filename, options.output, ".o"), effectiveOptimizationLevel(options), options.packedProfile, options.targetTriple, options.debugInfo, options.recordTrace, options.lto, stderr); err != nil {
				fmt.Fprintf(stderr, "error: %s\n", err)
				return 1
			}
			return 0
		}
		objectOptions := backend.LLVMObjectEmitOptions{
			OptLevel:      effectiveOptimizationLevel(options),
			PackedProfile: options.packedProfile,
			TargetTriple:  options.targetTriple,
			DebugInfo:     options.debugInfo,
			Trace:         options.recordTrace,
		}
		objectPath := outputPathForEmit(program.filename, options.output, ".o")
		var err error
		if activeRetained != nil && activeRetained.objects != nil {
			err = activeRetained.objects.WriteObject(result, objectPath, objectOptions)
		} else {
			err = newPersistentObjectSession().WriteObject(result, objectPath, objectOptions)
		}
		if err != nil {
			fmt.Fprintf(stderr, "error: %s\n", err)
			return 1
		}
		return 0
	case emitCArchive:
		if err := buildCArchive(result, program.filename, options.output, effectiveOptimizationLevel(options), options.packedProfile, options.targetTriple, stderr); err != nil {
			fmt.Fprintf(stderr, "error: %s\n", err)
			return 1
		}
		return 0
	default:
		fmt.Fprintf(stderr, "error: unsupported emit mode %q\n", options.emit)
		printUsage(stderr)
		return 1
	}
}
