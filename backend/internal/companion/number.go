package companion

import (
	"math"
	"strconv"
	"strings"
)

// maxExponentDigits bounds how much of a JSON exponent is read. Larger exponents
// are classified without materializing the number.
const maxExponentDigits = 7

// parseJSONInteger decides exactly (no floating-point rounding) whether a JSON
// number literal denotes an integer, as JSON Schema "integer" requires: 1.0 and
// 1e2 are integers, 1.5 and 1.000…0001 are not. The value is clamped to the int64
// range, with overflow reporting whether clamping happened.
func parseJSONInteger(literal string) (value int64, overflow bool, ok bool) {
	negative := strings.HasPrefix(literal, "-")
	text := strings.TrimPrefix(literal, "-")

	mantissa, exponentText := text, ""
	if index := strings.IndexAny(text, "eE"); index >= 0 {
		mantissa, exponentText = text[:index], text[index+1:]
	}
	integerPart, fractionPart := mantissa, ""
	if index := strings.IndexByte(mantissa, '.'); index >= 0 {
		integerPart, fractionPart = mantissa[:index], mantissa[index+1:]
	}
	digits := integerPart + fractionPart
	if digits == "" || strings.Trim(digits, "0123456789") != "" {
		return 0, false, false
	}

	firstNonZero := strings.IndexFunc(digits, func(character rune) bool { return character != '0' })
	if firstNonZero < 0 {
		return 0, false, true
	}

	exponentNegative := strings.HasPrefix(exponentText, "-")
	exponentDigits := strings.TrimLeft(strings.TrimLeft(exponentText, "+-"), "0")
	if len(exponentDigits) > maxExponentDigits {
		if exponentNegative {
			// A non-zero mantissa scaled by at least 10^-10000000 is not an integer.
			return 0, false, false
		}
		return clampOverflow(negative), true, true
	}
	exponent := 0
	if exponentDigits != "" {
		parsed, err := strconv.Atoi(exponentDigits)
		if err != nil {
			return 0, false, false
		}
		exponent = parsed
	}
	if exponentNegative {
		exponent = -exponent
	}

	// The decimal point sits after `point` digits of `digits`.
	point := len(integerPart) + exponent
	if point < len(digits) {
		tailStart := point
		if tailStart < 0 {
			tailStart = 0
		}
		if strings.Trim(digits[tailStart:], "0") != "" {
			return 0, false, false
		}
	}
	if firstNonZero >= point {
		// Only zeros before the point and (checked above) after it.
		return 0, false, true
	}

	integerDigitCount := point - firstNonZero
	if integerDigitCount > 19 {
		return clampOverflow(negative), true, true
	}
	var builder strings.Builder
	end := point
	if end > len(digits) {
		end = len(digits)
	}
	builder.WriteString(digits[firstNonZero:end])
	for builder.Len() < integerDigitCount {
		builder.WriteByte('0')
	}

	magnitude, err := strconv.ParseUint(builder.String(), 10, 64)
	if err != nil {
		return clampOverflow(negative), true, true
	}
	if negative {
		if magnitude > uint64(math.MaxInt64)+1 {
			return math.MinInt64, true, true
		}
		return -int64(magnitude-1) - 1, false, true
	}
	if magnitude > math.MaxInt64 {
		return math.MaxInt64, true, true
	}
	return int64(magnitude), false, true
}

func clampOverflow(negative bool) int64 {
	if negative {
		return math.MinInt64
	}
	return math.MaxInt64
}
