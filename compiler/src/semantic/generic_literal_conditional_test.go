//go:build cgo

package semantic

import (
	"testing"

	"elisacore/src/ast"
)

// A conditional choosing between integer literals, given for a type parameter a generic call
// infers, takes the type a bare literal takes there, not the unbound parameter itself.
func TestConditionalLiteralArgumentBindsATypeParameterAsALiteralDoes(t *testing.T) {
	result := analyzeTreeTestSource(t, "generic_literal_conditional.elisa", `def width_of[Result](value: Result) -> usize:
    size_of(Result)

def run(flag: bool) -> usize:
    width_of(1 if flag else 0) + width_of(7)
`)
	var conditionalType, literalType Type
	for expr, exprType := range result.ExprTypes {
		switch node := expr.(type) {
		case *ast.TernaryExpr:
			conditionalType = exprType
		case *ast.IntLit:
			if node.Value == "7" {
				literalType = exprType
			}
		}
	}
	if conditionalType == nil || literalType == nil {
		t.Fatalf("the argument types were not recorded: conditional %v, literal %v", conditionalType, literalType)
	}
	if _, isTypeParam := conditionalType.(*TypeParamType); isTypeParam {
		t.Fatalf("the conditional was typed as the unbound type parameter %s", conditionalType)
	}
	if conditionalType.String() != literalType.String() {
		t.Fatalf("expected the conditional to take %s, as a bare literal does; got %s", literalType, conditionalType)
	}
}
