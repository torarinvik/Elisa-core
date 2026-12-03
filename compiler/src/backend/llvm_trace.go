//go:build cgo

package backend

import (
	"unsafe"

	"elisacore/src/ast"
	"elisacore/src/backend/llvm"
	"elisacore/src/semantic"
)

// traceCapturableScalar reports whether a value of this semantic type fits a single
// integer register and is safe to widen to i64 for recording. Aggregates, error unions,
// optionals, dstr etc. are skipped (recorded as a plain step) -- both because they do not
// fit i64 and because their LLVM value representation is not always a plain scalar the
// widening helper can consume.
func traceCapturableScalar(t semantic.Type) bool {
	if t == nil {
		return false
	}
	if _, ok := t.(*semantic.RefType); ok {
		return true
	}
	return isNumericType(t) || semantic.IsBoolType(t)
}

// traceState drives -ftrace instrumentation: it emits a call to
// elisa_trace_record(func_name, line) at every statement. The runtime (in
// debug_referee.elisa) keeps only a fixed-size ring of recent steps, giving bounded
// "rewind a few steps" observability with no reversible execution. The function name is
// passed as a pointer to a per-function private string constant, so there is no separate
// id/name table to maintain or relocate.
type traceState struct {
	g          *llvmGenerator
	recordFn   llvm.ValueRef
	recordFnTy llvm.TypeRef
	valueFn    llvm.ValueRef
	valueFnTy  llvm.TypeRef
	nameCache  map[string]llvm.ValueRef
}

func (g *llvmGenerator) initTrace() {
	if g == nil || g.module == nil || g.trace != nil {
		return
	}
	t := &traceState{g: g, nameCache: map[string]llvm.ValueRef{}}
	var fnTy llvm.TypeRef
	t.recordFn = llvm.DeclareTraceRecord(g.module, g.context, &fnTy)
	t.recordFnTy = fnTy
	var valFnTy llvm.TypeRef
	t.valueFn = llvm.DeclareTraceRecordValue(g.module, g.context, &valFnTy)
	t.valueFnTy = valFnTy
	g.trace = t
}

// nameGlobalFor returns a private, deduplicated string constant for a name (function or
// variable). Caching keeps one global per distinct name.
func (t *traceState) nameGlobalFor(name string) llvm.ValueRef {
	if g, ok := t.nameCache[name]; ok {
		return g
	}
	nameC := llvm.CString(name)
	g := llvm.TraceStringGlobal(t.g.module, t.g.context, nameC, llvm.Size(len(name)))
	llvm.Free(unsafe.Pointer(nameC))
	t.nameCache[name] = g
	return g
}

// recordValue emits a value record if the value widens to i64 (scalar/pointer); otherwise
// it falls back to a plain step record so the line still appears in the path.
func (t *traceState) recordValue(state *functionState, line int, varName string, value llvm.ValueRef, valueType semantic.Type) {
	if t == nil || state == nil || state.builder == nil || state.traceNameGlobal == nil {
		return
	}
	if line < 0 {
		line = 0
	}
	var v64 llvm.ValueRef
	if value != nil && traceCapturableScalar(valueType) {
		v64 = llvm.TraceValueToI64(state.builder, t.g.context, value)
	}
	if v64 == nil || varName == "" || varName == "_" {
		t.recordStep(state, line)
		return
	}
	varGlobal := t.nameGlobalFor(varName)
	llvm.BuildTraceValueCall(state.builder, t.g.context, t.valueFnTy, t.valueFn,
		state.traceNameGlobal, llvm.Unsigned(line), varGlobal, v64, llvm.Unsigned(traceValueSigned(valueType)))
}

func traceValueSigned(t semantic.Type) uint {
	if t == nil {
		return 0
	}
	if bitInt, ok := t.(*semantic.BitIntType); ok && bitInt.Signed {
		return 1
	}
	builtin, ok := t.(*semantic.BuiltinType)
	if !ok {
		return 0
	}
	switch builtin.Name {
	case "int", "i8", "i16", "i32", "i64", "isize":
		return 1
	default:
		return 0
	}
}

// recordStmt emits the per-statement record call. It runs after setLoc so the call
// inherits the current debug location when -g is also enabled.
func (t *traceState) recordStmt(state *functionState, stmt ast.Stmt) {
	if t == nil || state == nil || stmt == nil || state.builder == nil || state.traceNameGlobal == nil {
		return
	}
	// Declarations and assignments self-record (with their value) in their own handlers;
	// skip the generic step here so each such line produces exactly one entry.
	switch stmt.(type) {
	case *ast.VarDeclStmt, *ast.AssignStmt:
		return
	}
	t.recordStep(state, stmt.Pos().Line)
}

// recordStep emits a plain step record (function + line) -- the execution path with no
// captured value.
func (t *traceState) recordStep(state *functionState, line int) {
	if t == nil || state == nil || state.builder == nil || state.traceNameGlobal == nil {
		return
	}
	if line < 0 {
		line = 0
	}
	llvm.BuildTraceCall(state.builder, t.g.context, t.recordFnTy, t.recordFn,
		state.traceNameGlobal, llvm.Unsigned(line))
}
