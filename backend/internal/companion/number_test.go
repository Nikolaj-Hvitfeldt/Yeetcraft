package companion

import (
	"math"
	"strings"
	"testing"
)

func TestParseJSONInteger(t *testing.T) {
	cases := []struct {
		literal  string
		value    int64
		overflow bool
		ok       bool
	}{
		{"0", 0, false, true},
		{"-0", 0, false, true},
		{"375", 375, false, true},
		{"-12", -12, false, true},
		{"1.0", 1, false, true},
		{"1.000", 1, false, true},
		{"1e2", 100, false, true},
		{"1E+2", 100, false, true},
		{"12.5e1", 125, false, true},
		{"1500e-3", 1, false, false},
		{"1500e-2", 15, false, true},
		{"0.0e5", 0, false, true},
		{"0.5", 0, false, false},
		{"1.5", 0, false, false},
		{"9001." + strings.Repeat("0", 80) + "1", 0, false, false},
		{"1" + strings.Repeat("0", 400) + "e-400", 1, false, true},
		{"1e-400", 0, false, false},
		{"1e-99999999999", 0, false, false},
		{"9223372036854775807", math.MaxInt64, false, true},
		{"9223372036854775808", math.MaxInt64, true, true},
		{"-9223372036854775808", math.MinInt64, false, true},
		{"-9223372036854775809", math.MinInt64, true, true},
		{"1e19", math.MaxInt64, true, true},
		{"1e30", math.MaxInt64, true, true},
		{"1e99999999999", math.MaxInt64, true, true},
		{"2.5e99999999999", math.MaxInt64, true, true},
	}

	for _, testCase := range cases {
		value, overflow, ok := parseJSONInteger(testCase.literal)
		if ok != testCase.ok || (ok && (value != testCase.value || overflow != testCase.overflow)) {
			t.Errorf("parseJSONInteger(%.40q) = (%d, %t, %t), want (%d, %t, %t)",
				testCase.literal, value, overflow, ok, testCase.value, testCase.overflow, testCase.ok)
		}
	}
}

func TestNonIntegralLiteralFailsSchema(t *testing.T) {
	valid := string(readExample(t, "request/minimal-trash-death.json"))

	for _, field := range []string{`"challengeMapId": 375`, `"ordinal": 0`, `"keystoneLevel": 12`} {
		replacement := field + "." + strings.Repeat("0", 90) + "1"
		_, err := ParseBatch([]byte(strings.Replace(valid, field, replacement, 1)))
		requireEnvelopeCode(t, err, CodeSchemaValidationFailed)
	}
}
