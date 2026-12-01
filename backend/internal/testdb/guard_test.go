package testdb

import (
	"strings"
	"testing"
)

func TestRequireTestMode(t *testing.T) {
	t.Setenv(testModeEnvKey, "")

	if err := RequireTestMode(); err == nil {
		t.Fatal("expected error when test mode is unset")
	}

	t.Setenv(testModeEnvKey, "1")

	if err := RequireTestMode(); err != nil {
		t.Fatalf("expected no error when test mode is 1: %v", err)
	}
}

func TestRequireTestDatabaseName(t *testing.T) {
	for _, name := range []string{"yeetcraft_test", "yeetcraft_fix_b_test"} {
		if err := RequireTestDatabaseName(name); err != nil {
			t.Fatalf("expected %s to pass: %v", name, err)
		}
	}

	for _, name := range []string{"yeetcraft", "postgres", "_test", "prod_testimonials", "yeetcraft_test_copy", "yeetcraft_TEST"} {
		if err := RequireTestDatabaseName(name); err == nil {
			t.Fatalf("expected %q to be refused", name)
		}
	}
}

func TestLoadTestDatabaseConfigRequiresTestMode(t *testing.T) {
	t.Setenv(testModeEnvKey, "")
	t.Setenv("TEST_DATABASE_URL", "postgres://localhost/yeetcraft_test")

	if _, err := LoadTestDatabaseConfig(); err == nil {
		t.Fatal("expected error when test mode is unset")
	}
}

func TestLoadTestDatabaseConfigUsesTestDatabaseURL(t *testing.T) {
	t.Setenv(testModeEnvKey, "1")
	t.Setenv(allowRemoteEnvKey, "")
	t.Setenv("TEST_DATABASE_URL", "postgres://localhost/yeetcraft_test")
	t.Setenv("DATABASE_URL", "postgres://localhost/other")

	databaseConfig, err := LoadTestDatabaseConfig()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if databaseConfig.URL != "postgres://localhost/yeetcraft_test" {
		t.Fatalf("expected TEST_DATABASE_URL to win, got %q", databaseConfig.URL)
	}
}

func TestLoadTestDatabaseConfigNeverFallsBackToDatabaseURL(t *testing.T) {
	t.Setenv(testModeEnvKey, "1")
	t.Setenv("TEST_DATABASE_URL", "")
	t.Setenv("DATABASE_URL", "postgres://localhost/yeetcraft_test")

	if databaseConfig, err := LoadTestDatabaseConfig(); err == nil {
		t.Fatalf("expected an error without TEST_DATABASE_URL, got config %q", databaseConfig.URL)
	}
}

func TestLoadTestDatabaseConfigRefusesRemoteHosts(t *testing.T) {
	t.Setenv(testModeEnvKey, "1")
	t.Setenv(allowRemoteEnvKey, "")

	remote := []string{
		"postgres://postgres:secret@db.example.com:5432/yeetcraft_test",
		"postgresql://postgres.ref:secret@aws-0-eu.pooler.supabase.com:6543/yeetcraft_test",
		"postgres://10.0.0.5/yeetcraft_test",
		"postgres://127.0.0.1,db.example.com/yeetcraft_test",
		"host=db.example.com dbname=yeetcraft_test",
		"postgres://localhost.example.com/yeetcraft_test",
	}
	for _, databaseURL := range remote {
		t.Setenv("TEST_DATABASE_URL", databaseURL)
		_, err := LoadTestDatabaseConfig()
		if err == nil {
			t.Fatalf("expected %q to be refused", databaseURL)
		}
		if strings.Contains(err.Error(), "secret") {
			t.Fatalf("guard error must not echo credentials: %v", err)
		}
	}

	t.Setenv(allowRemoteEnvKey, "1")
	t.Setenv("TEST_DATABASE_URL", remote[0])
	if _, err := LoadTestDatabaseConfig(); err != nil {
		t.Fatalf("%s=1 must allow a remote test database: %v", allowRemoteEnvKey, err)
	}
}

func TestLoadTestDatabaseConfigAllowsLoopbackHosts(t *testing.T) {
	t.Setenv(testModeEnvKey, "1")
	t.Setenv(allowRemoteEnvKey, "")

	for _, databaseURL := range []string{
		"postgres://postgres@127.0.0.1:55432/yeetcraft_test?sslmode=disable",
		"postgres://localhost/yeetcraft_test",
		"postgres://LOCALHOST/yeetcraft_test",
		"postgres://db.localhost/yeetcraft_test",
		"postgres://[::1]:5432/yeetcraft_test",
		"postgres://127.0.0.2/yeetcraft_test",
		"host=/var/run/postgresql dbname=yeetcraft_test",
	} {
		t.Setenv("TEST_DATABASE_URL", databaseURL)
		if _, err := LoadTestDatabaseConfig(); err != nil {
			t.Fatalf("expected %q to be allowed: %v", databaseURL, err)
		}
	}
}

func TestLoadTestDatabaseConfigRefusesUnparseableURLWithoutEchoingIt(t *testing.T) {
	t.Setenv(testModeEnvKey, "1")
	t.Setenv(allowRemoteEnvKey, "")
	t.Setenv("TEST_DATABASE_URL", "postgres://user:secret@%zz/yeetcraft_test")

	_, err := LoadTestDatabaseConfig()
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("expected a parse refusal without credentials, got %v", err)
	}
}

func TestSplitSQLStatementsSkipsComments(t *testing.T) {
	statements := splitSQLStatements(`
-- comment
select 1;

insert into seasons (id) values ('x');
`)

	if len(statements) != 2 {
		t.Fatalf("expected 2 statements, got %d: %#v", len(statements), statements)
	}
}

func TestSplitSQLStatementsKeepsDollarQuotedBodies(t *testing.T) {
	statements := splitSQLStatements(`
create function check_cell() returns trigger
language plpgsql
as $$
begin
  -- body comment stays
  if 1 > 0 then
    raise exception 'negative';
  end if;
  return null;
end;
$$;

do $$ begin perform 1; end $$;
select 2;
`)

	if len(statements) != 3 {
		t.Fatalf("expected 3 statements, got %d: %#v", len(statements), statements)
	}
	if !strings.Contains(statements[0], "return null;") || !strings.HasSuffix(statements[0], "$$;") {
		t.Fatalf("function body was split: %q", statements[0])
	}
	if !strings.Contains(statements[0], "-- body comment stays") {
		t.Fatalf("comments inside a body must be kept: %q", statements[0])
	}
}

func TestRequireIntegrationTestDatabaseURL(t *testing.T) {
	t.Setenv(testModeEnvKey, "")
	t.Setenv("TEST_DATABASE_URL", "postgres://localhost/yeetcraft_test")

	if err := RequireIntegrationTestDatabaseURL(); err == nil {
		t.Fatal("expected error when test mode is unset")
	}

	t.Setenv(testModeEnvKey, "1")
	t.Setenv("TEST_DATABASE_URL", "")

	if err := RequireIntegrationTestDatabaseURL(); err == nil {
		t.Fatal("expected error when TEST_DATABASE_URL is unset")
	}
}

func TestBaselineStatsCount(t *testing.T) {
	if len(BaselineStats) != 8 {
		t.Fatalf("expected 8 baseline stat rows, got %d", len(BaselineStats))
	}
}

func TestSeededCharactersCount(t *testing.T) {
	if len(SeededCharacters) != 7 {
		t.Fatalf("expected 7 seeded characters, got %d", len(SeededCharacters))
	}
}

func TestSeededDungeonChallengeMapIDs(t *testing.T) {
	if DungeonAlphaChallengeMapID != 9001 || DungeonBetaChallengeMapID != 9002 {
		t.Fatalf(
			"expected synthetic testdb map IDs 9001/9002, got %d/%d",
			DungeonAlphaChallengeMapID,
			DungeonBetaChallengeMapID,
		)
	}
	if DungeonAlphaChallengeMapID == DungeonBetaChallengeMapID {
		t.Fatal("expected seeded dungeon challenge_map_id values to be unique")
	}
}

func TestApplicationTablesIncludesCharacters(t *testing.T) {
	tables := ApplicationTables()
	if !containsString(tables, "characters") {
		t.Fatalf("expected ApplicationTables to include characters, got %#v", tables)
	}
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
