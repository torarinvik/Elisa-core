//go:build cgo

package backend

import (
	"strings"
	"testing"
)

func TestBorrowedDynamicProtocolDispatch(t *testing.T) {
	src := `
protocol Scorer:
    def score(self: Self&, value: i32) -> i32

struct Offset:
    amount: i32

impl Scorer for Offset:
    def score(self: Self&, value: i32) -> i32:
        self.amount + value

struct Scale:
    factor: i32

impl Scorer for Scale:
    def score(self: Self&, value: i32) -> i32:
        self.factor * value

def evaluate(use_scale: bool) -> i32:
    offset = Offset{amount: 3}
    scale = Scale{factor: 2}
    scorer: dyn Scorer =
        if use_scale:
            dyn Scorer(&scale)
        else:
            dyn Scorer(&offset)
    scorer.score(10)

def evaluate_concrete() -> i32:
    offset = Offset{amount: 3}
    offset.score(10)

def main() -> i32:
    0 if evaluate(true) == 20 and evaluate(false) == 13 and evaluate_concrete() == 13 else 1
`
	result := parseAndAnalyzeBackendTest(t, "dynamic_scorer.elisa", src)
	ir, err := generateLLVMIRWithDefaultPackedLoweringForTest(result)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ptr @__impl__Scorer__Scale__score", "ptr @__impl__Scorer__Offset__score", "call i32 %dyn.method(", "call i32 @__impl__Scorer__Offset__score("} {
		if !strings.Contains(ir, want) {
			t.Errorf("missing %s in IR:\n%s", want, ir)
		}
	}
	for _, unwanted := range []string{"ptrtoint ptr %dyn.method", "call ptr @malloc", "call ptr @calloc"} {
		if strings.Contains(ir, unwanted) {
			t.Errorf("unexpected %s in IR:\n%s", unwanted, ir)
		}
	}
}
