package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"elisacore/src/ast"
	"elisacore/src/easm"
	"elisacore/src/frontendir"
	"elisacore/src/semantic"
)

const (
	sourceExtension     = ".elisa"
	interfaceExtension  = ".elisai"
	frontendIRExtension = ".elisair"
	loweredExtension    = ".lowered.elisa"
)

func isSurfaceSourcePath(path string) bool {
	ext := strings.ToLower(strings.TrimSpace(filepath.Ext(path)))
	return ext == sourceExtension || ext == interfaceExtension
}

type loadedProgram struct {
	parseNotices          []string
	proofReportRequested  bool // --explain will print the proof report
	objectCacheIneligible bool
	tokenCache            *sourceTokenCache
	filename              string
	source                []byte
	file                  *ast.File
	easm                  []*easm.Module
	sourceFiles           []string
	// testScope is the resolved, sorted -test-source files of an -emit test request.
	// It is part of the early test cache key, which a scoped run both reads and writes.
	testScope    []string
	cacheHandoff *buildCacheArtifactHandoff
}

// loadedProgramLoader pins only the matching input to the snapshot loaded by
// this request's initial cache lookup. Cache keys and compilation see the same
// bytes even if a source file changes after that lookup. Other paths still load.
func loadedProgramLoader(preloaded *loadedProgram, load func(string, io.Writer) (*loadedProgram, bool)) func(string, io.Writer) (*loadedProgram, bool) {
	if preloaded == nil {
		return load
	}
	return func(filename string, stderr io.Writer) (*loadedProgram, bool) {
		if filename == preloaded.filename {
			return preloaded, true
		}
		return load(filename, stderr)
	}
}

func loadProgramInput(filename string, stderr io.Writer) (*loadedProgram, bool) {
	return cliOptions{}.loadProgramInput(filename, stderr)
}

func (options cliOptions) loadProgramInput(filename string, stderr io.Writer) (*loadedProgram, bool) {
	if strings.EqualFold(filepath.Ext(filename), frontendIRExtension) {
		data, err := os.ReadFile(filename)
		if err != nil {
			fmt.Fprintf(stderr, "error: %s\n", err)
			return nil, false
		}
		bundle, err := frontendir.Decode(data)
		if err != nil {
			fmt.Fprintf(stderr, "error: %s\n", err)
			return nil, false
		}
		loadedFilename := bundle.SourceFilename
		if strings.TrimSpace(loadedFilename) == "" {
			loadedFilename = filename
		}
		return &loadedProgram{
			filename: loadedFilename,
			source:   append([]byte(nil), bundle.ResolvedSource...),
			file:     bundle.File,
		}, true
	}
	seen := map[string]bool{}
	var src []byte
	var err error
	if len(options.includeDirs) == 0 {
		src, err = readSourceWithIncludes(filename, seen)
	} else {
		src, err = readSourceWithIncludesWithOptions(filename, seen, sourceExpandOptions{includeDirs: options.includeDirs})
	}
	if err != nil {
		fmt.Fprintf(stderr, "error: %s\n", err)
		return nil, false
	}
	sourceFiles := make([]string, 0, len(seen))
	for path := range seen {
		if canonical, err := filepath.EvalSymlinks(path); err == nil {
			sourceFiles = append(sourceFiles, filepath.Clean(canonical))
		} else {
			sourceFiles = append(sourceFiles, filepath.Clean(path))
		}
	}
	return &loadedProgram{filename: filename, source: src, sourceFiles: sourceFiles}, true
}

func parseLoadedProgram(program *loadedProgram, stderr io.Writer) (*ast.File, bool) {
	if program == nil {
		fmt.Fprintf(stderr, "error: missing program input\n")
		return nil, false
	}
	if program.file != nil {
		return program.file, true
	}
	return parseProgramWithTokenCache(program.filename, program.source, stderr, program.tokenCache)
}

func analyzeLoadedProgram(program *loadedProgram, stderr io.Writer) (*ast.File, *semantic.Result, bool) {
	return analyzeLoadedProgramWithOptions(program, stderr, semantic.AnalyzeOptions{})
}

func analyzeLoadedProgramWithOptions(program *loadedProgram, stderr io.Writer, options semantic.AnalyzeOptions) (*ast.File, *semantic.Result, bool) {
	return analyzeLoadedProgramWithSession(program, stderr, options, nil)
}

func analyzeSemanticWithSession(file *ast.File, options semantic.AnalyzeOptions, session *semantic.IncrementalAnalysisSession) *semantic.Result {
	if session != nil {
		return session.Analyze(file, options)
	}
	if activeRetained != nil {
		return activeRetained.analyze(file, options)
	}
	return semantic.AnalyzeWithOptions(file, options)
}

func analyzeLoadedProgramWithSession(program *loadedProgram, stderr io.Writer, options semantic.AnalyzeOptions, session *semantic.IncrementalAnalysisSession) (*ast.File, *semantic.Result, bool) {
	var pending *analysisDiskRestoration
	var retained *retainedRuntime
	if session == nil {
		retained = activeRetained
	}
	return analyzeLoadedProgramUsingPreparationWithRetained(program, stderr, options, func(file *ast.File, options semantic.AnalyzeOptions) *semantic.Result {
		if session == nil && activeRetained == nil && analysisDiskCacheEnabled() && program != nil && program.file == nil {
			if observer := analysisDiskRequestObserver(); observer != "" {
				debugAnalysisDisk(stderr, "bypass request observer %s", observer)
				return semantic.AnalyzeWithOptions(file, options)
			}
			return analyzeSemanticFromDisk(program, file, options, stderr, pending)
		}
		return analyzeSemanticWithSession(file, options, session)
	}, func(options semantic.AnalyzeOptions) func() {
		if session == nil && activeRetained == nil && analysisDiskCacheEnabled() && !analysisDiskRequestObserverEnabled() {
			pending = startAnalysisDiskRestoration(program, options)
		}
		return pending.join
	}, retained, func(options semantic.AnalyzeOptions) (*ast.File, bool) {
		if pending != nil && pending.checkpointCandidate {
			pending.join()
			if pending.build != nil && pending.build.build.SourceParseRecorded &&
				validateAnalysisDiskBuildCheckpoint(pending.artifact, program, options, pending.build) == nil {
				return nil, true
			}
		}
		return parseLoadedProgramSource(program, stderr)
	})
}

func parseLoadedProgramSource(program *loadedProgram, stderr io.Writer) (*ast.File, bool) {
	program.parseNotices = nil
	return parseProgramRecordingNotices(program.filename, program.source, stderr, program.tokenCache, &program.parseNotices)
}

// Keep provenance/options handling identical for the normal analyzer and
// opt-in dependency audits; an injected analyzer must still do full analysis.
func analyzeLoadedProgramUsing(program *loadedProgram, stderr io.Writer, options semantic.AnalyzeOptions, analyze func(*ast.File, semantic.AnalyzeOptions) *semantic.Result) (*ast.File, *semantic.Result, bool) {
	return analyzeLoadedProgramUsingPreparation(program, stderr, options, analyze, nil)
}

func analyzeLoadedProgramUsingPreparation(program *loadedProgram, stderr io.Writer, options semantic.AnalyzeOptions, analyze func(*ast.File, semantic.AnalyzeOptions) *semantic.Result, prepare func(semantic.AnalyzeOptions) func()) (*ast.File, *semantic.Result, bool) {
	return analyzeLoadedProgramUsingPreparationWithRetained(program, stderr, options, analyze, prepare, nil, nil)
}

func analyzeLoadedProgramUsingPreparationWithRetained(program *loadedProgram, stderr io.Writer, options semantic.AnalyzeOptions, analyze func(*ast.File, semantic.AnalyzeOptions) *semantic.Result, prepare func(semantic.AnalyzeOptions) func(), retained *retainedRuntime, parse func(semantic.AnalyzeOptions) (*ast.File, bool)) (*ast.File, *semantic.Result, bool) {
	if program == nil {
		fmt.Fprintf(stderr, "error: missing program input\n")
		return nil, nil, false
	}
	if program.file != nil {
		// A decoded frontend-IR AST does not carry the include loader's source
		// provenance, so it cannot authorize source-sensitive TaskGroup proofs.
		options.TrustedRuntimeSourceFiles = nil
		result := analyze(program.file, options)
		if result == nil {
			return nil, nil, false
		}
		frontendSMTTimingLog(stderr, result)
		result.EASMModules = append([]*easm.Module(nil), program.easm...)
		if warns := result.Notices(); len(warns) > 0 {
			for _, w := range warns {
				if shouldSuppressDeprecatedWarningsForTests(w) {
					continue
				}
				fmt.Fprintf(stderr, "%s\n", w)
			}
		}
		if errs := result.Errors(); len(errs) > 0 {
			for _, e := range errs {
				fmt.Fprintf(stderr, "%s\n", e)
			}
			return nil, nil, false
		}
		return program.file, result, true
	}
	if runtimeSource := compilerTaskGroupRuntimeSourcePath(); runtimeSource != "" {
		for _, sourceFile := range program.sourceFiles {
			if sourceFile == runtimeSource {
				options.TrustedRuntimeSourceFiles = append(options.TrustedRuntimeSourceFiles, runtimeSource)
				break
			}
		}
	}
	if requested := os.Getenv("ELISACORE_TRUSTED_RUNTIME_SOURCE"); requested != "" {
		runtimeSource, err := includedTrustedRuntimeSource(program, requested)
		if err != nil {
			fmt.Fprintf(stderr, "error: %s\n", err)
			return nil, nil, false
		}
		options.TrustedRuntimeSourceFiles = append(options.TrustedRuntimeSourceFiles, runtimeSource)
	}
	// Source authority and final semantic options are established before any
	// speculative restore. Join even when the primary parse rejects the input.
	var join func()
	if prepare != nil {
		join = prepare(options)
	}
	defer func() {
		if join != nil {
			join()
		}
		if program.tokenCache != nil {
			program.tokenCache.releaseRequestTokens()
		}
	}()
	file, result, ok := analyzeProgramWithParser(program.filename, program.source, stderr, options, retained, analyze, func() (*ast.File, bool) {
		if parse != nil {
			return parse(options)
		}
		return parseLoadedProgramSource(program, stderr)
	})
	if ok && result != nil {
		result.EASMModules = append([]*easm.Module(nil), program.easm...)
	}
	return file, result, ok
}

// includedTrustedRuntimeSource resolves an explicitly trusted runtime path only when the
// include loader expanded that exact file. The Stage1 seed uses this to authorize its vendored
// standard-library copy; a declaration's filename or a same-named file elsewhere is insufficient.
func includedTrustedRuntimeSource(program *loadedProgram, requested string) (string, error) {
	if program == nil || strings.TrimSpace(requested) == "" {
		return "", fmt.Errorf("trusted runtime source must name an included source file")
	}
	canonical, err := filepath.Abs(filepath.Clean(requested))
	if err != nil {
		return "", fmt.Errorf("resolve trusted runtime source %q: %w", requested, err)
	}
	if resolved, err := filepath.EvalSymlinks(canonical); err == nil {
		canonical = filepath.Clean(resolved)
	}
	for _, sourceFile := range program.sourceFiles {
		if sourceFile == canonical {
			return canonical, nil
		}
	}
	return "", fmt.Errorf("trusted runtime source %q was not among the expanded includes", canonical)
}

func compilerTaskGroupRuntimeSourcePath() string {
	directory := compilerStandardLibraryDirectory()
	if directory == "" {
		return ""
	}
	candidate := filepath.Join(directory, "elisacore_runtime_concurrency.elisa")
	if canonical, err := filepath.EvalSymlinks(candidate); err == nil {
		return filepath.Clean(canonical)
	}
	return ""
}

// compilerStandardLibraryDirectory finds compiler/runtime/elisacore_std of the module this
// compiler was built from, searching from the source file, the working directory and the
// executable. It returns "" when no such directory exists.
func compilerStandardLibraryDirectory() string {
	const relative = "runtime/elisacore_std"
	starts := make([]string, 0, 3)
	if _, sourceFile, _, ok := runtime.Caller(0); ok {
		starts = append(starts, filepath.Dir(sourceFile))
	}
	if cwd, err := os.Getwd(); err == nil {
		starts = append(starts, cwd)
	}
	if executable, err := os.Executable(); err == nil {
		starts = append(starts, filepath.Dir(executable))
	}
	for _, start := range starts {
		if !filepath.IsAbs(start) {
			if absolute, err := filepath.Abs(start); err == nil {
				start = absolute
			}
		}
		for dir := start; dir != ""; dir = filepath.Dir(dir) {
			module, err := os.ReadFile(filepath.Join(dir, "go.mod"))
			if err == nil && strings.HasPrefix(strings.TrimSpace(string(module)), "module elisacore") {
				candidate := filepath.Join(dir, filepath.FromSlash(relative))
				if canonical, err := filepath.EvalSymlinks(candidate); err == nil {
					return filepath.Clean(canonical)
				}
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
		}
	}
	return ""
}

func buildFrontendIRBundle(program *loadedProgram, file *ast.File) *frontendir.Bundle {
	if program == nil {
		return nil
	}
	return &frontendir.Bundle{
		Version:        frontendir.BundleVersion,
		SourceFilename: program.filename,
		ResolvedSource: append([]byte(nil), program.source...),
		File:           file,
	}
}
