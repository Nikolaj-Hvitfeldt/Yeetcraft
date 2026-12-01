package companion

import (
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"regexp"
	"sort"
	"strings"
)

// Patterns copied from contracts/companion/v1/schema/ingest-batch-request.schema.json.
// The UUID pattern is intentionally looser than RFC 4122 version/variant checks
// (IMPLEMENTATION_MAP.md "UUID validation").
var (
	uuidPattern             = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	sha256DigestPattern     = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	playerGUIDPattern       = regexp.MustCompile(`^Player-[0-9A-Za-z]+-[0-9A-Za-z]+$`)
	canonicalInstantPattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{9}Z$`)
)

var (
	envelopeKeys  = keySet("schemaVersion", "batchId", "installationId", "events")
	eventKeys     = keySet("clientEventId", "characterGuid", "deathInstant", "ordinal", "category", "run", "encounter", "causes")
	runKeys       = keySet("clientRunId", "challengeModeStartInstant", "challengeMapId", "keystoneLevel", "seasonId")
	encounterKeys = keySet("encounterId")
	causeKeys     = keySet("rank", "sourceType", "spellId", "creatureId", "environmentalType", "amount", "overkill", "confidence")
	sourceTypes   = keySet("spell", "range", "melee", "environmental")
	confidences   = keySet("high", "medium", "low")
)

func keySet(keys ...string) map[string]struct{} {
	set := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		set[key] = struct{}{}
	}
	return set
}

func validateEnvelope(tree any) (Batch, error) {
	root, isObject := tree.(object)
	if !isObject {
		return Batch{}, schemaFailure("request body must be a JSON object")
	}

	rawVersion, present := root["schemaVersion"]
	if !present {
		return Batch{}, schemaFailure("schemaVersion is required")
	}
	version, ok := integerValue(rawVersion, 0, 1<<53)
	if !ok {
		if _, isNumber := rawVersion.(json.Number); isNumber {
			return Batch{}, versionMismatch(rawVersion)
		}
		return Batch{}, schemaFailure("schemaVersion must be an integer")
	}
	if version != SchemaVersion {
		return Batch{}, versionMismatch(rawVersion)
	}

	rawBatchID, present := root["batchId"]
	if !present {
		return Batch{}, schemaFailure("batchId is required")
	}
	batchID, isString := rawBatchID.(string)
	if !isString {
		return Batch{}, schemaFailure("batchId must be a string")
	}
	if !uuidPattern.MatchString(batchID) {
		return Batch{}, &EnvelopeError{Code: CodeInvalidBatchID, Message: "batchId must be a lowercase RFC 4122 UUID string"}
	}

	rawEvents, present := root["events"]
	if !present {
		return Batch{}, schemaFailure("events is required")
	}
	eventValues, isArray := rawEvents.([]any)
	if !isArray {
		return Batch{}, schemaFailure("events must be an array")
	}
	if len(eventValues) == 0 {
		return Batch{}, &EnvelopeError{Code: CodeEmptyEvents, Message: "events must contain at least one death event"}
	}
	if len(eventValues) > MaxEvents {
		return Batch{}, &EnvelopeError{
			Code:    CodeBatchSizeExceeded,
			Message: fmt.Sprintf("events exceeds the maximum of %d items per batch", MaxEvents),
		}
	}

	if err := rejectUnknownKeys(root, envelopeKeys, ""); err != nil {
		return Batch{}, err
	}

	batch := Batch{SchemaVersion: SchemaVersion, BatchID: batchID}

	if rawInstallationID, present := root["installationId"]; present {
		installationID, isString := rawInstallationID.(string)
		if !isString || !uuidPattern.MatchString(installationID) {
			return Batch{}, schemaFailure("installationId must be a lowercase UUID string")
		}
		batch.InstallationID = &installationID
	}

	batch.Events = make([]Event, 0, len(eventValues))
	for index, rawEvent := range eventValues {
		event, err := validateEvent(rawEvent, fmt.Sprintf("events[%d]", index))
		if err != nil {
			return Batch{}, err
		}
		batch.Events = append(batch.Events, event)
	}

	return batch, nil
}

func versionMismatch(rawVersion any) error {
	return &EnvelopeError{
		Code:    CodeSchemaVersionMismatch,
		Message: fmt.Sprintf("schemaVersion %v is not supported on /api/companion/v1/deaths/batch", rawVersion),
	}
}

func validateEvent(rawEvent any, path string) (Event, error) {
	fields, isObject := rawEvent.(object)
	if !isObject {
		return Event{}, schemaFailure(path + " must be an object")
	}
	if err := rejectUnknownKeys(fields, eventKeys, path); err != nil {
		return Event{}, err
	}

	var event Event
	var err error

	if event.ClientEventID, err = requiredPatternString(fields, "clientEventId", sha256DigestPattern, path); err != nil {
		return Event{}, err
	}
	if event.CharacterGUID, err = requiredPatternString(fields, "characterGuid", playerGUIDPattern, path); err != nil {
		return Event{}, err
	}
	if event.DeathInstant, err = requiredPatternString(fields, "deathInstant", canonicalInstantPattern, path); err != nil {
		return Event{}, err
	}

	rawOrdinal, present := fields["ordinal"]
	if !present {
		return Event{}, schemaFailure(path + ".ordinal is required")
	}
	// The schema has no maximum: any non-negative integer is structurally valid.
	// Values above int64 are clamped; ValidateEventSemantics rejects anything above
	// int32 per event as invalid_ordinal instead of failing the whole request.
	ordinal, ok := nonNegativeInteger(rawOrdinal)
	if !ok {
		return Event{}, schemaFailure(path + ".ordinal must be a non-negative integer")
	}
	event.Ordinal = ordinal

	if rawCategory, present := fields["category"]; present {
		category, isString := rawCategory.(string)
		if !isString || category != "death" {
			return Event{}, schemaFailure(path + ".category must be \"death\" when present")
		}
		event.Category = &category
	}

	rawRun, present := fields["run"]
	if !present {
		return Event{}, schemaFailure(path + ".run is required")
	}
	if event.Run, err = validateRun(rawRun, path+".run"); err != nil {
		return Event{}, err
	}

	rawEncounter, present := fields["encounter"]
	if !present {
		return Event{}, schemaFailure(path + ".encounter is required")
	}
	if rawEncounter != nil {
		encounterFields, isObject := rawEncounter.(object)
		if !isObject {
			return Event{}, schemaFailure(path + ".encounter must be null or an object")
		}
		if err := rejectUnknownKeys(encounterFields, encounterKeys, path+".encounter"); err != nil {
			return Event{}, err
		}
		encounterID, err := requiredInteger(encounterFields, "encounterId", 1, MaxWireID, path+".encounter")
		if err != nil {
			return Event{}, err
		}
		event.Encounter = &Encounter{EncounterID: int(encounterID)}
	}

	if rawCauses, present := fields["causes"]; present {
		causeValues, isArray := rawCauses.([]any)
		if !isArray {
			return Event{}, schemaFailure(path + ".causes must be an array")
		}
		if len(causeValues) > MaxCauses {
			return Event{}, schemaFailure(fmt.Sprintf("%s.causes must contain at most %d items", path, MaxCauses))
		}
		event.Causes = make([]Cause, 0, len(causeValues))
		for causeIndex, rawCause := range causeValues {
			cause, err := validateCause(rawCause, fmt.Sprintf("%s.causes[%d]", path, causeIndex))
			if err != nil {
				return Event{}, err
			}
			event.Causes = append(event.Causes, cause)
		}
	}

	return event, nil
}

func validateRun(rawRun any, path string) (Run, error) {
	fields, isObject := rawRun.(object)
	if !isObject {
		return Run{}, schemaFailure(path + " must be an object")
	}
	if err := rejectUnknownKeys(fields, runKeys, path); err != nil {
		return Run{}, err
	}

	var run Run
	var err error
	if run.ClientRunID, err = requiredPatternString(fields, "clientRunId", sha256DigestPattern, path); err != nil {
		return Run{}, err
	}
	if run.ChallengeModeStartInstant, err = requiredPatternString(fields, "challengeModeStartInstant", canonicalInstantPattern, path); err != nil {
		return Run{}, err
	}
	mapID, err := requiredInteger(fields, "challengeMapId", 1, MaxWireID, path)
	if err != nil {
		return Run{}, err
	}
	run.ChallengeMapID = int(mapID)
	keystoneLevel, err := requiredInteger(fields, "keystoneLevel", 0, MaxKeystone, path)
	if err != nil {
		return Run{}, err
	}
	run.KeystoneLevel = int(keystoneLevel)

	if rawSeasonID, present := fields["seasonId"]; present {
		seasonID, isString := rawSeasonID.(string)
		if !isString || !uuidPattern.MatchString(seasonID) {
			return Run{}, schemaFailure(path + ".seasonId must be a lowercase UUID string")
		}
		run.SeasonID = &seasonID
	}

	return run, nil
}

func validateCause(rawCause any, path string) (Cause, error) {
	fields, isObject := rawCause.(object)
	if !isObject {
		return Cause{}, schemaFailure(path + " must be an object")
	}
	if err := rejectUnknownKeys(fields, causeKeys, path); err != nil {
		return Cause{}, err
	}

	var cause Cause
	rank, err := requiredInteger(fields, "rank", 1, MaxCauses, path)
	if err != nil {
		return Cause{}, err
	}
	cause.Rank = int(rank)

	if cause.SourceType, err = requiredEnum(fields, "sourceType", sourceTypes, path); err != nil {
		return Cause{}, err
	}
	if cause.Amount, err = requiredInteger(fields, "amount", 0, MaxDamageAmount, path); err != nil {
		return Cause{}, err
	}
	if cause.Overkill, err = requiredInteger(fields, "overkill", 0, MaxDamageAmount, path); err != nil {
		return Cause{}, err
	}
	if cause.Confidence, err = requiredEnum(fields, "confidence", confidences, path); err != nil {
		return Cause{}, err
	}

	if cause.SpellID, err = optionalWireID(fields, "spellId", path); err != nil {
		return Cause{}, err
	}
	if cause.CreatureID, err = optionalWireID(fields, "creatureId", path); err != nil {
		return Cause{}, err
	}

	if rawEnvironmentalType, present := fields["environmentalType"]; present {
		environmentalType, isString := rawEnvironmentalType.(string)
		// CONTRACT.md limits environmentalType to 1-64 UTF-8 bytes, which is never
		// looser than the schema's 64-character maxLength.
		if !isString || len(environmentalType) == 0 || len(environmentalType) > MaxEnvTypeBytes {
			return Cause{}, schemaFailure(path + ".environmentalType must be a 1-64 byte string")
		}
		cause.EnvironmentalType = &environmentalType
	}

	if (cause.SourceType == "spell" || cause.SourceType == "range") && cause.SpellID == nil {
		return Cause{}, schemaFailure(path + ".spellId is required for sourceType " + cause.SourceType)
	}
	if cause.SourceType == "environmental" && cause.EnvironmentalType == nil {
		return Cause{}, schemaFailure(path + ".environmentalType is required for sourceType environmental")
	}

	return cause, nil
}

func rejectUnknownKeys(fields object, allowed map[string]struct{}, path string) error {
	unknown := make([]string, 0)
	for key := range fields {
		if _, isAllowed := allowed[key]; !isAllowed {
			unknown = append(unknown, key)
		}
	}
	if len(unknown) == 0 {
		return nil
	}

	sort.Strings(unknown)
	location := path
	if location == "" {
		location = "request"
	}
	return schemaFailure(fmt.Sprintf("%s has unsupported property %q", location, truncate(unknown[0], 64)))
}

func requiredPatternString(fields object, key string, pattern *regexp.Regexp, path string) (string, error) {
	raw, present := fields[key]
	if !present {
		return "", schemaFailure(joinPath(path, key) + " is required")
	}
	value, isString := raw.(string)
	if !isString || !pattern.MatchString(value) {
		return "", schemaFailure(joinPath(path, key) + " has an invalid format")
	}
	return value, nil
}

func requiredEnum(fields object, key string, allowed map[string]struct{}, path string) (string, error) {
	raw, present := fields[key]
	if !present {
		return "", schemaFailure(joinPath(path, key) + " is required")
	}
	value, isString := raw.(string)
	if !isString {
		return "", schemaFailure(joinPath(path, key) + " must be a string")
	}
	if _, isAllowed := allowed[value]; !isAllowed {
		return "", schemaFailure(joinPath(path, key) + " has an unsupported value")
	}
	return value, nil
}

func requiredInteger(fields object, key string, minimum int64, maximum int64, path string) (int64, error) {
	raw, present := fields[key]
	if !present {
		return 0, schemaFailure(joinPath(path, key) + " is required")
	}
	value, ok := integerValue(raw, minimum, maximum)
	if !ok {
		return 0, schemaFailure(fmt.Sprintf("%s must be an integer between %d and %d", joinPath(path, key), minimum, maximum))
	}
	return value, nil
}

func optionalWireID(fields object, key string, path string) (*int, error) {
	raw, present := fields[key]
	if !present {
		return nil, nil
	}
	value, ok := integerValue(raw, 1, MaxWireID)
	if !ok {
		return nil, schemaFailure(fmt.Sprintf("%s must be an integer between 1 and %d", joinPath(path, key), MaxWireID))
	}
	converted := int(value)
	return &converted, nil
}

// integerValue accepts JSON numbers whose value is integral (JSON Schema
// "integer" semantics, so 1.0 is an integer) within [minimum, maximum].
func integerValue(raw any, minimum int64, maximum int64) (int64, bool) {
	number, isNumber := raw.(json.Number)
	if !isNumber {
		return 0, false
	}

	text := number.String()
	if !strings.ContainsAny(text, ".eE") {
		parsed, ok := new(big.Int).SetString(text, 10)
		if !ok || !parsed.IsInt64() {
			return 0, false
		}
		value := parsed.Int64()
		return value, value >= minimum && value <= maximum
	}

	floatValue, _, err := big.ParseFloat(text, 10, 256, big.ToNearestEven)
	if err != nil || !floatValue.IsInt() {
		return 0, false
	}
	intValue, accuracy := floatValue.Int64()
	if accuracy != big.Exact {
		return 0, false
	}
	return intValue, intValue >= minimum && intValue <= maximum
}

func joinPath(path string, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

func truncate(value string, maximum int) string {
	if len(value) <= maximum {
		return value
	}
	return value[:maximum]
}

// nonNegativeInteger accepts any integral JSON number >= 0 (JSON Schema
// "integer" with only a minimum) and clamps values above int64 to MaxInt64.
func nonNegativeInteger(raw any) (int64, bool) {
	number, isNumber := raw.(json.Number)
	if !isNumber {
		return 0, false
	}

	value, _, err := big.ParseFloat(number.String(), 10, 1024, big.ToZero)
	if err != nil || !value.IsInt() || value.Sign() < 0 {
		return 0, false
	}

	converted, accuracy := value.Int64()
	if accuracy != big.Exact {
		return math.MaxInt64, true
	}
	return converted, true
}
