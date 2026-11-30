//go:build cgo

package semantic

import (
	"strings"
	"testing"
)

// An array literal that mixes string literals with string views takes the views' type,
// whichever comes first. A `static u8&` value that is not a literal has no known length,
// so it does not convert.

func requireNoIncompatibleElements(t *testing.T, source string) {
	t.Helper()
	for _, message := range semanticErrorsFor(t, source) {
		if strings.Contains(message, "incompatible") {
			t.Fatalf("string literals must adapt to the sview elements, got: %v", message)
		}
	}
}

func TestArrayLiteralLeadingStringLiteralAdaptsToSview(t *testing.T) {
	requireNoIncompatibleElements(t, `
def lengths(name: sview) -> usize:
    for part in ["ab", name, "cd"] |sum: usize = 0| -> sum:
        sum <- sum + part.len
`)
}

func TestArrayLiteralTrailingStringLiteralAdaptsToSview(t *testing.T) {
	requireNoIncompatibleElements(t, `
def lengths(name: sview) -> usize:
    for part in [name, "cd", name] |sum: usize = 0| -> sum:
        sum <- sum + part.len
`)
}

func TestArrayLiteralStaticByteReferenceStaysIncompatibleWithSview(t *testing.T) {
	requireOneErrorContaining(t, `
def lengths(name: sview, bytes: static u8&) -> usize:
    for part in [bytes, name] |sum: usize = 0| -> sum:
        sum <- sum + part.len
`, "array literal elements are incompatible")
}
