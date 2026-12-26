package semantic

import (
	"strings"
	"testing"
)

// An edit of the constant, or of the body, chooses the branch of a value again. The branch for 2
// holds a value of the wrong type, so a choice that was kept shows in the messages.
func TestRetainedEditsChooseTheBranchOfAStaticValueAgain(t *testing.T) {
	const source = `const WIDE: i64 = 1

def chosen(count: i64) -> i64:
    found: i64 =
        static if WIDE == 2:
            "text"
        static else:
            count + 5
    found

def other(count: i64) -> i64:
    chosen(count)
`
	wrong := strings.Replace(source, "WIDE: i64 = 1", "WIDE: i64 = 2", 1)
	if diags := AnalyzeWithOptions(retainedParse(t, wrong), AnalyzeOptions{}).Diagnostics; len(diags) == 0 {
		t.Fatal("the branch for 2 is accepted")
	}
	retainedUpdatesAgreeWithFreshAnalyses(t, source,
		strings.Replace(source, "count + 5", "count + 6", 1),
		wrong,
		source,
		strings.Replace(source, "WIDE == 2", "WIDE == 1", 1),
		source)
}
