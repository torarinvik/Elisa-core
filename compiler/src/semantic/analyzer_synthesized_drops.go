package semantic

import (
	"elisacore/src/ast"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// induceSynthesizedDrops is docs/126 D3 for structs: a struct whose fields must be dropped
// is itself dropped when it dies. A field must be dropped when it is declared
// `owned region`, when its type declares `__drop__`, or when its type is such a struct.
// The struct becomes affine and droppable, like a type that declares `__drop__`: it moves
// rather than copies, and its death frees each such field in reverse declaration order.
//
// A struct that declares `__drop__` keeps its own destructor, and a linear struct keeps
// its explicit consuming API; neither is changed here. The pass runs to a fixed point,
// so a holder of a holder is dropped too, however deep the nesting.
func (a *Analyzer) induceSynthesizedDrops(decls []scopedDecl) {
	var candidates []*StructType
	for _, scoped := range decls {
		decl, ok := scoped.Decl.(*ast.StructDecl)
		if !ok {
			continue
		}
		structType, ok := a.namedTypes[joinQualifiedName(scoped.Namespace, decl.Name)].(*StructType)
		if ok && structType != nil && structType.DropHook == "" && !(structType.Affine && !structType.Droppable) {
			candidates = append(candidates, structType)
		}
	}
	for changed := true; changed; {
		changed = false
		for _, structType := range candidates {
			if structType.SynthesizedDrop || !a.structHasDroppedField(structType) {
				continue
			}
			structType.SynthesizedDrop = true
			structType.Affine = true
			structType.Droppable = true
			if structType.Decl != nil {
				structType.Decl.Affine = true
				structType.Decl.Droppable = true
			}
			changed = true
		}
	}
}

// structHasDroppedField reports whether a value of structType holds, directly in a field,
// something its death must release.
func (a *Analyzer) structHasDroppedField(structType *StructType) bool {
	for _, field := range structType.Fields {
		if field.Ghost || field.Phantom {
			continue
		}
		if field.OwnsRegion || a.isDropType(field.Type) {
			return true
		}
	}
	return false
}

// analyzeDestroyRegionHolder checks `destroy holder`, where holder is a value that owns
// regions: it frees them all now and consumes the holder, so any later use is an error.
func (a *Analyzer) analyzeDestroyRegionHolder(n *ast.DestroyStmt) {
	sym, ok := a.currentScope.Lookup(n.Name)
	if !ok || sym == nil {
		a.errorf(n.Pos(), "undefined region %q", n.Name)
		return
	}
	if ref, isRef := sym.Type.(*RefType); isRef && ref != nil {
		a.analyzeDestroyHolderThroughReference(n, sym, ref)
		return
	}
	if !HasSynthesizedDrop(sym.Type) || !a.ownsRegionTransitively(sym.Type) {
		a.errorf(n.Pos(), "`destroy` takes a region or a value that owns one; %q has type %s", n.Name, sym.Type)
		return
	}
	holder := &ast.Ident{Position: n.Pos(), Name: n.Name}
	// Reading the holder first reports a holder that was already destroyed or moved away.
	a.analyzeExpr(holder)
	a.consumeAffineValueExpr(&ast.MoveExpr{Position: n.Pos(), Operand: holder}, sym.Type, "destroy of "+strconv.Quote(n.Name))
}

// analyzeDestroyHolderThroughReference checks `destroy owner`, where owner is a mutable
// reference to a holder: it frees the holder's regions now and resets what they held, the
// `owned region` fields and the fields that live in them, to zero, so the holder stays a
// valid value of its type that owns nothing. Its other fields keep their values. What was
// read out of the regions before is invalidated, as it is by destroying the holder itself.
func (a *Analyzer) analyzeDestroyHolderThroughReference(n *ast.DestroyStmt, sym *Symbol, ref *RefType) {
	if !HasSynthesizedDrop(ref.Elem) || !a.ownsRegionTransitively(ref.Elem) {
		a.errorf(n.Pos(), "`destroy` takes a region or a value that owns one; %q has type %s", n.Name, sym.Type)
		return
	}
	if !ref.Mutable {
		a.errorf(n.Pos(), "`destroy` through a reference resets the holder it points at, so %q must be a mutable reference; it has type %s", n.Name, sym.Type)
		return
	}
	if field, ok := a.regionResetFieldWithoutZero(ref.Elem, 0); ok {
		a.errorf(n.Pos(), "`destroy` through a reference resets the fields that live in the holder's regions to zero, and field %q has no valid zero value", field)
		return
	}
	a.analyzeExpr(&ast.Ident{Position: n.Pos(), Name: n.Name})
	reason := "destroy of " + strconv.Quote(n.Name)
	a.invalidateTiedRegionRefs(affineValueKey{Root: sym}, reason)
	if sym.Kind == SymbolParam {
		a.invalidateParamHolderRefs(sym, reason)
	}
}

// invalidateParamHolderRefs ends every value read out of the regions of the holder that
// parameter holder reaches: such a value depends on the parameter by index (see
// tiedPlaceProvenance), so it is given a dependency on the holder that is no longer valid.
func (a *Analyzer) invalidateParamHolderRefs(holder *Symbol, reason string) {
	for sym, state := range a.currentRegionRefs {
		// The reference itself stays valid: it points at the reset holder.
		if sym == holder {
			continue
		}
		if next, changed := invalidateParamDependencyInState(state, holder, reason); changed {
			a.setCurrentRegionRefState(sym, next)
		}
	}
}

func invalidateParamDependencyInState(state regionRefState, holder *Symbol, reason string) (regionRefState, bool) {
	changed := false
	if state.ParamDeps.Contains(holder.ParamIndex) || (state.HasDirectParamDep && state.DirectParamDep == holder.ParamIndex) {
		state.Deps = cloneRegionDependencyStates(state.Deps)
		if state.Deps == nil {
			state.Deps = map[*Symbol]regionDependencyState{}
		}
		state.Deps[holder] = regionDependencyState{Valid: false, InvalidatedBy: reason}
		changed = true
	}
	if len(state.Fields) != 0 {
		fields := cloneRegionRefFields(state.Fields)
		for name, field := range fields {
			if next, fieldChanged := invalidateParamDependencyInState(field, holder, reason); fieldChanged {
				fields[name] = next
				changed = true
			}
		}
		if changed {
			state.Fields = fields
		}
	}
	return state, changed
}

// regionResetFieldWithoutZero names the first field that resetting a holder of type t would
// zero, an `owned region` field aside, whose zero is not a valid value of its type.
func (a *Analyzer) regionResetFieldWithoutZero(t Type, depth int) (string, bool) {
	base, _, _, ok := structLiteralBaseAndBindings(t)
	if !ok || base == nil || depth > 32 {
		return "", false
	}
	for _, field := range base.Fields {
		if field.Ghost || field.Phantom || field.OwnsRegion {
			continue
		}
		if _, tied := base.RegionTies[field.Name]; tied {
			if a.zeroedContainsProtocolState(field.Type, 0) || a.zeroedTypeContainsSView(field.Type) || a.zeroedTypeHasInvalidRepresentation(field.Type) {
				return field.Name, true
			}
			continue
		}
		if a.ownsRegionTransitively(field.Type) {
			if nested, found := a.regionResetFieldWithoutZero(field.Type, depth+1); found {
				return field.Name + "." + nested, true
			}
		}
	}
	return "", false
}

// ownsRegionTransitively reports whether a value of t owns a region, directly in an
// `owned region` field or inside a field it drops.
func (a *Analyzer) ownsRegionTransitively(t Type) bool {
	base, _, _, ok := structLiteralBaseAndBindings(t)
	if !ok || base == nil || !base.SynthesizedDrop {
		return false
	}
	for _, field := range base.Fields {
		if field.OwnsRegion || a.ownsRegionTransitively(field.Type) {
			return true
		}
	}
	return false
}

// recordFieldRegionTies finds the fields written `@memory`, where memory is a sibling
// `owned region` field, and records each tie on the struct. The qualifier is taken off the
// field's type expression: a field's type stays the plain type, and the field takes its
// region from the place it is reached through (see TiedFieldRegion).
func (a *Analyzer) recordFieldRegionTies(decl *ast.StructDecl, structType *StructType) {
	owned := map[string]bool{}
	for _, field := range decl.Fields {
		if ast.IsOwnedRegionType(field.Type) {
			owned[field.Name] = true
		}
	}
	if len(owned) == 0 {
		return
	}
	for index := range decl.Fields {
		field := &decl.Fields[index]
		region, stripped, ok := ast.TakeTypeRegion(field.Type)
		if !ok || !owned[region] {
			continue
		}
		if region == field.Name {
			a.errorf(field.Position, "field %q cannot live in itself", field.Name)
			continue
		}
		if structType.RegionTies == nil {
			structType.RegionTies = map[string]string{}
		}
		structType.RegionTies[field.Name] = region
		field.Type = stripped
	}
}

// TiedFieldRegion returns the region a tied field lives in when reached through the place
// expression object: `holder.memory` for `holder.items`, `owner.state.memory` for
// `owner.state.items`. It returns "" when the field is not tied, or when object is not a
// named place, which holds no region a later statement could name.
func TiedFieldRegion(object ast.Expr, objectType Type, field string) string {
	base, _, _, ok := structLiteralBaseAndBindings(peelRefTypes(objectType))
	if !ok || base == nil || base.RegionTies == nil {
		return ""
	}
	region, tied := base.RegionTies[field]
	if !tied {
		return ""
	}
	place, ok := ast.PlacePath(object)
	if !ok {
		return ""
	}
	return place + "." + region
}

func peelRefTypes(t Type) Type {
	for {
		ref, ok := t.(*RefType)
		if !ok || ref == nil {
			return t
		}
		t = ref.Elem
	}
}

// tiedPlaceRegion returns the region of the tied field that place expr is in, or "".
func (a *Analyzer) tiedPlaceRegion(expr ast.Expr) string {
	field, ok := stripParenExpr(expr).(*ast.FieldExpr)
	if !ok || field == nil {
		return ""
	}
	if region := TiedFieldRegion(field.Object, a.exprType(field.Object), field.Field); region != "" {
		return region
	}
	return a.tiedPlaceRegion(field.Object)
}

// lookupPlaceRegion resolves a place region, `holder.memory`: a value in scope, then fields,
// through references, ending at an `owned region` field. It returns the value's symbol.
func (a *Analyzer) lookupPlaceRegion(region string) (*Symbol, bool) {
	path := strings.Split(region, ".")
	if len(path) < 2 || a.currentScope == nil {
		return nil, false
	}
	root, ok := a.currentScope.Lookup(path[0])
	if !ok || root == nil || (root.Kind != SymbolLocal && root.Kind != SymbolParam) {
		return nil, false
	}
	typ := root.Type
	for index, name := range path[1:] {
		base, _, _, ok := structLiteralBaseAndBindings(peelRefTypes(typ))
		if !ok || base == nil {
			return nil, false
		}
		field, ok := base.Fields[name]
		if !ok {
			return nil, false
		}
		if index == len(path)-2 {
			return root, field.OwnsRegion
		}
		typ = field.Type
	}
	return nil, false
}

// tiedPlaceProvenance gives a tied field access the provenance of the holder whose region it
// lives in: a dependency on a local holder, `holder` for `holder.items`, or on the parameter
// that reaches a caller's holder, so the caller ties the result to the holder it passed.
func (a *Analyzer) tiedPlaceProvenance(expr *ast.FieldExpr) (regionRefState, bool) {
	region := a.tiedPlaceRegion(expr)
	if region == "" {
		return regionRefState{}, false
	}
	holder, ok := a.lookupPlaceRegion(region)
	if !ok || holder == nil {
		return regionRefState{}, false
	}
	switch holder.Kind {
	case SymbolLocal:
		return regionRefStateFromDependency(holder, 0), true
	case SymbolParam:
		return regionRefStateFromParamDependency(holder.ParamIndex), true
	}
	return regionRefState{}, false
}

// invalidateTiedRegionRefs ends every value that lives in a region a consumed holder owns.
// Destroying the holder frees those regions; moving it hands them to a new holder, which a
// value read through the old name no longer follows.
func (a *Analyzer) invalidateTiedRegionRefs(key affineValueKey, reason string) {
	if key.Root == nil || key.Path != "" || !a.ownsRegionTransitively(peelRefTypes(key.Root.Type)) {
		return
	}
	a.invalidateRegionRefs(key.Root, func(regionDependencyState) bool { return true }, reason)
}

// rejectReturnFromLocalHolder reports a returned value that lives in a region a local holder
// owns: the holder is dropped as the function returns, and its regions with it.
func (a *Analyzer) rejectReturnFromLocalHolder(value ast.Expr) {
	state, ok := a.regionRefStateForExpr(value)
	if !ok {
		return
	}
	for _, holder := range sortedSymbolKeys(state.Deps) {
		if holder.Kind == SymbolLocal && state.Deps[holder].Valid && a.ownsRegionTransitively(holder.Type) {
			a.errorf(value.Pos(), "returned value lives in a region owned by local %q, which is freed when this function returns; return the holder itself, or copy the value into a region the caller provides", holder.Name)
			return
		}
	}
}

// localRegionHolder returns the local that expr names when that local owns regions.
func (a *Analyzer) localRegionHolder(expr ast.Expr) *Symbol {
	ident, ok := stripParenExpr(expr).(*ast.Ident)
	if !ok || ident == nil || a.currentScope == nil {
		return nil
	}
	sym, ok := a.currentScope.Lookup(ident.Name)
	if !ok || sym == nil || sym.Kind != SymbolLocal || !a.ownsRegionTransitively(sym.Type) {
		return nil
	}
	return sym
}

// TiedFieldAllocationRegion returns the local region a struct literal builds a tied field's
// value in: the one it moves into the owned region field that field is tied to, as in
// `Holder{memory: move memory, items: [1, 2]}`. It returns "" for any other field, and when
// that region is not moved from a local region. Both compilers' passes use it, so where a
// field is built is decided once.
func TiedFieldAllocationRegion(base *StructType, expr *ast.StructLitExpr, field string) string {
	if base == nil || base.RegionTies == nil || expr == nil {
		return ""
	}
	regionField, tied := base.RegionTies[field]
	if !tied {
		return ""
	}
	moved, ok := explicitMoveOperand(StructLiteralFieldArg(base, expr, regionField))
	if !ok {
		return ""
	}
	region, ok := stripParenExpr(moved).(*ast.Ident)
	if !ok || region == nil {
		return ""
	}
	return region.Name
}

// StructLiteralFieldArg returns the argument a struct literal gives a field, named or by
// position, or nil.
func StructLiteralFieldArg(base *StructType, expr *ast.StructLitExpr, field string) ast.Expr {
	if base == nil || base.Decl == nil || expr == nil {
		return nil
	}
	if expr.NamedArgCount() != 0 {
		for index := range expr.Args {
			if expr.ArgName(index) == field {
				return expr.Args[index]
			}
		}
		return nil
	}
	for index, decl := range base.Decl.Fields {
		if decl.Name == field && index < len(expr.Args) {
			return expr.Args[index]
		}
	}
	return nil
}

// StructBase returns the struct declaration behind t, an instance or a reference to one.
func StructBase(t Type) *StructType {
	base, _, _, ok := structLiteralBaseAndBindings(peelRefTypes(t))
	if !ok {
		return nil
	}
	return base
}

// checkTiedFieldValueRegion reports a tied field given a value whose storage may live outside
// the field's region, such as a local built in another region before the literal: the holder
// would keep a value that dies with that region. A value built inside the literal lives in the
// field's region, and so does a local built while that region was the ambient one.
func (a *Analyzer) checkTiedFieldValueRegion(value ast.Expr, field, region string, moved movedLocalRegion) {
	if state, ok := a.regionRefStateForExpr(value); ok {
		if other, found := regionOutside(state, region); found {
			a.errorf(value.Pos(), "field %q lives in region %q, but this value lives in %s; build it inside the literal, or in region %q", field, region, other, region)
			return
		}
	}
	if !moved.carriesStorage || moved.region == region {
		return
	}
	where := "another region"
	if moved.region != "" {
		where = localRegionPhrase(moved.region)
	}
	a.errorf(value.Pos(), "field %q lives in region %q, but local %q was built in %s; build the value inside the literal, or in region %q", field, region, moved.name, where, region)
}

// movedLocalRegion is what a struct literal argument that hands over a local says about where
// that local's storage lives, read before the literal's analysis retypes it.
type movedLocalRegion struct {
	name           string
	region         string
	carriesStorage bool
}

// movedLocalRegionOf reads where the local a struct literal argument hands over, `move items`
// or `items`, keeps its storage: the region its type names, else the one region its value
// depends on.
func (a *Analyzer) movedLocalRegionOf(value ast.Expr) movedLocalRegion {
	if moved, ok := explicitMoveOperand(value); ok {
		value = moved
	}
	local, ok := stripParenExpr(value).(*ast.Ident)
	if !ok || local == nil || a.currentScope == nil {
		return movedLocalRegion{}
	}
	symbol, found := a.currentScope.Lookup(local.Name)
	if !found || symbol == nil || symbol.Kind != SymbolLocal || symbol.Type == nil {
		return movedLocalRegion{}
	}
	moved := movedLocalRegion{name: local.Name, region: containerRegion(symbol.Type)}
	moved.carriesStorage = moved.region != "" || argCarriesRegionlessBacking(symbol.Type) || a.typeCanContainRegionRefs(symbol.Type, map[string]bool{})
	if moved.region == "" && moved.carriesStorage {
		if state, ok := a.regionRefStateForExpr(local); ok && !hasRegionParamDependencies(state) {
			moved.region = soleRegionDependency(state)
		}
	}
	return moved
}

// soleRegionDependency names the one live region a provenance depends on, field by field, or ""
// when it depends on none or on several.
func soleRegionDependency(state regionRefState) string {
	region := ""
	var visit func(regionRefState) bool
	visit = func(state regionRefState) bool {
		for _, dependency := range sortedSymbolKeys(state.Deps) {
			if !state.Deps[dependency].Valid {
				continue
			}
			if region != "" && region != dependency.Name {
				return false
			}
			region = dependency.Name
		}
		for _, name := range slices.Sorted(maps.Keys(state.Fields)) {
			if !visit(state.Fields[name]) {
				return false
			}
		}
		return true
	}
	if !visit(state) {
		return ""
	}
	return region
}

// regionOutside finds a region the provenance depends on other than region, field by field.
func regionOutside(state regionRefState, region string) (string, bool) {
	for _, dependency := range sortedSymbolKeys(state.Deps) {
		if dependency.Name != region {
			return localRegionPhrase(dependency.Name), true
		}
	}
	if hasRegionParamDependencies(state) {
		return "a region the caller provides", true
	}
	for _, name := range slices.Sorted(maps.Keys(state.Fields)) {
		if other, found := regionOutside(state.Fields[name], region); found {
			return other, true
		}
	}
	return "", false
}

// isSelfContainedHolder reports whether a value of t, or of the value an error union or
// optional t carries, keeps all its storage in regions it owns: each field is an owned
// region, tied to one, or holds no region storage at all.
func (a *Analyzer) isSelfContainedHolder(t Type) bool {
	switch wrapped := t.(type) {
	case *ErrorUnionType:
		return wrapped != nil && a.isSelfContainedHolder(wrapped.Value)
	case *OptionalType:
		return wrapped != nil && a.isSelfContainedHolder(wrapped.Value)
	}
	base := StructBase(t)
	if base == nil || base.RegionTies == nil || HasSynthesizedDrop(t) && !a.ownsRegionTransitively(t) {
		return false
	}
	for name, field := range base.Fields {
		if field.Ghost || field.Phantom || field.OwnsRegion {
			continue
		}
		if _, tied := base.RegionTies[name]; tied {
			continue
		}
		if a.typeCanContainRegionRefs(field.Type, map[string]bool{}) {
			return false
		}
	}
	return true
}

// paramStructIsSelfContainedHolderIn reports whether a parameter's struct type keeps all
// its storage in regions it owns. Growing it needs no region from the caller: each tied
// field grows in the holder's own region.
func (a *Analyzer) paramStructIsSelfContainedHolderIn(scoped scopedDecl, typ ast.TypeExpr) bool {
	result := false
	a.withResolutionContext(scoped.Namespace, scoped.Usings, func() {
		saved := a.suppressDiagnostics
		restoreReportProbe := a.beginProofReportProbe()
		defer restoreReportProbe.restore()
		a.suppressDiagnostics = true
		resolved := a.resolveType(typ)
		a.suppressDiagnostics = saved
		result = resolved != nil && a.isSelfContainedHolder(stripRefForBounds(resolved))
	})
	return result
}

// rejectMoveOutOfDroppedField reports a `move` of one field out of a value that drops its fields
// when it dies, where the field's own drop cannot be disarmed: a field with a destructor, or an
// owned region. The holder would drop the field again. A field holding an owned dynamic value is
// emptied by the move, so the holder's drop skips it.
func (a *Analyzer) rejectMoveOutOfDroppedField(moved ast.Expr) bool {
	field, ok := stripParenExpr(moved).(*ast.FieldExpr)
	if !ok || field == nil || field.Object == nil {
		return false
	}
	holderType := peelRefTypes(a.exprType(field.Object))
	base := StructBase(holderType)
	if base == nil || !HasSynthesizedDrop(holderType) && DropHookSymbol(holderType) == "" {
		return false
	}
	declared, found := base.Fields[field.Field]
	if !found || !declared.OwnsRegion && DropHookSymbol(declared.Type) == "" && !HasSynthesizedDrop(declared.Type) {
		return false
	}
	a.errorf(moved.Pos(), "cannot move field %q out of %q, which drops its fields when it dies; move the whole value, or destroy it", field.Field, affineValueDisplayName(field.Object))
	return true
}
