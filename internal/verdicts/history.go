package verdicts

import (
	"context"
	"sort"
)

// MaxHistory bounds one subject's history read.
const MaxHistory = 500

// HistoryReader reads every verdict one workspace holds on one subject, superseded ones included, oldest first.
// Past MaxHistory it keeps the newest MaxHistory, still oldest first.
type HistoryReader interface {
	ListSubject(ctx context.Context, workspace string, subject SubjectKey) ([]Verdict, error)
}

func (m *MemStore) ListSubject(_ context.Context, workspace string, k SubjectKey) ([]Verdict, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Fail != nil {
		return nil, m.Fail
	}
	if err := needWorkspace(workspace); err != nil {
		return nil, err
	}
	out := []Verdict{}
	for _, v := range m.byID {
		if v.Workspace == workspace && v.SubjectKind == k.Kind && v.SubjectRef == k.Ref {
			out = append(out, v)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	if len(out) > MaxHistory {
		out = out[len(out)-MaxHistory:]
	}
	return out, nil
}

func (s *PGStore) ListSubject(ctx context.Context, workspace string, k SubjectKey) ([]Verdict, error) {
	if err := needWorkspace(workspace); err != nil {
		return nil, err
	}
	// The newest MaxHistory, returned oldest first.
	rows, err := s.Pool.Query(ctx, `SELECT `+cols+` FROM (SELECT `+cols+` FROM verdicts
		WHERE workspace = $1 AND subject_kind = $2 AND subject_ref = $3 ORDER BY created_at DESC, id DESC LIMIT $4) newest
		ORDER BY created_at, id`, workspace, string(k.Kind), k.Ref, MaxHistory)
	if err != nil {
		return nil, unavailable(err)
	}
	defer rows.Close()
	out := []Verdict{}
	for rows.Next() {
		v, err := scanVerdict(rows)
		if err != nil {
			return nil, unavailable(err)
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, unavailable(err)
	}
	return out, nil
}

func (g *Gated) ListSubject(ctx context.Context, workspace string, k SubjectKey) ([]Verdict, error) {
	if !g.Ready() {
		return nil, ErrUnavailable
	}
	hr, ok := g.Inner.(HistoryReader)
	if !ok {
		return nil, ErrUnavailable
	}
	return hr.ListSubject(ctx, workspace, k)
}
