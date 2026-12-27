package semantic

import "testing"

// Of two functions that are equally concrete, the one that takes the first argument as it is given
// is meant: an address goes to the parameter that takes one, writable or not, a value to the other.
func TestEquallyConcreteFunctionsAreChosenByHowTheReceiverIsPassed(t *testing.T) {
	number := &BuiltinType{Name: "i64"}
	readable := &RefType{Elem: number}
	writable := &RefType{Elem: number, Mutable: true}
	a := &Analyzer{}
	for _, order := range []struct {
		actual Type
		better Type
		worse  Type
	}{
		{writable, writable, readable},
		{writable, readable, number},
		{readable, readable, number},
		{number, number, readable},
	} {
		better, worse := a.receiverMatchRank(order.better, order.actual), a.receiverMatchRank(order.worse, order.actual)
		if better <= worse {
			t.Errorf("%s: %s ranks %d, %s ranks %d", diagnosticTypeString(order.actual), diagnosticTypeString(order.better), better, diagnosticTypeString(order.worse), worse)
		}
	}
}
