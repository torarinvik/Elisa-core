package semantic

import (
	"elisacore/src/ast"
	"elisacore/src/regionframesyntax"
	"strings"
)

// A container of an inferred region grows in one arena for its whole life. The back end finds
// that arena through the variable that a growth names: the container, or a local reference
// declared from it (`other = &items`), which takes the arena along (llvm_container_stacks.go).
// Any other reference, one that a value holds, a call returns or a condition picks, grows the
// container in the shared arena of the region. The container then moves between the two arenas,
// so its own one must not be a backing that only grows in place.

// containerReferences describes how the body of a region reaches the region's containers.
type containerReferences struct {
	// standsFor maps a name to the containers it stands for: the container's own name and the
	// local references declared from it. Sibling blocks may give one name to several containers.
	standsFor map[string]map[string]bool
	// held marks the containers that some other reference may grow.
	held map[string]bool
}

func (a *Analyzer) containerReferencesIn(body []ast.Stmt, containers map[string]bool) containerReferences {
	references := containerReferences{standsFor: make(map[string]map[string]bool, len(containers)), held: map[string]bool{}}
	for name := range containers {
		references.standsFor[name] = map[string]bool{name: true}
	}
	isReference := map[string]bool{}
	// The mentions that leave no reference behind: what grows through them grows in place.
	passing := map[ast.Expr]bool{}
	pass := func(place ast.Expr) {
		if mention := containerMention(place); mention != nil {
			passing[mention] = true
		}
	}
	walkPruned(body, func(node any) bool {
		switch n := node.(type) {
		case *ast.VarDeclStmt:
			source, addressed := regionframesyntax.DeclaredReference(n)
			if source != nil && (addressed || isReference[source.Name]) && references.standsFor[source.Name] != nil {
				references.declare(n.Name, source.Name)
				isReference[n.Name] = true
				passing[source] = true
			}
		case *ast.ExprStmt:
			pass(n.Expr)
		case *ast.AssignStmt:
			// A mutation manifest discards the returned reference just
			// like the same call written as an expression statement.
			if n.ArgManifest {
				pass(n.Value)
			}
		case *ast.FieldExpr:
			pass(n.Object)
		case *ast.IndexExpr:
			pass(n.Object)
		case *ast.SliceExpr:
			pass(n.Object)
		case *ast.IterForStmt:
			pass(n.Source)
		case *ast.AddrOfExpr:
			if name, ok := containerMention(n).(*ast.Ident); ok && !passing[name] {
				references.hold(name.Name)
			}
		case *ast.Ident:
			if isReference[n.Name] && !passing[n] {
				references.hold(n.Name)
			}
		case *ast.CallExpr:
			if a.callKeepsContainerReference(n, passing[n]) {
				references.holdAllNamedIn(n)
			}
			for _, argument := range n.Args {
				pass(argument)
			}
		case ast.Expr:
			if a.mayHoldContainerReference(n) {
				references.holdAllNamedIn(n)
			}
		}
		return true
	})
	return references
}

// containerMention returns the variable or the call that PLACE passes on: what is left of it
// without parentheses, casts and `&`. It is nil for any other expression.
func containerMention(place ast.Expr) ast.Expr {
	for {
		switch n := regionframesyntax.UnwrapRegionValue(place).(type) {
		case *ast.AddrOfExpr:
			place = n.Operand
		case *ast.CastExpr:
			place = n.Operand
		case *ast.Ident:
			return n
		case *ast.CallExpr:
			return n
		default:
			return nil
		}
	}
}

// callKeepsContainerReference reports whether a reference to a container that CALL names may
// outlive the call: in its result or in what another argument refers to. A builtin method such
// as push returns the container itself, which is one more mention of it; PASSING says that this
// one leaves no reference behind.
func (a *Analyzer) callKeepsContainerReference(call *ast.CallExpr, passing bool) bool {
	arguments := call.Args
	if receiver, ok := call.Func.(*ast.FieldExpr); ok && receiver != nil {
		arguments = append([]ast.Expr{receiver.Object}, arguments...)
	}
	if returnsReceiver, builtin := BuiltinContainerMethod(a.exprType(call.Func)); builtin {
		if returnsReceiver && !passing {
			return true
		}
	} else if typeMayHoldContainerReference(a.exprType(call), map[Type]bool{}) {
		return true
	}
	for _, argument := range arguments {
		referent := a.exprType(argument)
		for {
			reference, ok := referent.(*RefType)
			if !ok || reference == nil {
				break
			}
			referent = reference.Elem
		}
		if typeMayHoldContainerReference(referent, map[Type]bool{}) {
			return true
		}
	}
	return false
}

// BuiltinContainerMethod reports whether CALLEE is a method of a builtin container, and whether
// a call of it returns a reference to the container itself, as `items.push(1).push(2)` uses.
func BuiltinContainerMethod(callee Type) (returnsReceiver, builtin bool) {
	method, ok := callee.(*FuncType)
	if !ok || method == nil || len(method.Params) == 0 {
		return false, false
	}
	container, _, _ := strings.Cut(method.Name, ".")
	switch container {
	case "darray", "store":
		return SameType(method.Params[0], method.Return), true
	case "dict", "set":
		return false, true
	}
	return false, false
}

// declare records that LOCAL is declared as a reference to what SOURCE stands for.
func (references containerReferences) declare(local, source string) {
	containers := references.standsFor[local]
	if containers == nil {
		containers = map[string]bool{}
		references.standsFor[local] = containers
	}
	for container := range references.standsFor[source] {
		containers[container] = true
	}
}

func (references containerReferences) hold(name string) {
	for container := range references.standsFor[name] {
		references.held[container] = true
	}
}

func (references containerReferences) holdAllNamedIn(value ast.Expr) {
	walkPruned(value, func(node any) bool {
		if name, ok := node.(*ast.Ident); ok && name != nil {
			references.hold(name.Name)
		}
		return true
	})
}

// forwardedContainers returns the containers that ARGUMENT passes to a call.
func (references containerReferences) forwardedContainers(argument ast.Expr) map[string]bool {
	if name := regionframesyntax.ForwardedIdent(argument); name != nil {
		return references.standsFor[name.Name]
	}
	return nil
}

// namesOf returns every name that stands for CONTAINER.
func (references containerReferences) namesOf(container string) map[string]bool {
	names := map[string]bool{}
	for name, containers := range references.standsFor {
		if containers[container] {
			names[name] = true
		}
	}
	return names
}

// mayHoldContainerReference reports whether VALUE, which is no call, makes something that can
// hold a reference to a container it names. A path below a variable does not.
func (a *Analyzer) mayHoldContainerReference(value ast.Expr) bool {
	switch value.(type) {
	case *ast.ParenExpr, *ast.CanExpr, *ast.MoveExpr, *ast.CastExpr:
		return false
	}
	return typeMayHoldContainerReference(a.exprType(value), map[Type]bool{})
}

// typeMayHoldContainerReference reports whether a value of type T can hold a writable reference
// to a whole container. Anything not known to be free of one counts.
func typeMayHoldContainerReference(t Type, seen map[Type]bool) bool {
	if t == nil || seen[t] {
		return false
	}
	seen[t] = true
	anyField := func(fields map[string]Field) bool {
		for _, field := range fields {
			if typeMayHoldContainerReference(field.Type, seen) {
				return true
			}
		}
		return false
	}
	switch tt := t.(type) {
	case *InvalidType, *NeverType, *NullType, *BuiltinType, *BitIntType, *BitGroupType, *IDType, *ConstEnumType,
		*ErrorSetType, *CStrType, *SViewType, *OpaqueType:
		return false
	case *TypeParamType, *ConstParamType, *ConstValueType, *StructStateCaseType, *StructStateSetType,
		*RefStorageValueType, *RegionParamType, *RegionValueType, *AddressSpaceType:
		// Arguments of generic types. The body cannot give a value of a type parameter a
		// reference to a container of its own.
		return false
	case *RefType:
		switch StripAggregateStateType(tt.Elem).(type) {
		case *DArrayType, *DictType, *SetType:
			if tt.Mutable {
				return true
			}
		}
		return typeMayHoldContainerReference(tt.Elem, seen)
	case *ArrayType:
		return typeMayHoldContainerReference(tt.Elem, seen)
	case *DArrayType:
		return typeMayHoldContainerReference(tt.Elem, seen)
	case *ViewType:
		return typeMayHoldContainerReference(tt.Elem, seen)
	case *SetType:
		return typeMayHoldContainerReference(tt.Elem, seen)
	case *DictType:
		return typeMayHoldContainerReference(tt.Key, seen) || typeMayHoldContainerReference(tt.Value, seen)
	case *DictEntryType:
		return typeMayHoldContainerReference(tt.Dict, seen)
	case *OptionalType:
		return typeMayHoldContainerReference(tt.Value, seen)
	case *ErrorUnionType:
		return typeMayHoldContainerReference(tt.Value, seen)
	case *AggregateStateType:
		return typeMayHoldContainerReference(tt.Base, seen)
	case *TupleType:
		for _, field := range tt.Fields {
			if typeMayHoldContainerReference(field.Type, seen) {
				return true
			}
		}
		return false
	case *StructType:
		return anyField(tt.Fields)
	case *EnumType:
		if anyField(tt.Common) {
			return true
		}
		for _, variant := range tt.Variants {
			for _, payload := range variant.Payload {
				if typeMayHoldContainerReference(payload, seen) {
					return true
				}
			}
		}
		return false
	case *GenericInstanceType:
		for _, argument := range tt.Args {
			if typeMayHoldContainerReference(argument, seen) {
				return true
			}
		}
		return typeMayHoldContainerReference(tt.Base, seen)
	}
	return true
}
