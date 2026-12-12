//go:build integration

// Package testutil starts throwaway dependencies for integration tests.
package testutil

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
)

const PostgresImage = "postgres:17-alpine"

// PostgresURLEnv names a Postgres superuser DSN to use instead of starting a container: a CI job
// that runs Postgres as a service, where the job cannot start containers. Each StartPostgres then
// gets a database of its own on that server, dropped when the test ends.
const PostgresURLEnv = "TEST_POSTGRES_URL"

// StartPostgres runs a disposable Postgres and returns its DSN.
func StartPostgres(t *testing.T) string {
	t.Helper()
	if server := os.Getenv(PostgresURLEnv); server != "" {
		return createDatabase(t, server)
	}
	ctx := context.Background()
	ctr, err := postgres.Run(ctx, PostgresImage,
		postgres.WithDatabase("superwitness"), postgres.WithUsername("sw"), postgres.WithPassword("sw"),
		postgres.BasicWaitStrategies())
	if err != nil {
		t.Fatalf("start postgres: %v", err)
	}
	t.Cleanup(func() { _ = testcontainers.TerminateContainer(ctr) })
	dsn, err := ctr.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	return dsn
}

// createDatabase makes a uniquely named database on a shared server and drops it, with any
// connection the test left open, when the test ends.
func createDatabase(t *testing.T, server string) string {
	t.Helper()
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	name := "sw_test_" + hex.EncodeToString(b)
	adminExec(t, server, "CREATE DATABASE "+name)
	t.Cleanup(func() { adminExec(t, server, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)") })
	return withDB(t, server, name)
}

// adminExec runs statements, in order, over a connection of their own to the server's postgres database.
func adminExec(t *testing.T, server string, stmts ...string) {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, withDB(t, server, "postgres"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	for _, stmt := range stmts {
		exec(t, conn, stmt)
	}
}
