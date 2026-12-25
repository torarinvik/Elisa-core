package semantic

import (
	"elisacore/src/lexer"
	"strings"
)

// Privacy is semantic metadata only: fields retain their normal layout and ABI.
func (a *Analyzer) checkPrivateStructField(st *StructType, name string, pos lexer.Pos) {
	if st == nil || st.Decl == nil || pos.Line == 0 {
		return
	}
	owner := st.Namespace
	if a.currentNamespace == owner || (owner != "" && strings.HasPrefix(a.currentNamespace, owner+".")) {
		return
	}
	for _, field := range st.Decl.Fields {
		if field.Name == name && field.Private {
			a.errorf(pos, "field %q of %q is private to module %q", name, st.Name, owner)
			return
		}
	}
}

func (a *Analyzer) checkPrivateFieldOfType(actual Type, name string, pos lexer.Pos) {
	actual = StripAggregateStateType(actual)
	if ref, ok := actual.(*RefType); ok {
		actual = ref.Elem
	}
	if generic, ok := actual.(*GenericInstanceType); ok {
		actual = generic.Base
	}
	if st, ok := actual.(*StructType); ok {
		a.checkPrivateStructField(st, name, pos)
	}
}

// Zero initialization writes every stored field, including fields of nested values.
// References and empty dynamic containers do not initialize their pointees/elements.
func (a *Analyzer) checkPrivateZeroedType(t Type, pos lexer.Pos, seen map[Type]bool) {
	t = StripAggregateStateType(t)
	if t == nil || seen[t] {
		return
	}
	seen[t] = true
	switch value := t.(type) {
	case *StructType:
		for _, name := range orderedStructFieldNames(value) { // map: declaration order for a stable report order
			field := value.Fields[name]
			a.checkPrivateStructField(value, name, pos)
			a.checkPrivateZeroedType(field.Type, pos, seen)
		}
	case *GenericInstanceType:
		if visitGenericInstance(seen, value) != instanceNew {
			return // every private field of its struct has been checked
		}
		if base, ok := value.Base.(*StructType); ok {
			bindings := genericBindingsForStructInstance(base, value.Args)
			regions := regionBindingsForStructInstance(base, value.Args)
			for _, name := range orderedStructFieldNames(base) { // map: declaration order for a stable report order
				field := base.Fields[name]
				a.checkPrivateStructField(base, name, pos)
				a.checkPrivateZeroedType(a.substituteType(field.Type, bindings, nil, regions, nil), pos, seen)
			}
		}
	case *ArrayType:
		a.checkPrivateZeroedType(value.Elem, pos, seen)
	case *TupleType:
		for _, field := range value.Fields {
			a.checkPrivateZeroedType(field.Type, pos, seen)
		}
	}
}

// Discarding a linear owner ends the obligation without calling any cleanup.
// Only code allowed to dismantle its private representation can do that.
func (a *Analyzer) checkPrivateLinearDiscard(t Type, pos lexer.Pos) {
	st := plainStructValueType(StripAggregateStateType(t))
	if st == nil || st.Decl == nil || !st.Affine || st.Droppable {
		return
	}
	owner := st.Namespace
	if a.currentNamespace == owner || (owner != "" && strings.HasPrefix(a.currentNamespace, owner+".")) {
		return
	}
	for _, field := range st.Decl.Fields {
		if field.Private {
			a.errorf(pos, "cannot discard a linear value with private fields outside module %q; transfer it to a consuming function", owner)
			return
		}
	}
}
