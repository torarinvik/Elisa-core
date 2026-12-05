package semantic

import (
	"reflect"
	"testing"

	"elisacore/src/lexer"
)

// Transforms that differ only in source position must sort the same whichever order they were
// collected in; parallel body workers collect them in different orders.
func TestDedupeAndSortFactTransformsIsIndependentOfInputOrder(t *testing.T) {
	transform := func(line int) FactTransform {
		return FactTransform{
			Kind:      FactTransformRecompute,
			Classes:   []FactClass{FactTypestate},
			Target:    "resolved",
			Source:    "control-flow instruction",
			SourcePos: lexer.Pos{File: "a.elisa", Line: line, Col: 1},
			Reason:    "assign",
		}
	}
	forward := dedupeAndSortFactTransforms([]FactTransform{transform(3), transform(1), transform(2)})
	backward := dedupeAndSortFactTransforms([]FactTransform{transform(2), transform(1), transform(3)})
	if !reflect.DeepEqual(forward, backward) {
		t.Fatalf("order depends on input: %v vs %v", forward, backward)
	}
}
