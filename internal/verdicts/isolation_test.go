package verdicts

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

// isolationContract holds every Store to the same rule: wsB cannot read, list, correct or
// collide with anything wsA recorded, and cannot tell that it exists.
func isolationContract(t *testing.T, s Store) {
	t.Helper()
	ctx := context.Background()
	t0 := time.Date(2026, 10, 4, 12, 0, 0, 0, time.UTC)
	const subject = "superpipeline:brd_01/run_01"
	rr, hr := s.(RubricReader), s.(HistoryReader)

	// wsA records a verdict and a rubric.
	if _, created, err := s.Insert(ctx, verdict("vrd_a1", "shared-key", nil, t0)); err != nil || !created {
		t.Fatalf("wsA insert: %v %v", created, err)
	}
	rubric := Rubric{Workspace: wsA, ID: "press", Version: 1, Name: "Press (A)", Scale: json.RawMessage(`{"kind":"text"}`),
		Body: "A's rubric", CreatedBy: "prn_human01", CreatedAt: t0}
	if err := s.InsertRubric(ctx, rubric); err != nil {
		t.Fatal(err)
	}

	// wsB reads: each answer is the one a database with nothing in it would give.
	if _, err := s.GetByKey(ctx, wsB, "shared-key"); !errors.Is(err, ErrNotFound) {
		t.Errorf("wsB GetByKey of wsA's key: %v; want ErrNotFound", err)
	}
	if _, err := s.Get(ctx, wsB, "vrd_a1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("wsB Get of wsA's verdict: %v; want ErrNotFound", err)
	}
	if cur, err := s.ListCurrent(ctx, wsB, []SubjectKey{{SubjectRun, subject}}); err != nil || len(cur) != 0 {
		t.Errorf("wsB ListCurrent on a subject wsA judged: %+v %v; want none", cur, err)
	}
	if hist, err := hr.ListSubject(ctx, wsB, SubjectKey{SubjectRun, subject}); err != nil || len(hist) != 0 {
		t.Errorf("wsB ListSubject on a subject wsA judged: %+v %v; want none", hist, err)
	}
	if ok, err := s.RubricExists(ctx, wsB, "press", 1); err != nil || ok {
		t.Errorf("wsB RubricExists of wsA's rubric: %v %v; want false", ok, err)
	}
	if _, err := rr.GetRubric(ctx, wsB, "press", 1); !errors.Is(err, ErrRubricNotFound) {
		t.Errorf("wsB GetRubric of wsA's rubric: %v; want ErrRubricNotFound", err)
	}
	if all, err := rr.ListRubrics(ctx, wsB); err != nil || len(all) != 0 {
		t.Errorf("wsB ListRubrics: %+v %v; want none", all, err)
	}

	// wsB writes: the same idempotency key and the same rubric id are its own, not a conflict
	// with wsA's and not a replay of wsA's.
	mine := verdict("vrd_b1", "shared-key", nil, t0.Add(time.Minute))
	mine.Workspace, mine.Judge = wsB, "prn_judge_b"
	got, created, err := s.Insert(ctx, mine)
	if err != nil || !created || got.ID != "vrd_b1" || got.Workspace != wsB {
		t.Fatalf("wsB insert with a key wsA used: %+v created=%v %v; want its own new verdict", got, created, err)
	}
	theirs := rubric
	theirs.Workspace, theirs.Name = wsB, "Press (B)"
	if err := s.InsertRubric(ctx, theirs); err != nil {
		t.Errorf("wsB rubric with an id and version wsA used: %v; want it recorded", err)
	}

	// wsB cannot correct wsA's verdict, even writing to the store directly.
	sup := "vrd_a1"
	steal := verdict("vrd_b2", "steal", &sup, t0.Add(2*time.Minute))
	steal.Workspace = wsB
	if _, created, err := s.Insert(ctx, steal); err == nil || created {
		t.Errorf("wsB superseded wsA's verdict: created=%v err=%v", created, err)
	}
	if has, err := s.HasSuccessor(ctx, wsA, "vrd_a1"); err != nil || has {
		t.Errorf("wsA's verdict has a successor after wsB's attempt: %v %v", has, err)
	}
	if has, err := s.HasSuccessor(ctx, wsB, "vrd_a1"); err != nil || has {
		t.Errorf("wsB HasSuccessor of wsA's verdict: %v %v; want false", has, err)
	}

	// Nothing wsB did reached wsA, and each still sees exactly its own.
	if v, err := s.GetByKey(ctx, wsA, "shared-key"); err != nil || v.ID != "vrd_a1" || v.Workspace != wsA {
		t.Errorf("wsA GetByKey after wsB used the key: %+v %v", v, err)
	}
	if v, err := s.GetByKey(ctx, wsB, "shared-key"); err != nil || v.ID != "vrd_b1" {
		t.Errorf("wsB GetByKey of its own key: %+v %v", v, err)
	}
	for ws, want := range map[string]string{wsA: "vrd_a1", wsB: "vrd_b1"} {
		cur, err := s.ListCurrent(ctx, ws, []SubjectKey{{SubjectRun, subject}})
		if err != nil || len(cur) != 1 || cur[0].ID != want {
			t.Errorf("%s ListCurrent = %+v %v; want only %s", ws, cur, err, want)
		}
		hist, err := hr.ListSubject(ctx, ws, SubjectKey{SubjectRun, subject})
		if err != nil || len(hist) != 1 || hist[0].ID != want {
			t.Errorf("%s ListSubject = %+v %v; want only %s", ws, hist, err, want)
		}
	}
	if r, err := rr.GetRubric(ctx, wsA, "press", 1); err != nil || r.Name != "Press (A)" {
		t.Errorf("wsA's rubric after wsB recorded the same id: %+v %v", r, err)
	}
	if r, err := rr.GetRubric(ctx, wsB, "press", 1); err != nil || r.Name != "Press (B)" {
		t.Errorf("wsB's own rubric: %+v %v", r, err)
	}
	if all, err := rr.ListRubrics(ctx, wsB); err != nil || len(all) != 1 || all[0].Name != "Press (B)" {
		t.Errorf("wsB ListRubrics = %+v %v; want only its own", all, err)
	}
}

// noWorkspaceContract: a call that names no workspace reads nothing and writes nothing.
func noWorkspaceContract(t *testing.T, s Store) {
	t.Helper()
	ctx := context.Background()
	if _, _, err := s.Insert(ctx, verdict("vrd_n1", "kn", nil, time.Now())); err != nil {
		t.Fatal(err)
	}
	nobody := verdict("vrd_n2", "kn2", nil, time.Now())
	nobody.Workspace = ""
	if _, created, err := s.Insert(ctx, nobody); !errors.Is(err, ErrNoWorkspace) || created {
		t.Errorf("Insert without a workspace: created=%v %v", created, err)
	}
	if err := s.InsertRubric(ctx, Rubric{ID: "press", Version: 7, Name: "n", Scale: json.RawMessage(`{}`)}); !errors.Is(err, ErrNoWorkspace) {
		t.Errorf("InsertRubric without a workspace: %v", err)
	}
	if _, err := s.GetByKey(ctx, "", "kn"); !errors.Is(err, ErrNoWorkspace) {
		t.Errorf("GetByKey: %v", err)
	}
	if _, err := s.Get(ctx, "", "vrd_n1"); !errors.Is(err, ErrNoWorkspace) {
		t.Errorf("Get: %v", err)
	}
	if _, err := s.HasSuccessor(ctx, "", "vrd_n1"); !errors.Is(err, ErrNoWorkspace) {
		t.Errorf("HasSuccessor: %v", err)
	}
	if vs, err := s.ListCurrent(ctx, "", []SubjectKey{{SubjectRun, "superpipeline:brd_01/run_01"}}); !errors.Is(err, ErrNoWorkspace) || len(vs) != 0 {
		t.Errorf("ListCurrent: %+v %v", vs, err)
	}
	if _, err := s.RubricExists(ctx, "", "press", 1); !errors.Is(err, ErrNoWorkspace) {
		t.Errorf("RubricExists: %v", err)
	}
	if vs, err := s.(HistoryReader).ListSubject(ctx, "", SubjectKey{SubjectRun, "superpipeline:brd_01/run_01"}); !errors.Is(err, ErrNoWorkspace) || len(vs) != 0 {
		t.Errorf("ListSubject: %+v %v", vs, err)
	}
	if rs, err := s.(RubricReader).ListRubrics(ctx, ""); !errors.Is(err, ErrNoWorkspace) || len(rs) != 0 {
		t.Errorf("ListRubrics: %+v %v", rs, err)
	}
	if _, err := s.(RubricReader).GetRubric(ctx, "", "press", 1); !errors.Is(err, ErrNoWorkspace) {
		t.Errorf("GetRubric: %v", err)
	}
}

func TestMemStoreKeepsWorkspacesApart(t *testing.T)   { isolationContract(t, NewMemStore()) }
func TestMemStoreRefusesNoWorkspace(t *testing.T)     { noWorkspaceContract(t, NewMemStore()) }
func TestGatedStoreKeepsWorkspacesApart(t *testing.T) { isolationContract(t, openGated()) }

func openGated() *Gated {
	g := &Gated{Inner: pingMem{NewMemStore()}}
	g.Open()
	return g
}

// The service takes the workspace from the caller's verified principal and nothing else: the
// same request from another workspace's judge is that workspace's own verdict.
func TestRecordIsScopedToTheCallersWorkspace(t *testing.T) {
	svc, store, subjects := newService(t)
	ctx := context.Background()
	humanB := human
	humanB.ID, humanB.Tenant = "prn_humanb01", wsB

	a, created, err := svc.Record(ctx, human, req("k1"))
	if err != nil || !created || a.Workspace != wsA {
		t.Fatalf("wsA record: %+v %v %v", a, created, err)
	}

	// The same idempotency key from wsB is neither a replay of wsA's verdict nor a conflict
	// with it. (press@1 exists only in wsA, so wsB judges against a stage.)
	rb := req("k1")
	rb.Standard = "stage:review"
	b, created, err := svc.Record(ctx, humanB, rb)
	if err != nil || !created || b.ID == a.ID || b.Workspace != wsB || b.Judge != "prn_humanb01" {
		t.Fatalf("wsB record with wsA's key: %+v created=%v %v; want its own new verdict", b, created, err)
	}

	// wsA's rubric does not exist for wsB.
	_, _, err = svc.Record(ctx, humanB, req("k2"))
	wantCode(t, err, 422, "unknown_rubric")

	// wsB cannot supersede wsA's verdict, and is told only what an unknown id is told.
	sup := rb
	sup.IdempotencyKey, sup.Supersedes = "k3", &a.ID
	_, _, err = svc.Record(ctx, humanB, sup)
	wantCode(t, err, 422, "supersedes_not_found")
	missing := "vrd_doesnotexist"
	sup.IdempotencyKey, sup.Supersedes = "k4", &missing
	_, _, errMissing := svc.Record(ctx, humanB, sup)
	wantCode(t, errMissing, 422, "supersedes_not_found")
	if has, _ := store.HasSuccessor(ctx, wsA, a.ID); has {
		t.Error("wsA's verdict was superseded from wsB")
	}

	// The subject is resolved for the caller's workspace.
	if subjects.workspace != wsB {
		t.Errorf("the subject was resolved for %q; want the caller's workspace %q", subjects.workspace, wsB)
	}

	// A caller whose token names no workspace records nothing.
	nobody := human
	nobody.Tenant = ""
	_, _, err = svc.Record(ctx, nobody, req("k5"))
	wantCode(t, err, 403, "workspace_required")
	if _, err := store.GetByKey(ctx, wsA, "k5"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a verdict was recorded without a workspace: %v", err)
	}
}
