// Package halffloat rounds numbers to IEEE 754 binary16, the format of Elisa's `f16`.
//
// A binary16 value has a sign, five exponent bits and ten fraction bits: eleven significant
// bits for a normal value, a largest finite value of 65504, and subnormal values spaced
// 2^-24 apart below 2^-14. Go has no 16-bit float, so constant folding keeps an `f16` value
// as the float64 that holds it exactly, and rounds with Round wherever a value becomes `f16`.
package halffloat

import "math"

const (
	// significantBits counts the bits of a normal binary16 value's significand, the leading one included.
	significantBits = 11
	// smallestSpacingExponent is the exponent of the spacing of subnormal binary16 values, 2^-24.
	smallestSpacingExponent = -24
	// Largest is the largest finite binary16 value.
	Largest = 65504.0
)

// Round returns value rounded to the nearest binary16 value, ties to even, as a float64.
// A value beyond the largest finite binary16 value rounds to the infinity of its sign, a value
// too small for the smallest subnormal rounds to a zero of its sign, and a NaN stays a NaN.
func Round(value float64) float64 {
	if value == 0 || math.IsNaN(value) || math.IsInf(value, 0) {
		return value
	}
	magnitude := math.Abs(value)
	// magnitude = fraction * 2^exponent with fraction in [0.5, 1): the leading bit is 2^(exponent-1),
	// so the last of the eleven significant bits is 2^(exponent-11), but never below 2^-24.
	_, exponent := math.Frexp(magnitude)
	spacingExponent := max(exponent-significantBits, smallestSpacingExponent)
	// Scaling by a power of two is exact, so the rounding below is the only one.
	rounded := math.Ldexp(math.RoundToEven(math.Ldexp(magnitude, -spacingExponent)), spacingExponent)
	if rounded > Largest {
		rounded = math.Inf(1)
	}
	return math.Copysign(rounded, value)
}
