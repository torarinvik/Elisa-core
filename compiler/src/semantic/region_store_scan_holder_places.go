package semantic

import "elisacore/src/ast"

// A local that holds parts of the target also has storage of its own. The rules below tell a
// place or a value of that storage from one that lies in the target.

// storeScanDeclaredTypeOf is the type of expr inside decl's body, from the analysis or from the
// declarations of the names it is made of.
func (a *Analyzer) storeScanDeclaredTypeOf(decl *ast.FuncDecl, expr ast.Expr) (Type, bool) {
	if known, ok := a.storeScanExprType(decl, expr); ok && known != nil {
		return known, true
	}
	if projected, ok := a.storeScanParamProjectionType(decl, expr); ok && projected != nil {
		return projected, true
	}
	return a.storeScanCallResultFieldType(decl, expr)
}

// storeScanCarriesNoStorage: expr is a value like `walk.count`, whose type holds no storage and
// cannot encode an address, so it is no part of what its root holds.
func (a *Analyzer) storeScanCarriesNoStorage(decl *ast.FuncDecl, expr ast.Expr) bool {
	known, ok := a.storeScanDeclaredTypeOf(decl, expr)
	return ok && a.storeScanTypeIsPlainValue(known)
}

// storeScanOnlyGrowsReceiver: a call of name on receiver is a builtin growth method, which moves
// its arguments into the receiver and never the receiver into an argument.
func (a *Analyzer) storeScanOnlyGrowsReceiver(decl *ast.FuncDecl, receiver ast.Expr, name string) bool {
	if !containerGrowthMethods[name] {
		return false
	}
	known, ok := a.storeScanDeclaredTypeOf(decl, receiver)
	if !ok {
		return a.storeScanReceiverIsBuiltinDArray(decl, receiver)
	}
	switch stripRefForBounds(known).(type) {
	case *DArrayType, *DictType, *SetType:
		return true
	}
	return false
}

// storeScanLeavesHolder: a store into place, whose root is a local that holds parts of the
// target, may write inside such a part. The first projection stays in the holder's own storage
// (`holder.list`, `holder[0]`), and so does each further field of a struct that lies there by
// value (`holder.views.list`). A place behind a reference, or an element of a list in the holder,
// may lie in the target.
func (a *Analyzer) storeScanLeavesHolder(decl *ast.FuncDecl, place ast.Expr) bool {
	if storeScanPlaceDepth(place) < 2 {
		return false
	}
	if holder, known := a.storeScanDeclaredTypeOf(decl, rootIdentExpr(place)); !known || storeScanIsReference(holder) {
		return true
	}
	for storeScanPlaceDepth(place) >= 2 {
		field, ok := stripAddrAndParens(place).(*ast.FieldExpr)
		if !ok || field == nil {
			return true
		}
		if object, known := a.storeScanDeclaredTypeOf(decl, field.Object); !known || !storeScanIsInlineStruct(object) {
			return true
		}
		place = field.Object
	}
	return false
}

func storeScanIsReference(t Type) bool {
	_, ok := t.(*RefType)
	return ok
}

func storeScanIsInlineStruct(t Type) bool {
	structure, ok := StripAggregateStateType(t).(*StructType)
	return ok && structure != nil
}
