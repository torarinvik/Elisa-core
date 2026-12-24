package semantic

import "elisacore/src/ast"

// The symbol of a cast hook, and that of a function that builds a named type, carries the line
// and column of its declaration, so it changes when lines above the declaration do.

// hookSymbolNameAt gives the name that a hook's symbol has when its declaration stands at the
// position of declared, and false for a function that is no hook.
func hookSymbolNameAt(fn, declared *ast.FuncDecl, symbol *Symbol) (string, bool) {
	ft, ok := symbol.Type.(*FuncType)
	if !ok || ft == nil {
		return "", false
	}
	switch {
	case fn.Name == "__cast__" && symbol.Name == castHookSymbolName(ft.Name, ft, fn.Pos()):
		return castHookSymbolName(ft.Name, ft, declared.Pos()), true
	case fn.Name != "__cast__" && fn.Name != "__init__" && symbol.Name != ft.Name && symbol.Name == initHookSymbolName(ft.Name, ft, fn.Pos()):
		return initHookSymbolName(ft.Name, ft, declared.Pos()), true
	}
	return "", false
}

// renameMovedHooks gives every hook the name that a fresh analysis of the edited program gives
// it. It runs before any declaration moves. The tables that name a hook by its symbol follow.
func (a *Analyzer) renameMovedHooks(newOf func(ast.Decl) ast.Decl) {
	renamed := map[string]string{}
	var symbols []*Symbol
	for fn, symbol := range a.funcDeclSymbols {
		if fn == nil || symbol == nil {
			continue
		}
		declared, _ := newOf(fn).(*ast.FuncDecl)
		if declared == nil || declared.Pos().Line == fn.Pos().Line && declared.Pos().Col == fn.Pos().Col {
			continue
		}
		if name, isHook := hookSymbolNameAt(fn, declared, symbol); isHook && name != symbol.Name {
			renamed[symbol.Name] = name
			symbols = append(symbols, symbol)
		}
	}
	if len(renamed) == 0 {
		return
	}
	for _, symbol := range symbols {
		symbol.Name = renamed[symbol.Name]
	}
	renameKeys(a.globalScope.Symbols, renamed)
	renameKeys(a.functionTypes, renamed)
	// `Span(1)` is analyzed as a call of the hook by its name.
	for _, call := range a.loweredInitCalls {
		if callee, ok := call.Func.(*ast.Ident); ok {
			if name, moved := renamed[callee.Name]; moved {
				callee.Name = name
			}
		}
	}
}

// renameKeys moves the values of renamed keys. One hook's new name may be another's old one.
func renameKeys[V any](table map[string]V, renamed map[string]string) {
	moved := make(map[string]V, len(renamed))
	for old, name := range renamed {
		if value, ok := table[old]; ok {
			moved[name] = value
			delete(table, old)
		}
	}
	for name, value := range moved {
		table[name] = value
	}
}
