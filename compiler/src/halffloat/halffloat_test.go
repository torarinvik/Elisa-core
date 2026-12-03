package halffloat

import (
	"math"
	"testing"
)

func TestRoundKeepsBinary16Values(t *testing.T) {
	for _, value := range []float64{1, -0.5, 0.0999755859375, 65504, math.Ldexp(1, -14), math.Ldexp(1, -24), 2048, 1.5} {
		if got := Round(value); got != value {
			t.Errorf("Round(%v) = %v, want the value unchanged", value, got)
		}
	}
}

func TestRoundsToNearestEven(t *testing.T) {
	cases := []struct{ value, want float64 }{
		{0.1, 0.0999755859375},
		{1.1, 1.099609375},
		// Halfway between 2048 and 2050 the even significand, 2048, wins; 2051 is halfway to 2052.
		{2049, 2048},
		{2051, 2052},
		// 65519 is below the midpoint to 65536 and rounds down; the midpoint 65520 rounds to even, past the largest value.
		{65519, 65504},
		{65520, math.Inf(1)},
		{70000, math.Inf(1)},
		{-70000, math.Inf(-1)},
		// Subnormal values are spaced 2^-24 apart; half of that spacing rounds to the even zero.
		{1e-7, math.Ldexp(2, -24)},
		{math.Ldexp(1, -25), 0},
		{math.Ldexp(3, -26), math.Ldexp(1, -24)},
		{1e-8, 0},
	}
	for _, c := range cases {
		if got := Round(c.value); got != c.want {
			t.Errorf("Round(%v) = %v, want %v", c.value, got, c.want)
		}
	}
}

func TestRoundKeepsSignsAndSpecialValues(t *testing.T) {
	if got := Round(-1e-8); got != 0 || !math.Signbit(got) {
		t.Errorf("Round(-1e-8) = %v, want negative zero", got)
	}
	if got := Round(math.NaN()); !math.IsNaN(got) {
		t.Errorf("Round(NaN) = %v, want NaN", got)
	}
	if got := Round(math.Inf(-1)); !math.IsInf(got, -1) {
		t.Errorf("Round(-Inf) = %v, want -Inf", got)
	}
}
