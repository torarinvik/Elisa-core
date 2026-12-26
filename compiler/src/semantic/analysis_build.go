package semantic

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"reflect"
	"sync/atomic"
	"time"

	"elisacore/src/ast"
	"elisacore/src/lexer"
)

// AnalysisBuild is an unfinished initial analysis. It never exposes a semantic
// Result until every declaration and whole-program check has completed. Between
// declarations it can be saved and restored by a later ordinary process.
// Checkpoints admit only the exact same source and invocation, unlike the
// completed RetainedAnalysis, which supports incremental edits.
type AnalysisBuild struct {
	// Recorded parser notices can be replayed for an exact bootstrap resume.
	SourceParseRecorded  bool
	SourceParseNotices   []string
	externalSourceDigest [sha256.Size]byte
	retained             *RetainedAnalysis
	file                 *ast.File
	loweredFile          *ast.File
	steps                []analysisStep   // callees first
	spans                []diagnosticSpan // what each declaration reported, by its place
	next                 int
	postNext             int
	started              bool
	done                 bool
	LastStats            AnalysisBuildStats
	lateStarted          bool
	lateNext             int
	lateLast             map[*ast.FuncDecl]int
}

// AnalysisBuildStats describes the latest step, including the indivisible
// declaration that most exceeded the requested time slice.
type AnalysisBuildStats struct {
	Declarations    int
	PostPhases      int
	LastPostPhase   string
	Elapsed         time.Duration
	Slowest         time.Duration
	SlowestPosition lexer.Pos
	PostFrames      int
}

// BeginAnalysisBuild completes the declaration phase and stops before bodies.
// The build owns file and any supplied independent comparison parse of src.
// Pass nil for pristine to defer that parse until a completed baseline needs it.
func BeginAnalysisBuild(file, pristine *ast.File, src []byte, options AnalyzeOptions) (*AnalysisBuild, error) {
	if file == nil {
		return nil, fmt.Errorf("missing build AST")
	}
	r := &RetainedAnalysis{options: options, pristine: pristine, src: src, windows: map[*ast.FuncDecl][2]int{}, rbDeps: map[*ast.FuncDecl]map[*ast.FuncDecl]bool{}, frameDiags: map[*ast.FuncDecl][]Diagnostic{}}
	build := &AnalysisBuild{retained: r}
	pendingRetainedMu.Lock()
	defer pendingRetainedMu.Unlock()
	analyzeWithLookupRecorder(file, options, nil, nil, nil, &analysisSetup{retained: r, build: build})
	if r.a == nil || build.file == nil {
		return nil, fmt.Errorf("declaration phase did not create a resumable analysis")
	}
	build.steps, _ = calleesFirst(r.decls)
	return build, nil
}

// Advance analyzes at most maxDeclarations declarations, callees first, or stops
// at the next declaration or final-check boundary after budget expires. Each
// final-check phase also counts against the unit limit. The late return-borrow
// phase can yield between frame checks when its time budget expires. A non-positive
// limit means no limit. A declaration is indivisible, and functions that call each
// other count as one: callers must still enforce their process timeout. Bounded calls
// leave finishing checks for a subsequent step after the last body, so publication
// need not share that body's time budget.
// Calls may not overlap any other semantic analysis.
func (b *AnalysisBuild) Advance(maxDeclarations int, budget time.Duration) (*Result, *RetainedAnalysis, error) {
	return b.AdvanceBefore(maxDeclarations, budget, -1)
}

// analysisBuildRunning is the index of the declaration an Advance is analyzing,
// or -1. A watchdog reads it to name a body that is still running at its
// process deadline.
var analysisBuildRunning atomic.Int64

func init() { analysisBuildRunning.Store(-1) }

// RunningDeclaration reports the declaration index being analyzed, or -1.
func RunningDeclaration() int { return int(analysisBuildRunning.Load()) }

// AdvanceBefore is Advance that also stops before declaration stopBefore unless
// it is the first one of this step, so a body known to be slow starts with a
// whole step's budget. A negative stopBefore never stops.
func (b *AnalysisBuild) AdvanceBefore(maxDeclarations int, budget time.Duration, stopBefore int) (*Result, *RetainedAnalysis, error) {
	if err := b.validate(); err != nil {
		return nil, nil, err
	}
	if b.done {
		return b.retained.result, b.retained, nil
	}
	pendingRetainedMu.Lock()
	defer pendingRetainedMu.Unlock()
	r := b.retained
	a := r.a
	defer a.closeSMT()
	started := time.Now()
	b.LastStats = AnalysisBuildStats{}
	defer func() { b.LastStats.Elapsed = time.Since(started) }()
	if !b.started {
		a.recordVerifiedTaskGroupSubmitsInDecls(r.decls)
		a.bodyDiagnosticsStart = len(a.diagnostics)
		b.spans = make([]diagnosticSpan, len(r.decls))
		b.started = true
	}
	completed := 0
	for b.next < len(b.steps) {
		if completed > 0 && (maxDeclarations > 0 && completed >= maxDeclarations || budget > 0 && time.Since(started) >= budget || b.next == stopBefore) {
			break
		}
		declStart := time.Now()
		analysisBuildRunning.Store(int64(b.next))
		step := b.steps[b.next]
		a.analyzeStep(r.decls, step, b.spans)
		analysisBuildRunning.Store(-1)
		if elapsed := time.Since(declStart); elapsed > b.LastStats.Slowest {
			b.LastStats.Slowest, b.LastStats.SlowestPosition = elapsed, r.decls[step.Places[0]].Decl.Pos()
		}
		b.LastStats.Declarations++
		b.next++
		completed++
		if b.next == len(b.steps) {
			a.putBackInWrittenOrder(r.decls, b.spans, a.bodyDiagnosticsStart)
			b.spans = nil
		}
	}
	if b.postNext == 0 && !b.lateStarted {
		r.bodyEnd = len(a.diagnostics)
	}
	if b.next < len(b.steps) || completed > 0 && (maxDeclarations > 0 && completed >= maxDeclarations || budget > 0 && time.Since(started) >= budget) {
		return nil, nil, nil
	}
	// Give final checks their own bounded step after the last body, even when
	// that body left unused budget. A final check and checkpoint serialization
	// may otherwise exceed the process deadline together with the last bodies.
	// completed>0 lets a restored boundary proceed and leaves empty builds alone.
	if completed > 0 && b.postNext == 0 && (maxDeclarations > 0 || budget > 0) {
		return nil, nil, nil
	}
	// Count post phases as scheduling units too, so tests and callers can force
	// a checkpoint at each boundary without changing any semantic policy.
	for b.postNext < len(analysisPostPhaseNames) {
		if completed > 0 && (maxDeclarations > 0 && completed >= maxDeclarations || budget > 0 && time.Since(started) >= budget) {
			return nil, nil, nil
		}
		b.LastStats.LastPostPhase = analysisPostPhaseNames[b.postNext]
		if b.postNext == 0 {
			complete := false
			postTimed(analysisPostPhaseNames[0], func() { complete = b.advanceLateReturnBorrowFrames(started, budget) })
			if !complete {
				return nil, nil, nil
			}
		} else {
			a.runPostPhase(b.postNext, r.decls, r.options, nil)
		}
		b.postNext++
		b.LastStats.PostPhases++
		completed++
	}
	if completed > 0 && (maxDeclarations > 0 && completed >= maxDeclarations || budget > 0 && time.Since(started) >= budget) {
		return nil, nil, nil
	}
	// Only a completed retained baseline needs its independent comparison parse.
	if r.pristine == nil {
		pristine, why := proofReportBindingSource(b.file.Filename, r.src)
		if why != "" {
			return nil, nil, fmt.Errorf("restore checkpoint comparison syntax: %s", why)
		}
		r.pristine = pristine
	}
	result := a.finishProgramResult(b.file, b.loweredFile, r.decls, r.options, nil)
	r.result = result
	r.refreshPlainDefaultProducts()
	b.done = true
	return result, r, nil
}

// Stop only between complete frame checks. All summaries and frame diagnostics
// stay in the checkpoint; the final result remains unavailable until every phase
// completes. A frame is indivisible, just like a body declaration.
func (b *AnalysisBuild) advanceLateReturnBorrowFrames(started time.Time, budget time.Duration) bool {
	r := b.retained
	a := r.a
	if !b.lateStarted {
		a.recheckFunctionEffects(r.decls)
		r.lateFrames = append(r.lateFrames[:0], a.returnBorrowLateFrames...)
		a.prepareLateReturnBorrowFrames()
		b.lateLast = lastReturnBorrowFrames(r.lateFrames)
		b.lateStarted = true
	}
	frames := r.lateFrames
	consumed := 0
	for b.lateNext < len(frames) {
		if consumed > 0 && budget > 0 && time.Since(started) >= budget {
			return false
		}
		index := b.lateNext
		late := frames[index]
		if b.lateLast[late.frame.fn] == index {
			frameStart := time.Now()
			a.evaluateLateReturnBorrowFrame(late)
			if elapsed := time.Since(frameStart); elapsed > b.LastStats.Slowest {
				b.LastStats.Slowest, b.LastStats.SlowestPosition = elapsed, late.frame.fn.Pos()
			}
		}
		b.lateNext++
		b.LastStats.PostFrames++
		consumed++
	}
	if len(frames) > 0 {
		r.keepReturnBorrowSummaries(a.returnBorrowFuncSummaries)
	}
	b.lateLast = nil
	return true
}

func (b *AnalysisBuild) Progress() (completed, total int) {
	if b == nil || b.retained == nil {
		return 0, 0
	}
	return b.next, len(b.steps)
}

// PostProgress reports completed whole-program checks. Body progress stays at
// its final count while these phases are resumed across processes.
func (b *AnalysisBuild) PostProgress() (int, int) {
	if b == nil {
		return 0, len(analysisPostPhaseNames)
	}
	return b.postNext, len(analysisPostPhaseNames)
}

// HasUncacheableSMTOutcome reports whether this in-progress build observed a
// solver outcome that makes its cursor unsafe to publish as a clean checkpoint.
func (b *AnalysisBuild) HasUncacheableSMTOutcome() bool {
	return b != nil && b.retained != nil && b.retained.a != nil && (b.retained.a.smtUnavailable || b.retained.a.smtSnapshotTainted)
}

func (b *AnalysisBuild) MatchesInvocation(filename string, src []byte, options AnalyzeOptions) bool {
	return b != nil && b.retained != nil && b.file != nil && b.file.Filename == filename && bytes.Equal(b.retained.src, src) && reflect.DeepEqual(b.retained.options, options)
}

func (b *AnalysisBuild) validate() error {
	if b == nil || b.retained == nil || b.retained.a == nil || b.file == nil || b.loweredFile == nil || b.retained.a.retained != b.retained || b.next < 0 || b.next > len(b.steps) {
		return fmt.Errorf("incomplete analysis build")
	}
	if b.started && b.next < len(b.steps) && len(b.spans) != len(b.retained.decls) {
		return fmt.Errorf("analysis build has no record of what its declarations reported")
	}
	if b.retained.plainDefaults != nil && (b.retained.plainDefaults.Updating || b.retained.plainDefaults.Poisoned) {
		return fmt.Errorf("analysis build retains an active/poisoned default contribution transaction")
	}
	if b.retained.a.noStorageOverlay != nil {
		return fmt.Errorf("construction no-storage overlay cannot be persisted/restored or resumed")
	}
	if b.retained.a.optimizationSymbolIdentityOverlay != nil {
		return fmt.Errorf("construction optimization-symbol identity overlay cannot be persisted/restored or resumed")
	}
	if b.retained.a.storeScanBinderOverlay != nil {
		return fmt.Errorf("construction store-scan binder overlay cannot be persisted/restored or resumed")
	}
	if b.retained.a.storeScanParamFactsOverlay != nil {
		return fmt.Errorf("construction store-scan parameter-facts overlay cannot be persisted/restored or resumed")
	}
	if b.retained.a.iterBinderElementOverlay != nil {
		return fmt.Errorf("construction iteration-binder overlay cannot be persisted/restored or resumed")
	}
	if b.retained.a.exprFactsOverlay != nil {
		return fmt.Errorf("analysis build retains a construction expression-facts overlay")
	}
	if b.retained.a.exprTypeOverlay != nil {
		return fmt.Errorf("analysis build retains a construction expression-type overlay")
	}
	if b.postNext < 0 || b.postNext > len(analysisPostPhaseNames) || b.postNext > 0 && b.next != len(b.steps) || b.done && b.postNext != len(analysisPostPhaseNames) {
		return fmt.Errorf("analysis build phase mismatch")
	}
	if !b.lateStarted && (b.lateNext != 0 || b.postNext > 0) || b.lateStarted && (b.next != len(b.steps) || b.lateNext < 0 || b.lateNext > len(b.retained.lateFrames) || b.postNext > 0 && b.lateNext != len(b.retained.lateFrames)) {
		return fmt.Errorf("analysis build late-frame mismatch")
	}
	if !b.lateStarted && b.lateLast != nil || b.postNext > 0 && b.lateLast != nil || b.lateStarted && b.postNext == 0 && b.lateNext < len(b.retained.lateFrames) && b.lateLast == nil {
		return fmt.Errorf("analysis build late-frame index mismatch")
	}
	if b.done != (b.retained.result != nil) {
		return fmt.Errorf("analysis build completion mismatch")
	}
	return nil
}

// MarshalState publishes only an idle checkpoint. Unsupported graph values
// reject the entire checkpoint; they are never silently dropped.
func (b *AnalysisBuild) MarshalState() ([]byte, error) {
	return b.MarshalStateWithCapacity(0)
}

// MarshalStateWithCapacity uses a prior checkpoint's size as an allocation hint.
// It preserves the same schema and validation as MarshalState.
func (b *AnalysisBuild) MarshalStateWithCapacity(capacity int) ([]byte, error) {
	return b.marshalState(capacity, false)
}

// MarshalStateWithExternalSource omits the expanded source when the caller can
// supply it again at restore time. The payload binds the exact source digest.
func (b *AnalysisBuild) MarshalStateWithExternalSource(capacity int) ([]byte, error) {
	return b.marshalState(capacity, true)
}

func (b *AnalysisBuild) marshalState(capacity int, externalSource bool) ([]byte, error) {
	pendingRetainedMu.Lock()
	defer pendingRetainedMu.Unlock()
	if err := b.validate(); err != nil {
		return nil, err
	}
	r := b.retained
	a := r.a
	if b.done {
		return nil, fmt.Errorf("analysis build is already complete")
	}
	if r.rbUpdating || r.depth != 0 || len(r.rbStack) != 0 || a.parallel != nil || len(a.storageViewLoopUseFrames) != 0 || len(a.returnBorrowAliasFrames) != 0 || len(a.returnBorrowAliasJournal) != 0 || len(a.returnBorrowDeferFrames) != 0 || a.smtSolver != nil {
		return nil, fmt.Errorf("analysis build is not idle")
	}
	if why := a.proofReportCheckpointFor(b.loweredFile); why != "" {
		return nil, fmt.Errorf("proof report checkpoint: %s", why)
	}
	if a.smtUnavailable {
		return nil, fmt.Errorf("solver availability was transient; retry analysis in the next process")
	}
	if a.smtSnapshotTainted {
		return nil, fmt.Errorf("solver query outcome was not reusable; retry analysis in the next process")
	}
	// The private build owns this independent comparison parse. Suspend its
	// reference while encoding so checkpoints carry source bytes once; restore
	// it before releasing the retained-analysis lock, including on error.
	pristine := r.pristine
	r.pristine = nil
	// Store-scan indexes are derived from declaration syntax. Rebuild them
	// on demand after restore instead of saving the index for every body
	// visited so far. Preserve the live indexes for an in-process advance.
	storeScanIndexes := a.storeScanIndexCache
	a.storeScanIndexCache = nil
	// Visible-name candidates depend only on the current lexical context
	// and registered aliases. The restored analyzer rebuilds them on demand.
	visibleCandidates := a.visibleCandidates
	a.visibleCandidates = visibleCandidateCache{}
	// These dependencies are computed from immutable local initializers.
	localDefinitionDeps := a.smtLocalDefDeps
	a.smtLocalDefDeps = nil
	// These predicates are derived from the frozen type graph. Keep their
	// live tables for in-process advances and rebuild them lazily on restore.
	typeMemos := [...]*map[Type]bool{
		&a.programLivedTypes, &a.regionRefsMemo, &a.affineHandleMemo,
		&a.typeParamMemo, &a.borrowedOwnerRefMemo, &a.mutableBorrowCapabilityMemo,
		&a.storeScanAddressMemo, &a.storeScanPlainValueMemo, &a.storeScanProgramLivedMemo,
		&a.storeScanNoStorageCache, &a.storeScanViewOnlyCache, &a.storeScanSharesCache,
	}
	var savedTypeMemos [len(typeMemos)]map[Type]bool
	for i, memo := range typeMemos {
		savedTypeMemos[i], *memo = *memo, nil
	}
	// The graph codec preserves slice backing storage. History only uses its
	// live entries, so spare capacity must not pull old queries into the file.
	history := a.smtHistory
	a.smtHistory = history[:len(history):len(history)]
	prefixes, historyCapacity := planCheckpointHistory(history)
	if prefixes != nil {
		a.smtHistory = nil
	}
	source := r.src
	if externalSource {
		b.externalSourceDigest = sha256.Sum256(source)
		r.src = nil
	}
	defer func() {
		a.smtHistory = history
		r.src = source
		b.externalSourceDigest = [sha256.Size]byte{}
		r.pristine = pristine
		a.storeScanIndexCache = storeScanIndexes
		a.visibleCandidates = visibleCandidates
		a.smtLocalDefDeps = localDefinitionDeps
		for i, memo := range typeMemos {
			*memo = savedTypeMemos[i]
		}
	}()
	data, err := semanticStateRegistry().EncodeFramedWithCapacity(b, capacity)
	if err == nil && prefixes != nil {
		data = appendCheckpointHistory(data, history, prefixes, historyCapacity)
	}
	return data, err
}

func RestoreAnalysisBuild(data []byte) (*AnalysisBuild, error) {
	return restoreAnalysisBuild(data, nil, false)
}

// RestoreAnalysisBuildWithSource accepts checkpoints whose expanded source is
// supplied by the caller, as well as self-contained checkpoints.
func RestoreAnalysisBuildWithSource(data, source []byte) (*AnalysisBuild, error) {
	return restoreAnalysisBuild(data, source, true)
}

func restoreAnalysisBuild(data, source []byte, externalSource bool) (*AnalysisBuild, error) {
	graph, compactHistory, err := splitCheckpointHistory(data)
	if err != nil {
		return nil, err
	}
	value, err := semanticStateRegistry().Decode(graph)
	if err != nil {
		return nil, err
	}
	b, ok := value.(*AnalysisBuild)
	if !ok {
		return nil, fmt.Errorf("not an analysis build checkpoint")
	}
	if err := b.validate(); err != nil {
		return nil, err
	}
	if b.done {
		return nil, fmt.Errorf("completed analysis is not a build checkpoint")
	}
	if b.retained.a.smtUnavailable || b.retained.a.smtSnapshotTainted {
		return nil, fmt.Errorf("solver state was transient; retry analysis in the next process")
	}
	if why := b.retained.a.proofReportCheckpointFor(b.loweredFile); why != "" {
		return nil, fmt.Errorf("proof report checkpoint: %s", why)
	}
	if b.externalSourceDigest != ([sha256.Size]byte{}) {
		if !externalSource || b.retained.src != nil || sha256.Sum256(source) != b.externalSourceDigest {
			return nil, fmt.Errorf("analysis build source mismatch")
		}
		b.retained.src = source
		b.externalSourceDigest = [sha256.Size]byte{}
	}
	if compactHistory != nil {
		if b.retained.a.smtHistory != nil {
			return nil, fmt.Errorf("duplicate checkpoint SMT history")
		}
		history, err := restoreCheckpointHistory(compactHistory)
		if err != nil {
			return nil, err
		}
		b.retained.a.smtHistory = history
	}
	b.retained.post = func(decls []scopedDecl, appended map[*ast.FuncDecl]*FuncType) {
		b.retained.a.runPostPhases(decls, b.retained.options, nil, appended)
	}
	return b, nil
}
