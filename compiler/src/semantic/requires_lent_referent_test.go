//go:build cgo

package semantic

import (
	"strings"
	"testing"
)

const lentReferentCallee = `
def take(source: darray[u8]&, length: usize) -> usize:
    requires length <= source.count
    length
`

// A clause on a reference parameter reads the value the caller lent, whether the caller
// borrows it in writing (`&source`) or passes the value and lets the call borrow it.
func TestRequiresReadsTheLentValueThroughAReferenceParameter(t *testing.T) {
	for name, argument := range map[string]string{"implicit": "source", "explicit": "&source"} {
		src := lentReferentCallee + `
def main() -> i64:
    source: darray[u8] = [1, 2, 3]
    got: usize = take(` + argument + `, source.count)
    return 0 if got == 3
    1
`
		result := analyzeContractStrict(t, "lent_referent_"+name+".elisa", src)
		if errs := result.Errors(); len(errs) != 0 {
			t.Fatalf("%s borrow: `source.count <= source.count` holds; got: %v", name, errs)
		}
	}
}

// Reading through the reference changes only what the clause is about: a length one past
// the lent array still fails the precondition.
func TestRequiresThroughAReferenceParameterStillReportsAViolation(t *testing.T) {
	src := lentReferentCallee + `
def main() -> i64:
    source: darray[u8] = [1, 2, 3]
    got: usize = take(source, source.count + 1)
    return 0 if got == 4
    1
`
	result := analyzeContractStrict(t, "lent_referent_violation.elisa", src)
	if !strings.Contains(strings.Join(result.Errors(), "\n"), "precondition of \"take\"") {
		t.Fatalf("`source.count + 1 <= source.count` never holds and must be reported; got: %v", result.Errors())
	}
}

// Linear and ordinary mutable loans wrap their reference annotation in MutableType.
// A contract on a nested field reads the caller's value before the loan begins.
func TestRequiresReadsMutableLentFields(t *testing.T) {
	for _, mode := range []struct{ name, parameter, call string }{
		{"linear", "lmut Batch", "batch <- check(batch, length)"},
		{"mutable", "mutable Batch&", "check(&batch, length)"},
	} {
		for _, test := range []struct {
			length string
			valid  bool
		}{
			{"batch.data.count", true},
			{"batch.data.count + 1", false},
		} {
			source := `
struct Batch:
    data: darray[u8]

def check(batch: ` + mode.parameter + `, length: usize) -> void:
    requires length == batch.data.count
    pass

def main() -> i64:
    batch: mutable Batch = Batch{data: [1, 2]}
    length: usize = ` + test.length + `
    ` + mode.call + `
    0
`
			result := analyzeContractStrict(t, "mutable_loan_"+mode.name+".elisa", source)
			errs := result.Errors()
			if (test.valid && len(errs) != 0) || (!test.valid && !strings.Contains(strings.Join(errs, "\n"), "precondition of \"check\"")) {
				t.Fatalf("%s, %s: unexpected contract result: %v", mode.name, test.length, errs)
			}
		}
	}
}
