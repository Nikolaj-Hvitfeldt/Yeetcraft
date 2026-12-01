package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"yeetcraft/backend/internal/repository"
)

var uuidPattern = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[1-5][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

const (
	// maxJSONRequestBodyBytes caps browser write and review request bodies. The
	// largest legitimate body (reprocess with 500 UUIDs) is about 20 KiB.
	maxJSONRequestBodyBytes = 64 << 10
	// maxStatsBatchUpdates caps PATCH /api/stats/batch entries; a season has far
	// fewer dungeons than this.
	maxStatsBatchUpdates = 64
	// maxStatValue caps an entered deaths/yeets total. Totals are stored as int4
	// adjustments, so values must stay well below 2147483647.
	maxStatValue = 1_000_000
)

// repositoryErrorLogf is swapped in tests to capture repository error logs.
var repositoryErrorLogf = log.Printf

type StatsRepository interface {
	GetSeasonLeaders(ctx context.Context, seasonID string) (repository.SeasonLeaders, error)
	GetPlayerStats(ctx context.Context, playerID string, seasonID string) (repository.PlayerStats, error)
	GetPlayerStatsByDisplaySlug(ctx context.Context, playerSlug string, seasonID string) (repository.PlayerStats, error)
	ListSeasons(ctx context.Context) ([]repository.SeasonSummary, error)
	ListSeasonDungeons(ctx context.Context, seasonID string) (repository.SeasonSummary, []repository.DungeonSummary, error)
	ListDungeonLeaderboard(ctx context.Context, seasonID string, dungeonID string) (repository.DungeonLeaderboard, error)
	SetStatsBatch(ctx context.Context, playerID string, seasonID string, updates []repository.StatUpdate) ([]repository.StatRow, error)
}

type StatsHandler struct {
	statsRepository StatsRepository
}

type SeasonsResponse struct {
	Seasons []repository.SeasonSummary `json:"seasons"`
}

type CurrentSeasonDungeonsResponse struct {
	Season   repository.SeasonSummary    `json:"season"`
	Dungeons []repository.DungeonSummary `json:"dungeons"`
}

type StatsBatchResponse struct {
	Stats []repository.StatRow `json:"stats"`
}

type SetStatsBatchDungeonUpdate struct {
	DungeonID string `json:"dungeonId"`
	Deaths    int    `json:"deaths"`
	Yeets     int    `json:"yeets"`
	// ExpectedRevision is optional (ADR 002). When absent the write is last-writer-wins.
	ExpectedRevision *int `json:"expectedRevision,omitempty"`
}

// StaleRevisionResponse is the 409 body for PATCH /api/stats/batch.
type StaleRevisionResponse struct {
	Error     string                        `json:"error"`
	Message   string                        `json:"message"`
	Conflicts []repository.RevisionConflict `json:"conflicts"`
}

type SetStatsBatchRequest struct {
	PlayerID string                       `json:"playerId"`
	SeasonID string                       `json:"seasonId"`
	Stats    []SetStatsBatchDungeonUpdate `json:"stats"`
}

func NewStatsHandler(statsRepository StatsRepository) StatsHandler {
	return StatsHandler{
		statsRepository: statsRepository,
	}
}

func (statsHandler StatsHandler) SeasonLeaders(responseWriter http.ResponseWriter, request *http.Request) {
	seasonID := request.URL.Query().Get("seasonId")
	if seasonID != "" && !isValidUUID(seasonID) {
		WriteError(responseWriter, http.StatusBadRequest, "Bad Request", "seasonId must be a valid UUID.")
		return
	}

	leaders, err := statsHandler.statsRepository.GetSeasonLeaders(request.Context(), seasonID)
	if err != nil {
		writeRepositoryError(responseWriter, err)
		return
	}

	WriteJSON(responseWriter, http.StatusOK, leaders)
}

func (statsHandler StatsHandler) PlayerStats(responseWriter http.ResponseWriter, request *http.Request) {
	playerID := chi.URLParam(request, "playerId")
	if !isValidUUID(playerID) {
		WriteError(responseWriter, http.StatusBadRequest, "Bad Request", "playerId must be a valid UUID.")
		return
	}

	seasonID := request.URL.Query().Get("seasonId")
	if seasonID != "" && !isValidUUID(seasonID) {
		WriteError(responseWriter, http.StatusBadRequest, "Bad Request", "seasonId must be a valid UUID.")
		return
	}

	playerStats, err := statsHandler.statsRepository.GetPlayerStats(request.Context(), playerID, seasonID)
	if err != nil {
		writeRepositoryError(responseWriter, err)
		return
	}

	WriteJSON(responseWriter, http.StatusOK, playerStats)
}

func (statsHandler StatsHandler) PlayerStatsBySlug(responseWriter http.ResponseWriter, request *http.Request) {
	playerSlug := strings.TrimSpace(chi.URLParam(request, "playerSlug"))
	if playerSlug == "" {
		WriteError(responseWriter, http.StatusBadRequest, "Bad Request", "playerSlug is required.")
		return
	}

	seasonID := request.URL.Query().Get("seasonId")
	if seasonID != "" && !isValidUUID(seasonID) {
		WriteError(responseWriter, http.StatusBadRequest, "Bad Request", "seasonId must be a valid UUID.")
		return
	}

	playerStats, err := statsHandler.statsRepository.GetPlayerStatsByDisplaySlug(request.Context(), playerSlug, seasonID)
	if err != nil {
		writeRepositoryError(responseWriter, err)
		return
	}

	WriteJSON(responseWriter, http.StatusOK, playerStats)
}

func (statsHandler StatsHandler) Seasons(responseWriter http.ResponseWriter, request *http.Request) {
	seasons, err := statsHandler.statsRepository.ListSeasons(request.Context())
	if err != nil {
		writeRepositoryError(responseWriter, err)
		return
	}

	WriteJSON(responseWriter, http.StatusOK, SeasonsResponse{
		Seasons: seasons,
	})
}

func (statsHandler StatsHandler) DungeonLeaderboard(responseWriter http.ResponseWriter, request *http.Request) {
	seasonID := chi.URLParam(request, "seasonId")
	if !isValidUUID(seasonID) {
		WriteError(responseWriter, http.StatusBadRequest, "Bad Request", "seasonId must be a valid UUID.")
		return
	}

	dungeonID := chi.URLParam(request, "dungeonId")
	if !isValidUUID(dungeonID) {
		WriteError(responseWriter, http.StatusBadRequest, "Bad Request", "dungeonId must be a valid UUID.")
		return
	}

	leaderboard, err := statsHandler.statsRepository.ListDungeonLeaderboard(request.Context(), seasonID, dungeonID)
	if err != nil {
		writeRepositoryError(responseWriter, err)
		return
	}

	WriteJSON(responseWriter, http.StatusOK, leaderboard)
}

func (statsHandler StatsHandler) CurrentSeasonDungeons(responseWriter http.ResponseWriter, request *http.Request) {
	seasonID := request.URL.Query().Get("seasonId")
	if seasonID != "" && !isValidUUID(seasonID) {
		WriteError(responseWriter, http.StatusBadRequest, "Bad Request", "seasonId must be a valid UUID.")
		return
	}

	season, dungeons, err := statsHandler.statsRepository.ListSeasonDungeons(request.Context(), seasonID)
	if err != nil {
		writeRepositoryError(responseWriter, err)
		return
	}

	WriteJSON(responseWriter, http.StatusOK, CurrentSeasonDungeonsResponse{
		Season:   season,
		Dungeons: dungeons,
	})
}

func (statsHandler StatsHandler) SetStatsBatch(responseWriter http.ResponseWriter, request *http.Request) {
	var setStatsBatchRequest SetStatsBatchRequest
	if !decodeJSONRequest(responseWriter, request, &setStatsBatchRequest) {
		return
	}

	// UUIDs are case-insensitive: lowercase every ID so the duplicate check and the
	// repository's lock order match the database's UUID identity.
	setStatsBatchRequest.PlayerID = strings.ToLower(setStatsBatchRequest.PlayerID)
	setStatsBatchRequest.SeasonID = strings.ToLower(setStatsBatchRequest.SeasonID)

	if !isValidUUID(setStatsBatchRequest.PlayerID) {
		WriteError(responseWriter, http.StatusBadRequest, "Bad Request", "playerId must be a valid UUID.")
		return
	}

	if !isValidUUID(setStatsBatchRequest.SeasonID) {
		WriteError(responseWriter, http.StatusBadRequest, "Bad Request", "seasonId must be a valid UUID.")
		return
	}

	if len(setStatsBatchRequest.Stats) == 0 {
		WriteError(responseWriter, http.StatusBadRequest, "Bad Request", "stats must contain at least one dungeon update.")
		return
	}

	if len(setStatsBatchRequest.Stats) > maxStatsBatchUpdates {
		WriteError(responseWriter, http.StatusBadRequest, "Bad Request", fmt.Sprintf("stats may contain at most %d dungeon updates.", maxStatsBatchUpdates))
		return
	}

	updates := make([]repository.StatUpdate, 0, len(setStatsBatchRequest.Stats))
	seenDungeonIDs := make(map[string]struct{}, len(setStatsBatchRequest.Stats))

	for _, dungeonUpdate := range setStatsBatchRequest.Stats {
		dungeonUpdate.DungeonID = strings.ToLower(dungeonUpdate.DungeonID)
		if !isValidUUID(dungeonUpdate.DungeonID) {
			WriteError(responseWriter, http.StatusBadRequest, "Bad Request", "dungeonId must be a valid UUID.")
			return
		}

		if _, isDuplicate := seenDungeonIDs[dungeonUpdate.DungeonID]; isDuplicate {
			WriteError(responseWriter, http.StatusBadRequest, "Bad Request", "stats must not contain duplicate dungeonId values.")
			return
		}
		seenDungeonIDs[dungeonUpdate.DungeonID] = struct{}{}

		if dungeonUpdate.Deaths < 0 || dungeonUpdate.Yeets < 0 {
			WriteError(responseWriter, http.StatusBadRequest, "Bad Request", "deaths and yeets must be greater than or equal to 0.")
			return
		}

		if dungeonUpdate.Deaths > maxStatValue || dungeonUpdate.Yeets > maxStatValue {
			WriteError(responseWriter, http.StatusBadRequest, "Bad Request", fmt.Sprintf("deaths and yeets must be at most %d.", maxStatValue))
			return
		}

		if dungeonUpdate.ExpectedRevision != nil && *dungeonUpdate.ExpectedRevision < 0 {
			WriteError(responseWriter, http.StatusBadRequest, "Bad Request", "expectedRevision must be greater than or equal to 0.")
			return
		}

		updates = append(updates, repository.StatUpdate{
			DungeonID:        dungeonUpdate.DungeonID,
			Deaths:           dungeonUpdate.Deaths,
			Yeets:            dungeonUpdate.Yeets,
			ExpectedRevision: dungeonUpdate.ExpectedRevision,
		})
	}

	statRows, err := statsHandler.statsRepository.SetStatsBatch(
		request.Context(),
		setStatsBatchRequest.PlayerID,
		setStatsBatchRequest.SeasonID,
		updates,
	)
	if err != nil {
		var staleRevisionError *repository.StaleRevisionError
		if errors.As(err, &staleRevisionError) {
			WriteJSON(responseWriter, http.StatusConflict, StaleRevisionResponse{
				Error:     "stale_revision",
				Message:   "One or more stats were changed on the server since they were loaded.",
				Conflicts: staleRevisionError.Conflicts,
			})
			return
		}
		writeRepositoryError(responseWriter, err)
		return
	}

	WriteJSON(responseWriter, http.StatusOK, StatsBatchResponse{
		Stats: statRows,
	})
}

func decodeJSONRequest(responseWriter http.ResponseWriter, request *http.Request, destination any) bool {
	request.Body = http.MaxBytesReader(responseWriter, request.Body, maxJSONRequestBodyBytes)
	decoder := json.NewDecoder(request.Body)
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(destination); err != nil {
		var maxBytesError *http.MaxBytesError
		if errors.As(err, &maxBytesError) {
			WriteError(responseWriter, http.StatusRequestEntityTooLarge, "Payload Too Large", fmt.Sprintf("Request body must be at most %d KiB.", maxJSONRequestBodyBytes>>10))
			return false
		}
		WriteError(responseWriter, http.StatusBadRequest, "Bad Request", "Request body must be valid JSON.")
		return false
	}

	return true
}

func validateStatTarget(responseWriter http.ResponseWriter, playerID string, seasonID string, dungeonID string) bool {
	if !isValidUUID(playerID) {
		WriteError(responseWriter, http.StatusBadRequest, "Bad Request", "playerId must be a valid UUID.")
		return false
	}

	if !isValidUUID(seasonID) {
		WriteError(responseWriter, http.StatusBadRequest, "Bad Request", "seasonId must be a valid UUID.")
		return false
	}

	if !isValidUUID(dungeonID) {
		WriteError(responseWriter, http.StatusBadRequest, "Bad Request", "dungeonId must be a valid UUID.")
		return false
	}

	return true
}

func isValidUUID(value string) bool {
	return uuidPattern.MatchString(value)
}

func writeRepositoryError(responseWriter http.ResponseWriter, err error) {
	if errors.Is(err, context.Canceled) {
		WriteError(responseWriter, 499, "Client Closed Request", "The request was canceled.")
		return
	}

	if errors.Is(err, context.DeadlineExceeded) {
		WriteError(responseWriter, http.StatusRequestTimeout, "Request Timeout", "The request timed out.")
		return
	}

	var pgError *pgconn.PgError
	if errors.As(err, &pgError) {
		switch pgError.Code {
		case "22P02":
			WriteError(responseWriter, http.StatusBadRequest, "Bad Request", "A request parameter must be a valid UUID.")
			return
		case "22003":
			WriteError(responseWriter, http.StatusBadRequest, "Bad Request", "A numeric value is out of range.")
			return
		}
	}

	switch {
	case errors.Is(err, repository.ErrNotFound):
		WriteError(responseWriter, http.StatusNotFound, "Not Found", "The requested resource was not found.")
	case errors.Is(err, repository.ErrNegativeStat):
		WriteError(responseWriter, http.StatusBadRequest, "Bad Request", "The resulting stat value cannot be below 0.")
	default:
		repositoryErrorLogf("repository error: %s", describeError(err))
		InternalServerError(responseWriter)
	}
}

// describeError renders an error for server logs. PostgreSQL errors are reduced to
// their SQLSTATE, constraint, and table: their message and detail (and wrapping
// text built from them) can quote row values such as private character GUIDs.
func describeError(err error) string {
	var pgError *pgconn.PgError
	if errors.As(err, &pgError) {
		return fmt.Sprintf(
			"postgres error code=%s constraint=%s table=%s",
			pgError.Code,
			pgError.ConstraintName,
			pgError.TableName,
		)
	}

	return err.Error()
}
