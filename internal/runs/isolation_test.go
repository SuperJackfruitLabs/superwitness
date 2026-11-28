package runs

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/SuperJackfruitLabs/superwitness/internal/verdicts"
)

// isolationContract holds every Store to the same rule: wsB cannot list, count, page into or
// change the runs wsA reported, and its own report of the same run is its own row, not a
// verdict on whether wsA has one. addVerdict records a verdict where the store reads them.
func isolationContract(t *testing.T, s Store, addVerdict func(verdicts.Verdict)) {
	t.Helper()
	ctx := context.Background()
	now := t0.Add(time.Hour)
	all := func(ws string, f Filter) Page {
		t.Helper()
		if f.Limit == 0 {
			f.Limit = 50
		}
		p, err := s.List(ctx, ws, f)
		if err != nil {
			t.Fatalf("%s list %+v: %v", ws, f, err)
		}
		return p
	}

	// wsA reports three runs, one of them finished and judged.
	a := []Run{mk("brd_01/run_01", "succeeded", 0, t0.Add(time.Minute)), mk("brd_01/run_02", "running", 1, t0), mk("brd_01/run_03", "failed", 2, t0)}
	a[0].StageKey = ptr("review")
	if _, err := s.Upsert(ctx, wsA, a, now); err != nil {
		t.Fatal(err)
	}
	addVerdict(verdicts.Verdict{Workspace: wsA, ID: "vrd_a1", IdempotencyKey: "k1", Kind: "review", SubjectKind: verdicts.SubjectRun,
		SubjectRef: "superpipeline:brd_01/run_01", Judge: "prn_human01", JudgeKind: verdicts.JudgeHuman, Standard: "stage:review",
		Value: json.RawMessage(`{"decision":"pass"}`), EvidenceRefs: json.RawMessage(`[]`), CreatedAt: t0.Add(time.Minute)})

	// wsB lists nothing, under every filter that matches wsA's runs, and counts nothing.
	for name, f := range map[string]Filter{
		"no filter": {}, "source": {Source: "superpipeline"}, "scope": {ScopeID: "brd_01"}, "executor": {Executor: "prn_agent01"},
		"stage": {StageKey: "review"}, "status": {Statuses: []string{"succeeded", "running", "failed"}},
		"needs_verdict": {NeedsVerdict: true}, "since": {Since: ptr(t0.Add(-time.Hour))}, "until": {Until: ptr(t0.Add(24 * time.Hour))},
	} {
		p := all(wsB, f)
		n := 0
		for _, c := range p.Counts {
			n += c
		}
		if len(p.Runs) != 0 || n != 0 || p.Next != nil {
			t.Errorf("wsB list (%s) = %v, counts %v; want nothing of wsA's", name, refs(p.Runs), p.Counts)
		}
	}
	if sc, err := s.Scopes(ctx, wsB); err != nil || len(sc) != 0 {
		t.Errorf("wsB scopes = %+v %v; want none", sc, err)
	}
	// A cursor taken from wsA's listing pages wsB into nothing.
	first := all(wsA, Filter{Limit: 1})
	if first.Next == nil {
		t.Fatal("wsA's first page has no cursor")
	}
	if p := all(wsB, Filter{After: first.Next}); len(p.Runs) != 0 {
		t.Errorf("wsB paged into wsA's runs with wsA's cursor: %v", refs(p.Runs))
	}

	// wsB reports the same source and external_ref, with an older reported_at than wsA's. It is
	// applied as wsB's own run: wsA's newer row neither blocks it nor is changed by it.
	mine := mk("brd_01/run_01", "failed", 0, t0.Add(-time.Hour))
	mine.ScopeName, mine.Title = ptr("Press (B)"), ptr("B's run")
	applied, err := s.Upsert(ctx, wsB, []Run{mine}, now.Add(time.Minute))
	if err != nil || !applied[0] {
		t.Fatalf("wsB report of a run wsA also holds: applied=%v %v; want its own row", applied, err)
	}
	pa, pb := all(wsA, Filter{}), all(wsB, Filter{})
	if !eq(refs(pa.Runs), []string{"brd_01/run_03", "brd_01/run_02", "brd_01/run_01"}) || pa.Counts["succeeded"] != 1 || pa.Counts["failed"] != 1 {
		t.Errorf("wsA after wsB's report = %v %v", refs(pa.Runs), pa.Counts)
	}
	for _, r := range pa.Runs {
		if r.ExternalRef == "brd_01/run_01" && (r.Status != "succeeded" || r.Title != nil || !r.UpdatedAt.Equal(now) ||
			r.LatestVerdict == nil || r.LatestVerdict.ID != "vrd_a1") {
			t.Errorf("wsA's run was changed by wsB's report: %+v", r)
		}
	}
	if len(pb.Runs) != 1 || pb.Runs[0].Status != "failed" || *pb.Runs[0].Title != "B's run" || pb.Counts["failed"] != 1 || pb.Counts["succeeded"] != 0 {
		t.Fatalf("wsB after its report = %+v %v; want exactly its own run", pb.Runs, pb.Counts)
	}
	// wsA's verdict on the run is not wsB's: wsB's run has no latest verdict and still needs one.
	if pb.Runs[0].LatestVerdict != nil {
		t.Errorf("wsB's run shows wsA's verdict: %+v", pb.Runs[0].LatestVerdict)
	}
	if got := refs(all(wsB, Filter{NeedsVerdict: true}).Runs); !eq(got, []string{"brd_01/run_01"}) {
		t.Errorf("wsB needs_verdict = %v; wsA's verdict must not count for wsB's run", got)
	}
	if got := refs(all(wsA, Filter{NeedsVerdict: true}).Runs); !eq(got, []string{"brd_01/run_03"}) {
		t.Errorf("wsA needs_verdict = %v", got)
	}
	sa, _ := s.Scopes(ctx, wsA)
	sb, _ := s.Scopes(ctx, wsB)
	if len(sa) != 1 || sa[0].Runs != 3 || *sa[0].Name != "Press" || len(sb) != 1 || sb[0].Runs != 1 || *sb[0].Name != "Press (B)" {
		t.Errorf("scopes: wsA %+v, wsB %+v; want each its own count and name", sa, sb)
	}

	// No workspace named: nothing is read or written.
	if _, err := s.Upsert(ctx, "", []Run{mk("brd_09/run_01", "running", 0, t0)}, now); !errors.Is(err, ErrNoWorkspace) {
		t.Errorf("upsert without a workspace: %v", err)
	}
	if p, err := s.List(ctx, "", Filter{Limit: 10}); !errors.Is(err, ErrNoWorkspace) || len(p.Runs) != 0 {
		t.Errorf("list without a workspace: %v %v", refs(p.Runs), err)
	}
	if sc, err := s.Scopes(ctx, ""); !errors.Is(err, ErrNoWorkspace) || len(sc) != 0 {
		t.Errorf("scopes without a workspace: %+v %v", sc, err)
	}
}

func TestMemStoreKeepsWorkspacesApart(t *testing.T) {
	vs := verdicts.NewMemStore()
	isolationContract(t, NewMemStore(vs), func(v verdicts.Verdict) {
		if _, _, err := vs.Insert(context.Background(), v); err != nil {
			t.Fatal(err)
		}
	})
}
