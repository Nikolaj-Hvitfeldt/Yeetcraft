package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"yeetcraft/backend/internal/handler"
	"yeetcraft/backend/internal/repository"
)

// Every Phase 5 review route, reads included, sits behind the browser API_KEY.

type countingReviewRepository struct {
	calls int
}

func (fake *countingReviewRepository) ListDeathEvents(context.Context, repository.DeathEventFilter) (repository.DeathEventPage, error) {
	fake.calls++
	return repository.DeathEventPage{Events: []repository.DeathEventView{}}, nil
}

func (fake *countingReviewRepository) GetDeathEvent(context.Context, string) (repository.DeathEventView, error) {
	fake.calls++
	return repository.DeathEventView{}, nil
}

func (fake *countingReviewRepository) ListReviewItems(context.Context, repository.ReviewItemFilter) (repository.ReviewQueue, error) {
	fake.calls++
	return repository.ReviewQueue{}, nil
}

func (fake *countingReviewRepository) ReprocessReviewItems(context.Context, []string) ([]repository.ReprocessResult, error) {
	fake.calls++
	return []repository.ReprocessResult{}, nil
}

func (fake *countingReviewRepository) AssignReviewCharacter(context.Context, string, string) ([]repository.ReprocessResult, error) {
	fake.calls++
	return []repository.ReprocessResult{}, nil
}

func (fake *countingReviewRepository) AssignReviewDungeon(context.Context, string, string) ([]repository.ReprocessResult, error) {
	fake.calls++
	return []repository.ReprocessResult{}, nil
}

const reviewTestUUID = "55555555-5555-4555-8555-555555555555"

var reviewRoutes = []struct {
	method string
	path   string
	body   string
}{
	{http.MethodGet, "/api/death-events", ""},
	{http.MethodGet, "/api/death-events/" + reviewTestUUID, ""},
	{http.MethodGet, "/api/review-items", ""},
	{http.MethodPost, "/api/review-items/reprocess", `{}`},
	{http.MethodPost, "/api/review-items/" + reviewTestUUID + "/assign-character", `{"characterId":"` + reviewTestUUID + `"}`},
	{http.MethodPost, "/api/review-items/" + reviewTestUUID + "/assign-dungeon", `{"dungeonId":"` + reviewTestUUID + `"}`},
}

func newReviewAuthRouter(configuredAPIKey string) (*chi.Mux, *countingReviewRepository) {
	fake := &countingReviewRepository{}
	router := chi.NewRouter()
	handler.RegisterReviewRoutes(router.With(APIKey(configuredAPIKey)), handler.NewReviewHandler(fake))
	return router, fake
}

func TestReviewRoutesRequireAPIKey(t *testing.T) {
	for _, route := range reviewRoutes {
		t.Run(route.method+" "+route.path, func(t *testing.T) {
			cases := []struct {
				name       string
				configured string
				header     func(*http.Request)
				status     int
			}{
				{"no credential", testAPIKey, func(*http.Request) {}, http.StatusUnauthorized},
				{"wrong key", testAPIKey, func(request *http.Request) { request.Header.Set(headerAPIKey, "wrong") }, http.StatusUnauthorized},
				{"query token is not accepted", testAPIKey, func(*http.Request) {}, http.StatusUnauthorized},
				{"server key missing fails closed", "", func(request *http.Request) { request.Header.Set(headerAPIKey, testAPIKey) }, http.StatusServiceUnavailable},
				{"X-API-Key", testAPIKey, func(request *http.Request) { request.Header.Set(headerAPIKey, testAPIKey) }, http.StatusOK},
				{"Bearer", testAPIKey, func(request *http.Request) { request.Header.Set("Authorization", "Bearer "+testAPIKey) }, http.StatusOK},
			}
			for _, testCase := range cases {
				router, fake := newReviewAuthRouter(testCase.configured)
				target := route.path
				if testCase.name == "query token is not accepted" {
					separator := "?"
					if strings.Contains(target, "?") {
						separator = "&"
					}
					target += separator + "token=" + testAPIKey
				}
				request := httptest.NewRequest(route.method, target, strings.NewReader(route.body))
				request.Header.Set("Content-Type", "application/json")
				testCase.header(request)
				recorder := httptest.NewRecorder()
				router.ServeHTTP(recorder, request)
				if recorder.Code != testCase.status {
					t.Fatalf("%s: expected %d, got %d (%s)", testCase.name, testCase.status, recorder.Code, recorder.Body.String())
				}
				if (testCase.status == http.StatusOK) != (fake.calls == 1) {
					t.Fatalf("%s: repository calls = %d", testCase.name, fake.calls)
				}
			}
		})
	}
}
