package join

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SuperJackfruitLabs/superwitness/internal/source"
	"github.com/SuperJackfruitLabs/superwitness/internal/source/fake"
	"github.com/SuperJackfruitLabs/superwitness/internal/verdicts"
)

func devSubjects(t *testing.T) (*Subjects, *fake.Dev) {
	t.Helper()
	d, err := fake.NewDev()
	if err != nil {
		t.Fatal(err)
	}
	return &Subjects{Superpipeline: d.SP, AgentPod: d.AP, Attempts: d, Evidence: source.FixedWorkspace(testWS), Timeout: 200 * time.Millisecond}, d
}

func TestResolveRun(t *testing.T) {
	s, d := devSubjects(t)
	ref, _ := source.NewSuperpipelineRef(fake.DevBoard, fake.DevRun)
	subj, err := s.ResolveRun(context.Background(), testWS, ref)
	if err != nil || !subj.Found || subj.Complete || !slices.Contains(subj.Executors, fake.DevExecutor) {
		t.Errorf("subject = %+v, %v", subj, err)
	}

	d.SP.Fragment.Run.Run.AgentPrincipalID = "" // superpipeline sent agent_principal_id: null
	subj, _ = s.ResolveRun(context.Background(), testWS, ref)
	if subj.Complete {
		t.Error("a null agent_principal_id must leave the subject incomplete; agt_01 is never guessed")
	}

	d.SP.Status, d.AP.Status = source.StatusNotFound, source.StatusNotFound
	if subj, err := s.ResolveRun(context.Background(), testWS, ref); err != nil || subj.Found {
		t.Errorf("both not found: %+v %v", subj, err)
	}
	d.SP.Status, d.AP.Status = source.StatusTimeout, source.StatusNotFound
	if _, err := s.ResolveRun(context.Background(), testWS, ref); err == nil {
		t.Error("one timeout and one not_found cannot prove absence")
	}
}

func TestResolveAttempt(t *testing.T) {
	s, d := devSubjects(t)
	subj, err := s.ResolveAttempt(context.Background(), testWS, fake.DevAttempt)
	if err != nil || !subj.Found || subj.Complete || subj.Executors[0] != fake.DevExecutor {
		t.Errorf("subject = %+v, %v", subj, err)
	}
	if subj, err := s.ResolveAttempt(context.Background(), testWS, "attempt_nope"); err != nil || subj.Found {
		t.Errorf("unknown attempt: %+v %v", subj, err)
	}
	d.AP.Fragment.Ledger.Attempts[0].AgentPrincipalID = ""
	if subj, _ := s.ResolveAttempt(context.Background(), testWS, fake.DevAttempt); subj.Complete {
		t.Error("an attempt without an occupant principal must be incomplete")
	}
}

// Any executor without a principal id leaves the subject incomplete, from either source.
func TestResolveRunIncompleteWhenAnyExecutorUnmapped(t *testing.T) {
	s, d := devSubjects(t)
	ref, _ := source.NewSuperpipelineRef(fake.DevBoard, fake.DevRun)
	d.AP.Fragment.Ledger.Attempts[0].AgentPrincipalID = ""
	if subj, err := s.ResolveRun(context.Background(), testWS, ref); err != nil || !subj.Found || subj.Complete {
		t.Errorf("unmapped ledger occupant: %+v %v", subj, err)
	}
	d2, _ := fake.NewDev()
	s2 := &Subjects{Superpipeline: d2.SP, AgentPod: d2.AP, Attempts: d2, Evidence: source.FixedWorkspace(testWS), Timeout: 200 * time.Millisecond}
	d2.AP.Status = source.StatusUnavailable
	if subj, _ := s2.ResolveRun(context.Background(), testWS, ref); subj.Complete {
		t.Error("an unreadable ledger cannot prove the executor set is complete")
	}
}

func TestExecutionChildContributorClosure(t *testing.T) {
	s, d := devSubjects(t)
	parent := "prn_" + strings.Repeat("a", 20)
	child := "prn_" + strings.Repeat("b", 20)
	d.AP.Fragment.Execution = &source.ExecutionEnvelope{ExternalSource: "superpipeline", ExternalRunID: fake.DevRun, BoardID: d.AP.Fragment.Ledger.BoardID, CardID: d.AP.Fragment.Ledger.CardID, Executions: []source.ExecutionEvidence{{Binding: source.ExecutionBinding{PrincipalID: parent}, Contributors: source.ExecutionContributors{Closure: "complete"}, Children: []source.ExecutionChild{{ContributorPrincipalID: &child}}}}}
	d.AP.Fragment.ExecutionStatus = source.StatusOK
	ref, _ := source.NewSuperpipelineRef(fake.DevBoard, fake.DevRun)
	subj, err := s.ResolveRun(context.Background(), testWS, ref)
	if err != nil || !subj.Complete || !slices.Contains(subj.Executors, child) {
		t.Fatalf("%+v %v", subj, err)
	}
	d.AP.Fragment.Execution.Executions[0].Children[0].ContributorPrincipalID = nil
	subj, err = s.ResolveRun(context.Background(), testWS, ref)
	if err != nil || subj.Complete {
		t.Fatalf("unresolved child: %+v %v", subj, err)
	}
}

func TestWorkUsageDoesNotPromoteEstimateOrUnknownToReported(t *testing.T) {
	_, d := devSubjects(t)
	ref, _ := source.NewSuperpipelineRef(fake.DevBoard, fake.DevRun)
	cost := 1.25
	d.SP.Fragment.WorkStatus = source.StatusOK
	d.SP.Fragment.Work = &source.WorkEvidence{Usage: source.WorkUsage{Status: "estimated", EstimatedCostUSD: &cost}}
	j := Joiner{Superpipeline: d.SP, AgentPod: d.AP}
	doc, err := j.Build(context.Background(), testWS, ref)
	if err != nil || doc.Cost.Status != "estimated" || doc.Cost.USD == nil || doc.Cost.InputTokens != nil {
		t.Fatalf("%+v %v", doc.Cost, err)
	}
	d.SP.Fragment.Work.Usage.Status = "unknown"
	doc, err = j.Build(context.Background(), testWS, ref)
	if err != nil || doc.Cost.Status != "unknown" || doc.Cost.USD != nil {
		t.Fatalf("%+v %v", doc.Cost, err)
	}
}

func TestAttemptContributorClosureUsesHubSessionBinding(t *testing.T) {
	s, d := devSubjects(t)
	child := "prn_" + strings.Repeat("b", 20)
	execution := source.ExecutionEvidence{Binding: source.ExecutionBinding{PrincipalID: "prn_" + strings.Repeat("a", 20), HubSessionID: d.AP.Fragment.Ledger.Attempts[0].SessionID}, Contributors: source.ExecutionContributors{Closure: "complete"}, Children: []source.ExecutionChild{{ContributorPrincipalID: &child}}}
	d.AP.Fragment.Execution = &source.ExecutionEnvelope{Executions: []source.ExecutionEvidence{execution}}
	d.AP.Fragment.ExecutionStatus = source.StatusOK
	subj, err := s.ResolveAttempt(context.Background(), testWS, fake.DevAttempt)
	if err != nil || !subj.Complete || !slices.Contains(subj.Executors, child) {
		t.Fatalf("%+v %v", subj, err)
	}
	d.AP.Fragment.Execution.Executions[0].Binding.HubSessionID = "different_hub_session"
	subj, err = s.ResolveAttempt(context.Background(), testWS, fake.DevAttempt)
	if err != nil || subj.Complete || slices.Contains(subj.Executors, child) {
		t.Fatal("unjoined child may not establish attempt closure")
	}
}

// otherWS is a workspace the fake sources do not answer for.
const otherWS = "org_000000000000000000bb"

// counting counts the fetches that reach a source.
type counting struct {
	source.Source
	n int
}

func (c *counting) Fetch(ctx context.Context, ref source.RunRef) (source.Fragment, source.SourceStatus) {
	c.n++
	return c.Source.Fetch(ctx, ref)
}

// The sources answer for one workspace. For a caller of any other, a run or attempt they hold is
// not found, exactly as one they do not hold, and they are not even asked.
func TestSubjectsAreNotFoundForAnotherWorkspace(t *testing.T) {
	ctx := context.Background()
	d, err := fake.NewDev()
	if err != nil {
		t.Fatal(err)
	}
	sp, ap := &counting{Source: d.SP}, &counting{Source: d.AP}
	s := &Subjects{Superpipeline: sp, AgentPod: ap, Attempts: d, Evidence: source.FixedWorkspace(testWS), Timeout: 200 * time.Millisecond}
	ref, _ := source.NewSuperpipelineRef(fake.DevBoard, fake.DevRun)
	missing, _ := source.NewSuperpipelineRef(fake.DevBoard, "run_99")

	if subj, err := s.ResolveRun(ctx, testWS, ref); err != nil || !subj.Found {
		t.Fatalf("the sources' own workspace: %+v %v", subj, err)
	}
	gone, err := s.ResolveRun(ctx, testWS, missing)
	if err != nil || gone.Found {
		t.Fatalf("a run nobody has: %+v %v", gone, err)
	}
	asked := sp.n + ap.n
	for _, ws := range []string{otherWS, ""} {
		subj, err := s.ResolveRun(ctx, ws, ref)
		if err != nil || !reflect.DeepEqual(subj, gone) {
			t.Errorf("workspace %q, a run the sources hold: %+v %v; want exactly what a missing run answers, %+v", ws, subj, err, gone)
		}
	}
	if sp.n+ap.n != asked {
		t.Errorf("the sources were asked %d more times for another workspace's caller", sp.n+ap.n-asked)
	}

	if subj, err := s.ResolveAttempt(ctx, testWS, fake.DevAttempt); err != nil || !subj.Found {
		t.Fatalf("the sources' own workspace, attempt: %+v %v", subj, err)
	}
	goneAttempt, err := s.ResolveAttempt(ctx, testWS, "attempt_nope")
	if err != nil || goneAttempt.Found {
		t.Fatalf("an attempt nobody has: %+v %v", goneAttempt, err)
	}
	if subj, err := s.ResolveAttempt(ctx, otherWS, fake.DevAttempt); err != nil || !reflect.DeepEqual(subj, goneAttempt) {
		t.Errorf("another workspace, an attempt the sources hold: %+v %v; want %+v", subj, err, goneAttempt)
	}

	// No owner wired: nobody is shown anything. An owner that cannot be told: unresolved, for everyone.
	s.Evidence = nil
	if subj, err := s.ResolveRun(ctx, testWS, ref); err != nil || subj.Found {
		t.Errorf("no evidence workspace wired: %+v %v; want not found", subj, err)
	}
	s.Evidence = func(context.Context) (string, error) { return "", errors.New("issuer unreachable") }
	if _, err := s.ResolveRun(ctx, testWS, ref); err == nil {
		t.Error("an evidence workspace that cannot be told resolved a subject")
	}
	if _, err := s.ResolveAttempt(ctx, otherWS, fake.DevAttempt); err == nil {
		t.Error("an evidence workspace that cannot be told resolved an attempt")
	}
}

// A run document shows only the verdicts its own workspace recorded on the run.
func TestBuildReadsOnlyTheWorkspacesVerdicts(t *testing.T) {
	j, _, store := devJoiner(t)
	for id, ws := range map[string]string{"vrd_mine": testWS, "vrd_theirs": otherWS} {
		if _, _, err := store.Insert(context.Background(), verdicts.Verdict{Workspace: ws, ID: id, IdempotencyKey: "k", Kind: "grader",
			SubjectKind: verdicts.SubjectRun, SubjectRef: "superpipeline:brd_01/run_01", Judge: "prn_grader01",
			JudgeKind: verdicts.JudgeAgent, Standard: "stage:review", Value: json.RawMessage(`{"score":0.7}`),
			EvidenceRefs: json.RawMessage(`[]`), CreatedAt: time.Date(2026, 10, 4, 12, 0, 0, 0, time.UTC)}); err != nil {
			t.Fatal(err)
		}
	}
	doc, err := j.Build(context.Background(), testWS, devRef(t))
	if err != nil {
		t.Fatal(err)
	}
	var owned []string
	for _, v := range doc.Verdicts {
		if v.Source == "superwitness" {
			owned = append(owned, v.ID)
		}
	}
	if len(owned) != 1 || owned[0] != "vrd_mine" {
		t.Errorf("recorded verdicts in the document = %v; want only this workspace's vrd_mine", owned)
	}
}

func TestKnown(t *testing.T) {
	ctx := context.Background()
	j, d, _ := devJoiner(t)
	ref := devRef(t)
	if known, st, _ := j.Known(ctx, ref); !known || st != source.StatusOK {
		t.Errorf("a run both sources hold: %v %s", known, st)
	}
	missing, _ := source.NewSuperpipelineRef(fake.DevBoard, "run_99")
	if known, st, _ := j.Known(ctx, missing); known || st != source.StatusOK {
		t.Errorf("a run neither holds: %v %s; want not known, and sure of it", known, st)
	}
	// One source down and the other not knowing the run: it cannot be said, so it is not known.
	d.SP.Status = source.StatusUnavailable
	if known, st, name := j.Known(ctx, missing); known || st != source.StatusUnavailable || name != source.Superpipeline {
		t.Errorf("superpipeline down, the hub without the run: %v %s %s", known, st, name)
	}
	// One source down, the other holding the run: known.
	if known, _, _ := j.Known(ctx, ref); !known {
		t.Error("superpipeline down, the hub holding the run: not known")
	}
	d.SP.Status, d.AP.Status = "", source.StatusTimeout
	if known, st, name := j.Known(ctx, missing); known || st != source.StatusTimeout || name != source.AgentPod {
		t.Errorf("the hub timing out, superpipeline without the run: %v %s %s", known, st, name)
	}
}
