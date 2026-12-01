package repository

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"yeetcraft/backend/internal/companion"
)

// Website corrections (ADR 001). One transaction: correction idempotency check,
// event compare-and-set on expectedEventRevision, category update (revision + 1),
// append-only audit row, and aggregate cell refresh (aggregate revision + 1).

var (
	ErrStaleEventRevision            = errors.New("stale event revision")
	ErrCorrectionIdempotencyConflict = errors.New("correction idempotency key reused with a different request")
	ErrTransitionNotAllowed          = errors.New("category transition not allowed")
)

// StaleEventRevisionError carries the current event revision for the client.
type StaleEventRevisionError struct {
	CurrentRevision int
}

func (staleError *StaleEventRevisionError) Error() string {
	return fmt.Sprintf("stale event revision; current revision is %d", staleError.CurrentRevision)
}

func (staleError *StaleEventRevisionError) Is(target error) bool {
	return target == ErrStaleEventRevision
}

// IsValidCategory reports whether category is a website classification.
func IsValidCategory(category string) bool {
	switch category {
	case CategoryDeath, CategoryYeet, CategoryIgnored:
		return true
	default:
		return false
	}
}

// IsAllowedTransition implements the ADR 001 matrix: every change between death,
// yeet, and ignored is allowed; no-op transitions are not.
func IsAllowedTransition(fromCategory string, toCategory string) bool {
	return IsValidCategory(fromCategory) && IsValidCategory(toCategory) && fromCategory != toCategory
}

type CorrectionRequest struct {
	DeathEventID          string
	IdempotencyKey        string
	Actor                 string
	ExpectedEventRevision int
	ToCategory            string
}

type CorrectionRecord struct {
	ServerEventID       string    `json:"serverEventId"`
	IdempotencyKey      string    `json:"idempotencyKey"`
	Actor               string    `json:"actor"`
	FromCategory        string    `json:"fromCategory"`
	ToCategory          string    `json:"toCategory"`
	EventRevisionBefore int       `json:"eventRevisionBefore"`
	EventRevisionAfter  int       `json:"eventRevisionAfter"`
	AppliedAt           time.Time `json:"appliedAt"`
}

type CorrectionResult struct {
	Correction CorrectionRecord
	// Aggregate is the owning cell after the correction (current state on replay).
	Aggregate StatRow
	Replayed  bool
}

type CorrectionsRepository struct {
	pool *pgxpool.Pool
}

func NewCorrectionsRepository(pool *pgxpool.Pool) CorrectionsRepository {
	return CorrectionsRepository{pool: pool}
}

func correctionFingerprint(request CorrectionRequest) string {
	digest := companion.LengthPrefixedDigest(
		"yeetcraft-correction-v1",
		request.DeathEventID,
		request.Actor,
		strconv.Itoa(request.ExpectedEventRevision),
		request.ToCategory,
	)
	return hex.EncodeToString(digest)
}

func (correctionsRepository CorrectionsRepository) ApplyCorrection(ctx context.Context, request CorrectionRequest) (CorrectionResult, error) {
	if correctionsRepository.pool == nil {
		return CorrectionResult{}, ErrDatabaseNotConfigured
	}
	if !IsValidCategory(request.ToCategory) {
		return CorrectionResult{}, ErrTransitionNotAllowed
	}

	transaction, err := correctionsRepository.pool.Begin(ctx)
	if err != nil {
		return CorrectionResult{}, fmt.Errorf("begin correction transaction: %w", err)
	}
	defer transaction.Rollback(ctx)

	// Serialize requests sharing an idempotency key so replays never double apply.
	if _, err := transaction.Exec(ctx, `select pg_advisory_xact_lock(hashtextextended($1, 0))`, request.IdempotencyKey); err != nil {
		return CorrectionResult{}, fmt.Errorf("lock correction idempotency key: %w", err)
	}

	fingerprint := correctionFingerprint(request)
	existing, storedFingerprint, found, err := findCorrection(ctx, transaction, request.IdempotencyKey)
	if err != nil {
		return CorrectionResult{}, err
	}
	if found {
		if storedFingerprint != fingerprint {
			return CorrectionResult{}, ErrCorrectionIdempotencyConflict
		}
		aggregate, err := readAggregateForEvent(ctx, transaction, existing.ServerEventID)
		if err != nil {
			return CorrectionResult{}, err
		}
		if err := transaction.Commit(ctx); err != nil {
			return CorrectionResult{}, fmt.Errorf("commit correction replay: %w", err)
		}
		return CorrectionResult{Correction: existing, Aggregate: aggregate, Replayed: true}, nil
	}

	event, err := lockDeathEvent(ctx, transaction, request.DeathEventID)
	if err != nil {
		return CorrectionResult{}, err
	}

	if event.Revision != request.ExpectedEventRevision {
		return CorrectionResult{}, &StaleEventRevisionError{CurrentRevision: event.Revision}
	}

	if !IsAllowedTransition(event.Category, request.ToCategory) {
		return CorrectionResult{}, ErrTransitionNotAllowed
	}

	if _, err := lockAggregateCell(ctx, transaction, event.cell()); err != nil {
		return CorrectionResult{}, err
	}

	revisionAfter, err := reclassifyDeathEvent(ctx, transaction, event.ID, request.ToCategory)
	if err != nil {
		return CorrectionResult{}, err
	}

	record := CorrectionRecord{
		ServerEventID:       event.ID,
		IdempotencyKey:      request.IdempotencyKey,
		Actor:               request.Actor,
		FromCategory:        event.Category,
		ToCategory:          request.ToCategory,
		EventRevisionBefore: event.Revision,
		EventRevisionAfter:  revisionAfter,
	}
	if err := transaction.QueryRow(ctx, `
		insert into death_event_corrections (
			idempotency_key, request_fingerprint, death_event_id, actor,
			from_category, to_category, event_revision_before, event_revision_after
		)
		values ($1::uuid, $2, $3::uuid, $4, $5, $6, $7, $8)
		returning applied_at
	`,
		record.IdempotencyKey,
		fingerprint,
		record.ServerEventID,
		record.Actor,
		record.FromCategory,
		record.ToCategory,
		record.EventRevisionBefore,
		record.EventRevisionAfter,
	).Scan(&record.AppliedAt); err != nil {
		return CorrectionResult{}, fmt.Errorf("insert correction audit: %w", err)
	}
	record.AppliedAt = record.AppliedAt.UTC()

	aggregate, err := refreshAggregateCell(ctx, transaction, event.cell())
	if err != nil {
		return CorrectionResult{}, err
	}

	if err := transaction.Commit(ctx); err != nil {
		return CorrectionResult{}, fmt.Errorf("commit correction transaction: %w", err)
	}

	return CorrectionResult{Correction: record, Aggregate: aggregate}, nil
}

func findCorrection(ctx context.Context, transaction pgx.Tx, idempotencyKey string) (CorrectionRecord, string, bool, error) {
	var record CorrectionRecord
	var fingerprint string
	err := transaction.QueryRow(ctx, `
		select
			death_event_id::text, idempotency_key::text, actor, from_category, to_category,
			event_revision_before, event_revision_after, applied_at, request_fingerprint
		from death_event_corrections
		where idempotency_key = $1::uuid
	`, idempotencyKey).Scan(
		&record.ServerEventID,
		&record.IdempotencyKey,
		&record.Actor,
		&record.FromCategory,
		&record.ToCategory,
		&record.EventRevisionBefore,
		&record.EventRevisionAfter,
		&record.AppliedAt,
		&fingerprint,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return CorrectionRecord{}, "", false, nil
		}
		return CorrectionRecord{}, "", false, fmt.Errorf("find correction: %w", err)
	}
	record.AppliedAt = record.AppliedAt.UTC()

	return record, fingerprint, true, nil
}

func readAggregateForEvent(ctx context.Context, transaction pgx.Tx, eventID string) (StatRow, error) {
	var statRow StatRow
	err := transaction.QueryRow(ctx, `
		select
			events.player_id::text, events.season_id::text, events.dungeon_id::text,
			coalesce(totals.deaths, 0), coalesce(totals.yeets, 0),
			coalesce(totals.deaths, 0) + coalesce(totals.yeets, 0),
			coalesce(pds.revision, 0)
		from death_events events
		left join player_dungeon_totals totals
			on totals.player_id = events.player_id
			and totals.season_id = events.season_id
			and totals.dungeon_id = events.dungeon_id
		left join player_dungeon_stats pds
			on pds.player_id = events.player_id
			and pds.season_id = events.season_id
			and pds.dungeon_id = events.dungeon_id
		where events.id = $1::uuid
	`, eventID).Scan(
		&statRow.PlayerID,
		&statRow.SeasonID,
		&statRow.DungeonID,
		&statRow.Deaths,
		&statRow.Yeets,
		&statRow.TotalMistakes,
		&statRow.Revision,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return StatRow{}, ErrNotFound
		}
		return StatRow{}, fmt.Errorf("read event aggregate: %w", err)
	}

	return statRow, nil
}
