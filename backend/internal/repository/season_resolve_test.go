package repository

import (
	"testing"
	"time"
)

func TestSeasonCatalogResolve(t *testing.T) {
	const (
		seasonA  = "c3000003-0003-4000-8000-000000000001"
		seasonB  = "c3000003-0003-4000-8000-000000000002"
		dungeonX = "d0000000-0000-4000-8000-000000000001"
		dungeonY = "d0000000-0000-4000-8000-000000000002"
	)
	boundary := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)

	catalog := newSeasonCatalog(
		[]seasonWindow{
			{ID: seasonA, StartsAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), EndsAt: boundary},
			{ID: seasonB, StartsAt: boundary, EndsAt: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)},
		},
		[][2]string{{seasonA, dungeonX}, {seasonB, dungeonX}, {seasonB, dungeonY}},
	)
	hintA := seasonA
	hintB := seasonB
	unknownHint := "c3000003-0003-4000-8000-000000000099"

	cases := []struct {
		name      string
		startedAt time.Time
		dungeonID string
		hint      *string
		expected  string
	}{
		{"inside season A", time.Date(2026, 2, 10, 18, 30, 0, 0, time.UTC), dungeonX, nil, seasonA},
		{"matching hint", time.Date(2026, 2, 10, 18, 30, 0, 0, time.UTC), dungeonX, &hintA, seasonA},
		{"stale hint", time.Date(2026, 2, 10, 18, 30, 0, 0, time.UTC), dungeonX, &hintB, ""},
		{"unknown hint", time.Date(2026, 2, 10, 18, 30, 0, 0, time.UTC), dungeonX, &unknownHint, ""},
		{"start of season B is in B (half-open)", boundary, dungeonX, nil, seasonB},
		{"last microsecond of A", boundary.Add(-time.Microsecond), dungeonX, nil, seasonA},
		{"out-of-pool dungeon in A", time.Date(2026, 2, 10, 0, 0, 0, 0, time.UTC), dungeonY, nil, ""},
		{"dungeon membership never establishes a season alone", time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC), dungeonY, nil, ""},
		{"before every season (gap)", time.Date(2025, 12, 31, 23, 59, 59, 0, time.UTC), dungeonX, nil, ""},
		{"hint without timestamp coverage", time.Date(2028, 1, 1, 0, 0, 0, 0, time.UTC), dungeonX, &hintB, ""},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			seasonID, ok := catalog.resolve(testCase.startedAt, testCase.dungeonID, testCase.hint)
			if testCase.expected == "" {
				if ok {
					t.Fatalf("expected needs_review, got %s", seasonID)
				}
				return
			}
			if !ok || seasonID != testCase.expected {
				t.Fatalf("expected %s, got %q ok=%t", testCase.expected, seasonID, ok)
			}
		})
	}
}

func TestSeasonCatalogOverlapIsContradictory(t *testing.T) {
	const dungeonID = "d0000000-0000-4000-8000-000000000001"
	catalog := newSeasonCatalog(
		[]seasonWindow{
			{ID: "s1", StartsAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), EndsAt: time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)},
			{ID: "s2", StartsAt: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC), EndsAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)},
		},
		[][2]string{{"s1", dungeonID}, {"s2", dungeonID}},
	)

	if seasonID, ok := catalog.resolve(time.Date(2026, 6, 15, 0, 0, 0, 0, time.UTC), dungeonID, nil); ok {
		t.Fatalf("overlapping bounds must need review, got %s", seasonID)
	}
}

func TestToDatabasePrecisionFloorsNanoseconds(t *testing.T) {
	instant := time.Date(2026, 6, 30, 23, 59, 59, 999999999, time.UTC)
	if got := toDatabasePrecision(instant); got.Nanosecond() != 999999000 {
		t.Fatalf("expected floor to microseconds, got %d", got.Nanosecond())
	}
}

func TestAllowedTransitionMatrix(t *testing.T) {
	categories := []string{CategoryDeath, CategoryYeet, CategoryIgnored}
	allowed := 0
	for _, from := range categories {
		for _, to := range categories {
			if IsAllowedTransition(from, to) {
				allowed++
				if from == to {
					t.Fatalf("no-op %s -> %s must not be allowed", from, to)
				}
			}
		}
	}
	if allowed != 6 {
		t.Fatalf("ADR 001 allows exactly six transitions, got %d", allowed)
	}
	if IsAllowedTransition(CategoryDeath, "possible_yeet") || IsAllowedTransition("possible_yeet", CategoryDeath) {
		t.Fatal("unknown categories must not be allowed")
	}
}
