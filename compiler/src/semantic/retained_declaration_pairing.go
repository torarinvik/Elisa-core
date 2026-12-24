package semantic

import (
	"elisacore/src/ast"
	"fmt"
)

type retainedDeclarationPairing struct {
	removed, added             []*ast.FuncDecl
	pairs                      [][2]int
	addedConsts, removedConsts []ast.Decl
	addedTypes                 []ast.Decl // structs and enums
	removedStructs             []*ast.StructDecl
	insertedBefore             map[int]bool
	overloadNames              map[string]bool
	usingsAdded, usingsRemoved int
	blocks                     retainedBlockChanges
	movedFunctions             []*ast.FuncDecl // as the edited program declares them; also in added
}

// retainedPairDeclarations accepts only supported declaration additions and removals.
func retainedPairDeclarations(oldDecls, newDecls []ast.Decl, names retainedDeclarationNameIndex, topLevel map[ast.Decl]bool, memberOf map[ast.Decl]*ast.NamespaceDecl, oldRemovable, goneBlocks, freshBlocks map[ast.Decl]bool) (retainedDeclarationPairing, error) {
	paired, err := retainedPairAroundMoved(oldDecls, newDecls, names, topLevel, memberOf, oldRemovable, goneBlocks, freshBlocks, nil)
	if err == nil {
		return paired, nil
	}
	if moved, any := retainedMovedFunctions(oldDecls, newDecls, names); any {
		if around, stillOut := retainedPairAroundMoved(oldDecls, newDecls, names, topLevel, memberOf, oldRemovable, goneBlocks, freshBlocks, moved); stillOut == nil {
			return around, nil
		}
	}
	return paired, err
}

// retainedPairAroundMoved pairs the declarations beside the MOVED functions, which it takes out
// at their old places and adds at their new ones.
func retainedPairAroundMoved(oldDecls, newDecls []ast.Decl, names retainedDeclarationNameIndex, topLevel map[ast.Decl]bool, memberOf map[ast.Decl]*ast.NamespaceDecl, oldRemovable, goneBlocks, freshBlocks map[ast.Decl]bool, moved map[ast.Decl]string) (retainedDeclarationPairing, error) {
	newNames, oldValueNames, oldTypeNames := names.newNames, names.oldValueNames, names.oldTypeNames
	oldFunctionNames, newFunctionNames := names.oldFunctionNames, names.newFunctionNames
	oldFuncNameCount, newFuncNameCount := names.oldFuncNameCount, names.newFuncNameCount
	newTypeNames, newValueNames := names.newTypeNames, names.newValueNames
	var removed []*ast.FuncDecl
	var pairs [][2]int
	var added []*ast.FuncDecl
	var addedConsts []ast.Decl           // added typed consts, globals and externs with fresh names
	var removedConsts []ast.Decl         // consts, globals and externs whose name is gone from the edited program
	var addedTypes []ast.Decl            // added plain structs and enums with fresh names
	var removedStructs []*ast.StructDecl // plain structs whose name is gone from the edited program
	insertedBefore := map[int]bool{}     // pair index preceded by an added declaration
	overloadNames := map[string]bool{}   // qualified names with an edited overload set
	usingsAdded, usingsRemoved := 0, 0   // wildcard `using` lines added or removed
	var blocks retainedBlockChanges      // `extend` blocks added or removed with their members
	var movedFunctions []*ast.FuncDecl
	for i, j := 0, 0; i < len(oldDecls) || j < len(newDecls); {
		if i < len(oldDecls) && moved[oldDecls[i]] != "" && oldRemovable[oldDecls[i]] {
			overloadNames[moved[oldDecls[i]]] = true
			removed = append(removed, oldDecls[i].(*ast.FuncDecl))
			insertedBefore[len(pairs)] = true
			i++
			continue
		}
		if j < len(newDecls) && moved[newDecls[j]] != "" && (topLevel[newDecls[j]] || memberOf[newDecls[j]] != nil) {
			nf := newDecls[j].(*ast.FuncDecl)
			added, movedFunctions = append(added, nf), append(movedFunctions, nf)
			insertedBefore[len(pairs)] = true
			j++
			continue
		}
		// A block that only one of the programs has pairs with no other.
		if i < len(oldDecls) && goneBlocks[oldDecls[i]] {
			blocks.removed = append(blocks.removed, oldDecls[i].(*ast.NamespaceDecl))
			insertedBefore[len(pairs)] = true
			i++
			continue
		}
		if j < len(newDecls) && freshBlocks[newDecls[j]] {
			blocks.added = append(blocks.added, newDecls[j].(*ast.NamespaceDecl))
			insertedBefore[len(pairs)] = true
			j++
			continue
		}
		if i < len(oldDecls) && j < len(newDecls) && retainedSameDeclKind(oldDecls[i], newDecls[j]) {
			pairs = append(pairs, [2]int{i, j})
			i, j = i+1, j+1
			continue
		}
		// A removed struct or const: its name is gone from the edited source.
		if i < len(oldDecls) {
			if ost, ok := oldDecls[i].(*ast.StructDecl); ok && retainedPlainStruct(ost) && !newTypeNames[ost.Name] && !newValueNames[ost.Name] {
				removedStructs = append(removedStructs, ost)
				insertedBefore[len(pairs)] = true
				i++
				continue
			}
		}
		if i < len(oldDecls) {
			if oc, ok := oldDecls[i].(*ast.ConstDecl); ok && oc.Type != nil && !newValueNames[oc.Name] {
				removedConsts = append(removedConsts, oc)
				insertedBefore[len(pairs)] = true
				i++
				continue
			}
			if extern, ok := oldDecls[i].(*ast.ExternFuncDecl); ok && retainedPlainExtern(extern) && !newValueNames[extern.Name] {
				removedConsts = append(removedConsts, extern)
				insertedBefore[len(pairs)] = true
				i++
				continue
			}
			if og, ok := oldDecls[i].(*ast.GlobalDecl); ok && og.Type != nil && !newValueNames[og.Name] {
				removedConsts = append(removedConsts, og)
				insertedBefore[len(pairs)] = true
				i++
				continue
			}
		}
		// A removed wildcard `using`: its block's declarations take their new usings below.
		if i < len(oldDecls) && retainedWildcardUsing(oldDecls[i]) {
			usingsRemoved++
			insertedBefore[len(pairs)] = true
			i++
			continue
		}
		// A removed top-level or module/extend function: its name is gone.
		if i < len(oldDecls) {
			if of, ok := oldDecls[i].(*ast.FuncDecl); ok && oldRemovable[of] && newFuncNameCount[oldFunctionNames[of]] == 0 && retainedPlainFunction(of) {
				removed = append(removed, of)
				insertedBefore[len(pairs)] = true
				i++
				continue
			}
			// A removed overload: the name survives in another same-named function, which is
			// re-declared with the rest of its overload set below.
			if of, ok := oldDecls[i].(*ast.FuncDecl); ok && newFuncNameCount[oldFunctionNames[of]] != 0 && retainedPlainFunction(of) &&
				oldFuncNameCount[oldFunctionNames[of]] > newFuncNameCount[oldFunctionNames[of]] &&
				(j == len(newDecls) || !retainedSameDeclKind(of, newDecls[j])) {
				overloadNames[oldFunctionNames[of]] = true
				removed = append(removed, of)
				insertedBefore[len(pairs)] = true
				i++
				continue
			}
		}
		if j == len(newDecls) {
			return retainedDeclarationPairing{}, fmt.Errorf("declaration count changed (%d -> %d)", len(oldDecls), len(newDecls))
		}
		if retainedWildcardUsing(newDecls[j]) {
			usingsAdded++
			insertedBefore[len(pairs)] = true
			j++
			continue
		}
		if sd, ok := newDecls[j].(*ast.StructDecl); ok && retainedPlainStruct(sd) && (topLevel[sd] || memberOf[sd] != nil) && !oldTypeNames[sd.Name] && !oldValueNames[sd.Name] {
			addedTypes = append(addedTypes, sd)
			insertedBefore[len(pairs)] = true
			j++
			continue
		}
		if name := retainedPlainEnumName(newDecls[j]); name != "" && (topLevel[newDecls[j]] || memberOf[newDecls[j]] != nil) && !oldTypeNames[name] && !oldValueNames[name] {
			addedTypes = append(addedTypes, newDecls[j])
			insertedBefore[len(pairs)] = true
			j++
			continue
		}
		if cd, ok := newDecls[j].(*ast.ConstDecl); ok && cd.Type != nil && (topLevel[cd] || memberOf[cd] != nil) && !oldValueNames[cd.Name] && !newNames[cd.Name] {
			addedConsts = append(addedConsts, cd)
			insertedBefore[len(pairs)] = true
			j++
			continue
		}
		if gd, ok := newDecls[j].(*ast.GlobalDecl); ok && gd.Type != nil && (topLevel[gd] || memberOf[gd] != nil) && !oldValueNames[gd.Name] && !newNames[gd.Name] {
			addedConsts = append(addedConsts, gd)
			insertedBefore[len(pairs)] = true
			j++
			continue
		}
		if extern, ok := newDecls[j].(*ast.ExternFuncDecl); ok && retainedPlainExtern(extern) && (topLevel[extern] || memberOf[extern] != nil) && !oldValueNames[extern.Name] {
			addedConsts = append(addedConsts, extern)
			insertedBefore[len(pairs)] = true
			j++
			continue
		}
		nf, ok := newDecls[j].(*ast.FuncDecl)
		if ok && oldFuncNameCount[newFunctionNames[nf]] != 0 && newFuncNameCount[newFunctionNames[nf]] > oldFuncNameCount[newFunctionNames[nf]] &&
			(topLevel[nf] || memberOf[nf] != nil) && retainedPlainFunction(nf) {
			// An overload of an existing name: registration order decides which one owns the
			// bare name, so every same-named function is re-declared with it below.
			overloadNames[newFunctionNames[nf]] = true
			added = append(added, nf)
			insertedBefore[len(pairs)] = true
			j++
			continue
		}
		if !ok || !(topLevel[nf] || memberOf[nf] != nil) || oldFuncNameCount[newFunctionNames[nf]] != 0 || !retainedPlainFunction(nf) {
			return retainedDeclarationPairing{}, fmt.Errorf("declaration set changed at %s", retainedLineKey(newDecls[j].Pos()))
		}
		added = append(added, nf)
		insertedBefore[len(pairs)] = true
		j++
	}
	if len(pairs)+len(removed)+len(removedConsts)+len(removedStructs)+usingsRemoved+len(blocks.removed) != len(oldDecls) {
		return retainedDeclarationPairing{}, fmt.Errorf("declaration count changed (%d -> %d)", len(oldDecls), len(newDecls))
	}
	return retainedDeclarationPairing{removed, added, pairs, addedConsts, removedConsts, addedTypes, removedStructs, insertedBefore, overloadNames, usingsAdded, usingsRemoved, blocks, movedFunctions}, nil
}
