package semantic

import (
	"strings"
	"testing"
)

// Walks over a type's fields end at a generic struct that comes back to itself, directly or
// through a second one. They overflowed the stack, since each substitution of the type
// arguments makes a new type object.
func TestWalksEndAtAGenericStructThatComesBackToItself(t *testing.T) {
	for name, structs := range map[string]string{
		"directly":         "struct Loop[T]:\n    value: T\n    next: darray[Loop[T]]\n",
		"through a second": "struct Loop[T]:\n    value: T\n    next: Other[T]\nstruct Other[T]:\n    back: darray[Loop[T]]\n",
		"by reference":     "struct Loop[T]:\n    value: T\n    next: Loop[T]&?\n",
		"by value":         "struct Loop[T]:\n    value: T\n    next: Loop[T]?\n",
	} {
		t.Run(name, func(t *testing.T) {
			right := structCycleErrorsWithin(t, structs+"\ndef same(loop: Loop[i64]&) -> Loop[i64]&:\n    return loop\n\ndef number(loop: Loop[i64]&) -> i64:\n    return loop.value\n")
			if refused := name == "by value"; strings.Contains(right, "cannot contain") != refused || !refused && right != "" {
				t.Fatalf("a right program:\n%s", right)
			}
			wrong := structCycleErrorsWithin(t, structs+"\ndef number(loop: Loop[i64]) -> i64:\n    return loop\n")
			if !strings.Contains(wrong, "return") || strings.Contains(wrong, "recursion limit") {
				t.Fatalf("a wrong program:\n%s", wrong)
			}
		})
	}
}

func TestGenericInstanceVisits(t *testing.T) {
	base := &StructType{Name: "Loop", TypeParams: []string{"T"}}
	instance := func(argument Type) *GenericInstanceType {
		return &GenericInstanceType{Name: "Loop", Base: base, Args: []Type{argument}}
	}
	number := &BuiltinType{Name: "i64"}
	first := instance(&OptionalType{Value: &OptionalType{Value: number}})
	seen := map[Type]bool{first: true}
	if got := visitGenericInstance(seen, first); got != instanceNew {
		t.Fatalf("the instance itself: %v", got)
	}
	if got := visitGenericInstance(seen, instance(&OptionalType{Value: &OptionalType{Value: number}})); got != instanceKnown {
		t.Fatalf("an equal instance: %v", got)
	}
	if got := visitGenericInstance(seen, instance(number)); got != instanceNew {
		t.Fatalf("another argument: %v", got)
	}
	argument := Type(&BuiltinType{Name: "bool"})
	for range genericInstanceVisitLimit {
		argument = &OptionalType{Value: argument}
		seen[instance(argument)] = true
	}
	if got := visitGenericInstance(seen, instance(number)); got != instanceEndless {
		t.Fatalf("instances that never repeat: %v", got)
	}
}
