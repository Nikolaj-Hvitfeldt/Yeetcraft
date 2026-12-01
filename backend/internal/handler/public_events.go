package handler

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/go-chi/chi/v5"

	"yeetcraft/backend/internal/repository"
)

// Public event routes (Phase 7). Unauthenticated reads; the repository never
// selects GUIDs, ignored events, or held uploads (see public_events.go there).

type PublicEventsRepository interface {
	ListPublicDeaths(ctx context.Context, filter repository.PublicEventFilter) (repository.PublicDeathPage, error)
	ListPublicRuns(ctx context.Context, filter repository.PublicEventFilter) (repository.PublicRunPage, error)
	GetNemesisBoss(ctx context.Context, playerID string, seasonID string) (repository.NemesisBossResult, error)
}

type PublicEventsHandler struct {
	publicRepository PublicEventsRepository
}

func NewPublicEventsHandler(publicRepository PublicEventsRepository) PublicEventsHandler {
	return PublicEventsHandler{publicRepository: publicRepository}
}

// RegisterPublicEventRoutes mounts the public event reads (no auth middleware).
func RegisterPublicEventRoutes(router chi.Router, publicHandler PublicEventsHandler) {
	router.Get("/api/deaths", publicHandler.ListDeaths)
	router.Get("/api/runs", publicHandler.ListRuns)
	router.Get("/api/players/{playerId}/nemesis-boss", publicHandler.NemesisBoss)
}

// parsePublicEventFilter validates seasonId, playerId, dungeonId, (runId), limit,
// and before. It writes a 400 and returns false on invalid input.
func parsePublicEventFilter(responseWriter http.ResponseWriter, query url.Values, allowRun bool) (repository.PublicEventFilter, bool) {
	filter := repository.PublicEventFilter{
		SeasonID:  strings.TrimSpace(query.Get("seasonId")),
		PlayerID:  strings.TrimSpace(query.Get("playerId")),
		DungeonID: strings.TrimSpace(query.Get("dungeonId")),
	}
	ids := []struct {
		name  string
		value *string
	}{
		{"seasonId", &filter.SeasonID},
		{"playerId", &filter.PlayerID},
		{"dungeonId", &filter.DungeonID},
	}
	if allowRun {
		filter.RunID = strings.TrimSpace(query.Get("runId"))
		ids = append(ids, struct {
			name  string
			value *string
		}{"runId", &filter.RunID})
	}
	for _, id := range ids {
		if *id.value == "" {
			continue
		}
		if !isValidUUID(*id.value) {
			WriteError(responseWriter, http.StatusBadRequest, "Bad Request", id.name+" must be a valid UUID.")
			return repository.PublicEventFilter{}, false
		}
		*id.value = strings.ToLower(*id.value)
	}

	limit, ok := parseLimit(responseWriter, query.Get("limit"), repository.MaxPublicEventLimit)
	if !ok {
		return repository.PublicEventFilter{}, false
	}
	filter.Limit = limit

	if before := strings.TrimSpace(query.Get("before")); before != "" {
		cursor, err := repository.DecodeEventCursor(before)
		if err != nil {
			WriteError(responseWriter, http.StatusBadRequest, "Bad Request", "before must be a cursor returned by this route.")
			return repository.PublicEventFilter{}, false
		}
		filter.Before = &cursor
	}
	return filter, true
}

// ListDeaths serves GET /api/deaths.
func (publicHandler PublicEventsHandler) ListDeaths(responseWriter http.ResponseWriter, request *http.Request) {
	filter, ok := parsePublicEventFilter(responseWriter, request.URL.Query(), true)
	if !ok {
		return
	}
	page, err := publicHandler.publicRepository.ListPublicDeaths(request.Context(), filter)
	if err != nil {
		writeRepositoryError(responseWriter, err)
		return
	}
	WriteJSON(responseWriter, http.StatusOK, page)
}

// ListRuns serves GET /api/runs.
func (publicHandler PublicEventsHandler) ListRuns(responseWriter http.ResponseWriter, request *http.Request) {
	filter, ok := parsePublicEventFilter(responseWriter, request.URL.Query(), false)
	if !ok {
		return
	}
	page, err := publicHandler.publicRepository.ListPublicRuns(request.Context(), filter)
	if err != nil {
		writeRepositoryError(responseWriter, err)
		return
	}
	WriteJSON(responseWriter, http.StatusOK, page)
}

// NemesisBoss serves GET /api/players/{playerId}/nemesis-boss.
func (publicHandler PublicEventsHandler) NemesisBoss(responseWriter http.ResponseWriter, request *http.Request) {
	playerID := chi.URLParam(request, "playerId")
	if !isValidUUID(playerID) {
		WriteError(responseWriter, http.StatusBadRequest, "Bad Request", "playerId must be a valid UUID.")
		return
	}
	seasonID := strings.TrimSpace(request.URL.Query().Get("seasonId"))
	if seasonID != "" && !isValidUUID(seasonID) {
		WriteError(responseWriter, http.StatusBadRequest, "Bad Request", "seasonId must be a valid UUID.")
		return
	}
	result, err := publicHandler.publicRepository.GetNemesisBoss(request.Context(), strings.ToLower(playerID), strings.ToLower(seasonID))
	if err != nil {
		writeRepositoryError(responseWriter, err)
		return
	}
	WriteJSON(responseWriter, http.StatusOK, result)
}
