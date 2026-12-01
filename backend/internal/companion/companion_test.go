package companion

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const examplesDir = "../../../contracts/companion/v1/examples"

func readExample(t *testing.T, relativePath string) []byte {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(examplesDir, filepath.FromSlash(relativePath)))
	if err != nil {
		t.Fatalf("read example %s: %v", relativePath, err)
	}
	return body
}

func requireEnvelopeCode(t *testing.T, err error, expectedCode string) {
	t.Helper()
	var envelopeError *EnvelopeError
	if !errors.As(err, &envelopeError) {
		t.Fatalf("expected envelope error %s, got %v", expectedCode, err)
	}
	if envelopeError.Code != expectedCode {
		t.Fatalf("expected envelope code %s, got %s (%s)", expectedCode, envelopeError.Code, envelopeError.Message)
	}
	if len(envelopeError.Message) == 0 || len(envelopeError.Message) > 256 {
		t.Fatalf("envelope message must be 1-256 chars, got %d", len(envelopeError.Message))
	}
}

func TestValidRequestExamplesParseAndPassSemantics(t *testing.T) {
	for _, name := range []string{
		"request/minimal-trash-death.json",
		"request/boss-context-death.json",
		"request/repeated-death-after-resurrection.json",
		"request/mixed-duplicate-needs-review.json",
	} {
		t.Run(name, func(t *testing.T) {
			batch, err := ParseBatch(readExample(t, name))
			if err != nil {
				t.Fatalf("ParseBatch: %v", err)
			}
			if len(batch.BodySHA256) != 64 {
				t.Fatalf("expected body fingerprint, got %q", batch.BodySHA256)
			}
			for index, event := range batch.Events {
				if code := ValidateEventSemantics(event); code != "" {
					t.Fatalf("event %d: expected semantically valid, got %s", index, code)
				}
				if len(EventFingerprint(event)) != 64 {
					t.Fatalf("event %d: expected fingerprint", index)
				}
			}
		})
	}
}

func TestStructurallyInvalidRequestExamples(t *testing.T) {
	cases := map[string]string{
		"category-yeet.json":             CodeSchemaValidationFailed,
		"extra-envelope-field.json":      CodeSchemaValidationFailed,
		"spell-without-spell-id.json":    CodeSchemaValidationFailed,
		"invalid-instant-precision.json": CodeSchemaValidationFailed,
		"empty-events.json":              CodeEmptyEvents,
		"invalid-batch-id.json":          CodeInvalidBatchID,
		"invalid-character-guid.json":    CodeSchemaValidationFailed,
		"invalid-ordinal.json":           CodeSchemaValidationFailed,
		"invalid-encounter.json":         CodeSchemaValidationFailed,
		"too-many-causes.json":           CodeSchemaValidationFailed,
		"extra-cause-field.json":         CodeSchemaValidationFailed,
		"schema-version-mismatch.json":   CodeSchemaVersionMismatch,
	}

	for fileName, expectedCode := range cases {
		t.Run(fileName, func(t *testing.T) {
			_, err := ParseBatch(readExample(t, "request/invalid/"+fileName))
			requireEnvelopeCode(t, err, expectedCode)
		})
	}
}

func TestSemanticallyInvalidRequestExamples(t *testing.T) {
	cases := map[string]string{
		"cause-rank-gap.json":                RejectCauseRankNonContig,
		"cause-rank-duplicate.json":          RejectCauseRankDuplicate,
		"client-run-id-hash-mismatch.json":   RejectInvalidClientRunID,
		"client-event-id-hash-mismatch.json": RejectInvalidClientEventID,
		"death-before-run-start.json":        RejectDeathBeforeRunStart,
	}

	for fileName, expectedCode := range cases {
		t.Run(fileName, func(t *testing.T) {
			batch, err := ParseBatch(readExample(t, "request/invalid/"+fileName))
			if err != nil {
				t.Fatalf("expected schema-valid fixture, got %v", err)
			}
			if got := ValidateEventSemantics(batch.Events[0]); got != expectedCode {
				t.Fatalf("expected %s, got %q", expectedCode, got)
			}
		})
	}
}

func TestInvalidJSONExample(t *testing.T) {
	_, err := ParseBatch(readExample(t, "error/invalid-json.txt"))
	requireEnvelopeCode(t, err, CodeInvalidJSON)
}

func TestEnvelopeEdgeCases(t *testing.T) {
	valid := string(readExample(t, "request/minimal-trash-death.json"))

	cases := []struct {
		name string
		body string
		code string
	}{
		{"empty body", "", CodeInvalidJSON},
		{"whitespace body", "  \n", CodeInvalidJSON},
		{"invalid utf8", "{\"a\":\"\xff\"}", CodeInvalidJSON},
		{"trailing document", valid + "{}", CodeTrailingJSON},
		{"trailing garbage", valid + " x", CodeTrailingJSON},
		{"top-level array", "[]", CodeSchemaValidationFailed},
		{"duplicate key", strings.Replace(valid, `"schemaVersion": 1,`, `"schemaVersion": 1, "schemaVersion": 1,`, 1), CodeSchemaValidationFailed},
		{"string schema version", strings.Replace(valid, `"schemaVersion": 1`, `"schemaVersion": "1"`, 1), CodeSchemaValidationFailed},
		{"missing batch id", strings.Replace(valid, `"batchId"`, `"batchIdentifier"`, 1), CodeSchemaValidationFailed},
		{"missing events", `{"schemaVersion":1,"batchId":"a1000001-0001-4000-8000-000000000001"}`, CodeSchemaValidationFailed},
		{"depth exceeded", `{"schemaVersion":1,"x":` + strings.Repeat("[", 16) + strings.Repeat("]", 16) + `}`, CodeJSONDepthExceeded},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := ParseBatch([]byte(testCase.body))
			requireEnvelopeCode(t, err, testCase.code)
		})
	}
}

func TestDepthSixteenIsAllowed(t *testing.T) {
	// Depth 16 exactly: root object + 15 nested arrays fails only on schema, not depth.
	body := `{"schemaVersion":1,"x":` + strings.Repeat("[", 15) + strings.Repeat("]", 15) + `}`
	_, err := ParseBatch([]byte(body))
	var envelopeError *EnvelopeError
	if !errors.As(err, &envelopeError) || envelopeError.Code == CodeJSONDepthExceeded {
		t.Fatalf("expected non-depth error at depth 16, got %v", err)
	}
}

func TestBatchSizeLimits(t *testing.T) {
	event := extractFirstEvent(t, readExample(t, "request/minimal-trash-death.json"))

	build := func(count int) []byte {
		events := make([]string, count)
		for index := range events {
			events[index] = event
		}
		return []byte(fmt.Sprintf(`{"schemaVersion":1,"batchId":"a1000001-0001-4000-8000-000000000001","events":[%s]}`, strings.Join(events, ",")))
	}

	if _, err := ParseBatch(build(MaxEvents)); err != nil {
		t.Fatalf("expected 500 events to be accepted, got %v", err)
	}
	_, err := ParseBatch(build(MaxEvents + 1))
	requireEnvelopeCode(t, err, CodeBatchSizeExceeded)
}

func TestIntegerSemanticsAndBounds(t *testing.T) {
	valid := string(readExample(t, "request/minimal-trash-death.json"))

	withFloatOrdinal := strings.Replace(valid, `"ordinal": 0`, `"ordinal": 0.0`, 1)
	if _, err := ParseBatch([]byte(withFloatOrdinal)); err != nil {
		t.Fatalf("expected 0.0 to satisfy integer, got %v", err)
	}

	fractional := strings.Replace(valid, `"ordinal": 0`, `"ordinal": 0.5`, 1)
	_, err := ParseBatch([]byte(fractional))
	requireEnvelopeCode(t, err, CodeSchemaValidationFailed)

	tooBigMap := strings.Replace(valid, `"challengeMapId": 375`, `"challengeMapId": 1000000`, 1)
	_, err = ParseBatch([]byte(tooBigMap))
	requireEnvelopeCode(t, err, CodeSchemaValidationFailed)

	longEnv := strings.Replace(valid, `"Falling"`, `"`+strings.Repeat("é", 33)+`"`, 1)
	_, err = ParseBatch([]byte(longEnv))
	requireEnvelopeCode(t, err, CodeSchemaValidationFailed)
}

func TestSemanticInvalidCalendarInstant(t *testing.T) {
	batch, err := ParseBatch(readExample(t, "request/minimal-trash-death.json"))
	if err != nil {
		t.Fatalf("ParseBatch: %v", err)
	}
	event := batch.Events[0]
	event.DeathInstant = "2026-02-30T18:45:12.123456789Z"
	if got := ValidateEventSemantics(event); got != RejectInvalidInstant {
		t.Fatalf("expected invalid_instant, got %q", got)
	}
}

func TestEventFingerprintExcludesSeasonHintAndDetectsChanges(t *testing.T) {
	batch, err := ParseBatch(readExample(t, "request/boss-context-death.json"))
	if err != nil {
		t.Fatalf("ParseBatch: %v", err)
	}
	base := batch.Events[0]
	baseFingerprint := EventFingerprint(base)

	withoutHint := base
	withoutHint.Run.SeasonID = nil
	if EventFingerprint(withoutHint) != baseFingerprint {
		t.Fatal("seasonId hint must not change the immutable fingerprint")
	}

	withoutCategory := base
	withoutCategory.Category = nil
	if EventFingerprint(withoutCategory) != baseFingerprint {
		t.Fatal("absent category must be treated as death")
	}

	changedCause := base
	changedCause.Causes = append([]Cause(nil), base.Causes...)
	changedCause.Causes[0].Amount++
	if EventFingerprint(changedCause) == baseFingerprint {
		t.Fatal("changed cause must change the fingerprint")
	}

	noEncounter := base
	noEncounter.Encounter = nil
	if EventFingerprint(noEncounter) == baseFingerprint {
		t.Fatal("encounter change must change the fingerprint")
	}

	if _, conflict := InBatchConflict([]Event{base, withoutHint}); conflict {
		t.Fatal("same fingerprint twice in a batch is not a conflict")
	}
	if id, conflict := InBatchConflict([]Event{base, changedCause}); !conflict || id != base.ClientEventID {
		t.Fatalf("expected in-batch conflict for %s", base.ClientEventID)
	}
}

func extractFirstEvent(t *testing.T, body []byte) string {
	t.Helper()
	text := string(body)
	start := strings.Index(text, "[")
	end := strings.LastIndex(text, "]")
	if start < 0 || end < 0 {
		t.Fatal("unexpected example shape")
	}
	return strings.TrimSpace(text[start+1 : end])
}

func TestHugeOrdinalIsPerEventInvalidOrdinal(t *testing.T) {
	valid := string(readExample(t, "request/minimal-trash-death.json"))

	for _, ordinal := range []string{"2147483648", "9223372036854775808", "1e30"} {
		body := strings.Replace(valid, `"ordinal": 0`, `"ordinal": `+ordinal, 1)
		batch, err := ParseBatch([]byte(body))
		if err != nil {
			t.Fatalf("ordinal %s is schema-valid (no maximum), got %v", ordinal, err)
		}
		if got := ValidateEventSemantics(batch.Events[0]); got != RejectInvalidOrdinal {
			t.Fatalf("ordinal %s: expected invalid_ordinal, got %q", ordinal, got)
		}
	}
}
