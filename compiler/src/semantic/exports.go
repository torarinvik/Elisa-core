package semantic

import (
	"elisacore/src/ast"
)

// deferredAliasRefinement is an alias's refinement whose predicate validation waits until laws exist.
type deferredAliasRefinement struct {
	rt        *ast.RefinementTypeExpr
	base      Type
	namespace string
	usings    []string
}

// validateAliasRefinements runs the postponed predicate checks for refinement-typed aliases, in
// declaration order (deterministic diagnostics), once law symbols are in scope (docs/86 86-2).
func (a *Analyzer) validateAliasRefinements() {
	// Post-law pass: a still-missing law is now a real error. Iterate by index since the eager-deferred
	// struct-field entries are appended earlier; finalizingRefinements stops re-appending during the pass.
	a.finalizingRefinements = true
	defer func() { a.finalizingRefinements = false }()
	for i := 0; i < len(a.deferredAliasRefinements); i++ {
		d := a.deferredAliasRefinements[i]
		a.withResolutionContext(d.namespace, d.usings, func() {
			a.validateRefinementPreds(d.rt, d.base)
		})
	}
}

func (a *Analyzer) collectTypeAliases(decls []scopedDecl) {
	for _, scoped := range decls {
		aliasDecl, ok := scoped.Decl.(*ast.TypeAliasDecl)
		if !ok {
			continue
		}
		a.withResolutionContext(scoped.Namespace, scoped.Usings, func() {
			qualifiedName := joinQualifiedName(scoped.Namespace, aliasDecl.Name)
			// A refinement target (`type TileX = i32 is Bounded[..]`) erases to its base here, but its
			// predicate validation is DEFERRED: laws aren't collected until much later (docs/86 86-2).
			target := aliasDecl.Target
			refinement, _ := target.(*ast.RefinementTypeExpr)
			if refinement != nil {
				target = refinement.Base
			}
			// Parametric refinement aliases (`type SlotIndex[cap] = u32 is InRange[0, cap]`) are stored
			// in parametricAliasRefinements for instantiation at use sites; they are NOT entered into
			// namedTypes (the base type is concrete but the predicate has free parameter names). The
			// base type is still resolved and validated for concreteness here.
			if len(aliasDecl.TypeParams) > 0 {
				if refinement == nil {
					a.errorf(aliasDecl.Pos(), "parametric type alias %q must have a refinement predicate (`is Law[..]`)", qualifiedName)
					return
				}
				resolved := a.resolveType(target)
				if IsInvalidType(resolved) {
					return
				}
				if containsTypeParam(resolved) {
					a.errorf(aliasDecl.Pos(), "type alias %q must resolve to a concrete type in v1", qualifiedName)
					return
				}
				if _, exists := a.parametricAliasRefinements[qualifiedName]; exists {
					a.errorf(aliasDecl.Pos(), "%s", DuplicateTypeMessage(qualifiedName))
					return
				}
				a.parametricAliasRefinements[qualifiedName] = parametricAliasEntry{
					TypeParams: aliasDecl.TypeParams,
					Template:   refinement,
					Namespace:  scoped.Namespace,
					Usings:     scoped.Usings,
				}
				// Deferred predicate validation still runs (laws may not exist yet).
				a.deferredAliasRefinements = append(a.deferredAliasRefinements, deferredAliasRefinement{
					rt:        refinement,
					base:      resolved,
					namespace: scoped.Namespace,
					usings:    scoped.Usings,
				})
				return
			}
			resolved := a.resolveType(target)
			if IsInvalidType(resolved) {
				return
			}
			if existing, exists := a.namedTypes[qualifiedName]; exists {
				if SameType(existing, resolved) {
					return
				}
				a.errorf(aliasDecl.Pos(), "%s", DuplicateTypeMessage(qualifiedName))
				return
			}
			if containsTypeParam(resolved) {
				a.errorf(aliasDecl.Pos(), "type alias %q must resolve to a concrete type in v1", qualifiedName)
				return
			}
			a.namedTypes[qualifiedName] = resolved
			// Retain a refinement target so a param typed by this alias can be seeded with its
			// bound on function entry (docs/86 tier-2 brick 86-2). resolved is already erased.
			if refinement != nil {
				a.aliasRefinements[qualifiedName] = refinement
				a.deferredAliasRefinements = append(a.deferredAliasRefinements, deferredAliasRefinement{
					rt:        refinement,
					base:      resolved,
					namespace: scoped.Namespace,
					usings:    scoped.Usings,
				})
			}
			if scoped.Private {
				a.privateTypeNames[qualifiedName] = true
			}
		})
	}
}

func (a *Analyzer) collectExportTypeAliases(decls []scopedDecl) {
	for _, scoped := range decls {
		exportDecl, ok := scoped.Decl.(*ast.ExportTypeDecl)
		if !ok {
			continue
		}
		a.withResolutionContext(scoped.Namespace, scoped.Usings, func() {
			resolved := a.resolveType(exportDecl.ExportedType)
			if IsInvalidType(resolved) {
				return
			}
			// `export type Vec as Vec` exports a type under its own name: nothing new is
			// registered, the existing type simply gains a public C name. Only a DIFFERENT
			// type already holding the alias is a duplicate.
			sameName := false
			if existing, exists := a.namedTypes[exportDecl.Alias]; exists {
				if existing != resolved && !SameType(existing, resolved) {
					a.errorf(exportDecl.Pos(), "%s", DuplicateTypeMessage(exportDecl.Alias))
					return
				}
				sameName = true
			}
			if containsTypeParam(resolved) {
				a.errorf(exportDecl.Pos(), "export type %q must name a concrete C-ABI-compatible struct or concrete instantiation", exportDecl.Alias)
				return
			}
			if !exportedNamedTypeAllowed(resolved) {
				a.errorf(exportDecl.Pos(), "export type %q must name a concrete C-ABI-compatible struct or concrete instantiation", exportDecl.Alias)
				return
			}
			if !isCABICompatibleType(resolved) {
				a.errorf(exportDecl.Pos(), "export type %q is not C-ABI-compatible", exportDecl.Alias)
				return
			}
			if !sameName {
				a.namedTypes[exportDecl.Alias] = resolved
			}
			a.exportedTypes = append(a.exportedTypes, &ExportedType{PublicName: exportDecl.Alias, Type: resolved, Decl: exportDecl})
		})
	}
}

func (a *Analyzer) analyzeExports(decls []scopedDecl) {
	seenPublicNames := map[string]bool{}
	for _, exported := range a.exportedTypes {
		if exported != nil {
			seenPublicNames[exported.PublicName] = true
		}
	}
	for _, scoped := range decls {
		a.withResolutionContext(scoped.Namespace, scoped.Usings, func() {
			switch exportDecl := scoped.Decl.(type) {
			case *ast.ExportFuncDecl:
				a.analyzeExportFunc(exportDecl, seenPublicNames)
			case *ast.ExportGlobalDecl:
				a.analyzeExportGlobal(exportDecl, seenPublicNames)
			}
		})
	}
}

func (a *Analyzer) analyzeExportFunc(decl *ast.ExportFuncDecl, seenPublicNames map[string]bool) {
	if seenPublicNames[decl.Name] {
		a.errorf(decl.Pos(), "%s", DuplicateExportNameMessage(decl.Name))
		return
	}
	if existing, ok := a.globalScope.Lookup(decl.Name); ok {
		// `export fn foo(...) -> R = foo`: the public name IS the implementation's name.
		// That is not a collision, it is the common case -- an ABI-facing surface that
		// keeps the internal name -- and forbidding it forced every exporter to rename
		// its implementation `foo_impl`. The backend keeps the implementation's symbol
		// when its lowering already matches the export ABI, and otherwise moves the
		// implementation to `foo.impl` so the wrapper can own `foo`.
		if !(decl.Name == decl.TargetName && existing.Kind == SymbolFunc) {
			a.errorf(decl.Pos(), "exported symbol %q collides with existing %s", decl.Name, existing.Kind)
			return
		}
	}

	signature := a.funcTypeFromDecl(decl.Name, nil, nil, nil, nil, nil, nil, nil, nil, decl.Params, decl.ReturnType, false)
	if _, returnsView := signature.Return.(*ViewType); returnsView {
		a.errorf(decl.Pos(), "%s", ExportViewReturnMessage(decl.Name))
		return
	}
	if !isCABICompatibleExportFuncType(signature) {
		a.errorf(decl.Pos(), "export func %q is not C-ABI-compatible", decl.Name)
		return
	}

	targetSym, _, ok := a.lookupVisibleGlobal(decl.TargetName)
	if !ok {
		a.errorf(decl.Pos(), "%s", UndefinedExportTargetMessage(decl.TargetName))
		return
	}
	targetBase, ok := targetSym.Type.(*FuncType)
	if !ok {
		a.errorf(decl.Pos(), "export target %q is not a function", decl.TargetName)
		return
	}
	if !exportTargetImplicitParamsAreBackendOnly(targetBase) {
		a.errorf(decl.Pos(), "export target %q must not have implicit parameters in v1", decl.TargetName)
		return
	}

	bindings := map[string]Type{}
	targetSpecialized := targetBase
	targetGenericDecl, _ := targetSym.Node.(*ast.FuncDecl)
	params := genericParamsForFuncType(targetBase)
	if len(params) > 0 {
		if targetGenericDecl == nil {
			a.errorf(decl.Pos(), "export target %q does not support generic specialization", decl.TargetName)
			return
		}
		if len(decl.TargetTypeArgs) != len(params) {
			a.errorf(decl.Pos(), "export target %q expects %d %s, got %d", decl.TargetName, len(params), genericArgLabel(params), len(decl.TargetTypeArgs))
			return
		}
		for i, arg := range decl.TargetTypeArgs {
			resolved := a.resolveGenericArgForParam(arg, params[i])
			if IsInvalidType(resolved) {
				return
			}
			if containsTypeParam(resolved) {
				a.errorf(arg.Pos(), "export target specialization arguments must be concrete")
				return
			}
			bindings[params[i].Name] = resolved
		}
		targetSpecialized = specializeExportFuncType(a, targetBase, bindings)
	} else if len(decl.TargetTypeArgs) > 0 {
		a.errorf(decl.Pos(), "export target %q is not generic", decl.TargetName)
		return
	}

	if !sameExportSignature(signature, targetSpecialized) {
		a.errorf(decl.Pos(), "export func %q signature %s does not match target %q as %s", decl.Name, signature, decl.TargetName, targetSpecialized)
		return
	}

	seenPublicNames[decl.Name] = true
	linkName, _ := externLinkNameFromAnnotations(decl.Annotations)
	a.exportedFuncs = append(a.exportedFuncs, &ExportedFunc{
		PublicName:        decl.Name,
		LinkName:          linkName,
		Signature:         signature,
		TargetName:        decl.TargetName,
		TargetBase:        targetBase,
		TargetSpecialized: targetSpecialized,
		TargetGenericDecl: targetGenericDecl,
		TargetBindings:    copyTypeBindings(bindings),
		Decl:              decl,
	})
}

func (a *Analyzer) analyzeExportGlobal(decl *ast.ExportGlobalDecl, seenPublicNames map[string]bool) {
	publicName := decl.Alias
	if publicName == "" {
		publicName = decl.TargetName
	}
	if seenPublicNames[publicName] {
		a.errorf(decl.Pos(), "%s", DuplicateExportNameMessage(publicName))
		return
	}
	if existing, ok := a.globalScope.Lookup(publicName); ok {
		if publicName != decl.TargetName || existing.Kind != SymbolGlobal {
			a.errorf(decl.Pos(), "exported symbol %q collides with existing %s", publicName, existing.Kind)
			return
		}
	}

	targetSym, _, ok := a.lookupVisibleGlobal(decl.TargetName)
	if !ok {
		a.errorf(decl.Pos(), "%s", UndefinedExportTargetMessage(decl.TargetName))
		return
	}
	if targetSym.Kind != SymbolGlobal {
		a.errorf(decl.Pos(), "export global %q must target a global, got %s", publicName, targetSym.Kind)
		return
	}
	if !isCABICompatibleType(targetSym.Type) {
		a.errorf(decl.Pos(), "export global %q is not C-ABI-compatible", publicName)
		return
	}

	seenPublicNames[publicName] = true
	a.exportedGlobals = append(a.exportedGlobals, &ExportedGlobal{
		PublicName: publicName,
		Type:       targetSym.Type,
		TargetName: decl.TargetName,
		TargetKind: targetSym.Kind,
		Mutable:    targetSym.Mutable,
		Decl:       decl,
	})
}

func specializeExportFuncType(a *Analyzer, base *FuncType, bindings map[string]Type) *FuncType {
	if base == nil {
		return nil
	}
	specialized, _ := a.substituteType(base, bindings, nil, nil, nil).(*FuncType)
	if specialized == nil {
		return base
	}
	return &FuncType{
		Name:       specialized.Name,
		TypeParams: nil, RegionParams: append([]string(nil), specialized.RegionParams...), InferredRegionParams: append([]string(nil), specialized.InferredRegionParams...),
		GenericParams:               nil,
		Permissions:                 append([]string(nil), specialized.Permissions...),
		ShapeParams:                 append([]string(nil), specialized.ShapeParams...),
		FreshReturnShapeParams:      append([]string(nil), specialized.FreshReturnShapeParams...),
		InlineMode:                  specialized.InlineMode,
		HasInlineMode:               specialized.HasInlineMode,
		FastMath:                    specialized.FastMath,
		HasNoRecurse:                specialized.HasNoRecurse,
		HasAsyncEntry:               specialized.HasAsyncEntry,
		HasSegmentAgnostic:          specialized.HasSegmentAgnostic,
		HasSegmentEstablishing:      specialized.HasSegmentEstablishing,
		HasReentrantSafe:            specialized.HasReentrantSafe,
		SegmentTransition:           specialized.SegmentTransition,
		TemperatureMode:             specialized.TemperatureMode,
		HasTemperatureMode:          specialized.HasTemperatureMode,
		BoundaryPointerParamIndices: append([]int(nil), specialized.BoundaryPointerParamIndices...),
		SpecSignature:               cloneSpecSignature(specialized.SpecSignature),
		Poststates:                  cloneFuncPoststates(specialized.Poststates),
		RefinementEnsures:           append([]RefinementEnsure(nil), specialized.RefinementEnsures...),
		ParamRefinementRanges:       cloneNumRangeMapByIndex(specialized.ParamRefinementRanges),
		FrameWrites:                 cloneFrameWrites(specialized.FrameWrites),
		FrameBounded:                specialized.FrameBounded,
		Params:                      append([]Type(nil), specialized.Params...),
		ExplicitParamCount:          specialized.ExplicitParamCount,
		ExplicitParamNames:          append([]string(nil), specialized.ExplicitParamNames...),
		ExplicitParamDefaultExprs:   append([]ast.Expr(nil), specialized.ExplicitParamDefaultExprs...),
		ExplicitParamHasDefault:     append([]bool(nil), specialized.ExplicitParamHasDefault...),
		ImplicitParamNames:          append([]string(nil), specialized.ImplicitParamNames...),
		Return:                      specialized.Return,
		ReturnRegion:                specialized.ReturnRegion,
		Variadic:                    specialized.Variadic,
		SinkParams:                  append([]bool(nil), specialized.SinkParams...),
		SinkParamsKnown:             specialized.SinkParamsKnown,
		ReturnIsolation:             specialized.ReturnIsolation,
		ReturnIsolationKnown:        specialized.ReturnIsolationKnown,
		ReturnProvenance:            cloneRegionRefState(specialized.ReturnProvenance),
		ReturnProvenanceKnown:       specialized.ReturnProvenanceKnown,
		ReturnsOwnedRegion:          specialized.ReturnsOwnedRegion,
		OwnedParams:                 append([]bool(nil), specialized.OwnedParams...),
	}
}

func sameExportSignature(left *FuncType, right *FuncType) bool {
	if left == nil || right == nil {
		return left == right
	}
	leftExplicitCount := funcTypeExplicitParamCount(left)
	rightExplicitCount := funcTypeExplicitParamCount(right)
	if left.Variadic != right.Variadic || leftExplicitCount != rightExplicitCount {
		return false
	}
	if len(left.Params) < leftExplicitCount || len(right.Params) < rightExplicitCount {
		return false
	}
	// Parameter names are not part of a function type. Export declarations commonly
	// use public-facing names (for example `key`) while the implementation uses a
	// more descriptive name (for example `current_key`); requiring alpha-equivalent
	// names here rejects otherwise identical C-ABI signatures.
	for i := 0; i < leftExplicitCount; i++ {
		if !SameType(left.Params[i], right.Params[i]) {
			return false
		}
	}
	return SameType(left.Return, right.Return)
}

func exportTargetImplicitParamsAreBackendOnly(fn *FuncType) bool {
	if fn == nil {
		return true
	}
	explicitCount := funcTypeExplicitParamCount(fn)
	if len(fn.ImplicitParamNames) == 0 {
		return true
	}
	if len(fn.Params) < explicitCount+len(fn.ImplicitParamNames) {
		return false
	}
	for i := range fn.ImplicitParamNames {
		switch fn.Params[explicitCount+i].(type) {
		case *PackedEnumStoreType:
			// packed store implicit params are backend-only, OK
		default:
			return false
		}
	}
	return true
}

func exportedNamedTypeAllowed(t Type) bool {
	switch tt := t.(type) {
	case *StructType:
		return tt.ReprC && !tt.HasPackedGroups && !tt.PackedLayout && len(genericParamsForStructType(tt)) == 0
	case *GenericInstanceType:
		base, ok := tt.Base.(*StructType)
		return ok && base.ReprC && !base.HasPackedGroups && !base.PackedLayout && len(genericParamsForStructType(base)) == len(tt.Args)
	default:
		return false
	}
}

func isCABICompatibleFuncType(fn *FuncType) bool {
	if !isCABIFunctionShape(fn) {
		return false
	}
	for _, param := range fn.Params {
		if !isCABIFunctionBoundaryType(param) {
			return false
		}
	}
	return isCABIFunctionBoundaryType(fn.Return)
}

// isCABICompatibleExportFuncType is isCABICompatibleFuncType for an export's own signature,
// where a `view[T]` or `mutable view[T]` parameter of a C-compatible T crosses as two C
// parameters, `T *data, size_t len` (docs/07). A function-pointer type keeps the stricter
// rule: nothing splits its views.
func isCABICompatibleExportFuncType(fn *FuncType) bool {
	if !isCABIFunctionShape(fn) {
		return false
	}
	for _, param := range fn.Params {
		if view, ok := param.(*ViewType); ok {
			if !isCABIFunctionBoundaryType(view.Elem) {
				return false
			}
			continue
		}
		if !isCABIFunctionBoundaryType(param) {
			return false
		}
	}
	return isCABIFunctionBoundaryType(fn.Return)
}

// isCABIFunctionShape: a C function has no variadic Elisa tail, implicit or generic
// parameters, regions or permissions.
func isCABIFunctionShape(fn *FuncType) bool {
	return fn != nil && !fn.Variadic && len(fn.ImplicitParamNames) == 0 && len(genericParamsForFuncType(fn)) == 0 && len(fn.RegionParams) == 0 && len(fn.Permissions) == 0
}

func isCABIFunctionBoundaryType(t Type) bool {
	if _, ok := t.(*ArrayType); ok {
		return false
	}
	return isCABICompatibleType(t)
}

func isCABICompatibleType(t Type) bool {
	switch tt := t.(type) {
	case nil:
		return true
	case *BuiltinType:
		switch tt.Name {
		case "void", "bool", "char", "i8", "i16", "i32", "i64", "u8", "u16", "u32", "u64", "f16", "f32", "f64", "int", "isize", "usize", "uintptr":
			return true
		default:
			return false
		}
	case *IDType:
		return isCABICompatibleType(tt.Storage)
	case *AddressSpaceType:
		return isCABICompatibleType(tt.Storage)
	case *RefType:
		return true
	case *CStrType:
		// cstr is represented as a raw immutable byte pointer at the C/LLVM
		// boundary, so it is valid in exported structs and function-pointer
		// signatures just like a reference.
		return true
	case *ArrayType:
		return tt.HasConstSize && isCABICompatibleType(tt.Elem)
	case *FuncType:
		return isCABICompatibleFuncType(tt)
	case *BitIntType:
		return false
	case *BitGroupType:
		return false
	case *StructType:
		if !tt.ReprC || tt.HasPackedGroups || tt.PackedLayout || len(genericParamsForStructType(tt)) > 0 || tt.Decl == nil {
			return false
		}
		for _, fieldDecl := range tt.Decl.Fields {
			field, ok := tt.Fields[fieldDecl.Name]
			if !ok || !isCABICompatibleType(field.Type) {
				return false
			}
		}
		return true
	case *GenericInstanceType:
		base, ok := tt.Base.(*StructType)
		params := genericParamsForStructType(base)
		if !ok || !base.ReprC || base.HasPackedGroups || base.PackedLayout || base.Decl == nil || len(params) != len(tt.Args) {
			return false
		}
		bindings := genericBindingsForParams(params, tt.Args)
		for _, fieldDecl := range base.Decl.Fields {
			field, ok := base.Fields[fieldDecl.Name]
			if !ok || !isCABICompatibleType(substituteExportType(field.Type, bindings)) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func substituteExportType(t Type, bindings map[string]Type) Type {
	if len(bindings) == 0 {
		return t
	}
	switch tt := t.(type) {
	case *TypeParamType:
		if resolved, ok := bindings[tt.Name]; ok {
			return resolved
		}
		return tt
	case *RefType:
		return &RefType{Elem: substituteExportType(tt.Elem, bindings), Mutable: tt.Mutable, State: tt.State, Storage: tt.Storage, Region: tt.Region, ExplicitStorage: tt.ExplicitStorage}
	case *ArrayType:
		return &ArrayType{Elem: substituteExportType(tt.Elem, bindings), Size: tt.Size, HasConstSize: tt.HasConstSize, ConstSize: tt.ConstSize, SurfaceName: tt.SurfaceName}
	case *GenericInstanceType:
		args := make([]Type, 0, len(tt.Args))
		for _, arg := range tt.Args {
			args = append(args, substituteExportType(arg, bindings))
		}
		return &GenericInstanceType{Name: tt.Name, Base: tt.Base, Args: args}
	default:
		return t
	}
}

func copyTypeBindings(bindings map[string]Type) map[string]Type {
	if len(bindings) == 0 {
		return nil
	}
	out := make(map[string]Type, len(bindings))
	for key, value := range bindings {
		out[key] = value
	}
	return out
}
