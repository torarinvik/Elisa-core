//go:build cgo

package backend

import (
	"fmt"
	"reflect"
	"unsafe"

	"elisacore/src/ast"
	"elisacore/src/backend/llvm"
	"elisacore/src/lexer"
)

// comprehensionAliasContextForLoop recognizes the backend's fresh-result map
// lowering. The synthesized loop contains a source element binding and a
// destination indexed store, both over plain identifiers. Those two darrays are
// distinct because the destination was freshly allocated before the loop. Do not
// apply this fact to self-extend or user-written loops: a false no-alias claim is a
// silent miscompile, so failure to recognize the exact shape stays conservative.
func (s *functionState) comprehensionAliasContextForLoop(stmt *ast.ForStmt) *comprehensionAliasContext {
	if s == nil || stmt == nil || stmt.AutovecReason != "comprehension map" {
		return nil
	}
	var sourceName, destinationName string
	for _, bodyStmt := range stmt.Body {
		switch n := bodyStmt.(type) {
		case *ast.VarDeclStmt:
			if sourceName == "" {
				if index, ok := n.Value.(*ast.IndexExpr); ok {
					if object, ok := index.Object.(*ast.Ident); ok {
						sourceName = object.Name
					}
				}
			}
		case *ast.AssignStmt:
			if destinationName == "" {
				if index, ok := n.Target.(*ast.IndexExpr); ok {
					if object, ok := index.Object.(*ast.Ident); ok {
						destinationName = object.Name
					}
				}
			}
		}
	}
	if sourceName == "" || destinationName == "" || sourceName == destinationName {
		return nil
	}
	sequence := 0
	if s.g != nil {
		sequence = s.g.syntheticCounter
		s.g.syntheticCounter++
	}
	return &comprehensionAliasContext{
		domainName:       fmt.Sprintf("elisa.comprehension.%d", sequence),
		sourceName:       sourceName,
		destinationName:  destinationName,
		sourceScope:      "source",
		destinationScope: "destination",
	}
}

// permissionRefsGrantScalar reports whether a permission list grants the Scalar family — either
// the bare-family spelling `can Scalar` or any member spelling (`can Scalar.Loop`). Used to
// suppress expected-to-vectorize loop tagging inside the grant's lexical extent.
func permissionRefsGrantScalar(refs []ast.PermissionRef) bool {
	for _, ref := range refs {
		if ref.Name == "Scalar" {
			return true
		}
	}
	return false
}

// userLoopVectorEligible reports whether a USER-WRITTEN loop body is the clean element-wise shape
// the vectorizer should handle: straight-line (no branches, nested loops, breaks, or returns),
// call-free, containing at least one indexed store (`dst[i] <- value`), and with every indexed
// access already covered by a semantic bounds proof. The last condition is essential: a dynamic
// bounds trap inside the loop is an early exit that LLVM is not required to vectorize, so marking
// such a loop would turn a necessary safety check into a false-positive performance obligation.
// Loops outside this shape are NOT tagged — a call, branch, I/O, or accumulator dependency already
// explains scalar execution, and demanding `can Scalar` there would be noise.
func (s *functionState) userLoopVectorEligible(body []ast.Stmt) bool {
	hasIndexedStore := false
	indexedObjects := map[string]bool{}
	for _, stmt := range body {
		switch n := stmt.(type) {
		case *ast.VarDeclStmt:
			if n.Value != nil && ast.ExprContainsCall(n.Value) {
				return false
			}
			if !collectUserLoopIndexedObjects(n.Value, indexedObjects) {
				return false
			}
		case *ast.ExprStmt:
			if ast.ExprContainsCall(n.Expr) {
				return false
			}
			if !collectUserLoopIndexedObjects(n.Expr, indexedObjects) {
				return false
			}
		case *ast.AssignStmt:
			if n.Optional || ast.ExprContainsCall(n.Target) || ast.ExprContainsCall(n.Value) {
				return false
			}
			if !collectUserLoopIndexedObjects(n.Target, indexedObjects) || !collectUserLoopIndexedObjects(n.Value, indexedObjects) {
				return false
			}
			if _, ok := n.Target.(*ast.IndexExpr); ok {
				hasIndexedStore = true
			} else {
				// Assignment to a non-indexed target (bare accumulator, field) — a loop-carried
				// scalar dependency the vectorizer can't (or shouldn't be demanded to) handle.
				return false
			}
		default:
			return false
		}
	}
	// BOTH guards, because the two branches each found a real false positive and
	// neither subsumes the other. Bounds: a dynamic bounds trap inside the loop is
	// an early exit LLVM is not required to vectorize. Aliasing: without a proof
	// that two caller-owned buffers are disjoint, LLVM must keep a conservative
	// alias check and may legitimately leave the loop scalar. Marking either kind
	// would turn a valid program into a false -Wperf failure.
	return hasIndexedStore && len(indexedObjects) <= 1 && s.allIndexedAccessesProven(body)
}

// allIndexedAccessesProven is deliberately conservative. It reflect-walks only the AST subtree of
// a loop body and rejects the whole marker if it encounters an IndexExpr that is not in the
// analyzer's proof map. A missing map entry keeps the runtime guard, so treating it as ineligible
// preserves safety and only gives up a diagnostic/optimization opportunity.
func (s *functionState) allIndexedAccessesProven(body []ast.Stmt) bool {
	if s == nil || s.g == nil || s.g.result == nil {
		return false
	}
	seen := map[uintptr]bool{}
	var walk func(reflect.Value) bool
	walk = func(value reflect.Value) bool {
		if !value.IsValid() {
			return true
		}
		switch value.Kind() {
		case reflect.Interface:
			if value.IsNil() {
				return true
			}
			return walk(value.Elem())
		case reflect.Pointer:
			if value.IsNil() {
				return true
			}
			if ptr := value.Pointer(); ptr != 0 {
				if seen[ptr] {
					return true
				}
				seen[ptr] = true
			}
			if index, ok := value.Interface().(*ast.IndexExpr); ok {
				return s.indexBoundsProven(index)
			}
			return walk(value.Elem())
		case reflect.Struct:
			for i := 0; i < value.NumField(); i++ {
				if !walk(value.Field(i)) {
					return false
				}
			}
		case reflect.Slice, reflect.Array:
			for i := 0; i < value.Len(); i++ {
				if !walk(value.Index(i)) {
					return false
				}
			}
		}
		return true
	}
	for _, stmt := range body {
		if !walk(reflect.ValueOf(stmt)) {
			return false
		}
	}
	return true
}

// collectUserLoopIndexedObjects records the named containers used by indexed accesses in one
// straight-line user-loop statement. An unknown/indexed receiver is rejected conservatively: it
// may hide a second buffer or an aliasing field projection that the local shape check cannot prove.
func collectUserLoopIndexedObjects(value ast.Expr, objects map[string]bool) bool {
	if value == nil {
		return true
	}
	seen := map[uintptr]bool{}
	var walk func(reflect.Value) bool
	walk = func(current reflect.Value) bool {
		if !current.IsValid() {
			return true
		}
		switch current.Kind() {
		case reflect.Interface:
			if current.IsNil() {
				return true
			}
			return walk(current.Elem())
		case reflect.Pointer:
			if current.IsNil() {
				return true
			}
			if ptr := current.Pointer(); ptr != 0 {
				if seen[ptr] {
					return true
				}
				seen[ptr] = true
			}
			if index, ok := current.Interface().(*ast.IndexExpr); ok {
				ident, ok := index.Object.(*ast.Ident)
				if !ok || ident == nil || ident.Name == "" {
					return false
				}
				objects[ident.Name] = true
				return walk(reflect.ValueOf(index.Index))
			}
			return walk(current.Elem())
		case reflect.Struct:
			for i := 0; i < current.NumField(); i++ {
				if !walk(current.Field(i)) {
					return false
				}
			}
		case reflect.Slice, reflect.Array:
			for i := 0; i < current.Len(); i++ {
				if !walk(current.Index(i)) {
					return false
				}
			}
		}
		return true
	}
	return walk(reflect.ValueOf(value))
}

// tagAutovecExpectedLoop marks a loop's latch branch as expected-to-vectorize (compiler-synthesized
// comprehension builds via ForStmt.AutovecExpected, plus vector-eligible user loops). No-op at -O0,
// where no vectorization runs, and inside a `can Scalar` grant, which is the sanctioned way to
// accept a scalar loop (warning otherwise; hard error under -Wperf).
func (s *functionState) tagAutovecExpectedLoop(branchInst llvm.ValueRef, pos lexer.Pos, reason string) {
	if s == nil || s.g == nil || s.g.optLevel == OptimizationLevel0 || branchInst == nil {
		return
	}
	if s.scalarGrantDepth > 0 {
		return
	}
	if reason == "" {
		reason = "comprehension"
	}
	posC := cString(pos.String())
	defer llvm.Free(unsafe.Pointer(posC))
	reasonC := cString(reason)
	defer llvm.Free(unsafe.Pointer(reasonC))
	llvm.TagAutovecLoop(s.g.context, branchInst, posC, reasonC)
}

// verifyAutovecExpectations runs after the optimization pipeline. It scans every loop's `!llvm.loop`
// metadata for the `elisa.autovec.expected` marker and warns for any marked loop that lacks a real
// vector instruction in its latch block. LLVM stamps `isvectorized` on scalar-unrolled loops too, so
// that flag alone is not proof that SIMD was generated. The marker rides in the IR and is found
// wherever inlining moved the loop; warnings are deduplicated by source position.
func (g *llvmGenerator) verifyAutovecExpectations() {
	if g == nil || g.module == nil || g.optLevel == OptimizationLevel0 {
		return
	}
	loopKind := llvm.LoopMDKind(g.context)
	seen := map[string]bool{}
	for fn := llvm.GetFirstFunction(g.module); fn != nil; fn = llvm.GetNextFunction(fn) {
		for bb := llvm.GetFirstBasicBlock(fn); bb != nil; bb = llvm.GetNextBasicBlock(bb) {
			term := llvm.GetBasicBlockTerminator(bb)
			if term == nil {
				continue
			}
			loopMD := llvm.GetMetadata(term, loopKind)
			if loopMD == nil {
				continue
			}
			pos, reason, marked, vectorized := llvm.InspectAutovecLoopMetadata(loopMD)
			if vectorized && llvm.BasicBlockHasVectorInstruction(bb) == 0 && llvm.FunctionHasVectorInstruction(fn) == 0 {
				vectorized = false
			}
			if !marked || vectorized || seen[pos] {
				continue
			}
			seen[pos] = true
			enforce := g.result != nil && g.result.EnforcePerfLints
			g.perfWarnings = append(g.perfWarnings, autovecPerfWarning(pos, reason, int(g.optLevel), enforce))
		}
	}
}

// PerfWarnings returns the performance-friction warnings collected during optimized code generation
// (currently the auto-vectorization verifier). Empty unless the build optimized.
func (g *llvmGenerator) PerfWarnings() []string {
	if g == nil {
		return nil
	}
	return g.perfWarnings
}
