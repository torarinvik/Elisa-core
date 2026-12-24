package semantic

import (
	"reflect"

	"elisacore/src/ast"
)

// Pairing walks through both programs side by side, so a function that moved past others puts
// it out of step at the next declaration. The declarations that both programs have in the same
// order then show which functions moved. A moved function leaves its old place and is declared
// again at its new one, like a function whose signature changed.

// retainedMovedFunctions maps the moved functions of either program to their qualified names.
func retainedMovedFunctions(oldDecls, newDecls []ast.Decl, names retainedDeclarationNameIndex) (map[ast.Decl]string, bool) {
	type identity struct {
		kind reflect.Type
		name string
	}
	identify := func(decl ast.Decl, functions map[*ast.FuncDecl]string) identity {
		name := retainedValueDeclName(decl)
		switch n := decl.(type) {
		case *ast.FuncDecl:
			name = functions[n]
		case *ast.StructDecl:
			name = n.Name
		case *ast.EnumDecl:
			name = n.Name
		case *ast.ConstEnumDecl:
			name = n.Name
		case *ast.NamespaceDecl:
			name = n.Name + " " + n.Position.File
		}
		return identity{reflect.TypeOf(decl), name}
	}
	// Only a name that stands once in each program says which declaration is which.
	places := func(decls []ast.Decl, functions map[*ast.FuncDecl]string) map[identity]int {
		found := map[identity]int{}
		for i, decl := range decls {
			id := identify(decl, functions)
			if _, twice := found[id]; twice || id.name == "" {
				found[id] = -1
				continue
			}
			found[id] = i
		}
		return found
	}
	oldPlaces, newPlaces := places(oldDecls, names.oldFunctionNames), places(newDecls, names.newFunctionNames)
	type common struct{ old, current int }
	var both []common
	for i, decl := range oldDecls {
		id := identify(decl, names.oldFunctionNames)
		if j, known := newPlaces[id]; known && j >= 0 && oldPlaces[id] == i {
			both = append(both, common{i, j})
		}
	}
	movable := func(pair common) bool {
		before, isFunction := oldDecls[pair.old].(*ast.FuncDecl)
		return isFunction && retainedPlainFunction(before) && retainedPlainFunction(newDecls[pair.current].(*ast.FuncDecl))
	}
	// The heaviest increasing sequence: a declaration that cannot move outweighs all that can.
	// best[j] covers a range of new places that ends at j, as in a Fenwick tree.
	best := make([]int, len(newDecls)+1) // 1 + position in both of the best sequence's end
	weight, previous := make([]int, len(both)), make([]int, len(both))
	for k, pair := range both {
		own := 1
		if !movable(pair) {
			own = len(both) + 1
		}
		weight[k], previous[k] = own, -1
		for j := pair.current; j > 0; j &= j - 1 {
			if end := best[j] - 1; end >= 0 && weight[end]+own > weight[k] {
				weight[k], previous[k] = weight[end]+own, end
			}
		}
		for j := pair.current + 1; j < len(best); j += j & -j {
			if best[j] == 0 || weight[best[j]-1] < weight[k] {
				best[j] = k + 1
			}
		}
	}
	last := -1
	for k := range both {
		if last < 0 || weight[k] > weight[last] {
			last = k
		}
	}
	kept := map[int]bool{}
	for ; last >= 0; last = previous[last] {
		kept[last] = true
	}
	moved := map[ast.Decl]string{}
	for k, pair := range both {
		if kept[k] {
			continue
		}
		if !movable(pair) {
			return nil, false
		}
		name := names.oldFunctionNames[oldDecls[pair.old].(*ast.FuncDecl)]
		moved[oldDecls[pair.old]], moved[newDecls[pair.current]] = name, name
	}
	return moved, len(moved) != 0
}
