package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"elisacore/src/ast"
	"elisacore/src/backend"
	"elisacore/src/semantic"
	"elisacore/src/smt"
)

// Standalone builds use complete portable disk state by default. Explicit
// legacy controls retain priority; no default selection starts a retained server.
func analysisDiskCacheEnabled() bool {
	switch os.Getenv("ELISACORE_ANALYSIS_CACHE") {
	case "1":
		return true // preserve explicit disk selection, including server override
	case "0":
		return false
	case "":
		return buildCacheEnabled() && os.Getenv("ELISACORE_RETAINED_SERVER") == ""
	default:
		return false
	}
}
func analysisDiskBootstrapEnabled() bool {
	value := os.Getenv("ELISACORE_ANALYSIS_BOOTSTRAP")
	return value == "" || value == "1"
}

// These environment controls ask for per-analysis output or validation that a
// completed semantic snapshot cannot replay. Backend-only observers are
// intentionally absent: codegen still runs on a semantic-state hit and can
// produce their output from the current parsed source.
var analysisDiskRequestObserverVariables = [...]string{
	"ELISA_SMT_RLIMIT_LOG",
	"ELISA_SMT_TRACE",
	"ELISA_SEMANTIC_INTERNAL_PARITY_OUT",
	"ELISA_DUMP_DEATHTIME",
	"ELISA_DUMP_REGION_STACKS",
	"ELISA_REGION_DEBUG",
	"ELISA_ELEMSTATE_TRACE",
	"ELISA_STORE_PAYLOAD_TRACE",
	"ELISA_STORESCAN_TRACE",
	"ELISA_STORE_TRACE",
	"ELISA_RECLAIM_TRACE",
	"ELISA_PARALLEL_GRAPH_REPORT",
	"ELISA_PARALLEL_SHARING_REPORT",
	"ELISA_PARALLEL_DECLINE_LOG",
	"ELISA_POST_TIMING",
	"ELISA_DECL_TIMING",
	// These shadow/check modes validate work performed by the analyzer. A
	// restored snapshot would skip the validation for this invocation.
	"ELISA_REGION_FIXPOINT_SHADOW",
	"ELISA_TRACKED_SHARE_CHECK",
	"ELISA_SMT_PREAMBLE_SHADOW",
}

func analysisDiskRequestObserver() string {
	// Shadow fast preparation validates the current invocation against a fresh
	// scratch analysis. Replaying semantic or object-cache state would skip that
	// comparison, and a retained daemon may have captured a different mode at
	// startup, so keep this request in the local uncached path.
	if os.Getenv("ELISACORE_RETAINED_FAST_PREPARE") == "shadow" {
		return "ELISACORE_RETAINED_FAST_PREPARE"
	}
	for _, name := range analysisDiskRequestObserverVariables {
		if os.Getenv(name) != "" {
			return name
		}
	}
	return ""
}

func analysisDiskRequestObserverEnabled() bool { return analysisDiskRequestObserver() != "" }

// A retained server is a separate process with semantic observer globals
// captured at startup. Keep observer requests in the client process so their
// output/validation switches describe this invocation, not the server's
// startup environment. Backend parity also depends on a lexer package global
// captured at startup, but it does not require bypassing semantic disk state.
func retainedRequestRequiresLocalProcess() bool {
	// A supervised rebuild has a process-group deadline. The retained server
	// runs outside that group and does not cancel compilation on disconnect, so
	// forwarding would allow work to continue after the deadline.
	if os.Getenv("ELISA_REBUILD_SUPERVISED") == "1" {
		return true
	}
	// The outer s0cache certificate records process-local SMT taint. A retained
	// server has independent semantic state, so its result cannot be certified
	// by this client process. Keep certificate-backed requests local.
	if os.Getenv("ELISACORE_CACHE_CERTIFICATE") != "" {
		return true
	}
	return analysisDiskRequestObserverEnabled() || os.Getenv("ELISA_BACKEND_PARITY_OUT") != ""
}

const analysisStateMaxBytes = 2 << 30

type analysisDiskArtifact struct{ key, path string }

func analysisDiskArtifactFor(program *loadedProgram, options semantic.AnalyzeOptions) (analysisDiskArtifact, bool) {
	return analysisDiskArtifactForAuthority(program, options, true)
}

func analysisDiskArtifactForAuthority(program *loadedProgram, options semantic.AnalyzeOptions, includeOrigins bool) (analysisDiskArtifact, bool) {
	return analysisDiskArtifactPlaced(program, options, includeOrigins, func(text string) string { return text })
}

// analysisDiskArtifactPlaced is the artifact of the same request in another folder: PLACE gives
// each path, setting and option as it would be there.
func analysisDiskArtifactPlaced(program *loadedProgram, options semantic.AnalyzeOptions, includeOrigins bool, place func(string) string) (analysisDiskArtifact, bool) {
	if program == nil || program.file != nil || len(program.easm) != 0 || !isSurfaceSourcePath(program.filename) {
		return analysisDiskArtifact{}, false
	}
	h := sha256.New()
	testRunnerCacheWriteString(h, "semantic-disk-state-v1")
	stamp, err := analysisSourceIdentity()
	if err != nil {
		return analysisDiskArtifact{}, false
	}
	testRunnerCacheWriteString(h, stamp)
	cwd, err := os.Getwd()
	if err != nil {
		return analysisDiskArtifact{}, false
	}
	testRunnerCacheWriteString(h, place(cwd))
	testRunnerCacheWriteString(h, place(program.filename))
	encoded, err := json.Marshal(options)
	if err != nil {
		return analysisDiskArtifact{}, false
	}
	testRunnerCacheWriteBytes(h, "options", []byte(place(string(encoded))))
	for _, entry := range compilerCacheEnvKey() {
		name, _, _ := strings.Cut(entry, "=")
		// These controls only select backend emission strategy. They cannot change
		// semantic facts or diagnostics, so switching codegen modes must still be
		// able to restore the same portable analysis snapshot.
		if analysisDiskBackendStrategyEnv[name] {
			continue
		}
		testRunnerCacheWriteString(h, place(entry))
	}
	paths, err := json.Marshal(diagnosticPathInputs(program.filename, program.source))
	if err != nil {
		return analysisDiskArtifact{}, false
	}
	testRunnerCacheWriteBytes(h, "diagnostic-paths", []byte(place(string(paths))))
	origins := make([]string, len(program.sourceFiles))
	for i, origin := range program.sourceFiles {
		origins[i] = place(origin)
	}
	sort.Strings(origins)
	if includeOrigins {
		for _, origin := range origins {
			testRunnerCacheWriteString(h, "source-authority="+origin)
		}
	}
	target, err := backend.ResolveTargetIdentity(options.TargetTriple)
	if err != nil {
		return analysisDiskArtifact{}, false
	}
	writeResolvedNativeCacheTarget(h, target)
	if options.EnableSMT {
		selector := smt.ResolveBinary("")
		testRunnerCacheWriteString(h, "smt-selector="+selector)
		if selected, err := exec.LookPath(selector); err == nil {
			stamp, err := toolchainNativeContentStamp(selected)
			if err != nil {
				return analysisDiskArtifact{}, false
			}
			testRunnerCacheWriteString(h, selected)
			testRunnerCacheWriteString(h, stamp)
		} else {
			testRunnerCacheWriteString(h, "smt-unavailable")
		}
	}
	root, err := buildCacheRoot()
	if err != nil {
		return analysisDiskArtifact{}, false
	}
	key := hex.EncodeToString(h.Sum(nil))
	return analysisDiskArtifact{key: key, path: filepath.Join(root, "analysis", key+".state")}, true
}

// These variables change only how the backend schedules or partitions code
// generation. They do not affect analysis facts, diagnostics, or source
// authority, so they must not fragment the portable semantic-state cache.
var analysisDiskBackendStrategyEnv = map[string]bool{
	"ELISACORE_OBJECT_PARTITIONS":           true,
	"ELISACORE_PARALLEL_IR":                 true,
	"ELISACORE_EXPERIMENT_PARTITION_SUBMIT": true,
	"ELISACORE_PARALLEL_OPT":                true,
	"ELISACORE_PARALLEL_OPT_IMPORT":         true,
	"ELISACORE_IR_IMPORTS":                  true,
	"ELISACORE_NATIVE_FRAGMENTS":            true,
	"ELISACORE_PARTITION_SCHEDULE":          true,
	// Only decides when a replayed state is republished as the baseline.
	"ELISACORE_ANALYSIS_REBASELINE_MS": true,
}

// Probe the configured storage by actual I/O, not mode bits (which can lie
// under ACLs, containers or privileged users). This is a best-effort prerequisite
// for automatic checkpoints, never cache admission or semantic authority.
func analysisDiskCheckpointStorageAvailable(artifact analysisDiskArtifact) error {
	dir := filepath.Dir(artifact.path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".analysis-checkpoint-probe-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write([]byte{0})
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Remove(file.Name())
}

func (a analysisDiskArtifact) header() []byte { return []byte("ELISACSTATE1\n" + a.key + "\n") }
func (a analysisDiskArtifact) read() ([]byte, error) {
	f, err := os.Open(a.path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	header := a.header()
	if !info.Mode().IsRegular() || info.Size() <= int64(len(header)) || info.Size() > analysisStateMaxBytes {
		return nil, fmt.Errorf("invalid analysis cache size")
	}
	// The stat-checked immutable file has a known size. Reading directly into
	// its final allocation avoids repeatedly copying a half-gigabyte snapshot
	// as io.ReadAll grows its buffer. A concurrent size change fails closed.
	data := make([]byte, int(info.Size()))
	if _, err := io.ReadFull(f, data); err != nil {
		return nil, err
	}
	var extra [1]byte
	if n, err := f.Read(extra[:]); n != 0 || err != io.EOF {
		return nil, fmt.Errorf("analysis cache size changed during read")
	}
	if !bytes.HasPrefix(data, header) {
		return nil, fmt.Errorf("analysis cache identity mismatch")
	}
	markAnalysisDiskArtifactUsed(a.path)
	return data[len(header):], nil
}
func (a analysisDiskArtifact) publish(data []byte) error {
	if len(data)+len(a.header()) > analysisStateMaxBytes {
		return fmt.Errorf("analysis cache state exceeds size limit")
	}
	if err := os.MkdirAll(filepath.Dir(a.path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(a.path), ".analysis-publish-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(a.header()); err == nil {
		_, err = f.Write(data)
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := os.Rename(f.Name(), a.path); err != nil {
		return err
	}
	if strings.HasSuffix(a.path, analysisDiskCompleteStateSuffix) {
		evictAnalysisDiskCache(filepath.Dir(a.path), a.path, analysisDiskCacheBudgetBytes())
	}
	return nil
}

// analysisSourceStamp is the digest of the Go inputs that can change analysis
// results or the saved state's encoding: the packages semantic depends on, the
// main-package files that build, restore and replay that state, and the module
// metadata. scripts/stage0_provenance.py computes it and embeds it with -X, so a
// Stage0 change outside those inputs (backend, runtime, CLI) keeps the analysis
// cache. A build without it falls back to the whole executable's digest.
var analysisSourceStamp string

func analysisSourceIdentity() (string, error) {
	if len(analysisSourceStamp) == 64 {
		return "analysis-source:" + analysisSourceStamp, nil
	}
	return compilerSourceStamp()
}

// smtSourceStamp is the digest of ./src/smt and its dependencies, embedded the
// same way. Unsat proof records key on it, so analyzer changes keep them.
var smtSourceStamp string

func smtSourceIdentity() (string, error) {
	if len(smtSourceStamp) == 64 {
		return "smt-source:" + smtSourceStamp, nil
	}
	return compilerSourceStamp()
}

// Replays at least this long republish the updated state as the baseline
// (ELISACORE_ANALYSIS_REBASELINE_MS overrides; 0 republishes after every replay).
func analysisDiskRebaselineAfter() time.Duration {
	if text := os.Getenv("ELISACORE_ANALYSIS_REBASELINE_MS"); text != "" {
		if ms, err := strconv.Atoi(text); err == nil && ms >= 0 {
			return time.Duration(ms) * time.Millisecond
		}
	}
	return 5 * time.Second
}

// analysisRelocateMarkerSuffix names the sidecar asking the next replay to keep
// proof-report coordinates current so its state can be published.
const analysisRelocateMarkerSuffix = ".relocate"

func debugAnalysisDisk(stderr io.Writer, format string, args ...any) {
	if os.Getenv("ELISACORE_ANALYSIS_CACHE_DEBUG") == "1" {
		fmt.Fprintf(stderr, "[analysis-disk] "+format+"\n", args...)
	}
}

func analyzeSemanticFromDisk(program *loadedProgram, file *ast.File, options semantic.AnalyzeOptions, stderr io.Writer, pending *analysisDiskRestoration) *semantic.Result {
	artifact, eligible := analysisDiskArtifactFor(program, options)
	if !eligible {
		return analyzeUncachedProgramSource(program, file, options, stderr)
	}
	var state *semantic.RetainedAnalysis
	var result *semantic.Result
	var buildCheckpoint *analysisDiskBuildCheckpoint
	checkpointTried := false
	unchanged := false
	replayed := false
	replayElapsed := time.Duration(0)
	started := time.Now()
	if pending == nil || pending.artifact.key != artifact.key {
		pending.join()
		pending = startAnalysisDiskRestoration(program, options)
	}
	pending.join()
	if file == nil && (pending == nil || pending.build == nil) {
		var ok bool
		file, ok = parseLoadedProgramSource(program, stderr)
		if !ok {
			return nil
		}
	}
	if pending != nil {
		buildCheckpoint = pending.build
		checkpointTried = pending.buildTried
		if pending.buildTried && pending.buildErr != nil && !os.IsNotExist(pending.buildErr) {
			debugAnalysisDisk(stderr, "declined checkpoint: %v", pending.buildErr)
		}
	}
	if pending != nil && pending.build != nil {
		debugAnalysisDisk(stderr, "prefer exact bootstrap checkpoint over completed baseline")
	} else if pending != nil && pending.loaded {
		started = pending.started
		restored, preparation, err := pending.state, pending.preparation, pending.err
		if err == nil && !restored.MatchesInvocation(program.filename, options) {
			err = fmt.Errorf("analysis invocation mismatch")
		}
		if err == nil {
			state = restored
			if pending.familyReplay {
				debugAnalysisDisk(stderr, "replay source-family baseline")
			}
			if pending.movedFrom != "" {
				debugAnalysisDisk(stderr, "replay the baseline of %s", pending.movedFrom)
			}
			debugAnalysisDisk(stderr, "restore %s bytes=%d in=%v", artifact.key[:12], pending.bytes, time.Since(started).Round(time.Millisecond))
			if cached, ok := state.ResultForSource(program.source); ok && !pending.familyReplay {
				result = cached
				unchanged = true
				debugAnalysisDisk(stderr, "reuse unchanged revision")
			} else {
				if state.Refused() {
					err = fmt.Errorf("the stored analysis was refused")
				} else if preparation.prepared.AcceptsScratch(preparation.file) {
					if preparation.file == nil {
						debugAnalysisDisk(stderr, "scratch parsing deferred until needed")
					} else {
						debugAnalysisDisk(stderr, "prepared scratch in=%v", preparation.elapsed.Round(time.Millisecond))
					}
					// Without --explain nothing reads the report's coordinates in a
					// replay. A slow replay that must rebaseline leaves a marker so
					// the next process relocates and can publish its state.
					_, relocateMarked := os.Stat(artifact.path + analysisRelocateMarkerSuffix)
					// The state of another tree becomes this tree's own after the first replay.
					state.DeferProofReportCoordinates = !program.proofReportRequested && relocateMarked != nil && pending.movedFrom == ""
					updateStart := time.Now()
					result, err = state.UpdatePrepared(file, preparation.file, program.source, preparation.prepared)
					if err == nil {
						// Keep the admitted baseline immutable. Replaying a
						// supported source delta is much cheaper than writing
						// the entire graph, and reuses the same identity domain
						// on repeated edits/reverts in fresh processes.
						replayed = true
						replayElapsed = time.Since(updateStart)
						debugAnalysisDisk(stderr, "update changed=%d in=%v fast=%v%s", state.LastStats.Changed, time.Since(updateStart).Round(time.Millisecond), state.LastStats.FastPrepared, retainedFastNote(state.LastStats.FastDeclined))
						debugAnalysisDisk(stderr, "update phases pairing=%v scratch=%v compare=%v bodies=%v post=%v", state.LastStats.Pairing.Round(time.Millisecond), state.LastStats.Scratch.Round(time.Millisecond), state.LastStats.Compare.Round(time.Millisecond), state.LastStats.Bodies.Round(time.Millisecond), state.LastStats.Post.Round(time.Millisecond))
					}
				} else {
					err = fmt.Errorf("scratch parse failed")
				}
				if err != nil {
					debugAnalysisDisk(stderr, "fallback: %v", err)
					if pending != nil {
						rememberAnalysisReplayDecline(pending.shadowed)
					}
					state, restored, preparation = nil, nil, analysisScratchPreparation{}
					result = nil
					// Update can consume its parse even on a late fallback.
					if fresh, ok := pending.startOver(program); ok {
						file = fresh
					}
				}
			}
		} else {
			debugAnalysisDisk(stderr, "declined state: %v", err)
			pending.release()
		}
	}
	if result == nil {
		coldStart := time.Now()
		var pristine *ast.File
		if pending != nil {
			pristine = pending.coldPristine
		}
		if analysisDiskBootstrapEnabled() {
			if os.Getenv("ELISACORE_ANALYSIS_BOOTSTRAP") == "" {
				if err := analysisDiskCheckpointStorageAvailable(artifact); err != nil {
					// Persistent state is optional. Without writable storage,
					// use the established uncached analyzer rather than turn
					// unfinished progress into a compile failure. The external
					// process cap still applies; no deadline clock is reset.
					debugAnalysisDisk(stderr, "automatic checkpoint storage unavailable: %v; uncached local analysis", err)
					return analyzeUncachedProgramSource(program, file, options, stderr)
				}
			}
			result, state = advanceAnalysisDiskBuildWithCheckpoint(program, file, options, artifact, stderr, analysisDiskResumeCheckpoint(buildCheckpoint, pending), checkpointTried)
		} else {
			if pristine == nil {
				pristine, _ = parseAnalysisBuildPristine(program)
			}
			if pristine == nil {
				return semantic.AnalyzeWithOptions(file, options)
			}
			result, state = semantic.AnalyzeRetained(file, pristine, program.source, options)
		}
		debugAnalysisDisk(stderr, "cold analysis in=%v", time.Since(coldStart).Round(time.Millisecond))
	}
	// A baseline far behind the source makes every later process replay every edit
	// since it was written. Once a replay costs more than rewriting the state, the
	// updated state (the same graph the retained server keeps across edits) becomes
	// the new baseline, so the next edit replays only itself. An accepted baseline stays when
	// the edited program is refused, since a refused one is no base for the correction.
	moved := pending != nil && pending.movedFrom != ""
	rebaseline := replayed && !state.Refused() && (moved || replayElapsed >= analysisDiskRebaselineAfter())
	if replayed && !rebaseline {
		debugAnalysisDisk(stderr, "replay baseline; checkpoint unchanged")
	}
	if rebaseline {
		debugAnalysisDisk(stderr, "replay took %v; rebaseline", replayElapsed.Round(time.Millisecond))
	}
	if rebaseline && state != nil && state.ProofCoordinatesDeferred() {
		debugAnalysisDisk(stderr, "rebaseline deferred to the next build: proof coordinates not relocated")
		_ = os.WriteFile(artifact.path+analysisRelocateMarkerSuffix, nil, 0o644)
		rebaseline = false
	}
	if state != nil && !unchanged && (!replayed || rebaseline) {
		saveStart := time.Now()
		capacity := 0
		if buildCheckpoint != nil && buildCheckpoint.bytes >= 32<<20 {
			// The completed snapshot adds comparison metadata to the analyzed
			// graph. Use the checkpoint as a lower bound for the wire size.
			capacity = min(buildCheckpoint.bytes+buildCheckpoint.bytes/4, 1<<30)
		}
		data, err := state.MarshalStateWithCapacity(capacity)
		if err == nil {
			current, valid := analysisDiskArtifactFor(program, options)
			if valid && current.key == artifact.key {
				err = artifact.publish(data)
			} else {
				err = fmt.Errorf("analysis inputs changed during build")
			}
		}
		if err != nil {
			debugAnalysisDisk(stderr, "not stored: %v", err)
		} else {
			debugAnalysisDisk(stderr, "store bytes=%d in=%v", len(data), time.Since(saveStart).Round(time.Millisecond))
			// Retain a durable cold boundary until completed publication succeeds.
			building := analysisBuildArtifact(artifact, program.source)
			_ = os.Remove(building.path)
			_ = os.Remove(building.path + ".slow")
			_ = os.Remove(building.path + ".replay-declined")
			_ = os.Remove(artifact.path + analysisRelocateMarkerSuffix)
			if err := artifact.publishBaselineSource(program.source); err != nil {
				debugAnalysisDisk(stderr, "baseline source not stored: %v", err)
			}
			if err := publishAnalysisDiskFamily(program, options, artifact); err != nil {
				debugAnalysisDisk(stderr, "family not stored: %v", err)
			}
			if err := publishAnalysisDiskTree(program, options, artifact); err != nil {
				debugAnalysisDisk(stderr, "not offered to other trees: %v", err)
			}
		}
	}
	return result
}

func analyzeUncachedProgramSource(program *loadedProgram, file *ast.File, options semantic.AnalyzeOptions, stderr io.Writer) *semantic.Result {
	if file == nil {
		var ok bool
		file, ok = parseLoadedProgramSource(program, stderr)
		if !ok {
			return nil
		}
	}
	return semantic.AnalyzeWithOptions(file, options)
}
