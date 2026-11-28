// Package verdicts is superwitness's only writer: an append-only store of
// judgements, each naming a versioned standard, with the judge's kind taken from the
// hub's principal record.
package verdicts

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

type SubjectKind string

const (
	SubjectRun         SubjectKind = "run"
	SubjectAttempt     SubjectKind = "attempt"
	SubjectEvalCaseRun SubjectKind = "eval_case_run"
)

type JudgeKind string

const (
	JudgeHuman  JudgeKind = "human"
	JudgeAgent  JudgeKind = "agent"
	JudgeGrader JudgeKind = "grader"
	JudgeRule   JudgeKind = "rule"
)

type Verdict struct {
	// Workspace owns the verdict: the workspace of the token that recorded it. It is never read
	// from a request and never shown; every read is filtered by it.
	Workspace      string          `json:"-"`
	ID             string          `json:"id"`
	IdempotencyKey string          `json:"idempotency_key"`
	Kind           string          `json:"kind"`
	SubjectKind    SubjectKind     `json:"subject_kind"`
	SubjectRef     string          `json:"subject_ref"`
	Judge          string          `json:"judge"`
	JudgeKind      JudgeKind       `json:"judge_kind"`
	Standard       string          `json:"standard"`
	Value          json.RawMessage `json:"value"`
	Comment        string          `json:"comment"`
	EvidenceRefs   json.RawMessage `json:"evidence_refs"`
	Supersedes     *string         `json:"supersedes"`
	CreatedAt      time.Time       `json:"created_at"`
}

type SubjectKey struct {
	Kind SubjectKind
	Ref  string
}

type Rubric struct {
	Workspace string // the workspace the rubric belongs to
	ID        string
	Version   int
	Name      string
	Scale     json.RawMessage
	Body      string
	CreatedBy string
	CreatedAt time.Time
}

// RubricReader reads one workspace's rubrics for the API.
type RubricReader interface {
	ListRubrics(ctx context.Context, workspace string) ([]Rubric, error)
	GetRubric(ctx context.Context, workspace, id string, version int) (Rubric, error)
}

var (
	ErrNotFound          = errors.New("verdict not found")
	ErrAlreadySuperseded = errors.New("verdict already superseded")
	ErrRubricExists      = errors.New("rubric version already exists")
	ErrUnavailable       = errors.New("verdict store unavailable")
	// ErrNoWorkspace is a store call that names no workspace. Nothing is read or written for it.
	ErrNoWorkspace = errors.New("no workspace named")
)

// Store keeps every workspace's verdicts and rubrics apart. Each call names the workspace it
// acts for (Insert and InsertRubric in the record itself) and sees no other workspace's rows: a
// verdict or rubric that belongs to another workspace is ErrNotFound, exactly as a missing one.
// An empty workspace is ErrNoWorkspace.
type Store interface {
	Insert(ctx context.Context, v Verdict) (Verdict, bool, error)
	GetByKey(ctx context.Context, workspace, key string) (Verdict, error)
	Get(ctx context.Context, workspace, id string) (Verdict, error)
	HasSuccessor(ctx context.Context, workspace, id string) (bool, error)
	ListCurrent(ctx context.Context, workspace string, subjects []SubjectKey) ([]Verdict, error)
	RubricExists(ctx context.Context, workspace, id string, version int) (bool, error)
	InsertRubric(ctx context.Context, r Rubric) error
}

func needWorkspace(workspace string) error {
	if workspace == "" {
		return ErrNoWorkspace
	}
	return nil
}
