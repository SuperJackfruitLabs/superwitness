package verdicts

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
)

// ExistingDataWorkspaceEnv names the one-time setting the workspace migration needs when the
// database already holds rows: the workspace that owns everything recorded before workspaces.
const ExistingDataWorkspaceEnv = "SW_EXISTING_DATA_WORKSPACE"

// workspaceMigration is the version of the migration that gives every row a workspace. It is a
// Go migration, not a .sql file, because what it does to existing rows depends on a setting.
const workspaceMigration = 6

// ErrExistingDataWorkspace is the workspace migration refusing to guess who owns existing rows.
var ErrExistingDataWorkspace = errors.New("existing rows have no workspace")

// workspaceName is what a workspace id may look like: an organization plane org_ id, a hub
// tenant id, or "dev". It is also what makes the value safe to write into the DDL below.
var workspaceName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}$`)

// ValidWorkspaceName reports whether s can be a workspace id.
func ValidWorkspaceName(s string) bool { return workspaceName.MatchString(s) }

// MigrateOption adjusts a migration run.
type MigrateOption func(*migrateSettings)

type migrateSettings struct{ existingDataWorkspace string }

// ExistingDataWorkspace names the workspace that owns the runs, verdicts and rubrics recorded
// before rows had a workspace (SW_EXISTING_DATA_WORKSPACE). It is read once, by the migration
// that adds the column; without it that migration refuses a database that already holds rows.
func ExistingDataWorkspace(workspace string) MigrateOption {
	return func(s *migrateSettings) { s.existingDataWorkspace = workspace }
}

var workspaceTables = []string{"runs", "verdicts", "rubrics"}

// workspaceUp gives runs, verdicts and rubrics a workspace column (NOT NULL, part of each key)
// in one transaction. Existing rows are given owner; with no owner named and any row present it
// changes nothing and fails with ErrExistingDataWorkspace.
func workspaceUp(owner string) func(context.Context, *sql.Tx) error {
	return func(ctx context.Context, tx *sql.Tx) error {
		if owner != "" && !ValidWorkspaceName(owner) {
			return fmt.Errorf("%s: %q is not a workspace id (letters, digits, _ . : and -, at most 128)", ExistingDataWorkspaceEnv, owner)
		}
		// No row may arrive between the count and the new column.
		if _, err := tx.ExecContext(ctx, `LOCK TABLE runs, verdicts, rubrics IN ACCESS EXCLUSIVE MODE`); err != nil {
			return err
		}
		var nRuns, nVerdicts, nRubrics int
		if err := tx.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM runs), (SELECT count(*) FROM verdicts), (SELECT count(*) FROM rubrics)`).
			Scan(&nRuns, &nVerdicts, &nRubrics); err != nil {
			return err
		}
		if owner == "" && nRuns+nVerdicts+nRubrics > 0 {
			return fmt.Errorf("%w: this database holds %d runs, %d verdicts and %d rubrics recorded before superwitness kept "+
				"workspaces apart, and it will not guess whose they are. Set %s to the id of the workspace that owns them "+
				"(under the organization plane, its org_ id) and migrate again; nothing was changed",
				ErrExistingDataWorkspace, nRuns, nVerdicts, nRubrics, ExistingDataWorkspaceEnv)
		}
		for _, table := range workspaceTables {
			// A constant default fills existing rows without an UPDATE, which the append-only
			// triggers on verdicts and rubrics would refuse. The default is then dropped: every
			// later insert must name its workspace. owner matched workspaceName above, so it
			// holds nothing that could end the literal.
			add := `ALTER TABLE ` + table + ` ADD COLUMN workspace text COLLATE "C" NOT NULL` //nolint:gosec // G202: DDL takes no parameters; table is one of workspaceTables
			if owner != "" {
				add += ` DEFAULT '` + owner + `'`
			}
			add += ` CONSTRAINT ` + table + `_workspace_check CHECK (char_length(workspace) BETWEEN 1 AND 128)`
			if _, err := tx.ExecContext(ctx, add); err != nil {
				return fmt.Errorf("%s: %w", table, err)
			}
			if owner != "" {
				drop := `ALTER TABLE ` + table + ` ALTER COLUMN workspace DROP DEFAULT` //nolint:gosec // G202: DDL takes no parameters; table is one of workspaceTables
				if _, err := tx.ExecContext(ctx, drop); err != nil {
					return fmt.Errorf("%s: %w", table, err)
				}
			}
		}
		for _, stmt := range workspaceKeysUp {
			if _, err := tx.ExecContext(ctx, stmt); err != nil {
				return fmt.Errorf("%s: %w", stmt, err)
			}
		}
		return nil
	}
}

// workspaceKeysUp makes the workspace part of every key and leads every index with it, so one
// workspace's rows are found, counted and kept unique without reading another's.
var workspaceKeysUp = []string{
	// A run is one row per workspace, source and external_ref.
	`ALTER TABLE runs DROP CONSTRAINT runs_pkey`,
	`ALTER TABLE runs ADD PRIMARY KEY (workspace, source, external_ref)`,
	`DROP INDEX runs_sort_idx, runs_scope_idx, runs_status_idx, runs_executor_idx, runs_updated_idx, runs_stage_idx`,
	`CREATE INDEX runs_sort_idx     ON runs (workspace, sort_at DESC, source, external_ref)`,
	`CREATE INDEX runs_scope_idx    ON runs (workspace, scope_id, sort_at DESC)`,
	`CREATE INDEX runs_status_idx   ON runs (workspace, status, sort_at DESC)`,
	`CREATE INDEX runs_executor_idx ON runs (workspace, executor, sort_at DESC)`,
	`CREATE INDEX runs_updated_idx  ON runs (workspace, updated_at DESC)`,
	`CREATE INDEX runs_stage_idx    ON runs (workspace, stage_key, scope_id, sort_at DESC)`,
	// An idempotency key is unique per workspace: one workspace's key says nothing to another.
	`ALTER TABLE verdicts DROP CONSTRAINT verdicts_idempotency_key_key`,
	`ALTER TABLE verdicts ADD CONSTRAINT verdicts_workspace_idempotency_key_key UNIQUE (workspace, idempotency_key)`,
	// A correction names a verdict of its own workspace, enforced by the database.
	`ALTER TABLE verdicts ADD CONSTRAINT verdicts_workspace_id_key UNIQUE (workspace, id)`,
	`ALTER TABLE verdicts DROP CONSTRAINT verdicts_supersedes_fkey`,
	`ALTER TABLE verdicts ADD CONSTRAINT verdicts_supersedes_fkey FOREIGN KEY (workspace, supersedes) REFERENCES verdicts (workspace, id)`,
	`DROP INDEX verdicts_subject_idx`,
	`CREATE INDEX verdicts_subject_idx ON verdicts (workspace, subject_kind, subject_ref)`,
	// A rubric version is unique per workspace.
	`ALTER TABLE rubrics DROP CONSTRAINT rubrics_pkey`,
	`ALTER TABLE rubrics ADD PRIMARY KEY (workspace, id, version)`,
}

// workspaceKeysDown restores the keys of the schema before workspaces. It fails, changing
// nothing, when two workspaces hold rows the old keys would call the same.
var workspaceKeysDown = []string{
	`ALTER TABLE rubrics DROP CONSTRAINT rubrics_pkey`,
	`ALTER TABLE rubrics ADD PRIMARY KEY (id, version)`,
	`DROP INDEX verdicts_subject_idx`,
	`CREATE INDEX verdicts_subject_idx ON verdicts (subject_kind, subject_ref)`,
	`ALTER TABLE verdicts DROP CONSTRAINT verdicts_supersedes_fkey`,
	`ALTER TABLE verdicts ADD CONSTRAINT verdicts_supersedes_fkey FOREIGN KEY (supersedes) REFERENCES verdicts (id)`,
	`ALTER TABLE verdicts DROP CONSTRAINT verdicts_workspace_id_key`,
	`ALTER TABLE verdicts DROP CONSTRAINT verdicts_workspace_idempotency_key_key`,
	`ALTER TABLE verdicts ADD CONSTRAINT verdicts_idempotency_key_key UNIQUE (idempotency_key)`,
	`DROP INDEX runs_sort_idx, runs_scope_idx, runs_status_idx, runs_executor_idx, runs_updated_idx, runs_stage_idx`,
	`ALTER TABLE runs DROP CONSTRAINT runs_pkey`,
	`ALTER TABLE runs ADD PRIMARY KEY (source, external_ref)`,
	`CREATE INDEX runs_sort_idx     ON runs (sort_at DESC, source, external_ref)`,
	`CREATE INDEX runs_scope_idx    ON runs (scope_id, sort_at DESC)`,
	`CREATE INDEX runs_status_idx   ON runs (status, sort_at DESC)`,
	`CREATE INDEX runs_executor_idx ON runs (executor, sort_at DESC)`,
	`CREATE INDEX runs_updated_idx  ON runs (updated_at DESC)`,
	`CREATE INDEX runs_stage_idx    ON runs (stage_key, scope_id, sort_at DESC)`,
	`ALTER TABLE runs DROP COLUMN workspace`,
	`ALTER TABLE verdicts DROP COLUMN workspace`,
	`ALTER TABLE rubrics DROP COLUMN workspace`,
}

func workspaceDown(ctx context.Context, tx *sql.Tx) error {
	for _, stmt := range workspaceKeysDown {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("%s: %w", stmt, err)
		}
	}
	return nil
}
