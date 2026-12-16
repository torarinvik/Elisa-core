package semantic

import "elisacore/src/ast"

// storeScanDictReadHelpers are the runtime helpers that analysis lowers a builtin dict's `get`,
// `contains` and index reads to. The `_mut` forms return a writable place; none stores anything.
var storeScanDictReadHelpers = map[string]bool{
	"arena_dict_get": true, "arena_dict_get_mut": true, "arena_dict_contains": true,
	"arena_dict_get_cstr_view": true, "arena_dict_get_cstr_view_mut": true,
}

// storeScanIsDictRead reports a call that looks a key up in a builtin dict: it stores nothing
// into the dict or the key. Analysing a body lowers `table.rows.get(key)` to
// `arena_dict_get(&table.rows, key)`, so a scan meets either form, depending on whether the body
// was analysed before. Both must mean the same, or the verdict depends on that order.
func (a *Analyzer) storeScanIsDictRead(decl *ast.FuncDecl, call *ast.CallExpr) bool {
	if call == nil || call.NamedArgCount() != 0 || call.HasArgForward {
		return false
	}
	var dict ast.Expr
	switch callee := call.Func.(type) {
	case *ast.FieldExpr:
		if callee == nil || (callee.Field != "get" && callee.Field != "contains") || len(call.Args) != 1 {
			return false
		}
		dict = callee.Object
	case *ast.Ident:
		if callee == nil || !storeScanDictReadHelpers[callee.Name] || len(call.Args) != 2 || !a.storeScanNamesDictHelper(callee.Name) {
			return false
		}
		dict = stripAddrAndParens(call.Args[0])
	default:
		return false
	}
	t, known := a.storeScanExprType(decl, dict)
	if !known || t == nil {
		t, known = a.storeScanDeclTypeOf(decl, storeScanUnwrap(dict))
	}
	if !known || t == nil {
		return false
	}
	_, isDict := StripAggregateStateType(stripRefForBounds(t)).(*DictType)
	return isDict
}

// storeScanNamesDictHelper: every visible function called name reads a dict, as the runtime's do.
func (a *Analyzer) storeScanNamesDictHelper(name string) bool {
	for _, symbol := range a.ufcsFunctionsByName[name] {
		if symbol == nil {
			return false
		}
		function, _ := symbol.Type.(*FuncType)
		if function == nil || len(function.Params) != 2 {
			return false
		}
		if _, isDict := StripAggregateStateType(stripRefForBounds(function.Params[0])).(*DictType); !isDict {
			return false
		}
	}
	return true
}
