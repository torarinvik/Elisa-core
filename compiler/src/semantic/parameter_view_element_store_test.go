package semantic

import (
	"strings"
	"testing"
)

// The caller owns what a parameter's view shows, so a view of this function's own
// storage must not be stored into one of its elements.
func TestElementStoredThroughParameterViewOutlivesFunction(t *testing.T) {
	const prelude = `
struct Rows:
    labels: mutable view[sview]
`
	for _, tc := range []struct {
		name, body, refusal string
	}{
		{"local_bytes_into_view_parameter", `
def fill(labels: mutable view[sview]) -> void can[Memory.Allocate, Abort.Panic]:
    bytes: mutable darray[u8] = [65.u8()]
    labels[0] <- bytes.as_sview()
`, "escapes its inferred region via store into longer-lived storage"},
		{"local_bytes_into_view_field_of_parameter", `
def fill(rows: Rows) -> void can[Memory.Allocate, Abort.Panic]:
    bytes: mutable darray[u8] = [65.u8()]
    rows.labels[0] <- bytes.as_sview()
`, "escapes its inferred region via store into longer-lived storage"},
		{"local_array_slice_into_view_parameter", `
def fill(rows: mutable view[view[i64]]) -> void can[Abort.Panic]:
    local: i64[2] = [7, 8]
    rows[0] <- local[:]
`, "storing a borrowed view into longer-lived storage"},
		{"caller_views_literals_and_scalars", `
def fill(labels: mutable view[sview], rows: Rows, extra: sview, numbers: mutable view[i64]) -> void can[Memory.Allocate, Abort.Panic]:
    bytes: mutable darray[u8] = [65.u8()]
    local: i64[2] = [7, 8]
    labels[0] <- labels[1]
    labels[1] <- "fixed"
    rows.labels[0] <- extra
    numbers[0] <- local[1] + bytes.count.i64()
`, ""},
		{"local_view_of_local_storage", `
def fill() -> usize can[Memory.Allocate, Abort.Panic]:
    bytes: mutable darray[u8] = [65.u8()]
    mine: mutable darray[sview] = ["a", "b"]
    seen: mutable view[sview] = mine[:]
    seen[0] <- bytes.as_sview()
    seen[0].len
`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			errors := analyzeContractStrict(t, tc.name+".elisa", prelude+tc.body).Errors()
			if tc.refusal == "" {
				if len(errors) != 0 {
					t.Fatalf("expected no errors, got %v", errors)
				}
				return
			}
			if len(errors) != 1 || !strings.Contains(errors[0], tc.refusal) {
				t.Fatalf("expected one refusal containing %q, got %v", tc.refusal, errors)
			}
		})
	}
}
