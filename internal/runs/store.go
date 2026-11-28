package runs

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

var ErrUnavailable = errors.New("run registry unavailable")

// ErrNoWorkspace is a registry call that names no workspace. Nothing is read or written for it.
var ErrNoWorkspace = errors.New("no workspace named")

// VerdictSummary is a run's latest verdict that no other verdict supersedes.
type VerdictSummary struct {
	ID        string          `json:"id"`
	Judge     string          `json:"judge"`
	JudgeKind string          `json:"judge_kind"`
	Standard  string          `json:"standard"`
	Value     json.RawMessage `json:"value"`
	CreatedAt time.Time       `json:"created_at"`
}

// Filter selects runs. Zero fields select everything; Limit must be 1 or more.
type Filter struct {
	Source       string
	ScopeID      string
	Statuses     []string
	Executor     string
	StageKey     string
	Since, Until *time.Time // on the sort key: Since inclusive, Until exclusive
	NeedsVerdict bool       // terminal, and no verdict names the run
	After        *Cursor
	Limit        int
}

type Page struct {
	Runs   []Run
	Next   *Cursor        // nil on the last page
	Counts map[string]int // every status, for the filter without Statuses and After
}

// Store keeps every workspace's runs apart. Each call names the workspace it acts for, the one
// the caller's verified token names, and neither reads nor changes another workspace's rows: two
// workspaces may each hold a run with the same source and external_ref, and neither sees the
// other's. An empty workspace is ErrNoWorkspace.
type Store interface {
	// Upsert applies each report whose reported_at is newer than the one workspace stored, in one
	// transaction, and says which were applied. now becomes updated_at (and first_seen_at for a new run).
	Upsert(ctx context.Context, workspace string, batch []Run, now time.Time) ([]bool, error)
	List(ctx context.Context, workspace string, f Filter) (Page, error)
	// Scopes lists every scope workspace's runs were reported in, by source and id.
	Scopes(ctx context.Context, workspace string) ([]Scope, error)
}

func zeroCounts() map[string]int {
	m := make(map[string]int, len(Statuses))
	for _, s := range Statuses {
		m[s] = 0
	}
	return m
}
