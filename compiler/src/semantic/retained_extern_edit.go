package semantic

import (
	"fmt"
	"slices"

	"elisacore/src/ast"
)

// An `extern` function is a named value with a type, and has no body. An update adds and
// removes one as it does a global: whatever writes its name is analyzed again. Contracts,
// parameter defaults and generics give an extern results of the declaration phase that other
// declarations read, so those need a full analysis.

func retainedPlainExtern(fn *ast.ExternFuncDecl) bool {
	return !fn.Override && len(fn.TypeParams)+len(fn.PermissionParams)+len(fn.GenericParams)+len(fn.RegionParams) == 0 &&
		len(fn.Requires)+len(fn.Ensures)+len(fn.EnsureValues)+len(fn.Uses)+len(fn.Changes)+len(fn.Preserves)+len(fn.Fulfills) == 0 &&
		!slices.ContainsFunc(fn.Params, func(param ast.ParamDecl) bool { return param.DefaultValue != nil })
}

// retainedNativeSymbol is the native symbol that an extern claims for one signature; see
// validateExternLinkNameSignature. An extern of a module claims none without a link name.
func retainedNativeSymbol(fn *ast.ExternFuncDecl, namespace string) string {
	if name, _ := externLinkNameFromAnnotations(fn.Annotations); name != "" || namespace != "" {
		return name
	}
	return fn.Name
}

// removableExterns refuses to remove an extern whose native symbol another one claims too: the
// analysis keeps one signature for both, and does not know from which of them it has it.
func (r *RetainedAnalysis) removableExterns(removed []ast.Decl) error {
	gone := map[ast.Decl]bool{}
	for _, decl := range removed {
		gone[decl] = true
	}
	claims := map[string]int{}
	symbols := map[string]string{} // native symbol -> name of the extern that leaves
	for _, scoped := range r.decls {
		var symbol string
		switch n := scoped.Decl.(type) {
		case *ast.ExternFuncDecl:
			symbol = retainedNativeSymbol(n, scoped.Namespace)
			if gone[n] && symbol != "" {
				symbols[symbol] = n.Name
			}
		case *ast.ExternVarDecl:
			symbol, _ = externLinkNameFromAnnotations(n.Annotations)
		}
		if symbol != "" {
			claims[symbol]++
		}
	}
	for symbol, name := range symbols {
		if claims[symbol] > 1 {
			return fmt.Errorf("removed extern %s shares its native symbol", name)
		}
	}
	return nil
}

// forgetExtern drops what the declaration phase recorded for a removed extern besides its symbol.
func (a *Analyzer) forgetExtern(fn *ast.ExternFuncDecl, namespace string, symbol *Symbol) {
	delete(a.functionTypes, joinQualifiedName(namespace, fn.Name))
	delete(a.externLinkNames, retainedNativeSymbol(fn, namespace))
	if symbol != nil {
		a.forgetOverload(symbol)
	}
}

// forgetOverload takes a symbol from its overload list, which is keyed by the visible name and
// not by a receiver-mangled symbol name.
func (a *Analyzer) forgetOverload(symbol *Symbol) {
	for visible, list := range a.ufcsFunctionsByName {
		if !slices.Contains(list, symbol) {
			continue
		}
		kept := slices.DeleteFunc(slices.Clone(list), func(s *Symbol) bool { return s == symbol })
		if len(kept) == 0 {
			delete(a.ufcsFunctionsByName, visible)
		} else {
			a.ufcsFunctionsByName[visible] = kept
		}
	}
	a.ufcsFunctionsVersion++
	a.ufcsByLastSegment = nil
}
