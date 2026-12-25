package semantic

import (
	"fmt"
	"strings"
	"testing"

	"elisacore/src/ast"
)

// Functions that call each other and return a struct that refers to further ones.
const retainedLinkedCycle = `struct Link:
    value: i64&
struct Chain:
    first: Link
    second: Link
def pack(value: i64&, other: i64&) -> Chain:
    return Chain{first: Link{value: value}, second: Link{value: other}}
def forward(chain: Chain, value: i64&, count: i64) -> Chain:
    if count <= 0:
        return pack(value, chain.first.value)
    return Chain{first: backward(chain, value, count - 1).second, second: chain.first}
def backward(chain: Chain, value: i64&, count: i64) -> Chain:
    if count <= 0:
        return chain
    return Chain{first: sideways(chain, value, count - 1).first, second: forward(chain, value, count - 1).first}
def sideways(chain: Chain, value: i64&, count: i64) -> Chain:
    if count <= 0:
        return pack(chain.second.value, value)
    return Chain{first: forward(chain, value, count - 1).second, second: backward(chain, value, count - 1).second}
def caller(chain: Chain, value: i64&) -> Chain:
    return forward(chain, value, 3)
`

// retainedSummaryTexts writes the summary of every function out.
func retainedSummaryTexts(result *Result) map[string]string {
	texts := map[string]string{}
	for _, decl := range retainedWalkDecls(result.File) {
		if fn, ok := decl.(*ast.FuncDecl); ok {
			summary, _ := retainedFunctionSummary(result.analyzer, fn)
			texts[fn.Name] = fmt.Sprintf("%+v", summary)
		}
	}
	return texts
}

// An update that analyzed a member against the finished summaries of the others would go a
// step further than a full analysis, and one more step with every update.
func TestAnUpdateDerivesTheSummariesOfAGroupAsAFullAnalysisDoes(t *testing.T) {
	var long strings.Builder // more members than one part of a group holds
	long.WriteString(retainedLinkedCycle[:strings.Index(retainedLinkedCycle, "def forward")])
	const members = 19
	for member := 0; member < members; member++ {
		fmt.Fprintf(&long, `def step_%d(chain: Chain, value: i64&, count: i64) -> Chain:
    if count <= 0:
        return pack(value, chain.first.value)
    return Chain{first: step_%d(chain, value, count - 1).second, second: step_%d(chain, value, count - 1).first}
`, member, (member+1)%members, (member*7+3)%members)
	}
	long.WriteString("def caller(chain: Chain, value: i64&) -> Chain:\n    return step_4(chain, value, 3)\n")
	for name, source := range map[string]string{"linked": retainedLinkedCycle, "parts": long.String()} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("ELISA_PARALLEL_BODIES", "2")
			_, state := AnalyzeRetained(retainedParse(t, source), retainedParse(t, source), []byte(source), AnalyzeOptions{})
			edits := []string{
				strings.Replace(source, "count - 1", "count - 2", 1),
				strings.Replace(source, "return pack(value, chain.first.value)", "return pack(value, chain.second.value)", 1),
				strings.Replace(source, "value: other", "value: value", 1),
				source,
			}
			for step, current := range edits {
				warm, err := state.Update(retainedParse(t, current), retainedParse(t, current), []byte(current))
				if err != nil {
					t.Fatal(err)
				}
				after := retainedSummaryTexts(warm)
				for function, want := range retainedSummaryTexts(AnalyzeWithOptions(retainedParse(t, current), AnalyzeOptions{})) {
					if after[function] != want {
						t.Errorf("edit %d: the summary of %s is\n%s\nand a full analysis gives\n%s", step, function, after[function], want)
					}
				}
			}
		})
	}
}
