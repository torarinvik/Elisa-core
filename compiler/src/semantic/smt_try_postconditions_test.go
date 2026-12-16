//go:build cgo

package semantic

import (
	"strings"
	"testing"
)

const tryViewValidation = `
error Mismatch:
    Bad

def validate(a: view[i64], b: view[i64], c: view[i64]) -> void error[Mismatch]:
    ensure a.len == b.len and a.len == c.len
    raise Mismatch.Bad if a.len != b.len or a.len != c.len

def exact(a: view[i64], b: view[i64]) -> usize:
    requires a.len == b.len
    a.len

def check(x: view[i64], y: view[i64], z: view[i64], flag: bool) -> usize error[Mismatch]:
`

func TestSMTTryViewPostconditions(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		valid      bool
	}{
		{"success", "    try validate(z, y, x)\n    exact(x, y)", true},
		{"unrelated", "    try validate(z, y, y)\n    exact(x, y)", false},
		{"recovered", "    try validate(z, y, x) else void\n    exact(x, y)", false},
		{"branch", "    if flag:\n        try validate(z, y, x)\n    exact(x, y)", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := analyzeContractStrict(t, tc.name+".elisa", tryViewValidation+tc.body+"\n")
			errors := result.Errors()
			if tc.valid {
				if len(errors) != 0 {
					t.Fatal(errors)
				}
			} else if len(errors) != 1 || !strings.Contains(errors[0], `precondition of "exact"`) {
				t.Fatalf("expected missing proof: %v", errors)
			}
		})
	}
}
