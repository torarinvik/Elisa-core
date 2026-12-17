package regionframesyntax

import (
	"elisacore/src/ast"
	"testing"
)

func TestFactoryTypeClassificationPreservesRegionRules(t *testing.T) {
	fn := &ast.FuncDecl{Params: []ast.ParamDecl{{Type: &ast.MutableType{Elem: &ast.RefType{Elem: &ast.NamedType{Name: "Arena"}}}}}}
	if !HasArenaParam(fn) {
		t.Fatal("wrapped arena parameter was missed")
	}
	if !ReturnTypeIsOwnedContainer(&ast.BuiltinTypeExpr{Name: "darray"}) {
		t.Fatal("regionless darray should qualify")
	}
	if ReturnTypeIsOwnedContainer(&ast.BuiltinTypeExpr{Name: "darray", Region: "caller"}) {
		t.Fatal("explicit region must not qualify")
	}
	if ReturnTypeIsOwnedContainer(&ast.NamedType{Name: "sview"}) {
		t.Fatal("borrowed view must not qualify")
	}
	if TypeExprIsRegionless(&ast.BuiltinTypeExpr{Name: "darray", Region: "caller"}) || !TypeExprIsRegionless(&ast.NamedType{Name: "dstr"}) {
		t.Fatal("region annotation classification changed")
	}
}

func TestRegionlessFallibleContainer(t *testing.T) {
	text := &ast.NamedType{Name: "dstr"}
	errors := &ast.NamedType{Name: "Limit"}
	result := &ast.ErrorUnionTypeExpr{Value: text, Errors: errors}
	fn := &ast.FuncDecl{ReturnType: result}
	if _, ok := RegionlessReturnContainer(fn, "darray"); ok {
		t.Fatal("a string result cannot thread an array")
	}
	fn.ReturnRegion = "caller"
	if _, ok := RegionlessReturnContainer(fn, "dstr"); ok {
		t.Fatal("an explicit return region cannot be inferred")
	}
	fn.ReturnRegion = ""
	slot, ok := RegionlessReturnContainer(fn, "dstr")
	if !ok || slot != &text.Region {
		t.Fatal("expected the success payload's region slot")
	}
	*slot = "caller"
	if _, ok := RegionlessReturnContainer(fn, "dstr"); ok || errors.Region != "" {
		t.Fatal("inference must preserve the assigned region and leave the error type alone")
	}
	array := &ast.BuiltinTypeExpr{Name: "darray"}
	result.Value = array
	if slot, ok := RegionlessReturnContainer(fn, "darray"); !ok || slot != &array.Region {
		t.Fatal("expected the array payload's region slot")
	}
}
