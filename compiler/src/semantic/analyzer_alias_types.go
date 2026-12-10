package semantic

import (
	"elisacore/src/ast"
)

// An `alias Name = ...` declaration has two meanings:
//
//   - When its right-hand side is a single bare name of a type, such as `alias Word = i32` or
//     `alias HeapPayload = Payload`, it is a type alias. The alias is transparent: `Word` is the
//     same type as `i32`, not a new nominal type. The target resolves in the declaring module,
//     and the alias is visible under its qualified name like any type declared there.
//   - Otherwise it is an effect set: a comma list of permission refs, or a single name of a
//     permission family, effect or another effect set, used with `can`.
//
// A single bare name that is both a type and a permission family is ambiguous and is an error.
// A single bare name that is neither is reported as an unknown type at the name, once: uses of
// the alias then resolve to the invalid type without a second report.

// aliasTypeTarget returns the bare name an alias declaration may alias as a type: its right-hand
// side when that is one ref with no member, type arguments or realization.
func aliasTypeTarget(decl *ast.AliasDecl) (ast.PermissionRef, bool) {
	if decl == nil || len(decl.Refs) != 1 {
		return ast.PermissionRef{}, false
	}
	ref := decl.Refs[0]
	if ref.Name == "" || ref.Member != "" || len(ref.TypeArgs) != 0 || len(ref.Via) != 0 {
		return ast.PermissionRef{}, false
	}
	return ref, true
}

// aliasTargetType returns the concrete type a single-name alias target names in the current
// resolution context.
func (a *Analyzer) aliasTargetType(ref ast.PermissionRef) (Type, bool) {
	resolved, _, found := a.lookupVisibleType(ref.Name)
	if !found || resolved == nil || IsInvalidType(resolved) || containsTypeParam(resolved) {
		return nil, false
	}
	return resolved, true
}

// isTypeAliasDecl reports whether an alias declaration is a type alias: its single-name target
// names a type and no permission family.
func (a *Analyzer) isTypeAliasDecl(decl *ast.AliasDecl) bool {
	ref, ok := aliasTypeTarget(decl)
	if !ok {
		return false
	}
	if _, isType := a.aliasTargetType(ref); !isType {
		return false
	}
	_, _, isPermission := a.lookupVisiblePermission(ref.Name)
	return !isPermission
}

// collectAliasTypes registers each type alias written with `alias` under its qualified name.
// It runs after struct, enum and `type` names are known, so a target may be any of them.
func (a *Analyzer) collectAliasTypes(decls []scopedDecl) {
	for _, scoped := range decls {
		decl, ok := scoped.Decl.(*ast.AliasDecl)
		if !ok || decl == nil {
			continue
		}
		a.withResolutionContext(scoped.Namespace, scoped.Usings, func() {
			if !a.isTypeAliasDecl(decl) {
				return
			}
			ref, _ := aliasTypeTarget(decl)
			resolved, _ := a.aliasTargetType(ref)
			qualifiedName := joinQualifiedName(scoped.Namespace, decl.Name)
			if existing, exists := a.namedTypes[qualifiedName]; exists {
				if !SameType(existing, resolved) {
					a.errorf(decl.Pos(), "%s", DuplicateTypeMessage(qualifiedName))
				}
				return
			}
			a.namedTypes[qualifiedName] = resolved
			if scoped.Private {
				a.privateTypeNames[qualifiedName] = true
			}
		})
	}
}

// checkAliasTargets reports single-name aliases whose target is ambiguous or unknown. It runs
// once effects and effect sets are collected, so every effect-set target is known by then.
func (a *Analyzer) checkAliasTargets(decls []scopedDecl) {
	for _, scoped := range decls {
		decl, ok := scoped.Decl.(*ast.AliasDecl)
		if !ok || decl == nil {
			continue
		}
		ref, ok := aliasTypeTarget(decl)
		if !ok {
			continue
		}
		a.withResolutionContext(scoped.Namespace, scoped.Usings, func() {
			_, isType := a.aliasTargetType(ref)
			_, _, isPermission := a.lookupVisiblePermission(ref.Name)
			_, isEffectSet := a.lookupVisibleCapabilityAlias(ref.Name)
			switch {
			case isType && isPermission:
				a.errorf(ref.Position, "alias %q is ambiguous: %q names both a type and a permission family", decl.Name, ref.Name)
			case !isType && !isPermission && !isEffectSet:
				a.errorf(ref.Position, "%s", UnknownTypeMessage(ref.Name))
				// The alias is reported once, here; its uses resolve to the invalid type quietly.
				qualifiedName := joinQualifiedName(scoped.Namespace, decl.Name)
				if _, exists := a.namedTypes[qualifiedName]; !exists {
					a.namedTypes[qualifiedName] = invalidType
				}
			}
		})
	}
}
