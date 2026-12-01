package companion

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math"
	"strconv"
	"time"
)

const (
	domainTagRun         = "yeetcraft-run-v1"
	domainTagDeath       = "yeetcraft-death-v1"
	domainTagFingerprint = "yeetcraft-event-fingerprint-v1"
	canonicalInstantFmt  = "2006-01-02T15:04:05.000000000Z"
)

// ClientRunID recomputes the contract clientRunId digest.
func ClientRunID(startInstant string, challengeMapID int, keystoneLevel int) string {
	return "sha256:" + hex.EncodeToString(lengthPrefixedDigest(
		domainTagRun,
		startInstant,
		strconv.Itoa(challengeMapID),
		strconv.Itoa(keystoneLevel),
	))
}

// ClientEventID recomputes the contract clientEventId digest.
func ClientEventID(clientRunID string, characterGUID string, deathInstant string, ordinal int64) string {
	return "sha256:" + hex.EncodeToString(lengthPrefixedDigest(
		domainTagDeath,
		clientRunID,
		characterGUID,
		deathInstant,
		strconv.FormatInt(ordinal, 10),
	))
}

// ParseCanonicalInstant parses an RFC 3339 UTC instant with exactly nine
// fractional digits and rejects values that do not round-trip (for example
// month 13 or February 30).
func ParseCanonicalInstant(value string) (time.Time, bool) {
	if !canonicalInstantPattern.MatchString(value) {
		return time.Time{}, false
	}
	parsed, err := time.Parse(canonicalInstantFmt, value)
	if err != nil || parsed.Format(canonicalInstantFmt) != value {
		return time.Time{}, false
	}
	return parsed.UTC(), true
}

// ValidateEventSemantics applies the per-event semantic checks that JSON Schema
// cannot express. It returns "" when the event is semantically valid, otherwise a
// stable rejection code for an HTTP 200 `rejected` result.
func ValidateEventSemantics(event Event) string {
	startedAt, ok := ParseCanonicalInstant(event.Run.ChallengeModeStartInstant)
	if !ok {
		return RejectInvalidInstant
	}
	diedAt, ok := ParseCanonicalInstant(event.DeathInstant)
	if !ok {
		return RejectInvalidInstant
	}

	if event.Ordinal < 0 || event.Ordinal > math.MaxInt32 {
		return RejectInvalidOrdinal
	}

	if ClientRunID(event.Run.ChallengeModeStartInstant, event.Run.ChallengeMapID, event.Run.KeystoneLevel) != event.Run.ClientRunID {
		return RejectInvalidClientRunID
	}
	if ClientEventID(event.Run.ClientRunID, event.CharacterGUID, event.DeathInstant, event.Ordinal) != event.ClientEventID {
		return RejectInvalidClientEventID
	}

	if diedAt.Before(startedAt) {
		return RejectDeathBeforeRunStart
	}

	seenRanks := make(map[int]struct{}, len(event.Causes))
	for _, cause := range event.Causes {
		if _, duplicate := seenRanks[cause.Rank]; duplicate {
			return RejectCauseRankDuplicate
		}
		seenRanks[cause.Rank] = struct{}{}
	}
	for rank := 1; rank <= len(event.Causes); rank++ {
		if _, present := seenRanks[rank]; !present {
			return RejectCauseRankNonContig
		}
	}

	return ""
}

// EventFingerprint returns the lowercase hex SHA-256 of the contract's immutable
// per-event fingerprint tuple (CONTRACT.md "Per-event immutable fingerprint").
// The run seasonId hint is deliberately excluded.
func EventFingerprint(event Event) string {
	encounter := "null"
	if event.Encounter != nil {
		encounter = strconv.Itoa(event.Encounter.EncounterID)
	}

	category := "death"
	if event.Category != nil {
		category = *event.Category
	}

	fields := []string{
		domainTagFingerprint,
		event.ClientEventID,
		event.CharacterGUID,
		event.DeathInstant,
		strconv.FormatInt(event.Ordinal, 10),
		event.Run.ClientRunID,
		event.Run.ChallengeModeStartInstant,
		strconv.Itoa(event.Run.ChallengeMapID),
		strconv.Itoa(event.Run.KeystoneLevel),
		encounter,
		category,
		strconv.Itoa(len(event.Causes)),
	}
	for _, cause := range event.Causes {
		fields = append(fields,
			strconv.Itoa(cause.Rank),
			cause.SourceType,
			optionalInt(cause.SpellID),
			optionalInt(cause.CreatureID),
			optionalString(cause.EnvironmentalType),
			strconv.FormatInt(cause.Amount, 10),
			strconv.FormatInt(cause.Overkill, 10),
			cause.Confidence,
		)
	}

	return hex.EncodeToString(lengthPrefixedDigest(fields...))
}

// InBatchConflict reports the first clientEventId that appears more than once in
// a batch with different immutable fingerprints (CONTRACT.md: 409 event_id_conflict).
func InBatchConflict(events []Event) (string, bool) {
	fingerprints := make(map[string]string, len(events))
	for _, event := range events {
		fingerprint := EventFingerprint(event)
		if previous, seen := fingerprints[event.ClientEventID]; seen && previous != fingerprint {
			return event.ClientEventID, true
		}
		fingerprints[event.ClientEventID] = fingerprint
	}
	return "", false
}

// lengthPrefixedDigest hashes fields as 32-bit big-endian length + UTF-8 bytes,
// matching the contract identifier recipe. Wire fields are ASCII by schema, so
// NFC normalization is the identity.
func lengthPrefixedDigest(fields ...string) []byte {
	hash := sha256.New()
	var lengthBuffer [4]byte
	for _, field := range fields {
		binary.BigEndian.PutUint32(lengthBuffer[:], uint32(len(field)))
		hash.Write(lengthBuffer[:])
		hash.Write([]byte(field))
	}
	return hash.Sum(nil)
}

func optionalInt(value *int) string {
	if value == nil {
		return ""
	}
	return strconv.Itoa(*value)
}

func optionalString(value *string) string {
	if value == nil {
		return ""
	}
	return fmt.Sprintf("s:%s", *value)
}
