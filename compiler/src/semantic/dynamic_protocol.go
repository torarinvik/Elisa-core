package semantic

import (
	"elisacore/src/ast"
	"elisacore/src/lexer"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// DynamicProtocol contains the signatures after substituting public associated
// types. The receiver stays abstract and is passed by reference in every slot.
type DynamicProtocol struct {
	Name       string
	Associated []Type
	Hidden     bool
	Exclusive  bool
	Owned      bool
	Destructor *FuncType
	Methods    map[string]*FuncType
}

// A borrowed existential has two inseparable, non-null pointers. Neither
// field name can be spelled by a source program. Ordinary aggregate lifetime
// checks see the borrow even when the concrete receiver contains only scalars.
func DynamicProtocolOf(t Type) (string, bool) {
	st, ok := t.(*StructType)
	if !ok || st == nil || st.Dynamic == nil {
		return "", false
	}
	return st.Dynamic.Name, true
}

// OwnsDynamicProtocolValue reports packages owned directly, in tuples, or in
// ordinary records without a user destructor.
func OwnsDynamicProtocolValue(typ Type, impls map[string]*StaticImpl) bool {
	analyzer := Analyzer{staticImpls: impls}
	return analyzer.ownsDynamicProtocolValue(typ, nil, 0)
}

func (a *Analyzer) ownsDynamicProtocolValue(typ Type, visiting map[Type]bool, depth int) bool {
	typ = StripAggregateStateType(typ)
	if visiting[typ] || depth > semanticSubstitutionDepthLimit {
		return false
	}
	if tuple, ok := typ.(*TupleType); ok {
		for _, field := range tuple.Fields {
			if a.ownsDynamicProtocolValue(field.Type, visiting, depth+1) {
				return true
			}
		}
		return false
	}
	record, bindings, regions, ok := structLiteralBaseAndBindings(typ)
	if !ok || record == nil {
		return false
	}
	if record.Dynamic != nil {
		return record.Dynamic.Owned
	}
	if record.Decl == nil || record.DropHook != "" || record.PackedLayout || record.Layout == ast.StructLayoutSOA {
		return false
	}
	if visiting == nil {
		visiting = make(map[Type]bool)
	}
	visiting[typ] = true
	defer delete(visiting, typ)
	for _, field := range record.Fields {
		fieldType := field.Type
		if len(bindings)+len(regions) != 0 {
			fieldType = a.substituteType(fieldType, bindings, nil, regions, nil)
		}
		if a.ownsDynamicProtocolValue(fieldType, visiting, depth+1) {
			return true
		}
	}
	return false
}

func (p *StaticInterface) DynamicSlots() []string {
	return slices.Sorted(maps.Keys(p.Methods))
}

func (a *Analyzer) resolveDynamicProtocol(name string, pos lexer.Pos) (*StaticInterface, string) {
	if protocol, qualified, ok := a.lookupVisibleStaticInterface(name); ok && !protocol.Decl.IsEffect {
		return protocol, qualified
	}
	if qualified, owner, ok := a.inaccessiblePrivateName(name); ok {
		a.errorf(pos, "%q is private to module %q", qualified, owner)
	} else {
		a.errorf(pos, "dyn requires a protocol, got %q", name)
	}
	return nil, ""
}

func (a *Analyzer) dynamicProtocolType(name string, owned bool, pos lexer.Pos, args []ast.TypeExpr, impl *StaticImpl) Type {
	p, qualified := a.resolveDynamicProtocol(name, pos)
	if p == nil {
		return invalidType
	}
	if len(p.Bases)+len(p.Decl.GenericParams) != 0 || len(p.Methods) == 0 {
		a.errorf(pos, "dyn %s requires a nonempty protocol with fully determined method signatures", name)
		return invalidType
	}
	hidden := impl == nil && len(args) == 0 && len(p.AssociatedTypes) != 0
	if !hidden && impl == nil && len(args) != len(p.AssociatedTypes) {
		a.errorf(pos, "dyn %s expects %d associated type arguments, got %d", name, len(p.AssociatedTypes), len(args))
		return invalidType
	}
	bindings := make(map[string]Type, len(p.AssociatedTypes))
	var associatedTypes []Type
	// Declaration order is part of the type. Never derive it from map order.
	for _, member := range p.Decl.Members {
		associated, ok := member.(*ast.AssociatedTypeDecl)
		if !ok {
			continue
		}
		if hidden {
			continue
		}
		var binding Type
		if impl != nil {
			binding = impl.AssociatedTypes[associated.Name]
		} else if len(associatedTypes) < len(args) {
			binding = a.resolveType(args[len(associatedTypes)])
		}
		if !dynamicAssociatedValueType(binding) || isVoidType(binding) {
			a.errorf(pos, "dyn %s requires a fixed value type for %s", name, associated.Name)
			return invalidType
		}
		bindings[associated.Name] = binding
		associatedTypes = append(associatedTypes, binding)
	}
	surface := dynamicProtocolTypeName(qualified, associatedTypes, owned)
	dynamic := &DynamicProtocol{Owned: owned, Name: qualified, Hidden: hidden, Associated: associatedTypes, Methods: make(map[string]*FuncType, len(p.Methods))}
	for _, slot := range p.DynamicSlots() {
		method := *p.Methods[slot]
		method.Signature = bindDynamicSignature(method.Signature, bindings)
		if !dynamicMethodSupported(&method, hidden) {
			a.errorf(pos, "%s.%s needs a borrowed Self& receiver and a fixed value signature without contracts", surface, slot)
			return invalidType
		}
		// A single mutable method makes the entire package exclusive,
		// including when it is forwarded through a shared-looking method.
		dynamic.Exclusive = dynamic.Exclusive || method.Signature.Params[0].(*RefType).Mutable
		signature := method.Signature
		if len(signature.DeclaredPermissionRefs) != 0 {
			a.withResolutionContext(p.Namespace, p.Usings, func() {
				signature = a.dynamicEffectSignature(signature)
			})
		}
		dynamic.Methods[slot] = signature
	}
	decl := &ast.StructDecl{Position: pos, Name: surface}
	st := &StructType{Name: decl.Name, Decl: decl, Fields: map[string]Field{}, Dynamic: dynamic}
	fields := []string{"$receiver", "$methods"}
	if owned {
		fields = append(fields, "$destroy")
		st.Affine, st.Droppable, st.DropHook = true, true, "$dyn.drop"
		decl.Affine, decl.Droppable = true, true
	}
	for _, field := range fields {
		decl.Fields = append(decl.Fields, ast.FieldDecl{Position: pos, Name: field})
		st.declarationFieldOrder = append(st.declarationFieldOrder, field)
		st.Fields[field] = Field{Name: field, Type: &RefType{Elem: a.namedTypes["void"], Mutable: field == "$receiver" && dynamic.Exclusive, State: RefStateNonNull}}
	}
	return st
}

// A view argument of a protocol method is borrowed for the call. Its
// lifetime must hold for every implementation, even in a separate object.
func (a *Analyzer) protocolViewBorrowEscapes(fn *ast.FuncDecl, signature *FuncType, flow returnBorrowFlow) bool {
	if fn == nil || signature == nil || len(signature.Params) == 0 || len(flow.Params) == 0 {
		return false
	}
	receiver, borrowed := signature.Params[0].(*RefType)
	if !borrowed || receiver.Elem == nil {
		return false
	}
	for index := range flow.Params {
		if index <= 0 || index >= len(signature.Params) {
			continue
		}
		if _, view := signature.Params[index].(*ViewType); !view {
			continue
		}
		for _, impl := range a.staticImplsForReceiver(receiver.Elem) {
			for _, method := range impl.Methods {
				if method != nil && (method.Node == fn || method == a.funcDeclSymbols[fn]) {
					return true
				}
			}
		}
	}
	return false
}

func dynamicAssociatedValueType(value Type) bool {
	if _, symbolic := value.(*TypeParamType); symbolic {
		// The fixed-value constraint is checked when the parameter is bound.
		return true
	}
	return dynamicValueType(value, make(map[Type]bool))
}

func dynamicProtocolTypeName(name string, associated []Type, owned bool) string {
	surface := ast.DynamicProtocolName(name)
	if len(associated) > 0 {
		labels := make([]string, len(associated))
		for index, binding := range associated {
			labels[index] = binding.String()
		}
		surface += "[" + strings.Join(labels, ", ") + "]"
	}
	if owned {
		surface = "owned " + surface
	}
	return surface
}

// SubstituteDynamicProtocol substitutes associated bindings and slot signatures
// together, preserving the concrete protocol package identity used by codegen.
func SubstituteDynamicProtocol(n *StructType, resolve func(Type) Type) Type {
	if n.Dynamic == nil || len(n.Dynamic.Associated) == 0 {
		return n
	}
	associated := make([]Type, len(n.Dynamic.Associated))
	changed := false
	for index, binding := range n.Dynamic.Associated {
		resolved := resolve(binding)
		if IsInvalidType(resolved) || isVoidType(resolved) || !dynamicAssociatedValueType(resolved) {
			return invalidType
		}
		associated[index] = resolved
		changed = changed || resolved != binding
	}
	if !changed {
		return n
	}
	result := *n
	dynamic := *n.Dynamic
	dynamic.Associated = associated
	dynamic.Methods = make(map[string]*FuncType, len(n.Dynamic.Methods))
	for name, method := range n.Dynamic.Methods {
		specialized, ok := resolve(method).(*FuncType)
		if !ok {
			return invalidType
		}
		dynamic.Methods[name] = specialized
	}
	result.Name = dynamicProtocolTypeName(dynamic.Name, associated, dynamic.Owned)
	result.Dynamic = &dynamic
	return &result
}

// Bind associated values and the element types of borrowed view parameters.
// Other nested projections still need an established value ABI.
func bindDynamicSignature(original *FuncType, bindings map[string]Type) *FuncType {
	if len(bindings) == 0 || original == nil {
		return original
	}
	resolve := func(t Type) Type {
		if projection, ok := t.(*AssociatedTypeProjection); ok {
			return bindings[projection.Name]
		}
		return t
	}
	f := *original
	f.Params = slices.Clone(original.Params)
	for i, param := range f.Params {
		f.Params[i] = resolve(param)
		if view, ok := param.(*ViewType); ok {
			if _, projected := view.Elem.(*AssociatedTypeProjection); projected {
				resolved := *view
				resolved.Elem = resolve(view.Elem)
				f.Params[i] = &resolved
			}
		}
	}
	if union, ok := original.Return.(*ErrorUnionType); ok {
		copy := *union
		copy.Value = resolve(copy.Value)
		f.Return = &copy
	} else {
		f.Return = resolve(original.Return)
	}
	return &f
}

func dynamicMethodSupported(m *StaticInterfaceMethod, hidden bool) bool {
	f, d := m.Signature, m.Decl
	if d == nil || f == nil || len(f.Params) == 0 || f.Variadic || len(f.GenericParams)+len(f.PermissionParams)+len(f.RegionParams)+len(d.Requires)+len(d.EnsureValues)+len(d.Uses)+len(d.Changes)+len(d.Preserves)+len(d.Ensures)+len(d.Fulfills) != 0 {
		return false
	}
	receiver, ok := f.Params[0].(*RefType)
	if !ok || receiver.Linear || receiver.State != RefStateNonNull || receiver.Storage != RefStorageAny {
		return false
	}
	self, ok := receiver.Elem.(*TypeParamType)
	if !ok || self.Name != staticInterfaceSelfName {
		return false
	}
	if len(f.Params) != len(d.Params) || len(f.ExplicitParamNames) != len(f.Params) {
		return false
	}
	seen := make(map[Type]bool)
	valid := func(t Type) bool {
		if _, projection := t.(*AssociatedTypeProjection); projection {
			return hidden
		}
		if _, symbolic := t.(*TypeParamType); symbolic {
			return true
		}
		if union, fallible := t.(*ErrorUnionType); fallible {
			if _, symbolic := union.Value.(*TypeParamType); symbolic {
				return dynamicErrorPayloads(union, seen)
			}
		}
		return dynamicValueType(t, seen)
	}
	for i, t := range f.Params[1:] {
		param := d.Params[i+1]
		if param.DefaultValue != nil {
			return false
		}
		switch view := t.(type) {
		case *ViewType:
			// A parameter borrows the caller's memory. The result and
			// associated state still use the borrow-free value rules below.
			_, symbolic := view.Elem.(*TypeParamType)
			if view.Region != "" || (!symbolic && !dynamicValueType(view.Elem, seen)) {
				return false
			}
		default:
			if _, named := param.Type.(*ast.NamedType); !named || !valid(t) {
				return false
			}
		}
	}
	result := d.ReturnType
	if union, ok := result.(*ast.ErrorUnionTypeExpr); ok {
		result = union.Value
	}
	_, named := result.(*ast.NamedType)
	if union, ok := f.Return.(*ErrorUnionType); ok && hidden {
		if _, projected := union.Value.(*AssociatedTypeProjection); projected {
			// Only the success type is erased. Check the visible error
			// payloads under the same rules as a concrete result.
			return named && dynamicErrorPayloads(union, seen)
		}
	}
	return (named || isVoidType(f.Return)) && valid(f.Return)
}

// A value crossing an erased call may contain neither a borrow of the hidden
// receiver nor an ownership obligation. Inspect error payloads as well as the
// successful result. Cyclic by-value records are rejected at declaration.
func dynamicValueType(t Type, seen map[Type]bool) bool {
	if seen[t] {
		return true
	}
	seen[t] = true
	switch value := t.(type) {
	case *BuiltinType, *BitIntType, *ConstEnumType:
		return true
	case *ArrayType:
		return value.HasConstSize && value.ConstSize >= 0 && dynamicValueType(value.Elem, seen)
	case *StructType:
		if value.Affine || value.Resource || value.HasTypestate || value.Store || len(value.GenericParams) > 0 {
			return false
		}
		for _, field := range value.Fields {
			if field.IsTail || !dynamicValueType(field.Type, seen) {
				return false
			}
		}
		return true
	case *ErrorUnionType:
		return dynamicValueType(value.Value, seen) && dynamicErrorPayloads(value, seen)
	}
	return false
}

func dynamicErrorPayloads(union *ErrorUnionType, seen map[Type]bool) bool {
	if union.Errors == nil || union.Errors.HasParams() {
		return false
	}
	for _, payload := range union.Errors.Payloads {
		for _, item := range payload {
			if !dynamicValueType(item, seen) {
				return false
			}
		}
	}
	return true
}

// A fresh allocation has no existing alias to the receiver. Moving an
// ordinary reference into a package would not establish unique ownership.
func dynamicRegionReceiver(expr ast.Expr) bool {
	move, ok := expr.(*ast.MoveExpr)
	if !ok {
		return false
	}
	allocation, ok := move.Operand.(*ast.AllocExpr)
	return ok && allocation.Owner != nil && !allocation.AutoRegion
}

func (a *Analyzer) analyzeDynamicPack(call *ast.CallExpr, name string) Type {
	p, protocol := a.resolveDynamicProtocol(name, call.Pos())
	if p == nil {
		return invalidType
	}
	if len(call.Args) != 1 || call.NamedArgCount() != 0 || call.HasArgForward {
		a.errorf(call.Pos(), "dyn %s requires one receiver", name)
		return invalidType
	}
	actualType := a.analyzeExpr(call.Args[0])
	_, owned := call.Args[0].(*ast.MoveExpr)
	ref, ok := actualType.(*RefType)
	var destructor *FuncType
	if owned && dynamicRegionReceiver(call.Args[0]) {
		if !ok || ref.Region == "" || !dynamicValueType(ref.Elem, make(map[Type]bool)) {
			a.errorf(call.Pos(), "dyn %s requires a freshly allocated plain record for a region-backed owned receiver", name)
			return invalidType
		}
	} else if owned {
		if hook, exists := a.dropHookFor(actualType); exists && hook.FnType != nil {
			a.consumeAffineValueExpr(call.Args[0], actualType, "moved into dyn "+name)
			destructor = hook.FnType
		} else if _, record := actualType.(*StructType); !record || !dynamicValueType(actualType, make(map[Type]bool)) {
			a.errorf(call.Pos(), "dyn %s requires a plain record or a concrete drop type for a moved receiver", name)
			return invalidType
		}
		ref, ok = &RefType{Elem: actualType, State: RefStateNonNull, Mutable: true}, true
	}
	if !ok || ref.State != RefStateNonNull || ref.Linear {
		a.errorf(call.Pos(), "dyn %s requires a non-null reference", name)
		return invalidType
	}
	impl, ok := LookupStaticImpl(a.staticImpls, protocol, ref.Elem)
	if !ok || len(impl.TypeParams) != 0 {
		a.errorf(call.Pos(), "%s has no concrete implementation of %s", ref.Elem, name)
		return invalidType
	}
	// A static implementation can narrow its error set. A table slot must
	// preserve the exact result representation until an adapter is available.
	t := a.dynamicProtocolType(name, owned, call.Pos(), nil, impl)
	st, ok := t.(*StructType)
	if !ok {
		return invalidType
	}
	st.Dynamic.Destructor = destructor
	if st.Dynamic.Exclusive && !ref.Mutable {
		a.errorf(call.Pos(), "dyn %s requires a mutable receiver", protocol)
		return invalidType
	}
	for _, slot := range p.DynamicSlots() {
		sym := impl.Methods[slot]
		if sym == nil {
			a.errorf(call.Pos(), "missing implementation of %s.%s", protocol, slot)
			return invalidType
		}
		actual, ok := sym.Type.(*FuncType)
		if !ok || !SameType(actual.Return, st.Dynamic.Methods[slot].Return) {
			a.errorf(call.Pos(), "dyn %s.%s requires the exact protocol result type", protocol, slot)
			return invalidType
		}
	}
	a.recordBuiltinHelperFuncType(call, callIdentName(call), t)
	return t
}

func (a *Analyzer) analyzeDynamicMethod(call *ast.CallExpr, field *ast.FieldExpr, protocol string, expected Type) Type {
	dynamic := a.exprType(field.Object).(*StructType).Dynamic
	method := dynamic.Methods[field.Field]
	if method == nil {
		a.errorf(field.Pos(), "dyn %s has no method %q", protocol, field.Field)
		return invalidType
	}
	if dynamic.Hidden {
		// Open the package at its stable binding. Distinct bindings of the
		// same protocol must never share a projection, even in the same call.
		id, named := field.Object.(*ast.Ident)
		if !named {
			a.errorf(field.Pos(), "bind dyn %s to an immutable local or parameter before opening its associated types", protocol)
			return invalidType
		}
		symbol, found := a.lookupIdentifierScope(id)
		if !found || (symbol.Kind != SymbolParam && symbol.Kind != SymbolLocal) || symbol.Mutable || symbol.Node == nil {
			a.errorf(field.Pos(), "hidden associated types require an immutable dyn %s binding", protocol)
			return invalidType
		}
		pos := symbol.Node.Pos()
		owner := &StructType{Dynamic: dynamic, Name: fmt.Sprintf("$%s:%d:%d:%s", pos.File, pos.Offset, symbol.ParamIndex, id.Name)}
		bindings := map[string]Type{}
		for name := range a.staticInterfaces[protocol].AssociatedTypes {
			bindings[name] = &AssociatedTypeProjection{Receiver: owner, InterfaceName: protocol, Name: name}
		}
		method = bindDynamicSignature(method, bindings)
	}
	// Keep the declared permission row. The receiver is evaluated separately
	// from explicit arguments and never exposed as an unbound function.
	f := *method
	f.Name = ast.DynamicProtocolName(protocol) + "." + field.Field
	f.Params = f.Params[1:]
	f.ExplicitParamCount = funcTypeExplicitParamCount(method) - 1
	f.ExplicitParamNames = slices.Clone(f.ExplicitParamNames[1:])
	f.ExplicitParamDefaultExprs = nil
	f.ExplicitParamHasDefault = nil
	a.exprTypes[field] = &f
	args, ok := a.resolveFunctionCallArgs(call, &f)
	if !ok {
		return invalidType
	}
	return a.analyzeResolvedCallExprWithExpected(call, &f, args, expected)
}

// HidesDynamicBindings is a one-way conversion. Opening an abstract package
// never recovers a caller-selected concrete type.
func HidesDynamicBindings(dst, src Type) bool {
	d, ok := dst.(*StructType)
	if !ok || d == nil || d.Dynamic == nil || !d.Dynamic.Hidden {
		return false
	}
	s, ok := src.(*StructType)
	return ok && s != nil && s.Dynamic != nil && !s.Dynamic.Hidden && d.Dynamic.Owned == s.Dynamic.Owned && d.Dynamic.Name == s.Dynamic.Name
}
