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
	if err := RequireTestDatabaseName("yeetcraft_test"); err != nil {
		t.Fatalf("expected yeetcraft_test to pass: %v", err)
	}

	if err := RequireTestDatabaseName("yeetcraft"); err == nil {
		t.Fatal("expected yeetcraft without _test to fail")
	}
}

func TestLoadTestDatabaseConfigRequiresTestMode(t *testing.T) {
	t.Setenv(testModeEnvKey, "")
	t.Setenv("TEST_DATABASE_URL", "postgres://localhost/yeetcraft_test")

	if _, err := LoadTestDatabaseConfig(); err == nil {
		t.Fatal("expected error when test mode is unset")
	}
}

func TestLoadTestDatabaseConfigPrefersTestDatabaseURL(t *testing.T) {
	t.Setenv(testModeEnvKey, "1")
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
