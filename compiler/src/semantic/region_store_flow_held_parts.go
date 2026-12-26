package semantic

import (
	"reflect"

	"elisacore/src/ast"
)

// storeFlowHeldGroups joins the local that stmt binds, or stores into, to the names whose storage
// it can write from then on: `link = Link{table: table}` lets `link.table.rows <- x` write the
// table. Growing a list behind such a reference changes the table too (referred); growing a list
// that merely shares its elements does not (shared). A chain bound to a name is an alias of it,
// which storeFlowWritten joins by itself.
func (a *Analyzer) storeFlowHeldGroups(decl *ast.FuncDecl, stmt reflect.Value) (referred, shared [][]string) {
	var holders []string
	var value ast.Expr
	bindsName := false
	switch st := stmt.Interface().(type) {
	case *ast.VarDeclStmt:
		holders, value, bindsName = []string{st.Name}, st.Value, true
	case *ast.AssignStmt:
		if st.ArgManifest {
			return nil, nil
		}
		holders, _ = storeFlowChainRoots(st.Target)
		_, bindsName = returnBorrowStripParens(st.Target).(*ast.Ident)
		value = st.Value
	}
	if value == nil || len(holders) == 0 {
		return nil, nil
	}
	holders = a.storeFlowRenamedAll(holders)
	a.storeScanEachHeldPart(decl, value, nil, func(part ast.Expr, place Type) {
		if part == value && bindsName {
			if _, isChain := storeFlowChainRoots(part); isChain {
				return
			}
		}
		if place == nil {
			place = a.storeFlowExprType(part)
		}
		if !a.storeScanMayWriteThrough(place) {
			return
		}
		names := a.storeFlowHeldNames(part)
		if len(names) == 0 {
			return
		}
		names = append(names, holders...)
		if _, isReference := place.(*RefType); isReference || a.storeScanHoldsWritableReference(place, nil) {
			referred = append(referred, names)
		} else {
			shared = append(shared, names)
		}
	})
	return referred, shared
}

// storeFlowHeldNames are the names whose storage the value of expr may share: for a call only
// those of the arguments that its callee may return.
func (a *Analyzer) storeFlowHeldNames(expr ast.Expr) []string {
	call, isCall := returnBorrowStripParens(expr).(*ast.CallExpr)
	if !isCall || call == nil {
		return a.storeFlowExprNames(expr)
	}
	callee := a.storeFlowCallee(call)
	if callee == nil {
		return a.storeFlowExprNames(expr)
	}
	summary := a.storeFlowSummaryFor(callee)
	arguments := returnBorrowCallArgs(call)
	if summary == nil || len(arguments) != len(summary.retConn) {
		return a.storeFlowExprNames(expr)
	}
	var names []string
	for i, argument := range arguments {
		if summary.retConn[i] {
			names = append(names, a.storeFlowExprNames(argument)...)
		}
	}
	return names
}
