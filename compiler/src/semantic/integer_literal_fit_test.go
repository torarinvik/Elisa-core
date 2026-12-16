package semantic

import (
	"strings"
	"testing"
)

// An out-of-range integer literal implicitly adapted to a narrower integer type was
// silently truncated (`y: i8 = 1000` became -24). With no explicit cast, that is
// unambiguously a bug — it must be rejected (cf. Rust's overflowing-literal error).
func TestIntegerLiteralOverflowRejected(t *testing.T) {
	for _, c := range []struct{ ty, val, want string }{
		{"i8", "1000", "integer literal 1000 does not fit in i8"},
		{"i8", "-200", "integer literal -200 does not fit in i8"},
		{"u8", "-1", "integer literal -1 does not fit in u8"},
		{"u16", "70000", "integer literal 70000 does not fit in u16"},
	} {
		result := analyzeTreeTestSourceWithSemanticErrors(t, "lit_overflow.elisa", `def f() -> `+c.ty+`:
    y: `+c.ty+` = `+c.val+`
    return y
`)
		if all := strings.Join(result.Errors(), "\n"); !strings.Contains(all, c.want) {
			t.Fatalf("%s = %s: expected %q, got:\n%s", c.ty, c.val, c.want, all)
		}
	}
}

// In-range literals (including signed/unsigned boundaries and a full-width u64 constant
// stored as a negative int64 bit pattern) must NOT be flagged.
func TestInRangeIntegerLiteralsAccepted(t *testing.T) {
	for _, c := range []struct{ ty, val string }{
		{"i8", "-128"}, {"i8", "127"}, {"u8", "255"}, {"u8", "0"},
		{"u16", "65535"}, {"u64", "0xFFFFFFFFFFFFFFFF"}, {"i64", "9223372036854775807"},
	} {
		result := analyzeTreeTestSource(t, "lit_ok.elisa", `def f() -> `+c.ty+`:
    y: `+c.ty+` = `+c.val+`
    return y
`)
		if all := strings.Join(result.Errors(), "\n"); strings.Contains(all, "does not fit") {
			t.Fatalf("%s = %s: must be accepted, got:\n%s", c.ty, c.val, all)
		}
	}
}

// An explicit cast is the truncation mechanism, so it is allowed — but casting a
// compile-time constant that cannot fit the target warns (warn-on-lossy).
func TestConstantTruncatingCastWarns(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "cast_trunc.elisa", `def f() -> u8:
    return 300.u8()
`, AnalyzeOptions{})
	if !strings.Contains(allDiagnostics(result), "truncated by this cast") {
		t.Fatalf("expected truncation warning for 300.u8(); got:\n%s", allDiagnostics(result))
	}
}

// integerOperandProgram is a function whose last statement before the return is body, with a
// parameter of each width the operand tests use.
func integerOperandProgram(body string) string {
	return `def pick(flag: bool, byte: u8, small: i32, word: u32, wide: i64, maybe: u8?) -> i32:
    result: mutable i32 = small
    ` + body + `
    return result
`
}

// A literal takes the type of the value it is computed or compared with, of the other branch's
// destination, or of the other bound of a range, so it must fit there too.
func TestIntegerLiteralCutByItsContextRejected(t *testing.T) {
	for _, c := range []struct{ body, want string }{
		{"result <- small + 5000000000", "integer literal 5000000000 does not fit in i32"},
		{"result <- 5000000000 - small", "integer literal 5000000000 does not fit in i32"},
		{"result += 5000000000", "integer literal 5000000000 does not fit in i32"},
		{"result <- small & 0x1FFFFFFFF", "integer literal 8589934591 does not fit in i32"},
		{"other: u32 = word + -1", "integer literal -1 does not fit in u32"},
		{"other: u8 = 300 >> byte", "integer literal 300 does not fit in u8"},
		{"same: bool = byte == 200 + 100", "integer literal 300 does not fit in u8"},
		{"same: bool = byte == 300", "integer literal 300 does not fit in u8"},
		{"result <- 9223372036854775808", "integer literal 9223372036854775808 does not fit in i32"},
		{"other: u8? = 300", "integer literal 300 does not fit in u8"},
		{"other: u8 = get maybe else 300", "integer literal 300 does not fit in u8"},
		{"other: u8 = match flag:\n        true: 300\n        false: 1", "integer literal 300 does not fit in u8"},
		{"for index in small..<5000000000:\n        pass", "integer literal 5000000000 does not fit in i32"},
	} {
		result := analyzeTreeTestSourceWithSemanticErrors(t, "lit_operand.elisa", integerOperandProgram(c.body))
		if all := strings.Join(result.Errors(), "\n"); strings.Count(all, c.want) != 1 {
			t.Errorf("%s: expected %q once, got:\n%s", c.body, c.want, all)
		}
	}
}

// Edge values, masks that fill the operand's width, shift counts, 64-bit operands and casts that
// are written out lose nothing that the program did not ask to lose.
func TestIntegerLiteralThatFitsItsContextAccepted(t *testing.T) {
	for _, body := range []string{
		"result <- small + -2147483648",
		"result <- small & 0xFFFFFFFF",
		"other: u32 = word ^ -1",
		"other: u32 = word + 0xFFFFFFFF",
		"other: i64 = wide + 5000000000",
		"other: u8 = byte >> 7",
		"result <- small + 5000000000.i32()",
		"same: bool = byte == 200 + 55",
		"other: u8? = 255",
		"for index in small..<2147483647:\n        pass",
	} {
		result := analyzeTreeTestSource(t, "lit_operand_ok.elisa", integerOperandProgram(body))
		if all := strings.Join(result.Errors(), "\n"); strings.Contains(all, "does not fit") {
			t.Errorf("%s: must be accepted, got:\n%s", body, all)
		}
	}
}
