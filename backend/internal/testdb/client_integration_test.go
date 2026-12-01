//go:build integration

package testdb

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// A SQL file that fails part-way must leave nothing behind (Y2-10).
func TestExecuteSQLFilesRollsBackOnFailure(t *testing.T) {
	ctx := context.Background()
	client, err := NewIntegrationClient(ctx)
	if err != nil {
		t.Fatalf("NewIntegrationClient: %v", err)
	}
	defer client.Close()

	directory := t.TempDir()
	first := filepath.Join(directory, "first.sql")
	second := filepath.Join(directory, "second.sql")
	if err := os.WriteFile(first, []byte("create table testdb_tx_probe_one (id int);\n"), 0o600); err != nil {
		t.Fatalf("write sql: %v", err)
	}
	if err := os.WriteFile(second, []byte("create table testdb_tx_probe_two (id int);\nselect 1 / 0;\n"), 0o600); err != nil {
		t.Fatalf("write sql: %v", err)
	}

	if err := client.executeSQLFiles(ctx, first, second); err == nil {
		t.Fatal("expected the division by zero to fail the files")
	}

	for _, table := range []string{"testdb_tx_probe_one", "testdb_tx_probe_two"} {
		var exists bool
		if err := client.pool.QueryRow(ctx, `select to_regclass($1) is not null`, "public."+table).Scan(&exists); err != nil {
			t.Fatalf("check %s: %v", table, err)
		}
		if exists {
			_, _ = client.pool.Exec(ctx, "drop table if exists public."+table)
			t.Fatalf("%s must have been rolled back", table)
		}
	}
}
