package testdb

import (
	"fmt"
	"net"
	"os"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"

	"yeetcraft/backend/internal/config"
)

const (
	testModeEnvKey       = "YEETCRAFT_TEST_MODE"
	testDatabaseURLKey   = "TEST_DATABASE_URL"
	allowRemoteEnvKey    = "YEETCRAFT_TEST_ALLOW_REMOTE"
	testDatabaseNameTail = "_test"
)

var applicationTables = []string{
	"seasons",
	"players",
	"characters",
	"dungeons",
	"season_dungeons",
	"player_dungeon_stats",
	"stat_adjustments",
	"companion_ingest_batches",
	"companion_runs",
	"death_events",
	"death_event_causes",
	"companion_review_items",
	"death_event_corrections",
	"encounters",
	"spell_names",
	"creature_names",
}

// GuardError indicates a failed test-environment guard.
type GuardError struct {
	Message string
}

func (guardError GuardError) Error() string {
	return guardError.Message
}

// RequireTestMode returns an error when YEETCRAFT_TEST_MODE is not exactly "1".
func RequireTestMode() error {
	if os.Getenv(testModeEnvKey) != "1" {
		return GuardError{Message: fmt.Sprintf("%s must be set to 1 for test database commands", testModeEnvKey)}
	}

	return nil
}

// LoadTestDatabaseConfig returns database config from TEST_DATABASE_URL only. It
// never falls back to DATABASE_URL (which may point at a hosted database), and it
// refuses non-loopback hosts unless YEETCRAFT_TEST_ALLOW_REMOTE=1.
func LoadTestDatabaseConfig() (config.DatabaseConfig, error) {
	if err := RequireTestMode(); err != nil {
		return config.DatabaseConfig{}, err
	}

	testDatabaseURL := strings.TrimSpace(os.Getenv(testDatabaseURLKey))
	if testDatabaseURL == "" {
		return config.DatabaseConfig{}, GuardError{
			Message: testDatabaseURLKey + " must be set for test database commands (DATABASE_URL is never used)",
		}
	}

	if err := RequireLocalTestDatabaseHost(testDatabaseURL); err != nil {
		return config.DatabaseConfig{}, err
	}

	return config.DatabaseConfig{URL: testDatabaseURL}, nil
}

// RequireLocalTestDatabaseHost refuses a connection string whose hosts (including
// fallbacks) are not loopback: localhost, *.localhost, 127.0.0.0/8, ::1, or a Unix
// socket directory. YEETCRAFT_TEST_ALLOW_REMOTE=1 lifts this for a deliberate
// remote test database (for example a CI service container).
func RequireLocalTestDatabaseHost(databaseURL string) error {
	if os.Getenv(allowRemoteEnvKey) == "1" {
		return nil
	}

	parsed, err := pgconn.ParseConfig(databaseURL)
	if err != nil {
		// The parse error can echo the connection string; never surface it.
		return GuardError{Message: testDatabaseURLKey + " is not a valid PostgreSQL connection string"}
	}

	hosts := []string{parsed.Host}
	for _, fallback := range parsed.Fallbacks {
		hosts = append(hosts, fallback.Host)
	}

	for _, host := range hosts {
		if !isLoopbackHost(host) {
			return GuardError{
				Message: fmt.Sprintf(
					"refusing to run test database command against non-loopback host %q; set %s=1 to allow a remote test database",
					host,
					allowRemoteEnvKey,
				),
			}
		}
	}

	return nil
}

func isLoopbackHost(host string) bool {
	if strings.HasPrefix(host, "/") {
		return true
	}

	normalized := strings.ToLower(strings.TrimSuffix(host, "."))
	if normalized == "localhost" || strings.HasSuffix(normalized, ".localhost") {
		return true
	}

	ip := net.ParseIP(strings.Trim(normalized, "[]"))
	return ip != nil && ip.IsLoopback()
}

// RequireTestDatabaseName returns an error unless the connected database name ends
// in "_test" (so "prod_testimonials" or "staging_test_copy" are refused).
func RequireTestDatabaseName(databaseName string) error {
	if len(databaseName) <= len(testDatabaseNameTail) || !strings.HasSuffix(databaseName, testDatabaseNameTail) {
		return GuardError{
			Message: fmt.Sprintf(
				"refusing to run test database command against %q: database name must end in %s",
				databaseName,
				testDatabaseNameTail,
			),
		}
	}

	return nil
}

// ApplicationTables lists Yeetcraft tables used to detect an initialized schema.
func ApplicationTables() []string {
	return append([]string(nil), applicationTables...)
}
