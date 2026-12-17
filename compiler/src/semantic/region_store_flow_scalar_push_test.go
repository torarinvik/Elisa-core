package semantic

import (
	"elisacore/src/ast"
	"strings"
	"testing"
)

func TestStoreFlowGenericDarrayPushRetainsNumericAddressExpressions(t *testing.T) {
	for _, numeric := range []string{"uintptr", "usize", "isize", "u8", "u16", "u32", "u64", "i8", "i16", "i32", "i64", "f32", "f64"} {
		t.Run(numeric, func(t *testing.T) {
			source := &ast.Ident{Name: "source"}
			cast := &ast.CastExpr{Operand: source, Target: &ast.NamedType{Name: numeric}, Origin: ast.CastExprOriginExplicitCast}
			for _, expr := range []ast.Expr{cast, &ast.BinaryExpr{Left: cast, Right: &ast.IntLit{Value: "0"}}, &ast.CallExpr{Func: &ast.Ident{Name: "encode"}, Args: []ast.Expr{source}}} {
				receiver := &ast.Ident{Name: "target"}
				a := &Analyzer{analyzerFunctionRegionState: analyzerFunctionRegionState{
					storeFlowDarrays: map[string]bool{"target": true},
				},
					exprTypes: map[ast.Expr]Type{
						receiver: &DArrayType{Elem: &TypeParamType{Name: "E"}}, source: &RefType{Elem: &BuiltinType{Name: "u8"}}, expr: &BuiltinType{Name: numeric}, cast: &BuiltinType{Name: numeric},
					}}
				call := &ast.CallExpr{Func: &ast.FieldExpr{Object: receiver, Field: "push"}, Args: []ast.Expr{expr}}
				c := &storeFlowCtx{written: map[string]bool{"target": true}, scalars: map[string]bool{}}
				ret, handled := a.applyCallStoreFlow(call, c, map[*ast.CallExpr][]string{})
				origin := "source"
				found := false
				for _, edge := range c.edges {
					if edge == [2]string{origin, "target"} {
						found = true
					}
				}
				if !handled || !found || len(ret) < 2 {
					t.Fatalf("numeric address expression %T lost conservative provenance: handled=%v edges=%v result=%v", expr, handled, c.edges, ret)
				}
			}
		})
	}
}

// pushedRowProgram pushes a Row built from a scratch row into a longer-lived darray through a
// callee, whose store-flow summary decides whether the scratch row reaches the darray.
func pushedRowProgram(fields string) string {
	return `
struct Row:
    line: u32
    detail: sview = ""

def export_row[@output](source: Row, rows: mutable darray[Row]& @output) -> void:
    can Memory.Allocate, Abort.Panic:
        rows.push(Row{` + fields + `})

def main() -> i32:
    can Memory.Allocate, Abort.Panic:
        region output:
            rows: mutable darray[Row] @output = []
            region scratch:
                text: mutable darray[u8] @scratch = [104, 105]
                table: mutable darray[Row] @scratch = [Row{line: 1, detail: text.as_sview()}]
                for each in table |rows|:
                    export_row(each, rows)
            return 0 if rows.count == 1 and rows[0].line == 1 else 1
`
}

// A struct literal copies a scalar field read from the source: nothing of the source's storage
// reaches the darray.
func TestStoreFlowPushedLiteralCopiesScalarFields(t *testing.T) {
	analyzeTreeTestSource(t, "pushed_scalar_field.elisa", pushedRowProgram("line: source.line"))
}

// A view field read from the source still carries the source's storage into the darray.
func TestStoreFlowPushedLiteralKeepsViewFields(t *testing.T) {
	result := analyzeTreeTestSourceWithSemanticErrors(t, "pushed_view_field.elisa", pushedRowProgram("line: source.line, detail: source.detail"))
	if diagnostics := strings.Join(result.Errors(), "\n"); !strings.Contains(diagnostics, `region "scratch" is freed first`) {
		t.Fatalf("expected the view field pushed past region scratch to be refused, got:\n%s", diagnostics)
	}
}
