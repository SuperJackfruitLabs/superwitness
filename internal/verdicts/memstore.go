package verdicts

import (
	"context"
	"fmt"
	"sort"
	"sync"
)

// MemStore mirrors PGStore's constraints in memory, for unit tests: verdict ids are unique
// everywhere, idempotency keys and rubric versions per workspace.
type MemStore struct {
	Fail error

	mu      sync.Mutex
	byID    map[string]Verdict
	byKey   map[wsKey]string // (workspace, idempotency key) -> verdict id
	rubrics map[string]Rubric
}

type wsKey struct{ workspace, key string }

func rubricKey(workspace, id string, version int) string {
	return fmt.Sprintf("%s\x00%s@%d", workspace, id, version)
}

// in returns the verdict with this id when it belongs to workspace.
func (m *MemStore) in(workspace, id string) (Verdict, bool) {
	v, ok := m.byID[id]
	return v, ok && v.Workspace == workspace
}

func NewMemStore() *MemStore {
	return &MemStore{byID: map[string]Verdict{}, byKey: map[wsKey]string{}, rubrics: map[string]Rubric{}}
}

func (m *MemStore) Insert(_ context.Context, v Verdict) (Verdict, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Fail != nil {
		return Verdict{}, false, m.Fail
	}
	if err := needWorkspace(v.Workspace); err != nil {
		return Verdict{}, false, err
	}
	if id, ok := m.byKey[wsKey{v.Workspace, v.IdempotencyKey}]; ok {
		return m.byID[id], false, nil
	}
	if _, taken := m.byID[v.ID]; taken {
		return Verdict{}, false, fmt.Errorf("%w: verdict id %s already exists", ErrUnavailable, v.ID)
	}
	if v.Supersedes != nil {
		if _, ok := m.in(v.Workspace, *v.Supersedes); !ok {
			return Verdict{}, false, fmt.Errorf("%w: supersedes unknown verdict %s", ErrUnavailable, *v.Supersedes)
		}
		for _, e := range m.byID {
			if e.Supersedes != nil && *e.Supersedes == *v.Supersedes {
				return Verdict{}, false, ErrAlreadySuperseded
			}
		}
	}
	m.byID[v.ID] = v
	m.byKey[wsKey{v.Workspace, v.IdempotencyKey}] = v.ID
	return v, true, nil
}

func (m *MemStore) GetByKey(_ context.Context, workspace, key string) (Verdict, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Fail != nil {
		return Verdict{}, m.Fail
	}
	if err := needWorkspace(workspace); err != nil {
		return Verdict{}, err
	}
	id, ok := m.byKey[wsKey{workspace, key}]
	if !ok {
		return Verdict{}, ErrNotFound
	}
	return m.byID[id], nil
}

func (m *MemStore) Get(_ context.Context, workspace, id string) (Verdict, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Fail != nil {
		return Verdict{}, m.Fail
	}
	if err := needWorkspace(workspace); err != nil {
		return Verdict{}, err
	}
	v, ok := m.in(workspace, id)
	if !ok {
		return Verdict{}, ErrNotFound
	}
	return v, nil
}

func (m *MemStore) HasSuccessor(_ context.Context, workspace, id string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Fail != nil {
		return false, m.Fail
	}
	if err := needWorkspace(workspace); err != nil {
		return false, err
	}
	for _, e := range m.byID {
		if e.Workspace == workspace && e.Supersedes != nil && *e.Supersedes == id {
			return true, nil
		}
	}
	return false, nil
}

func (m *MemStore) ListCurrent(_ context.Context, workspace string, subjects []SubjectKey) ([]Verdict, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Fail != nil {
		return nil, m.Fail
	}
	if err := needWorkspace(workspace); err != nil {
		return nil, err
	}
	want := map[SubjectKey]bool{}
	for _, s := range subjects {
		want[s] = true
	}
	superseded := map[string]bool{}
	for _, e := range m.byID {
		if e.Supersedes != nil {
			superseded[*e.Supersedes] = true
		}
	}
	out := []Verdict{}
	for _, e := range m.byID {
		if e.Workspace == workspace && want[SubjectKey{e.SubjectKind, e.SubjectRef}] && !superseded[e.ID] {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func (m *MemStore) RubricExists(_ context.Context, workspace, id string, version int) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Fail != nil {
		return false, m.Fail
	}
	if err := needWorkspace(workspace); err != nil {
		return false, err
	}
	_, ok := m.rubrics[rubricKey(workspace, id, version)]
	return ok, nil
}

func (m *MemStore) InsertRubric(_ context.Context, r Rubric) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Fail != nil {
		return m.Fail
	}
	if err := needWorkspace(r.Workspace); err != nil {
		return err
	}
	k := rubricKey(r.Workspace, r.ID, r.Version)
	if _, ok := m.rubrics[k]; ok {
		return ErrRubricExists
	}
	m.rubrics[k] = r
	return nil
}

// All returns every verdict of one workspace, oldest first. The run registry's in-memory store reads it.
func (m *MemStore) All(workspace string) []Verdict {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Verdict, 0, len(m.byID))
	for _, v := range m.byID {
		if v.Workspace == workspace {
			out = append(out, v)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out
}
