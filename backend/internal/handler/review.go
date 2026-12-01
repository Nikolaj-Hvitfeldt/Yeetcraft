package handler

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"yeetcraft/backend/internal/repository"
)

// Website review routes (Phase 5). Every route here is editor-only and mounted
// behind the browser API_KEY middleware, reads included: the review queue carries
// raw character GUIDs, and the event feed includes ignored events and correction
// audit, which are editor data rather than public leaderboard data.

const (
	ReviewCodeCharacterHasGUID     = "character_guid_conflict"
	ReviewCodeGUIDAlreadyAssigned  = "guid_already_assigned"
	ReviewCodeDungeonHasMapID      = "dungeon_map_conflict"
	ReviewCodeMapIDAlreadyAssigned = "map_id_already_assigned"
	maxReprocessItemIDs            = 500
)

type ReviewRepository interface {
	ListDeathEvents(ctx context.Context, filter repository.DeathEventFilter) (repository.DeathEventPage, error)
	GetDeathEvent(ctx context.Context, eventID string) (repository.DeathEventView, error)
	ListReviewItems(ctx context.Context, filter repository.ReviewItemFilter) (repository.ReviewQueue, error)
	ReprocessReviewItems(ctx context.Context, itemIDs []string) ([]repository.ReprocessResult, error)
	AssignReviewCharacter(ctx context.Context, itemID string, characterID string) ([]repository.ReprocessResult, error)
	AssignReviewDungeon(ctx context.Context, itemID string, dungeonID string) ([]repository.ReprocessResult, error)
}

type ReviewHandler struct {
	reviewRepository ReviewRepository
}

func NewReviewHandler(reviewRepository ReviewRepository) ReviewHandler {
	return ReviewHandler{reviewRepository: reviewRepository}
}

// RegisterReviewRoutes mounts the review routes on a router that already applies
// the API_KEY middleware. Shared by the server and the auth tests.
func RegisterReviewRoutes(router chi.Router, reviewHandler ReviewHandler) {
	router.Get("/api/death-events", reviewHandler.ListDeathEvents)
	router.Get("/api/death-events/{eventId}", reviewHandler.GetDeathEvent)
	router.Get("/api/review-items", reviewHandler.ListReviewItems)
	router.Post("/api/review-items/reprocess", reviewHandler.Reprocess)
	router.Post("/api/review-items/{itemId}/assign-character", reviewHandler.AssignCharacter)
	router.Post("/api/review-items/{itemId}/assign-dungeon", reviewHandler.AssignDungeon)
}

type DeathEventResponse struct {
	Event repository.DeathEventView `json:"event"`
}

type ReprocessRequest struct {
	ReviewItemIDs []string `json:"reviewItemIds"`
}

type AssignCharacterRequest struct {
	CharacterID string `json:"characterId"`
}

type AssignDungeonRequest struct {
	DungeonID string `json:"dungeonId"`
}

type ReprocessResponse struct {
	Results []repository.ReprocessResult `json:"results"`
}

// ListDeathEvents serves GET /api/death-events.
func (reviewHandler ReviewHandler) ListDeathEvents(responseWriter http.ResponseWriter, request *http.Request) {
	query := request.URL.Query()
	filter := repository.DeathEventFilter{
		SeasonID:  strings.TrimSpace(query.Get("seasonId")),
		PlayerID:  strings.TrimSpace(query.Get("playerId")),
		DungeonID: strings.TrimSpace(query.Get("dungeonId")),
		Category:  strings.TrimSpace(query.Get("category")),
	}
	for name, value := range map[string]string{"seasonId": filter.SeasonID, "playerId": filter.PlayerID, "dungeonId": filter.DungeonID} {
		if value != "" && !isValidUUID(value) {
			WriteError(responseWriter, http.StatusBadRequest, "Bad Request", name+" must be a valid UUID.")
			return
		}
	}
	filter.SeasonID = strings.ToLower(filter.SeasonID)
	filter.PlayerID = strings.ToLower(filter.PlayerID)
	filter.DungeonID = strings.ToLower(filter.DungeonID)
	if filter.Category != "" && !repository.IsValidCategory(filter.Category) {
		WriteError(responseWriter, http.StatusBadRequest, "Bad Request", "category must be death, yeet, or ignored.")
		return
	}

	limit, ok := parseLimit(responseWriter, query.Get("limit"), repository.MaxDeathEventLimit)
	if !ok {
		return
	}
	filter.Limit = limit

	if before := strings.TrimSpace(query.Get("before")); before != "" {
		cursor, err := repository.DecodeEventCursor(before)
		if err != nil {
			WriteError(responseWriter, http.StatusBadRequest, "Bad Request", "before must be a cursor returned by this route.")
			return
		}
		filter.Before = &cursor
	}

	page, err := reviewHandler.reviewRepository.ListDeathEvents(request.Context(), filter)
	if err != nil {
		writeRepositoryError(responseWriter, err)
		return
	}
	WriteJSON(responseWriter, http.StatusOK, page)
}

// GetDeathEvent serves GET /api/death-events/{eventId}.
func (reviewHandler ReviewHandler) GetDeathEvent(responseWriter http.ResponseWriter, request *http.Request) {
	eventID := chi.URLParam(request, "eventId")
	if !isValidUUID(eventID) {
		WriteError(responseWriter, http.StatusBadRequest, "Bad Request", "eventId must be a valid UUID.")
		return
	}
	event, err := reviewHandler.reviewRepository.GetDeathEvent(request.Context(), strings.ToLower(eventID))
	if err != nil {
		writeRepositoryError(responseWriter, err)
		return
	}
	WriteJSON(responseWriter, http.StatusOK, DeathEventResponse{Event: event})
}

// ListReviewItems serves GET /api/review-items.
func (reviewHandler ReviewHandler) ListReviewItems(responseWriter http.ResponseWriter, request *http.Request) {
	query := request.URL.Query()
	status := strings.TrimSpace(query.Get("status"))
	if status != "" && !repository.IsValidReviewStatus(status) {
		WriteError(responseWriter, http.StatusBadRequest, "Bad Request", "status must be open, resolved, or all.")
		return
	}
	limit, ok := parseLimit(responseWriter, query.Get("limit"), repository.MaxReviewItemLimit)
	if !ok {
		return
	}

	queue, err := reviewHandler.reviewRepository.ListReviewItems(request.Context(), repository.ReviewItemFilter{Status: status, Limit: limit})
	if err != nil {
		writeRepositoryError(responseWriter, err)
		return
	}
	WriteJSON(responseWriter, http.StatusOK, queue)
}

// Reprocess serves POST /api/review-items/reprocess.
func (reviewHandler ReviewHandler) Reprocess(responseWriter http.ResponseWriter, request *http.Request) {
	var body ReprocessRequest
	if !decodeJSONRequest(responseWriter, request, &body) {
		return
	}
	if len(body.ReviewItemIDs) > maxReprocessItemIDs {
		WriteError(responseWriter, http.StatusBadRequest, "Bad Request", "reviewItemIds may list at most 500 items.")
		return
	}
	itemIDs := make([]string, 0, len(body.ReviewItemIDs))
	for _, itemID := range body.ReviewItemIDs {
		if !isValidUUID(itemID) {
			WriteError(responseWriter, http.StatusBadRequest, "Bad Request", "reviewItemIds must contain valid UUIDs.")
			return
		}
		itemIDs = append(itemIDs, strings.ToLower(itemID))
	}

	results, err := reviewHandler.reviewRepository.ReprocessReviewItems(request.Context(), itemIDs)
	if err != nil {
		writeReviewError(responseWriter, err)
		return
	}
	logReprocess("reprocess", results)
	WriteJSON(responseWriter, http.StatusOK, ReprocessResponse{Results: results})
}

// AssignCharacter serves POST /api/review-items/{itemId}/assign-character.
func (reviewHandler ReviewHandler) AssignCharacter(responseWriter http.ResponseWriter, request *http.Request) {
	itemID := chi.URLParam(request, "itemId")
	if !isValidUUID(itemID) {
		WriteError(responseWriter, http.StatusBadRequest, "Bad Request", "itemId must be a valid UUID.")
		return
	}
	var body AssignCharacterRequest
	if !decodeJSONRequest(responseWriter, request, &body) {
		return
	}
	if !isValidUUID(body.CharacterID) {
		WriteError(responseWriter, http.StatusBadRequest, "Bad Request", "characterId must be a valid UUID.")
		return
	}

	results, err := reviewHandler.reviewRepository.AssignReviewCharacter(request.Context(), strings.ToLower(itemID), strings.ToLower(body.CharacterID))
	if err != nil {
		writeReviewError(responseWriter, err)
		return
	}
	logReprocess("assign character", results)
	WriteJSON(responseWriter, http.StatusOK, ReprocessResponse{Results: results})
}

// AssignDungeon serves POST /api/review-items/{itemId}/assign-dungeon.
func (reviewHandler ReviewHandler) AssignDungeon(responseWriter http.ResponseWriter, request *http.Request) {
	itemID := chi.URLParam(request, "itemId")
	if !isValidUUID(itemID) {
		WriteError(responseWriter, http.StatusBadRequest, "Bad Request", "itemId must be a valid UUID.")
		return
	}
	var body AssignDungeonRequest
	if !decodeJSONRequest(responseWriter, request, &body) {
		return
	}
	if !isValidUUID(body.DungeonID) {
		WriteError(responseWriter, http.StatusBadRequest, "Bad Request", "dungeonId must be a valid UUID.")
		return
	}

	results, err := reviewHandler.reviewRepository.AssignReviewDungeon(request.Context(), strings.ToLower(itemID), strings.ToLower(body.DungeonID))
	if err != nil {
		writeReviewError(responseWriter, err)
		return
	}
	logReprocess("assign dungeon", results)
	WriteJSON(responseWriter, http.StatusOK, ReprocessResponse{Results: results})
}

func parseLimit(responseWriter http.ResponseWriter, raw string, maxLimit int) (int, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, true
	}
	limit, err := strconv.Atoi(raw)
	if err != nil || limit < 1 || limit > maxLimit {
		WriteError(responseWriter, http.StatusBadRequest, "Bad Request", "limit must be an integer from 1 to "+strconv.Itoa(maxLimit)+".")
		return 0, false
	}
	return limit, true
}

// logReprocess records outcome counts only: no GUIDs, payloads, or credentials.
func logReprocess(operation string, results []repository.ReprocessResult) {
	counts := map[string]int{}
	for _, result := range results {
		counts[result.Outcome]++
	}
	log.Printf(
		"review %s: items=%d accepted=%d duplicate=%d needs_review=%d rejected=%d",
		operation,
		len(results),
		counts[repository.OutcomeAccepted],
		counts[repository.OutcomeDuplicate],
		counts[repository.OutcomeNeedsReview],
		counts[repository.OutcomeRejected],
	)
}

func writeReviewError(responseWriter http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, repository.ErrReviewItemNotFound):
		WriteError(responseWriter, http.StatusNotFound, "Not Found", "The review item was not found.")
	case errors.Is(err, repository.ErrCharacterNotFound):
		WriteError(responseWriter, http.StatusNotFound, "Not Found", "The character was not found.")
	case errors.Is(err, repository.ErrDungeonNotFound):
		WriteError(responseWriter, http.StatusNotFound, "Not Found", "The dungeon was not found.")
	case errors.Is(err, repository.ErrCharacterHasGUID):
		WriteError(responseWriter, http.StatusConflict, ReviewCodeCharacterHasGUID, "That character is already linked to a different in-game character.")
	case errors.Is(err, repository.ErrGUIDAlreadyAssigned):
		WriteError(responseWriter, http.StatusConflict, ReviewCodeGUIDAlreadyAssigned, "This in-game character is already linked to another character. Re-check the item instead.")
	case errors.Is(err, repository.ErrDungeonHasMapID):
		WriteError(responseWriter, http.StatusConflict, ReviewCodeDungeonHasMapID, "That dungeon is already linked to a different challenge map.")
	case errors.Is(err, repository.ErrMapIDAlreadyAssigned):
		WriteError(responseWriter, http.StatusConflict, ReviewCodeMapIDAlreadyAssigned, "This challenge map is already linked to another dungeon. Re-check the item instead.")
	case errors.Is(err, repository.ErrEventIDConflict):
		WriteError(responseWriter, http.StatusConflict, "event_id_conflict", "A held event conflicts with a stored event. Nothing was changed.")
	case errors.Is(err, repository.ErrNegativeAggregate):
		WriteError(responseWriter, http.StatusConflict, CorrectionCodeNegativeAggregate, "Accepting the held events would make a displayed total negative. Nothing was changed.")
	default:
		writeRepositoryError(responseWriter, err)
	}
}
