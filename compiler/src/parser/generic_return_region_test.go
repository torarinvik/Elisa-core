package parser

import (
	"strings"
	"testing"

	"elisacore/src/ast"
)

func TestGenericAggregateReturnRegionContract(t *testing.T) {
	file, errs := parseSourceFile(t, "def make[@r](x: Packet[r] @r) -> Packet[r] @r:\n    return x\n")
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	fn := file.Decls[0].(*ast.FuncDecl)
	if fn.ReturnRegion != "r" {
		t.Fatalf("lost return contract: %q", fn.ReturnRegion)
	}
	ret := fn.ReturnType.(*ast.GenericType)
	if ret.Region != "" {
		t.Fatalf("return suffix not promoted: %q", ret.Region)
	}
	param := fn.Params[0].Type.(*ast.GenericType)
	if param.Region != "r" {
		t.Fatalf("parameter suffix lost: %q", param.Region)
	}
}

func TestGenericAggregateDynamicProtocolArgument(t *testing.T) {
	for _, name := range []string{"dyn Reader", "owned dyn Reader", "owned dyn Readers::Reader"} {
		t.Run(name, func(t *testing.T) {
			file, errs := parseSourceFile(t, "def transfer(value: Holding["+name+"]) -> Holding["+name+"]:\n    return move value\n")
			if len(errs) != 0 {
				t.Fatal(errs)
			}
			function := file.Decls[0].(*ast.FuncDecl)
			for _, annotation := range []ast.TypeExpr{function.Params[0].Type, function.ReturnType} {
				generic, ok := annotation.(*ast.GenericType)
				if !ok || generic.Name != "Holding" || len(generic.Args) != 1 {
					t.Fatalf("expected one argument to Holding, got %#v", annotation)
				}
				argument, ok := generic.Args[0].(*ast.NamedType)
				if !ok {
					t.Fatalf("expected a protocol type, got %#v", generic.Args[0])
				}
				if want := strings.ReplaceAll(name, "::", "."); argument.Name != want {
					t.Fatalf("expected protocol %q, got %q", want, argument.Name)
				}
			}
		})
	}
}
