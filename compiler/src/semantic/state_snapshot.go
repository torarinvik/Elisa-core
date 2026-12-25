package semantic

import (
	"bytes"
	"fmt"
	"reflect"
	"sync"

	"elisacore/src/ast"
	"elisacore/src/statecache"
)

//go:generate go run ./stategen

var semanticStateRegistry = sync.OnceValue(func() *statecache.Registry {
	registry := statecache.New(semanticStateTypes(), func(t reflect.Type, name string) bool {
		// The callback is reconstructed from the restored analyzer and options. No
		// executable code or process address is ever part of the disk state.
		// A state is written only after an update, when it is recorded where it is used.
		return t != reflect.TypeFor[RetainedAnalysis]() || name != "post" && name != "recordedIn"
	}, func(v reflect.Value, i int) reflect.Value { return settable(v.Field(i)) })
	registerSemanticSliceAllocators(registry)
	statecache.RegisterTypedMap[map[ast.Expr]Type](registry)
	statecache.RegisterTypedMap[map[ast.Expr]OptimizationFacts](registry)
	registry.EnableParallelDecode()
	registry.InternZeroPointer(invalidType)
	registry.InternZeroPointer(neverType)
	registry.InternZeroPointer(nullType)
	return registry
})

// MarshalState snapshots an idle analysis. All fields must be representable;
// unsupported aliases or invocation resources reject publication entirely.
// The CLI admits it only in the opt-in disk-cache mode during qualification.
func (r *RetainedAnalysis) MarshalState() ([]byte, error) {
	return r.MarshalStateWithCapacity(0)
}

// MarshalStateWithCapacity optionally reserves the expected wire size.
func (r *RetainedAnalysis) MarshalStateWithCapacity(capacity int) ([]byte, error) {
	if r == nil || r.a == nil || r.result == nil || r.rbUpdating || r.indexProofsUpdating || r.indexProofsByFunc != nil || r.indexProofsByDecl != nil || r.depth != 0 || r.hasFuncNameUsageTransientState() {
		return nil, fmt.Errorf("analysis is not idle")
	}
	if r.proofCoordinatesDeferred {
		return nil, fmt.Errorf("proof report coordinates were deferred")
	}
	if r.recordedIn.moves() {
		return nil, fmt.Errorf("the analysis was not updated since it moved here")
	}
	if r.plainDefaults != nil && (r.plainDefaults.Updating || r.plainDefaults.Poisoned) {
		return nil, fmt.Errorf("default contribution transaction is active or poisoned")
	}
	if why := r.a.proofReportCheckpointFor(r.result.LoweredFile); why != "" {
		return nil, fmt.Errorf("proof report authority: %s", why)
	}
	if r.a.noStorageOverlay != nil {
		return nil, fmt.Errorf("construction no-storage overlay cannot be persisted/restored or resumed")
	}
	if r.a.optimizationSymbolIdentityOverlay != nil {
		return nil, fmt.Errorf("construction optimization-symbol identity overlay cannot be persisted/restored or resumed")
	}
	if r.a.storeScanBinderOverlay != nil {
		return nil, fmt.Errorf("construction store-scan binder overlay cannot be persisted/restored or resumed")
	}
	if r.a.storeScanParamFactsOverlay != nil {
		return nil, fmt.Errorf("construction store-scan parameter-facts overlay cannot be persisted/restored or resumed")
	}
	if r.a.iterBinderElementOverlay != nil {
		return nil, fmt.Errorf("construction iteration-binder overlay cannot be persisted/restored or resumed")
	}
	if r.a.exprFactsOverlay != nil {
		return nil, fmt.Errorf("construction expression-facts overlay cannot be persisted/restored")
	}
	if r.a.exprTypeOverlay != nil {
		return nil, fmt.Errorf("construction expression-type overlay cannot be persisted")
	}
	if r.a.currentIndexProofContext || r.a.currentIndexProofHeaderOwner != nil || r.a.currentIndexProofOrigin != nil || r.a.currentIndexProofHeader {
		return nil, fmt.Errorf("analysis still owns an index-proof context")
	}
	if len(r.a.storageViewLoopUseFrames) != 0 || len(r.a.returnBorrowAliasFrames) != 0 || len(r.a.returnBorrowAliasJournal) != 0 || len(r.a.returnBorrowDeferFrames) != 0 || r.a.smtSolver != nil || r.result.shared != nil {
		return nil, fmt.Errorf("analysis still owns invocation resources")
	}
	if r.a.smtUnavailable {
		return nil, fmt.Errorf("solver availability was transient; retry analysis in the next process")
	}
	if r.a.smtSnapshotTainted {
		return nil, fmt.Errorf("solver query outcome was not reusable; retry analysis in the next process")
	}
	r.captureBodyUses()
	r.precomputeBaselineDigests()
	if !r.ensureFuncNameUsageIndex(r.decls) {
		return nil, fmt.Errorf("function value-name usage index could not be bound to retained declarations")
	}
	if why := r.a.proofReportCheckpointFor(r.result.LoweredFile); why != "" {
		return nil, fmt.Errorf("proof report checkpoint: %s", why)
	}
	r.pre = r.pre.comparisonState()
	return r.marshalComparisonProjection(capacity)
}

func RestoreAnalysisState(data []byte) (*RetainedAnalysis, error) {
	return restoreAnalysisState(func() (any, error) { return semanticStateRegistry().Decode(data) })
}

func restoreAnalysisState(decode func() (any, error)) (*RetainedAnalysis, error) {
	value, err := decode()
	if err != nil {
		return nil, err
	}
	r, ok := value.(*RetainedAnalysis)
	if !ok || r == nil || r.a == nil || r.result == nil || r.result.analyzer != r.a || r.a.retained != r {
		return nil, fmt.Errorf("incomplete semantic state")
	}
	if r.a.smtUnavailable || r.a.smtSnapshotTainted {
		return nil, fmt.Errorf("solver state was transient; retry analysis in the next process")
	}
	if r.hasFuncNameUsageTransientState() {
		return nil, fmt.Errorf("function value-name usage update state is transient")
	}
	if r.plainDefaults != nil && (r.plainDefaults.Updating || r.plainDefaults.Poisoned) {
		return nil, fmt.Errorf("default contribution transaction is active or poisoned")
	}
	if r.a.noStorageOverlay != nil {
		return nil, fmt.Errorf("construction no-storage overlay cannot be persisted/restored or resumed")
	}
	if r.a.optimizationSymbolIdentityOverlay != nil {
		return nil, fmt.Errorf("construction optimization-symbol identity overlay cannot be persisted/restored or resumed")
	}
	if r.a.storeScanBinderOverlay != nil {
		return nil, fmt.Errorf("construction store-scan binder overlay cannot be persisted/restored or resumed")
	}
	if r.a.storeScanParamFactsOverlay != nil {
		return nil, fmt.Errorf("construction store-scan parameter-facts overlay cannot be persisted/restored or resumed")
	}
	if r.a.iterBinderElementOverlay != nil {
		return nil, fmt.Errorf("construction iteration-binder overlay cannot be persisted/restored or resumed")
	}
	if r.a.exprFactsOverlay != nil {
		return nil, fmt.Errorf("persisted construction expression-facts overlay is unsupported")
	}
	if r.a.exprTypeOverlay != nil {
		return nil, fmt.Errorf("persisted construction expression-type overlay is unsupported")
	}
	if why := r.a.proofReportCheckpointFor(r.result.LoweredFile); why != "" {
		return nil, fmt.Errorf("proof report authority: %s", why)
	}
	r.pre = r.pre.comparisonState()
	r.post = func(decls []scopedDecl, appended map[*ast.FuncDecl]*FuncType) {
		r.a.runPostPhases(decls, r.options, nil, appended)
	}
	return r, nil
}

// MatchesInvocation guards the source root and semantic options in addition to
// the CLI's compiler/environment/toolchain cache identity.
func (r *RetainedAnalysis) MatchesInvocation(filename string, options AnalyzeOptions) bool {
	return r != nil && r.result != nil && r.result.File != nil && r.result.File.Filename == filename && reflect.DeepEqual(r.options, options)
}

func (r *RetainedAnalysis) ResultForSource(source []byte) (*Result, bool) {
	if r == nil || r.a == nil || r.result == nil || r.a.smtUnavailable || r.a.smtSnapshotTainted || r.recordedIn.moves() || !bytes.Equal(r.src, source) {
		return nil, false
	}
	return r.result, true
}

// Refused reports whether the analysis ended with errors. Such a state answers for its own
// source and is no base for an edited one: a pass that stopped at an error, or decided
// something because of it, left facts that the update of another function would not question.
func (r *RetainedAnalysis) Refused() bool {
	return r != nil && r.result != nil && len(r.result.Errors()) != 0
}

// HasUncacheableSMTOutcome reports whether analysis or code-generation
// specialization used solver state that cannot safely back a persistent build
// artifact. Call after generation so private specialization outcomes are seen.
func (r *Result) HasUncacheableSMTOutcome() bool {
	if r == nil || r.analyzer == nil {
		return false
	}
	unlock := r.lockAnalyzer()
	defer unlock()
	return r.analyzer.smtUnavailable || r.analyzer.smtSnapshotTainted
}
