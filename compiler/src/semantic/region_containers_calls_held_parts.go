package semantic

import (
	"fmt"
	"os"

	"elisacore/src/ast"
)

// checkCallStoresBehindHeldReference: a local that holds a reference to storage of the caller
// (`link = Link{table: table}`) is itself short-lived, but what a callee stores behind that
// reference lies in the caller's storage. Such a store must not keep anything of this function,
// neither from another argument (`put(link, given)`) nor from the local itself (`put_its(link)`).
func (a *Analyzer) checkCallStoresBehindHeldReference(call *ast.CallExpr, args []ast.Expr, index int) bool {
	if !a.storeScanHoldsWritableReference(a.exprType(args[index]), nil) || !a.localHoldsReferenceOfCaller(args[index]) {
		return false
	}
	decl := a.storeScannedCallee(call)
	if decl == nil {
		return false
	}
	rejected := false
	for other, arg := range args {
		if !typeCarriesRegionStorage(a.exprType(arg)) {
			continue
		}
		mode := a.calleeStoreModeInto(decl, other, storeScanPartsHeldBy(index))
		if mode == storeNone {
			continue
		}
		if mode != storeHeader && !a.storedPartsMayHoldRegionRefs(stripRefForBounds(a.exprType(arg))) {
			continue
		}
		regions := a.storeCallArgRegions(arg, mode)
		if active := a.activeContainerRegionName(); active != "" && len(regions) == 0 && isFreshContainerProducer(arg) {
			// A list made for the call lies in the region that this function allocates in.
			regions = append(regions, active)
		}
		for _, region := range regions {
			if a.lookupRegionParam(region) || a.isCompilerGeneratedAutoRegion(region) && a.autoRegionAdoptsCallerArena("") {
				continue
			}
			if storeScanTrace {
				fmt.Fprintf(os.Stderr, "HELDCALL at %s mode=%d region=%s\n", arg.Pos(), mode, region)
			}
			a.errorf(arg.Pos(), "call may store a value in region %q behind a reference that argument %d holds; region %q is freed first, leaving a dangling reference. Copy it into the target's region (or a region that outlives it) before the call", a.regionDisplayName(region), index+1, a.regionDisplayName(region))
			rejected = true
			break
		}
	}
	return rejected
}

// storeScannedCallee is the function that call reaches, if its body tells what it stores.
func (a *Analyzer) storeScannedCallee(call *ast.CallExpr) *ast.FuncDecl {
	decl, ok := a.resolveReadOnlyScanCallee(call)
	if !ok || decl == nil || !storeFlowCallFitsParams(decl, call) || funcHasArenaParam(decl) {
		return nil
	}
	return decl
}

// callStoresInCallersStorage: argument index belongs to a local, but the callee writes storage of
// this function's caller through it: `put(link.table, ..)` hands over the reference itself, and
// `put(link, ..)` a struct that holds it.
func (a *Analyzer) callStoresInCallersStorage(call *ast.CallExpr, args []ast.Expr, index int) bool {
	place := returnBorrowStripAddr(args[index])
	taken := a.placeLiesBehindReference(place)
	if !taken && !a.storeScanHoldsWritableReference(a.exprType(place), nil) || !a.localHoldsReferenceOfCaller(place) {
		return false
	}
	if taken {
		return true
	}
	decl := a.storeScannedCallee(call)
	if decl == nil {
		return false
	}
	for other, arg := range args {
		if a.declParamCarriesStorage(decl, other) && a.exprType(arg) != nil && a.calleeStoreModeInto(decl, other, storeScanPartsHeldBy(index)) != storeNone {
			return true
		}
	}
	return false
}

// placeLiesBehindReference: the way from the root of place to its end passes through a field or an
// element that is a reference (`link.table.rows` does, `link.name` lies in the root itself).
func (a *Analyzer) placeLiesBehindReference(place ast.Expr) bool {
	for {
		var object ast.Expr
		switch step := stripParenExpr(place).(type) {
		case *ast.FieldExpr:
			object = step.Object
		case *ast.IndexExpr:
			object = step.Object
		default:
			return false
		}
		if _, ok := a.exprType(place).(*RefType); ok {
			return true
		}
		place = object
	}
}

// localHoldsReferenceOfCaller: arg is, or belongs to, a local of this function that holds a
// writable reference to what one of the function's parameters refers to.
func (a *Analyzer) localHoldsReferenceOfCaller(arg ast.Expr) bool {
	decl := a.currentFuncDecl
	place := stripParenExpr(arg)
	if borrowed, ok := place.(*ast.AddrOfExpr); ok && borrowed != nil {
		place = stripParenExpr(borrowed.Operand)
	}
	root := rootIdentExpr(place)
	if decl == nil || root == nil || a.currentScope == nil {
		return false
	}
	symbol, ok := a.currentScope.Lookup(root.Name)
	if !ok || symbol == nil || symbol.Kind != SymbolLocal {
		return false
	}
	for index, param := range decl.Params {
		if !a.declParamCarriesStorage(decl, index) {
			continue
		}
		a.storeScanTaint(decl, index, param.Name, map[storeScanKey]bool{})
		if a.storeScanLastHolders[root.Name] {
			return true
		}
	}
	return false
}
