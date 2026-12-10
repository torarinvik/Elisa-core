//go:build cgo

package backend

import (
	"strings"
	"testing"
)

// A type alias written with `alias` is transparent, so code using it lowers exactly like code
// using the target type: the struct field and the signature carry plain i32 values.
func TestAliasTypeLowersAsItsTarget(t *testing.T) {
	result := parseAndAnalyzeBackendTest(t, "alias_type.elisa", `
module Units:
    alias Word = i32

struct Cell:
    value: Units::Word

def bump(word: Units::Word) -> Units::Word:
    cell: Cell = Cell{value: word}
    return cell.value + 1

def main() -> i32:
    return bump(41)
`)
	output, err := generateLLVMIRWithDefaultPackedLoweringForTest(result)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output, "define i32 @main") || !strings.Contains(output, "i32 @bump(i32") {
		t.Fatalf("alias did not lower as i32:\n%s", output)
	}
}
