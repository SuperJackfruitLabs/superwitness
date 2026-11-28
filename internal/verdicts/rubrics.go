package verdicts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"sort"

	"github.com/jackc/pgx/v5"
)

var ErrRubricNotFound = errors.New("rubric not found")

func sortRubrics(rs []Rubric) {
	sort.Slice(rs, func(i, j int) bool {
		if rs[i].ID != rs[j].ID {
			return rs[i].ID < rs[j].ID
		}
		return rs[i].Version > rs[j].Version
	})
}

func (m *MemStore) ListRubrics(_ context.Context, workspace string) ([]Rubric, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Fail != nil {
		return nil, m.Fail
	}
	if err := needWorkspace(workspace); err != nil {
		return nil, err
	}
	out := make([]Rubric, 0, len(m.rubrics))
	for _, r := range m.rubrics {
		if r.Workspace == workspace {
			out = append(out, r)
		}
	}
	sortRubrics(out)
	return out, nil
}

func (m *MemStore) GetRubric(_ context.Context, workspace, id string, version int) (Rubric, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Fail != nil {
		return Rubric{}, m.Fail
	}
	if err := needWorkspace(workspace); err != nil {
		return Rubric{}, err
	}
	r, ok := m.rubrics[rubricKey(workspace, id, version)]
	if !ok {
		return Rubric{}, ErrRubricNotFound
	}
	return r, nil
}

const rubricCols = `workspace, id, version, name, scale, body, created_by, created_at`

func scanRubric(row pgx.Row) (Rubric, error) {
	var r Rubric
	var scale []byte
	if err := row.Scan(&r.Workspace, &r.ID, &r.Version, &r.Name, &scale, &r.Body, &r.CreatedBy, &r.CreatedAt); err != nil {
		return Rubric{}, err
	}
	r.Scale, r.CreatedAt = canonical(scale), r.CreatedAt.UTC()
	return r, nil
}

// canonical re-encodes jsonb text compactly. Key order is Postgres's own, so the API never
// promises a scale's original bytes, only its meaning.
func canonical(raw []byte) json.RawMessage {
	var buf bytes.Buffer
	if json.Compact(&buf, raw) != nil {
		return raw
	}
	return buf.Bytes()
}

func (s *PGStore) ListRubrics(ctx context.Context, workspace string) ([]Rubric, error) {
	if err := needWorkspace(workspace); err != nil {
		return nil, err
	}
	rows, err := s.Pool.Query(ctx, `SELECT `+rubricCols+` FROM rubrics WHERE workspace = $1 ORDER BY id, version DESC`, workspace)
	if err != nil {
		return nil, unavailable(err)
	}
	defer rows.Close()
	out := []Rubric{}
	for rows.Next() {
		r, err := scanRubric(rows)
		if err != nil {
			return nil, unavailable(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, unavailable(err)
	}
	return out, nil
}

func (s *PGStore) GetRubric(ctx context.Context, workspace, id string, version int) (Rubric, error) {
	if err := needWorkspace(workspace); err != nil {
		return Rubric{}, err
	}
	r, err := scanRubric(s.Pool.QueryRow(ctx, `SELECT `+rubricCols+` FROM rubrics WHERE workspace = $1 AND id = $2 AND version = $3`,
		workspace, id, version))
	if errors.Is(err, pgx.ErrNoRows) {
		return Rubric{}, ErrRubricNotFound
	}
	if err != nil {
		return Rubric{}, unavailable(err)
	}
	return r, nil
}

func (g *Gated) ListRubrics(ctx context.Context, workspace string) ([]Rubric, error) {
	if !g.Ready() {
		return nil, ErrUnavailable
	}
	rr, ok := g.Inner.(RubricReader)
	if !ok {
		return nil, ErrUnavailable
	}
	return rr.ListRubrics(ctx, workspace)
}

func (g *Gated) GetRubric(ctx context.Context, workspace, id string, version int) (Rubric, error) {
	if !g.Ready() {
		return Rubric{}, ErrUnavailable
	}
	rr, ok := g.Inner.(RubricReader)
	if !ok {
		return Rubric{}, ErrUnavailable
	}
	return rr.GetRubric(ctx, workspace, id, version)
}
