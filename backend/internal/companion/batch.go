// Package companion implements the companion ingest v1 wire contract
// (contracts/companion/v1): envelope parsing, structural validation mirroring the
// JSON Schema, per-event semantic validation, deterministic ID recomputation, and
// fingerprints. It has no database or HTTP dependencies.
package companion

// Contract limits (CONTRACT.md "Limits").
const (
	SchemaVersion   = 1
	MaxBodyBytes    = 1 << 20
	MaxEvents       = 500
	MaxJSONDepth    = 16
	MaxCauses       = 3
	MaxWireID       = 999999
	MaxDamageAmount = 9999999999
	MaxKeystone     = 99
	MaxEnvTypeBytes = 64
)

// Envelope error codes (CONTRACT.md "Error taxonomy").
const (
	CodeInvalidJSON            = "invalid_json"
	CodeSchemaValidationFailed = "schema_validation_failed"
	CodeSchemaVersionMismatch  = "schema_version_mismatch"
	CodeEmptyEvents            = "empty_events"
	CodeBatchSizeExceeded      = "batch_size_exceeded"
	CodeJSONDepthExceeded      = "json_depth_exceeded"
	CodeTrailingJSON           = "trailing_json_not_allowed"
	CodeInvalidBatchID         = "invalid_batch_id"
)

// Per-event semantic rejection codes that can survive structural validation.
const (
	RejectInvalidClientRunID   = "invalid_client_run_id"
	RejectInvalidClientEventID = "invalid_client_event_id"
	RejectInvalidInstant       = "invalid_instant"
	RejectDeathBeforeRunStart  = "death_before_run_start"
	RejectInvalidOrdinal       = "invalid_ordinal"
	RejectCauseRankDuplicate   = "cause_rank_duplicate"
	RejectCauseRankNonContig   = "cause_rank_non_contiguous"
)

// Batch is a structurally valid ingest request.
type Batch struct {
	SchemaVersion  int
	BatchID        string
	InstallationID *string
	Events         []Event
	// BodySHA256 is the lowercase hex SHA-256 of the decoded request body bytes,
	// used as the batchId replay/conflict fingerprint.
	BodySHA256 string
}

// Event is one structurally valid death event. Field tags match the wire names so
// the event can be persisted verbatim in quarantine.
type Event struct {
	ClientEventID string     `json:"clientEventId"`
	CharacterGUID string     `json:"characterGuid"`
	DeathInstant  string     `json:"deathInstant"`
	Ordinal       int64      `json:"ordinal"`
	Category      *string    `json:"category,omitempty"`
	Run           Run        `json:"run"`
	Encounter     *Encounter `json:"encounter"`
	Causes        []Cause    `json:"causes,omitempty"`
}

// Run is the Mythic+ run context carried on every event.
type Run struct {
	ClientRunID               string  `json:"clientRunId"`
	ChallengeModeStartInstant string  `json:"challengeModeStartInstant"`
	ChallengeMapID            int     `json:"challengeMapId"`
	KeystoneLevel             int     `json:"keystoneLevel"`
	SeasonID                  *string `json:"seasonId,omitempty"`
}

// Encounter is the boss context active at death; nil for trash.
type Encounter struct {
	EncounterID int `json:"encounterId"`
}

// Cause is one ranked cause record.
type Cause struct {
	Rank              int     `json:"rank"`
	SourceType        string  `json:"sourceType"`
	SpellID           *int    `json:"spellId,omitempty"`
	CreatureID        *int    `json:"creatureId,omitempty"`
	EnvironmentalType *string `json:"environmentalType,omitempty"`
	Amount            int64   `json:"amount"`
	Overkill          int64   `json:"overkill"`
	Confidence        string  `json:"confidence"`
}

// EnvelopeError rejects a whole request before any per-event processing.
type EnvelopeError struct {
	Code    string
	Message string
}

func (envelopeError *EnvelopeError) Error() string {
	return envelopeError.Code + ": " + envelopeError.Message
}
