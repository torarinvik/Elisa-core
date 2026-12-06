package semantic

import (
	"elisacore/src/ast"
	"elisacore/src/lexer"
	"strconv"
)

// dischargeZeroedFieldRefinements proves that the all-zero value of `expected` satisfies every
// struct-field where-refinement it contains, as a construction from literal zeros would have
// to. `zeroed` (and a zero-filled `[]`) builds such a value without naming its fields, so the
// field predicates are checked here with every field of the owning struct replaced by its zero:
// `value: i64 where value >= 0` accepts zero, `value: i64 where value > 0` does not. Nested
// structs, tuples and fixed arrays are walked, since their zero value zeroes every leaf.
func (a *Analyzer) dischargeZeroedFieldRefinements(expected Type, pos lexer.Pos) {
	a.dischargeZeroedFieldRefinementsAt(expected, pos, map[Type]bool{}, 0)
}

func (a *Analyzer) dischargeZeroedFieldRefinementsAt(t Type, pos lexer.Pos, visited map[Type]bool, depth int) {
	t = StripAggregateStateType(t)
	if t == nil || visited[t] || depth > semanticSubstitutionDepthLimit {
		return
	}
	visited[t] = true
	switch tt := t.(type) {
	case *ArrayType:
		if tt != nil {
			a.dischargeZeroedFieldRefinementsAt(tt.Elem, pos, visited, depth+1)
		}
		return
	case *TupleType:
		if tt != nil {
			for _, field := range tt.Fields {
				a.dischargeZeroedFieldRefinementsAt(field.Type, pos, visited, depth+1)
			}
		}
		return
	}
	structType, _, _, ok := structLiteralBaseAndBindings(t)
	if !ok || structType == nil || structType.Decl == nil {
		return
	}
	resolved, _ := a.resolvedStructFields(t)
	declFields := structType.Decl.Fields
	zeros := make([]ast.Expr, len(declFields))
	for i := range declFields {
		zeros[i] = zeroLiteralForField(resolvedFieldType(resolved, declFields[i].Name), pos)
	}
	for i, field := range declFields {
		if zeros[i] == nil {
			if _, refined := fieldWhereRefinement(field); refined {
				// No literal spells this field's zero: the predicate cannot be proven.
				a.recordProof(pos, zeroedFieldRefinementSubject(field.Name, structType.Name), "where", ProofRuntime)
				a.proofLint(pos, "%s could not be proven statically", zeroedFieldRefinementSubject(field.Name, structType.Name))
			}
		} else {
			a.dischargeStructFieldWhereRefinement(field, i, declFields, zeros, structType.Name)
		}
		a.dischargeZeroedFieldRefinementsAt(resolvedFieldType(resolved, field.Name), pos, visited, depth+1)
	}
}

func fieldWhereRefinement(field ast.FieldDecl) (*ast.WhereRefinementTypeExpr, bool) {
	fieldType := field.Type
	if mutableType, ok := fieldType.(*ast.MutableType); ok && mutableType != nil {
		fieldType = mutableType.Elem
	}
	whereType, ok := whereRefinementTypeExpr(fieldType)
	return whereType, ok && whereType != nil && whereType.Predicate != nil
}

func zeroedFieldRefinementSubject(fieldName, structName string) string {
	return "where refinement on field " + strconv.Quote(fieldName) + " of " + structName
}

func resolvedFieldType(fields []moveBindResolvedField, name string) Type {
	for _, field := range fields {
		if field.Name == name {
			return field.Type
		}
	}
	return nil
}

// zeroLiteralForField spells the zero value of an integer, float or bool field as a literal the
// prover understands, or returns nil for any other field type.
func zeroLiteralForField(fieldType Type, pos lexer.Pos) ast.Expr {
	switch {
	case fieldType == nil:
		return nil
	case IsBoolType(fieldType):
		return &ast.BoolLit{Position: pos, Value: false}
	case IsFloatType(fieldType):
		return &ast.FloatLit{Position: pos, Value: "0.0"}
	case IsIntegralType(fieldType):
		return &ast.IntLit{Position: pos, Value: "0"}
	}
	return nil
}
