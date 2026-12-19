package semantic

import (
	"strings"
	"testing"
)

// Values copied as numbers keep nothing of the storage they are read from, so they do not let a
// call store a local view through another argument. Each case is paired with one that really
// stores the local view and stays refused.

func storeFlowCopiedValueErrors(t *testing.T, filename, src string) string {
	t.Helper()
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, filename, src, AnalyzeOptions{})
	return strings.Join(result.Errors(), "\n")
}

const storeFlowCopiedHandlerSource = `struct Holder:
    mutable values: view[f32]
    count: mutable usize

effect Visit:
    def apply(row: usize) -> bool

handler static Count(holder: mutable Holder&, source: view[f32]) for Visit:
    def apply(row: usize) -> bool:
        holder.count <- source.len + row
        true

def visit() -> bool can[Visit]:
    Visit.apply(1)

def count_into(holder: mutable Holder&, source: view[f32]) -> bool:
    holder.values <- holder.values[0:0]
    can Visit with Count(holder, source):
        return visit()

def caller(holder: mutable Holder&) -> bool:
    local: f32[2] = [1.0, 2.0]
    count_into(holder, local[:])

def main() -> i64:
    0
`

// A static handler's clause that writes only a number derived from one capture into another lets the call through.
func TestStoreFlowCopiedHandlerDoesNotStoreTheLocal(t *testing.T) {
	if got := storeFlowCopiedValueErrors(t, "handler_captures.elisa", storeFlowCopiedHandlerSource); got != "" {
		t.Fatalf("expected no refusal: %s", got)
	}
}

// The same call refused once the local view itself is stored.
func TestStoreFlowCopiedHandlerStoringTheLocalIsRefused(t *testing.T) {
	src := strings.Replace(storeFlowCopiedHandlerSource, "        holder.count <- source.len + row", "        holder.values <- source", 1)
	if got := storeFlowCopiedValueErrors(t, "handler_captures_stored.elisa", src); !strings.Contains(got, "call may store a reference to function-local storage") {
		t.Fatalf("expected the stored local view to be refused: %s", got)
	}
}

const storeFlowCopiedErrorUnionSource = `struct Holder:
    mutable values: view[f32]
    count: mutable usize

error Failure:
    Empty

def check(holder: mutable Holder&, values: view[f32]) -> void error[Failure]:
    raise Failure.Empty if values.len == 0
    holder.count <- values.len

def forward(holder: mutable Holder&, values: view[f32]) -> void error[Failure]:
    try check(holder, values)

def caller(holder: mutable Holder&) -> void error[Failure]:
    local: f32[2] = [1.0, 2.0]
    try forward(holder, local[:])

def main() -> i64:
    0
`

// A `void error[E]` result that carries no reference lets the call through.
func TestStoreFlowCopiedErrorUnionDoesNotStoreTheLocal(t *testing.T) {
	if got := storeFlowCopiedValueErrors(t, "void_error_result.elisa", storeFlowCopiedErrorUnionSource); got != "" {
		t.Fatalf("expected no refusal: %s", got)
	}
}

// The same call refused once the local view itself is stored.
func TestStoreFlowCopiedErrorUnionStoringTheLocalIsRefused(t *testing.T) {
	src := strings.Replace(storeFlowCopiedErrorUnionSource, "    holder.count <- values.len", "    holder.values <- values", 1)
	if got := storeFlowCopiedValueErrors(t, "void_error_result_stored.elisa", src); !strings.Contains(got, "call may store a reference to function-local storage") {
		t.Fatalf("expected the stored local view to be refused: %s", got)
	}
}

const storeFlowCopiedLengthSource = `struct Holder:
    mutable values: view[f32]
    count: mutable usize

def count_rows(holder: mutable Holder&, values: view[f32]) -> void:
    holder.values <- holder.values[0:0]
    for row in 0..<values.len / (holder.values.len + 1):
        holder.count <- row

def caller(holder: mutable Holder&) -> void:
    local: f32[2] = [1.0, 2.0]
    count_rows(holder, local[:])

def main() -> i64:
    0
`

// A loop bound that reads the lengths of a local view and of a parameter lets the call through.
func TestStoreFlowCopiedLengthDoesNotStoreTheLocal(t *testing.T) {
	if got := storeFlowCopiedValueErrors(t, "sequence_lengths.elisa", storeFlowCopiedLengthSource); got != "" {
		t.Fatalf("expected no refusal: %s", got)
	}
}

// The same call refused once the local view itself is stored.
func TestStoreFlowCopiedLengthStoringTheLocalIsRefused(t *testing.T) {
	src := strings.Replace(storeFlowCopiedLengthSource, "        holder.count <- row", "        holder.values <- values", 1)
	if got := storeFlowCopiedValueErrors(t, "sequence_lengths_stored.elisa", src); !strings.Contains(got, "call may store a reference to function-local storage") {
		t.Fatalf("expected the stored local view to be refused: %s", got)
	}
}

const storeFlowCopiedScalarFieldSource = `struct Holder:
    mutable values: view[f32]
    count: mutable usize

struct Shape:
    rows: usize
    data: view[f32]

def count_rows(holder: mutable Holder&, shape: Shape) -> void:
    holder.values <- holder.values[0:0]
    for row in 0..<shape.rows + holder.count:
        holder.count <- row

def caller(holder: mutable Holder&) -> void:
    local: f32[2] = [1.0, 2.0]
    count_rows(holder, Shape{rows: 2, data: local[:]})

def main() -> i64:
    0
`

// A loop bound that reads a scalar field of a struct holding a local view lets the call through.
func TestStoreFlowCopiedScalarFieldDoesNotStoreTheLocal(t *testing.T) {
	if got := storeFlowCopiedValueErrors(t, "scalar_fields.elisa", storeFlowCopiedScalarFieldSource); got != "" {
		t.Fatalf("expected no refusal: %s", got)
	}
}

// The same call refused once the local view itself is stored.
func TestStoreFlowCopiedScalarFieldStoringTheLocalIsRefused(t *testing.T) {
	src := strings.Replace(storeFlowCopiedScalarFieldSource, "        holder.count <- row", "        holder.values <- shape.data", 1)
	if got := storeFlowCopiedValueErrors(t, "scalar_fields_stored.elisa", src); !strings.Contains(got, "call may store a reference to function-local storage") {
		t.Fatalf("expected the stored local view to be refused: %s", got)
	}
}
