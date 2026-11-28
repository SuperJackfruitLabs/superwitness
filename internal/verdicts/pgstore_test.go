//go:build integration

package verdicts

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pressly/goose/v3"

	"github.com/SuperJackfruitLabs/superwitness/internal/source"
	"github.com/SuperJackfruitLabs/superwitness/internal/testutil"
)

func pgStore(t *testing.T) *PGStore {
	t.Helper()
	dsn := testutil.StartPostgres(t)
	ctx := context.Background()
	if err := Migrate(ctx, dsn); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, dsn); err != nil { // idempotent
		t.Fatalf("second migrate: %v", err)
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return &PGStore{Pool: pool}
}

func TestPGStoreContract(t *testing.T) { storeContract(t, pgStore(t)) }

func TestPGStoreHistoryKeepsTheNewest(t *testing.T) { historyContract(t, pgStore(t)) }

func TestPGStoreKeepsWorkspacesApart(t *testing.T) { isolationContract(t, pgStore(t)) }

func TestPGStoreRefusesNoWorkspace(t *testing.T) { noWorkspaceContract(t, pgStore(t)) }

func TestPGStoreIsAppendOnly(t *testing.T) {
	s := pgStore(t)
	ctx := context.Background()
	storeContract(t, s)
	for _, stmt := range []string{
		`UPDATE verdicts SET comment = 'edited'`,
		`DELETE FROM verdicts`,
		`TRUNCATE verdicts`,
		`UPDATE rubrics SET body = 'edited'`,
		`DELETE FROM rubrics`,
	} {
		_, err := s.Pool.Exec(ctx, stmt)
		if err == nil || !strings.Contains(err.Error(), "append-only") {
			t.Errorf("%s: err = %v", stmt, err)
		}
	}
}

// jsonb refuses a lone surrogate escape, which is why normalize must refuse it first.
func TestPGStoreRejectsLoneSurrogate(t *testing.T) {
	s := pgStore(t)
	v := verdict("vrd_s", "ks", nil, mustNow())
	v.Value = []byte(`{"text":"\ud800"}`)
	if _, _, err := s.Insert(context.Background(), v); err == nil {
		t.Error("jsonb accepted a lone surrogate; the 400 in normalize would then be unnecessary")
	}
	if !hasLoneSurrogate(v.Value) {
		t.Error("normalize's scan does not catch the value Postgres rejects")
	}
}

func TestPGStoreRejectsUnversionedStandard(t *testing.T) {
	s := pgStore(t)
	v := verdict("vrd_x", "kx", nil, mustNow())
	v.Standard = "rubric:press" // no version
	if _, _, err := s.Insert(context.Background(), v); err == nil {
		t.Error("database accepted a standard without a version")
	}
}

func TestPGStorePing(t *testing.T) {
	if st := pgStore(t).Ping(context.Background()); st != source.StatusOK {
		t.Errorf("ping = %s", st)
	}
}

// Postgres stores microseconds; truncating keeps round-trip comparisons equal.
func mustNow() time.Time { return time.Now().UTC().Truncate(time.Microsecond) }

// A database at 0.0.1's schema, holding verdicts and a rubric, upgrades in place.
func TestUpgradeFromFirstRelease(t *testing.T) {
	ctx := context.Background()
	dsn := testutil.StartPostgres(t)
	if err := MigrateTo(ctx, dsn, 1); err != nil {
		t.Fatalf("migrate to 0.0.1's schema: %v", err)
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	var before bool
	if err := pool.QueryRow(ctx, `SELECT to_regclass('public.runs') IS NOT NULL`).Scan(&before); err != nil || before {
		t.Fatalf("runs exists at version 1: %v %v", before, err)
	}
	seedBeforeWorkspaces(t, pool) // leaves verdicts and a rubric behind, as 0.0.1 wrote them
	count := func() (verdictsN, rubricsN int) {
		if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM verdicts), (SELECT count(*) FROM rubrics)`).
			Scan(&verdictsN, &rubricsN); err != nil {
			t.Fatal(err)
		}
		return verdictsN, rubricsN
	}
	v0, r0 := count()

	if err := Migrate(ctx, dsn, ExistingDataWorkspace(wsA)); err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	var after bool
	if err := pool.QueryRow(ctx, `SELECT to_regclass('public.runs') IS NOT NULL`).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if v1, r1 := count(); v0 != 3 || v1 != v0 || r1 != r0 || r0 == 0 || !after {
		t.Errorf("verdicts %d → %d, rubrics %d → %d, runs table %v; want 3 verdicts and the rubrics kept, and the table", v0, v1, r0, r1, after)
	}
	// The generated sort key and the C collation are what the list query relies on.
	var gen, coll string
	if err := pool.QueryRow(ctx, `SELECT
		(SELECT is_generated FROM information_schema.columns WHERE table_name = 'runs' AND column_name = 'sort_at'),
		(SELECT collation_name FROM information_schema.columns WHERE table_name = 'runs' AND column_name = 'external_ref')`).
		Scan(&gen, &coll); err != nil || gen != "ALWAYS" || coll != "C" {
		t.Errorf("sort_at generated = %q, external_ref collation = %q, %v", gen, coll, err)
	}
}

// seedBeforeWorkspaces writes three verdicts (one superseding another) and a rubric with the
// columns every release before workspaces had.
func seedBeforeWorkspaces(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	for _, stmt := range []string{
		`INSERT INTO rubrics (id, version, name, scale, body, created_by) VALUES ('press', 1, 'Press', '{"kind":"score"}', 'text', 'prn_human01')`,
		`INSERT INTO verdicts (id, idempotency_key, kind, subject_kind, subject_ref, judge, judge_kind, standard, value)
			VALUES ('vrd_old1', 'old-1', 'review', 'run', 'superpipeline:brd_01/run_01', 'prn_human01', 'human', 'rubric:press@1', '{"score":0.4}')`,
		`INSERT INTO verdicts (id, idempotency_key, kind, subject_kind, subject_ref, judge, judge_kind, standard, value, supersedes)
			VALUES ('vrd_old2', 'old-2', 'review', 'run', 'superpipeline:brd_01/run_01', 'prn_human01', 'human', 'rubric:press@1', '{"score":0.9}', 'vrd_old1')`,
		`INSERT INTO verdicts (id, idempotency_key, kind, subject_kind, subject_ref, judge, judge_kind, standard, value)
			VALUES ('vrd_old3', 'old-3', 'grader', 'attempt', 'attempt_01', 'prn_grader01', 'agent', 'stage:review', '{"score":1}')`,
	} {
		if _, err := pool.Exec(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
}

// A database that already holds rows is not migrated until the operator says whose they are:
// the migration fails with a message naming the setting, and changes nothing.
func TestWorkspaceMigrationRefusesToGuess(t *testing.T) {
	ctx := context.Background()
	dsn := testutil.StartPostgres(t)
	if err := MigrateTo(ctx, dsn, workspaceMigration-1); err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	seedBeforeWorkspaces(t, pool)
	if _, err := pool.Exec(ctx, `INSERT INTO runs (source, external_ref, status, source_status, reported_at, first_seen_at, updated_at)
		VALUES ('superpipeline', 'brd_01/run_01', 'succeeded', 'completed', now(), now(), now())`); err != nil {
		t.Fatal(err)
	}
	state := func() (version int64, columns int) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT (SELECT max(version_id) FROM goose_db_version),
			(SELECT count(*) FROM information_schema.columns WHERE column_name = 'workspace' AND table_name IN ('runs', 'verdicts', 'rubrics'))`).
			Scan(&version, &columns); err != nil {
			t.Fatal(err)
		}
		return version, columns
	}

	err = Migrate(ctx, dsn)
	if err == nil || !errors.Is(err, ErrExistingDataWorkspace) {
		t.Fatalf("migrating existing rows with no owner named: %v; want ErrExistingDataWorkspace", err)
	}
	for _, want := range []string{ExistingDataWorkspaceEnv, "1 runs, 3 verdicts and 1 rubrics", "nothing was changed"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal %q does not say %q", err, want)
		}
	}
	if v, cols := state(); v != workspaceMigration-1 || cols != 0 {
		t.Fatalf("after the refusal: schema version %d, %d workspace columns; want it untouched at %d", v, cols, workspaceMigration-1)
	}
	if err := Migrate(ctx, dsn, ExistingDataWorkspace("not a workspace'; DROP TABLE runs; --")); err == nil ||
		!strings.Contains(err.Error(), ExistingDataWorkspaceEnv) {
		t.Fatalf("a value that is not a workspace id: %v; want it refused", err)
	}
	if v, cols := state(); v != workspaceMigration-1 || cols != 0 {
		t.Fatalf("after a bad value: schema version %d, %d workspace columns", v, cols)
	}

	// Named, every existing row becomes that workspace's and no other's.
	if err := Migrate(ctx, dsn, ExistingDataWorkspace(wsA)); err != nil {
		t.Fatalf("migrating with the owner named: %v", err)
	}
	if err := Migrate(ctx, dsn); err != nil { // already applied: the setting is no longer needed
		t.Fatalf("migrating again without the setting: %v", err)
	}
	var strays int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM runs WHERE workspace <> $1) + (SELECT count(*) FROM verdicts WHERE workspace <> $1)
		+ (SELECT count(*) FROM rubrics WHERE workspace <> $1)`, wsA).Scan(&strays); err != nil || strays != 0 {
		t.Errorf("%d rows outside the named workspace, %v", strays, err)
	}
	s := &PGStore{Pool: pool}
	if hist, err := s.ListSubject(ctx, wsA, SubjectKey{SubjectRun, "superpipeline:brd_01/run_01"}); err != nil || len(hist) != 2 {
		t.Errorf("the owner's history after the migration: %+v %v; want both old verdicts", hist, err)
	}
	if cur, err := s.ListCurrent(ctx, wsA, []SubjectKey{{SubjectRun, "superpipeline:brd_01/run_01"}, {SubjectAttempt, "attempt_01"}}); err != nil ||
		len(cur) != 2 || cur[0].ID != "vrd_old2" {
		t.Errorf("the owner's current verdicts: %+v %v", cur, err)
	}
	if ok, err := s.RubricExists(ctx, wsA, "press", 1); err != nil || !ok {
		t.Errorf("the owner's rubric: %v %v", ok, err)
	}
	if hist, err := s.ListSubject(ctx, wsB, SubjectKey{SubjectRun, "superpipeline:brd_01/run_01"}); err != nil || len(hist) != 0 {
		t.Errorf("another workspace reads the old verdicts: %+v %v", hist, err)
	}
	if ok, _ := s.RubricExists(ctx, wsB, "press", 1); ok {
		t.Error("another workspace has the old rubric")
	}
	// The old chain can still be extended by its owner, and only inside its workspace.
	sup := "vrd_old2"
	if _, created, err := s.Insert(ctx, verdict("vrd_new", "new-1", &sup, mustNow())); err != nil || !created {
		t.Errorf("superseding an old verdict in its workspace: %v %v", created, err)
	}
}

// The column is NOT NULL with no default, part of every key, and leads an index on each table.
func TestWorkspaceColumnIsRequiredAndKeyed(t *testing.T) {
	s := pgStore(t)
	ctx := context.Background()
	for _, table := range []string{"runs", "verdicts", "rubrics"} {
		var nullable string
		var def *string
		if err := s.Pool.QueryRow(ctx, `SELECT is_nullable, column_default FROM information_schema.columns
			WHERE table_name = $1 AND column_name = 'workspace'`, table).Scan(&nullable, &def); err != nil || nullable != "NO" || def != nil {
			t.Errorf("%s.workspace: nullable=%q default=%v %v; want NOT NULL and no default", table, nullable, def, err)
		}
		var led int
		if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM pg_index i JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = i.indkey[0]
			WHERE i.indrelid = $1::regclass AND a.attname = 'workspace'`, table).Scan(&led); err != nil || led == 0 {
			t.Errorf("%s: %d indexes lead with workspace, %v; want at least one", table, led, err)
		}
	}
	keys := map[string]string{}
	rows, err := s.Pool.Query(ctx, `SELECT conname, pg_get_constraintdef(oid) FROM pg_constraint
		WHERE conrelid IN ('runs'::regclass, 'verdicts'::regclass, 'rubrics'::regclass) AND contype IN ('p', 'u', 'f')`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var name, def string
		if err := rows.Scan(&name, &def); err != nil {
			t.Fatal(err)
		}
		keys[name] = def
	}
	for name, want := range map[string]string{
		"runs_pkey":                              "PRIMARY KEY (workspace, source, external_ref)",
		"rubrics_pkey":                           "PRIMARY KEY (workspace, id, version)",
		"verdicts_workspace_idempotency_key_key": "UNIQUE (workspace, idempotency_key)",
		"verdicts_supersedes_fkey":               "FOREIGN KEY (workspace, supersedes) REFERENCES verdicts(workspace, id)",
	} {
		if keys[name] != want {
			t.Errorf("%s = %q; want %q", name, keys[name], want)
		}
	}
	if _, old := keys["verdicts_idempotency_key_key"]; old {
		t.Error("idempotency keys are still unique across workspaces")
	}
	// A row without a workspace is refused by the database itself.
	for _, stmt := range []string{
		`INSERT INTO runs (source, external_ref, status, source_status, reported_at, first_seen_at, updated_at)
			VALUES ('superpipeline', 'brd_01/run_01', 'running', 'x', now(), now(), now())`,
		`INSERT INTO rubrics (id, version, name, scale, body, created_by) VALUES ('press', 1, 'Press', '{}', 'b', 'prn_human01')`,
		`INSERT INTO verdicts (id, idempotency_key, kind, subject_kind, subject_ref, judge, judge_kind, standard, value)
			VALUES ('vrd_n', 'n', 'review', 'run', 'superpipeline:brd_01/run_01', 'prn_human01', 'human', 'stage:review', '{"score":1}')`,
	} {
		if _, err := s.Pool.Exec(ctx, stmt); err == nil || !strings.Contains(err.Error(), "workspace") {
			t.Errorf("a row with no workspace was accepted, or refused for another reason: %v", err)
		}
	}
}

// Down restores the schema before workspaces, and up applies again.
func TestWorkspaceMigrationDownAndUp(t *testing.T) {
	ctx := context.Background()
	dsn := testutil.StartPostgres(t)
	if err := Migrate(ctx, dsn); err != nil {
		t.Fatal(err)
	}
	if err := migrate(dsn, nil, func(p *goose.Provider) error { _, err := p.Down(ctx); return err }); err != nil {
		t.Fatalf("down: %v", err)
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	seedBeforeWorkspaces(t, pool) // the old columns and keys are back
	if err := Migrate(ctx, dsn, ExistingDataWorkspace(wsA)); err != nil {
		t.Fatalf("up again: %v", err)
	}
	if hist, err := (&PGStore{Pool: pool}).ListSubject(ctx, wsA, SubjectKey{SubjectRun, "superpipeline:brd_01/run_01"}); err != nil || len(hist) != 2 {
		t.Errorf("after down and up: %+v %v", hist, err)
	}
}
