package semantic

import (
	"reflect"

	"elisacore/src/ast"
	"elisacore/src/lexer"
)

// seqLoopStoreLeavesSpecs reports an element store `name[index] <- value` that the model may pass
// over: name is a view or array held by value, and neither the guard, the invariants nor any
// other part of the body reads name except for its length. The store then changes nothing the
// model tracks. Memory that overlaps name cannot be read under another name without Unsafe.Alias.
func (a *Analyzer) seqLoopStoreLeavesSpecs(stmt *ast.AssignStmt) bool {
	target, ok := stmt.Target.(*ast.IndexExpr)
	if !ok || a.seqLoopSpecs == nil || stmt.Optional || stmt.Value == nil || target.Index2 != nil ||
		target.Fallback != nil || target.LegacyElseFallback || target.AsSpecialize != nil || target.AsOverlayCall != nil {
		return false
	}
	id, named := stripOptimizationParens(target.Object).(*ast.Ident)
	if !named || !a.storeOperandChangesNothing(target.Index, 0) || !a.storeOperandChangesNothing(stmt.Value, 0) {
		return false
	}
	sym, found := a.currentScope.Lookup(id.Name)
	if !found || sym == nil || (sym.Kind != SymbolLocal && sym.Kind != SymbolParam) {
		return false
	}
	switch sym.Type.(type) {
	case *ViewType, *DArrayType, *ArrayType:
	default:
		return false
	}
	for _, spec := range a.seqLoopSpecs {
		if spec != nil && readsBeyondLength(reflect.ValueOf(spec), id.Name) {
			return false
		}
	}
	for _, part := range a.seqLoopBody {
		if readsBeyondLength(reflect.ValueOf(part), id.Name) {
			return false
		}
	}
	return true
}

// storeOperandChangesNothing reports an index or stored value whose evaluation writes nothing:
// an effect-free expression, or arithmetic, a plain struct literal or an element read of a
// named array, dynamic array or view over such operands. An element read may panic, and then
// the iteration does not go on.
func (a *Analyzer) storeOperandChangesNothing(expr ast.Expr, depth int) bool {
	if expr == nil || depth > 32 {
		return false
	}
	if sideEffectFreeExpr(expr, 0) {
		return true
	}
	switch n := expr.(type) {
	case *ast.ParenExpr:
		return a.storeOperandChangesNothing(n.Inner, depth+1)
	case *ast.UnaryExpr:
		return n.LoweredCall == nil && n.Op != lexer.TOKEN_AMPERSAND && a.storeOperandChangesNothing(n.Operand, depth+1)
	case *ast.BinaryExpr:
		return n.LoweredCall == nil && a.storeOperandChangesNothing(n.Left, depth+1) && a.storeOperandChangesNothing(n.Right, depth+1)
	case *ast.StructLitExpr:
		if n.CopyBase != nil || len(n.Spreads) != 0 {
			return false
		}
		for _, field := range n.Args {
			if !a.storeOperandChangesNothing(field, depth+1) {
				return false
			}
		}
		return true
	case *ast.IndexExpr:
		if n.Index2 != nil || n.Fallback != nil || n.LegacyElseFallback || n.AsSpecialize != nil || n.AsOverlayCall != nil {
			return false
		}
		id, named := stripOptimizationParens(n.Object).(*ast.Ident)
		if !named {
			return false
		}
		sym, found := a.currentScope.Lookup(id.Name)
		if !found || sym == nil || (sym.Kind != SymbolLocal && sym.Kind != SymbolParam) {
			return false
		}
		switch stripRefForBounds(sym.Type).(type) {
		case *ArrayType, *DArrayType, *ViewType:
			return a.storeOperandChangesNothing(n.Index, depth+1)
		}
	}
	return false
}

// readsBeyondLength reports a mention of name other than `name.len`, `name.count`, or the
// target of an element store to it.
func readsBeyondLength(v reflect.Value, name string) bool {
	if !v.IsValid() {
		return false
	}
	switch v.Kind() {
	case reflect.Interface, reflect.Pointer:
		if v.IsNil() {
			return false
		}
		if v.Kind() == reflect.Interface {
			return readsBeyondLength(v.Elem(), name)
		}
		switch n := v.Interface().(type) {
		case *ast.Ident:
			return n.Name == name
		case *ast.FieldExpr:
			if id, direct := n.Object.(*ast.Ident); direct && id.Name == name && !n.Safe && (n.Field == "len" || n.Field == "count") {
				return false
			}
		case *ast.AssignStmt:
			if index, store := n.Target.(*ast.IndexExpr); store && index.Index2 == nil {
				if id, direct := index.Object.(*ast.Ident); direct && id.Name == name {
					return readsBeyondLength(reflect.ValueOf(index.Index), name) || readsBeyondLength(reflect.ValueOf(n.Value), name)
				}
			}
		}
		return readsBeyondLength(v.Elem(), name)
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if readsBeyondLength(v.Field(i), name) {
				return true
			}
		}
	case reflect.Slice, reflect.Array:
		for i := 0; i < v.Len(); i++ {
			if readsBeyondLength(v.Index(i), name) {
				return true
			}
		}
	}
	return false
}
