package api_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SuperJackfruitLabs/superwitness/internal/api"
	"github.com/SuperJackfruitLabs/superwitness/internal/auth"
	"github.com/SuperJackfruitLabs/superwitness/internal/join"
	"github.com/SuperJackfruitLabs/superwitness/internal/runs"
	"github.com/SuperJackfruitLabs/superwitness/internal/source"
	"github.com/SuperJackfruitLabs/superwitness/internal/source/fake"
	"github.com/SuperJackfruitLabs/superwitness/internal/verdicts"
)

// Two workspaces share one superwitness. wsA is the workspace the sources answer for and the one
// that has reported runs, recorded verdicts and holds a rubric. wsB is another workspace whose
// people, agents and reporter are all properly signed in. Every route is then asked, as wsB, for
// what belongs to wsA, and must answer exactly as it does for something that does not exist.
const (
	wsA = "org_000000000000000000aa"
	wsB = "org_000000000000000000bb"

	humanA    = "ws:" + wsA + ":prn_humana01:human"
	reporterA = "ws:" + wsA + ":prn_reportera1:service:runs:write"
	humanB    = "ws:" + wsB + ":prn_humanb01:human"
	graderB   = "ws:" + wsB + ":prn_graderb01:agent:evidence:read,transcripts:read"
	reporterB = "ws:" + wsB + ":prn_reporterb1:service:runs:write"

	devRunRef   = "superpipeline:brd_01/run_01" // a run the sources hold, so wsA's
	devRunPath  = "/v1/runs/superpipeline/brd_01/run_01"
	missingPath = "/v1/runs/superpipeline/brd_01/run_99" // a run nobody holds
	caseRunRef  = "case:press-01@sha256:" + "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
)

// wsAuth accepts "ws:<workspace>:<principal>:<kind>[:<scope>,<scope>]": a verified token whose
// workspace claim is the second segment. It stands in for the issuer; nothing else in these
// tests can name a workspace.
type wsAuth struct{}

func (wsAuth) Verify(_ context.Context, tok string) (auth.Principal, error) {
	parts := strings.SplitN(tok, ":", 5)
	if len(parts) < 4 || parts[0] != "ws" {
		return auth.Principal{}, auth.ErrUnauthenticated
	}
	p := auth.Principal{Tenant: parts[1], ID: parts[2], Kind: auth.PrincipalKind(parts[3])}
	if len(parts) == 5 {
		p.Scopes = strings.Split(parts[4], ",")
	}
	return p, nil
}

type twoWorkspaces struct {
	srv   *httptest.Server
	store *verdicts.MemStore
	runs  *runs.MemStore
	hub   *fake.Dev
}

func newTwoWorkspaces(t *testing.T) *twoWorkspaces {
	t.Helper()
	d, err := fake.NewDev()
	if err != nil {
		t.Fatal(err)
	}
	store := verdicts.NewMemStore()
	rs := runs.NewMemStore(store)
	evidence := source.FixedWorkspace(wsA)
	ops := &api.Ops{
		Evidence: evidence,
		Join: &join.Joiner{Superpipeline: d.SP, AgentPod: d.AP, Traces: d.Traces, Logs: d.Logs, Errors: d.Errors,
			Verdicts: store, Principals: d},
		Spans: d, Logs: d, Attempts: d, Transcripts: d,
		Verdicts:   &verdicts.Service{Store: store, Subjects: &join.Subjects{Superpipeline: d.SP, AgentPod: d.AP, Attempts: d, Evidence: evidence}},
		Runs:       rs,
		RunSources: map[string]string{"prn_reportera1": "superpipeline", "prn_reporterb1": "superpipeline"},
		Rubrics:    store,
		History:    store,
		Now:        func() time.Time { return registryNow },
	}
	s := &api.Server{Ops: ops, Auth: wsAuth{}, SessionCookie: "sw_session", PublicURL: appOrigin,
		Sessions: sessions{
			"cookie-a": {ID: "prn_humana01", Kind: auth.KindHuman, Tenant: wsA},
			"cookie-b": {ID: "prn_humanb01", Kind: auth.KindHuman, Tenant: wsB},
		}}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	w := &twoWorkspaces{srv: srv, store: store, runs: rs, hub: d}

	// What wsA holds, recorded through the API with wsA's own tokens.
	if err := store.InsertRubric(t.Context(), verdicts.Rubric{Workspace: wsA, ID: "press", Version: 1, Name: "Press",
		Scale: json.RawMessage(`{"kind":"score"}`), Body: "A's rubric text", CreatedBy: "prn_humana01", CreatedAt: registryNow}); err != nil {
		t.Fatal(err)
	}
	report := `{"runs":[` + strings.Replace(strings.Replace(runReport, `"running"`, `"succeeded"`, 1), `"title"`, `"stage_key":"review","title"`, 1) +
		`,` + strings.Replace(runReport, "run_01", "run_02", 1) + `]}`
	if st, b := w.do(t, "POST", "/v1/runs", reporterA, "", report); st != 200 || strings.Count(b, `"applied":true`) != 2 {
		t.Fatalf("wsA report: %d %s", st, b)
	}
	return w
}

// do sends a request as a bearer token or, with cookie set, as a browser session (writes carry
// the app's Origin). It follows no redirect.
func (w *twoWorkspaces) do(t *testing.T, method, path, token, cookie, body string) (int, string) {
	t.Helper()
	st, b, _ := w.doH(t, method, path, token, cookie, body)
	return st, b
}

func (w *twoWorkspaces) doH(t *testing.T, method, path, token, cookie, body string) (int, string, http.Header) {
	t.Helper()
	req, _ := http.NewRequestWithContext(t.Context(), method, w.srv.URL+path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if cookie != "" {
		req.Header.Set("Cookie", "sw_session="+cookie)
		req.Header.Set("Origin", appOrigin)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), resp.Header
}

func (w *twoWorkspaces) verdict(t *testing.T, token, body string) (int, string, string) {
	t.Helper()
	st, b := w.do(t, "POST", "/v1/verdicts", token, "", body)
	var v struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal([]byte(b), &v)
	return st, b, v.ID
}

func verdictBody(key, kind, ref, standard, extra string) string {
	return `{"idempotency_key":"` + key + `","subject_kind":"` + kind + `","subject_ref":"` + ref + `","standard":"` + standard +
		`","value":{"score":0.5}` + extra + `}`
}

// sameAsMissing asks for something another workspace holds and for something nobody holds, and
// requires the two answers to be the same status and the same body once the two names are
// replaced by one: nothing in the answer may tell them apart.
func (w *twoWorkspaces) sameAsMissing(t *testing.T, name, method, token, cookie, theirs, missing, theirsName, missingName, body, missingBody string, wantStatus int, wantCode string) {
	t.Helper()
	st1, b1 := w.do(t, method, theirs, token, cookie, body)
	st2, b2 := w.do(t, method, missing, token, cookie, missingBody)
	if st1 != wantStatus || errCode(t, []byte(b1)) != wantCode {
		t.Errorf("%s: another workspace's answered %d %s; want %d %s", name, st1, b1, wantStatus, wantCode)
	}
	if st1 != st2 || strings.ReplaceAll(b1, theirsName, "X") != strings.ReplaceAll(b2, missingName, "X") {
		t.Errorf("%s: another workspace's record does not answer like a missing one:\n  theirs:  %d %s  missing: %d %s", name, st1, b1, st2, b2)
	}
}

// The sources hold one workspace's runs. Every read of a run's evidence, from another workspace,
// answers as for a run that does not exist: the document, spans, logs, both transcript reads and
// the by-attempt lookup, with a token and with a session.
func TestAnotherWorkspaceCannotReadARunsEvidence(t *testing.T) {
	w := newTwoWorkspaces(t)

	// wsA, which the sources answer for, reads its run.
	if st, b := w.do(t, "GET", devRunPath, humanA, "", ""); st != 200 || !strings.Contains(b, `"ref":"`+devRunRef+`"`) {
		t.Fatalf("wsA run document: %d %s", st, b)
	}
	if st, b := w.do(t, "GET", devRunPath+"/spans", humanA, "", ""); st != 200 || !strings.Contains(b, `"span_id"`) {
		t.Fatalf("wsA spans: %d %s", st, b)
	}
	if st, b := w.do(t, "GET", devRunPath+"/logs", humanA, "", ""); st != 200 || !strings.Contains(b, `"message"`) {
		t.Fatalf("wsA logs: %d %s", st, b)
	}
	if st, b := w.do(t, "GET", devRunPath+"/transcript", "", "cookie-a", ""); st != 200 || !strings.Contains(b, `"attempt_id":"attempt_01"`) {
		t.Fatalf("wsA transcript: %d %s", st, b)
	}
	if st, _, h := w.doH(t, "GET", "/v1/runs/by-attempt/attempt_01", humanA, "", ""); st != 302 || h.Get("Location") != devRunPath {
		t.Fatalf("wsA by-attempt: %d %q", st, h.Get("Location"))
	}
	asked := len(w.hub.AP.Seen())

	for _, c := range []struct{ name, token, cookie string }{{"a person's token", humanB, ""}, {"an agent's token", graderB, ""}, {"a session", "", "cookie-b"}} {
		for _, r := range []struct {
			suffix, code string
			status       int
		}{{"", "run_not_found", 404}, {"/spans", "run_not_found", 404}, {"/logs", "run_not_found", 404}, {"/spans?limit=1", "run_not_found", 404},
			{"/logs?level=error", "run_not_found", 404}} {
			w.sameAsMissing(t, c.name+" GET run"+r.suffix, "GET", c.token, c.cookie, devRunPath+r.suffix, missingPath+r.suffix,
				"run_01", "run_99", "", "", r.status, r.code)
		}
		w.sameAsMissing(t, c.name+" by-attempt", "GET", c.token, c.cookie, "/v1/runs/by-attempt/attempt_01", "/v1/runs/by-attempt/attempt_99",
			"attempt_01", "attempt_99", "", "", 404, "attempt_not_found")
	}
	// Transcripts need transcripts:read on a token, or a session: wsB has both, and still nothing.
	for _, c := range []struct{ name, token, cookie string }{{"an agent granted transcripts:read", graderB, ""}, {"a session", "", "cookie-b"}} {
		for _, suffix := range []string{"/transcript", "/transcript?attempt=attempt_01", "/transcript/items/3", "/transcript/items/3?full=1&attempt=attempt_01"} {
			w.sameAsMissing(t, c.name+" GET run"+suffix, "GET", c.token, c.cookie, devRunPath+suffix, missingPath+suffix,
				"run_01", "run_99", "", "", 404, "attempt_not_found")
		}
	}
	// None of wsB's reads reached the hub's ledger.
	if n := len(w.hub.AP.Seen()); n != asked {
		t.Errorf("wsB's reads reached the hub %d times", n-asked)
	}
}

// Traces and logs are matched by run id alone. Even the workspace the sources answer for is
// shown them only for a run superpipeline or the hub knows as its own.
func TestSpansAndLogsNeedARunTheSourcesKnow(t *testing.T) {
	w := newTwoWorkspaces(t)
	for _, suffix := range []string{"/spans", "/logs"} {
		if st, b := w.do(t, "GET", missingPath+suffix, humanA, "", ""); st != 404 || errCode(t, []byte(b)) != "run_not_found" {
			t.Errorf("wsA, a run neither source knows, %s: %d %s; want 404 run_not_found", suffix, st, b)
		}
	}
	// One source down and the other without the run: it cannot be told whose the run is.
	w.hub.SP.Status = source.StatusUnavailable
	if st, b := w.do(t, "GET", missingPath+"/spans", humanA, "", ""); st != 503 || errCode(t, []byte(b)) != "superpipeline_unavailable" {
		t.Errorf("wsA spans with superpipeline down and the hub without the run: %d %s", st, b)
	}
	// The other source still vouches for the run it holds.
	if st, b := w.do(t, "GET", devRunPath+"/spans", humanA, "", ""); st != 200 {
		t.Errorf("wsA spans with superpipeline down, the hub holding the run: %d %s", st, b)
	}
}

// A verdict is recorded in the caller's workspace and can name only that workspace's run,
// attempt, rubric and earlier verdict.
func TestAnotherWorkspaceCannotJudgeOrCorrect(t *testing.T) {
	w := newTwoWorkspaces(t)
	st, b, aID := w.verdict(t, humanA, verdictBody("shared-key", "run", devRunRef, "rubric:press@1", ""))
	if st != 201 || aID == "" {
		t.Fatalf("wsA verdict: %d %s", st, b)
	}
	if st, b, _ := w.verdict(t, humanA, verdictBody("a-case", "eval_case_run", caseRunRef, "case:press-01", "")); st != 201 {
		t.Fatalf("wsA case verdict: %d %s", st, b)
	}

	for _, tok := range []string{humanB, graderB} {
		// wsA's run and attempt are not subjects wsB can judge.
		w.sameAsMissing(t, "judge a run", "POST", tok, "", "/v1/verdicts", "/v1/verdicts", "run_01", "run_99",
			verdictBody("b-run", "run", devRunRef, "stage:review", ""),
			verdictBody("b-run", "run", "superpipeline:brd_01/run_99", "stage:review", ""), 404, "subject_not_found")
		w.sameAsMissing(t, "judge an attempt", "POST", tok, "", "/v1/verdicts", "/v1/verdicts", "attempt_01", "attempt_99",
			verdictBody("b-attempt", "attempt", "attempt_01", "stage:review", ""),
			verdictBody("b-attempt", "attempt", "attempt_99", "stage:review", ""), 404, "subject_not_found")
		// wsA's rubric is not a standard wsB can name.
		w.sameAsMissing(t, "name a rubric", "POST", tok, "", "/v1/verdicts", "/v1/verdicts", "press", "nope",
			verdictBody("b-rubric", "eval_case_run", caseRunRef, "rubric:press@1", ""),
			verdictBody("b-rubric", "eval_case_run", caseRunRef, "rubric:nope@1", ""), 422, "unknown_rubric")
		// wsA's verdict is not one wsB can supersede.
		w.sameAsMissing(t, "supersede a verdict", "POST", tok, "", "/v1/verdicts", "/v1/verdicts", aID, "vrd_doesnotexist",
			verdictBody("b-sup", "eval_case_run", caseRunRef, "case:press-01", `,"supersedes":"`+aID+`"`),
			verdictBody("b-sup", "eval_case_run", caseRunRef, "case:press-01", `,"supersedes":"vrd_doesnotexist"`), 422, "supersedes_not_found")
	}

	// The idempotency key wsA used is free in wsB: a new verdict of wsB's own, neither a replay
	// of wsA's verdict (200 with its body) nor a conflict with it (409).
	st, b, bID := w.verdict(t, humanB, verdictBody("shared-key", "eval_case_run", caseRunRef, "case:press-01", ""))
	if st != 201 || bID == "" || bID == aID || strings.Contains(b, "rubric:press@1") {
		t.Fatalf("wsB verdict with a key wsA used: %d %s; want 201 and its own verdict", st, b)
	}

	// History: each workspace reads its own verdicts on a subject; a subject only wsA judged has
	// none for wsB, exactly as a subject nobody judged.
	hist := func(tok, kind, ref string) (int, string) {
		return w.do(t, "GET", "/v1/verdicts?subject_kind="+kind+"&subject_ref="+ref, tok, "", "")
	}
	if st, b := hist(humanB, "run", devRunRef); st != 200 || b != `{"verdicts":[]}`+"\n" {
		t.Errorf("wsB history of a run wsA judged: %d %s; want no verdicts", st, b)
	}
	if _, never := hist(humanB, "run", "superpipeline:brd_01/run_99"); never != `{"verdicts":[]}`+"\n" {
		t.Errorf("history of a subject nobody judged: %s", never)
	}
	if st, b := w.do(t, "GET", "/v1/verdicts?subject_kind=run&subject_ref="+devRunRef, "", "cookie-b", ""); st != 200 || b != `{"verdicts":[]}`+"\n" {
		t.Errorf("wsB session history of a run wsA judged: %d %s", st, b)
	}
	if _, b := hist(humanA, "run", devRunRef); !strings.Contains(b, aID) || strings.Count(b, `"id"`) != 1 {
		t.Errorf("wsA history of its run: %s; want only %s, untouched", b, aID)
	}
	_, ha := hist(humanA, "eval_case_run", caseRunRef)
	_, hb := hist(humanB, "eval_case_run", caseRunRef)
	if strings.Contains(ha, bID) || strings.Count(ha, `"id"`) != 1 || !strings.Contains(hb, bID) || strings.Count(hb, `"id"`) != 1 ||
		strings.Contains(hb, "prn_humana01") {
		t.Errorf("a subject both judged: wsA reads %s, wsB reads %s; want each only its own", ha, hb)
	}
	if strings.Contains(ha, `"superseded_by":"`) {
		t.Errorf("wsA's verdict was superseded: %s", ha)
	}

	// wsA's run document shows wsA's verdict and never wsB's.
	_, doc := w.do(t, "GET", devRunPath, humanA, "", "")
	if !strings.Contains(doc, aID) || strings.Contains(doc, bID) {
		t.Errorf("wsA's run document: want %s and not %s in %s", aID, bID, doc)
	}
}

// The run registry: a workspace lists, counts, pages and filters only the runs its own reporters
// reported, and a report can neither change nor reveal another workspace's run.
func TestAnotherWorkspaceCannotListOrChangeRuns(t *testing.T) {
	w := newTwoWorkspaces(t)
	if st, b, _ := w.verdict(t, humanA, verdictBody("a-run", "run", devRunRef, "stage:review", "")); st != 201 {
		t.Fatalf("wsA verdict: %d %s", st, b)
	}
	type page struct {
		Runs []struct {
			ExternalRef   string          `json:"external_ref"`
			Status        string          `json:"status"`
			Title         *string         `json:"title"`
			LatestVerdict json.RawMessage `json:"latest_verdict"`
		} `json:"runs"`
		NextCursor *string        `json:"next_cursor"`
		Counts     map[string]int `json:"counts"`
	}
	list := func(tok, cookie, query string) page {
		t.Helper()
		st, b := w.do(t, "GET", "/v1/runs"+query, tok, cookie, "")
		var p page
		if st != 200 || json.Unmarshal([]byte(b), &p) != nil {
			t.Fatalf("GET /v1/runs%s: %d %s", query, st, b)
		}
		return p
	}
	total := func(p page) (n int) {
		for _, c := range p.Counts {
			n += c
		}
		return n
	}

	a := list(humanA, "", "")
	if len(a.Runs) != 2 || total(a) != 2 {
		t.Fatalf("wsA lists %+v; want its two runs", a)
	}
	// wsB lists nothing, whatever it filters by, and no count tells it wsA has runs.
	for _, q := range []string{"", "?source=superpipeline", "?scope=brd_01", "?stage_key=review", "?status=succeeded&status=running",
		"?needs_verdict=true", "?since=2026-01-01T00:00:00Z", "?until=2027-01-01T00:00:00Z", "?limit=1"} {
		for _, c := range []struct{ tok, cookie string }{{humanB, ""}, {graderB, ""}, {reporterB, ""}, {"", "cookie-b"}} {
			if p := list(c.tok, c.cookie, q); len(p.Runs) != 0 || total(p) != 0 || p.NextCursor != nil {
				t.Errorf("wsB GET /v1/runs%s = %+v; want no runs and zero counts", q, p)
			}
		}
	}
	// A cursor from wsA's listing does not page wsB into wsA's runs.
	first := list(humanA, "", "?limit=1")
	if first.NextCursor == nil {
		t.Fatal("wsA's first page has no cursor")
	}
	if p := list(humanB, "", "?cursor="+*first.NextCursor); len(p.Runs) != 0 {
		t.Errorf("wsB paged into wsA's runs: %+v", p.Runs)
	}
	if st, b := w.do(t, "GET", "/v1/scopes", humanB, "", ""); st != 200 || b != `{"scopes":[]}`+"\n" {
		t.Errorf("wsB scopes: %d %s; want none", st, b)
	}

	// wsB's reporter reports the same source and external_ref, older than wsA's report. It is
	// applied as wsB's own run. Were the row shared, it would be refused as stale and so tell
	// wsB that wsA holds the run, or overwrite it.
	mine := strings.NewReplacer(`"running"`, `"failed"`, `"Draft the release note"`, `"B's own run"`, `"Press"`, `"Press (B)"`,
		`"reported_at":"2026-10-06T09:00:01Z"`, `"reported_at":"2026-10-06T08:00:00Z"`).Replace(runReport)
	if st, b := w.do(t, "POST", "/v1/runs", reporterB, "", mine); st != 200 || !strings.Contains(b, `"applied":true`) {
		t.Fatalf("wsB report of a run wsA also holds: %d %s; want it applied as wsB's own", st, b)
	}
	a, b := list(humanA, "", ""), list(humanB, "", "")
	if len(a.Runs) != 2 || a.Counts["succeeded"] != 1 || a.Counts["running"] != 1 || a.Counts["failed"] != 0 {
		t.Errorf("wsA after wsB's report: %+v", a)
	}
	for _, r := range a.Runs {
		if r.ExternalRef == "brd_01/run_01" && (r.Status != "succeeded" || *r.Title != "Draft the release note" || string(r.LatestVerdict) == "null") {
			t.Errorf("wsA's run was changed by wsB's report: %+v", r)
		}
	}
	if len(b.Runs) != 1 || b.Runs[0].Status != "failed" || *b.Runs[0].Title != "B's own run" || total(b) != 1 {
		t.Fatalf("wsB after its report: %+v; want exactly its own run", b)
	}
	// wsA's verdict on the run is not shown on wsB's run of the same name, which still needs one.
	if string(b.Runs[0].LatestVerdict) != "null" {
		t.Errorf("wsB's run shows wsA's verdict: %s", b.Runs[0].LatestVerdict)
	}
	if p := list(humanB, "", "?needs_verdict=true"); len(p.Runs) != 1 {
		t.Errorf("wsB needs_verdict: %+v; wsA's verdict must not count for wsB's run", p.Runs)
	}
	if _, sc := w.do(t, "GET", "/v1/scopes", humanB, "", ""); sc != `{"scopes":[{"source":"superpipeline","id":"brd_01","name":"Press (B)","runs":1}]}`+"\n" {
		t.Errorf("wsB scopes after its report: %s", sc)
	}
	if _, sc := w.do(t, "GET", "/v1/scopes", humanA, "", ""); sc != `{"scopes":[{"source":"superpipeline","id":"brd_01","name":"Press","runs":2}]}`+"\n" {
		t.Errorf("wsA scopes after wsB's report: %s", sc)
	}
	// Holding a registry row of that name still gives wsB none of the run's evidence.
	if st, body := w.do(t, "GET", devRunPath, humanB, "", ""); st != 404 || errCode(t, []byte(body)) != "run_not_found" {
		t.Errorf("wsB run document after reporting the same name: %d %s", st, body)
	}
	if st, body := w.do(t, "GET", devRunPath+"/spans", humanB, "", ""); st != 404 {
		t.Errorf("wsB spans after reporting the same name: %d %s", st, body)
	}
}

// A report cannot say which workspace it is for: the workspace is the reporter's own.
func TestAReportCannotNameAWorkspace(t *testing.T) {
	w := newTwoWorkspaces(t)
	for _, field := range []string{`"workspace":"` + wsA + `",`, `"org":"` + wsA + `",`, `"tenant":"` + wsA + `",`} {
		body := strings.Replace(strings.Replace(runReport, "run_01", "run_77", 1), `{"source"`, `{`+field+`"source"`, 1)
		if st, b := w.do(t, "POST", "/v1/runs", reporterB, "", body); st != 422 {
			t.Errorf("a report with %s: %d %s; want it refused", field, st, b)
		}
	}
	// Nor can a query string or a header.
	req, _ := http.NewRequestWithContext(t.Context(), "GET", w.srv.URL+"/v1/runs?workspace="+wsA+"&org="+wsA+"&tenant="+wsA, nil)
	req.Header.Set("Authorization", "Bearer "+humanB)
	for _, h := range []string{"X-Workspace", "X-Org", "X-Tenant", "X-On-Behalf-Of"} {
		req.Header.Set(h, wsA)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"runs":[]`) {
		t.Errorf("wsB naming wsA in the query and headers: %d %s; want its own empty list", resp.StatusCode, body)
	}
	// A verdict request has no workspace field either.
	if st, b, _ := w.verdict(t, humanB, `{"workspace":"`+wsA+`",`+verdictBody("k", "run", devRunRef, "stage:review", "")[1:]); st != 400 {
		t.Errorf("a verdict naming a workspace: %d %s; want 400", st, b)
	}
}

// Rubrics belong to a workspace: another's is not listed and not found.
func TestAnotherWorkspaceCannotReadRubrics(t *testing.T) {
	w := newTwoWorkspaces(t)
	if st, b := w.do(t, "GET", "/v1/rubrics", humanA, "", ""); st != 200 || !strings.Contains(b, `"standard":"rubric:press@1"`) {
		t.Fatalf("wsA rubrics: %d %s", st, b)
	}
	if st, b := w.do(t, "GET", "/v1/rubrics/press/1", humanA, "", ""); st != 200 || !strings.Contains(b, "A's rubric text") {
		t.Fatalf("wsA rubric: %d %s", st, b)
	}
	for _, c := range []struct{ tok, cookie string }{{humanB, ""}, {graderB, ""}, {"", "cookie-b"}} {
		if st, b := w.do(t, "GET", "/v1/rubrics", c.tok, c.cookie, ""); st != 200 || b != `{"rubrics":[]}`+"\n" {
			t.Errorf("wsB rubrics: %d %s; want none", st, b)
		}
		w.sameAsMissing(t, "GET a rubric", "GET", c.tok, c.cookie, "/v1/rubrics/press/1", "/v1/rubrics/nope/1", "press", "nope", "", "", 404, "rubric_not_found")
	}
}

// /v1/me says who the caller is and nothing about anyone else.
func TestMeIsTheCallersOwn(t *testing.T) {
	w := newTwoWorkspaces(t)
	if st, b := w.do(t, "GET", "/v1/me", humanB, "", ""); st != 200 || !strings.Contains(b, `"principal":"prn_humanb01"`) || strings.Contains(b, "prn_humana01") {
		t.Errorf("me: %d %s", st, b)
	}
}

// With no workspace known for the sources (nothing wired, or the issuer unreachable), nobody is
// shown a run's evidence; stored records still answer for their own workspace.
func TestEvidenceIsShownToNobodyWhenItsWorkspaceIsUnknown(t *testing.T) {
	d, err := fake.NewDev()
	if err != nil {
		t.Fatal(err)
	}
	store := verdicts.NewMemStore()
	ops := &api.Ops{Join: &join.Joiner{Superpipeline: d.SP, AgentPod: d.AP, Traces: d.Traces, Logs: d.Logs, Errors: d.Errors, Verdicts: store},
		Spans: d, Logs: d, Attempts: d, Transcripts: d, Runs: runs.NewMemStore(store), Rubrics: store, History: store,
		Verdicts: &verdicts.Service{Store: store, Subjects: &join.Subjects{Superpipeline: d.SP, AgentPod: d.AP, Attempts: d}}}
	srv := httptest.NewServer((&api.Server{Ops: ops, Auth: wsAuth{}}).Handler())
	t.Cleanup(srv.Close)
	w := &twoWorkspaces{srv: srv}
	for _, path := range []string{devRunPath, devRunPath + "/spans", devRunPath + "/logs", "/v1/runs/by-attempt/attempt_01"} {
		if st, b := w.do(t, "GET", path, humanA, "", ""); st != 404 {
			t.Errorf("no evidence workspace wired, GET %s: %d %s; want 404", path, st, b)
		}
	}
	if st, b := w.do(t, "POST", "/v1/verdicts", humanA, "", verdictBody("k", "run", devRunRef, "stage:review", "")); st != 404 {
		t.Errorf("no evidence workspace wired, judging a run: %d %s; want 404 subject_not_found", st, b)
	}
	if st, b := w.do(t, "GET", "/v1/runs", humanA, "", ""); st != 200 {
		t.Errorf("the registry without an evidence workspace: %d %s", st, b)
	}

	ops.Evidence = func(context.Context) (string, error) { return "", context.DeadlineExceeded }
	for _, path := range []string{devRunPath, devRunPath + "/spans", devRunPath + "/logs", "/v1/runs/by-attempt/attempt_01"} {
		for _, tok := range []string{humanA, humanB} {
			st, b, h := w.doH(t, "GET", path, tok, "", "")
			if st != 503 || errCode(t, []byte(b)) != "source_unavailable" || h.Get("Retry-After") == "" {
				t.Errorf("evidence workspace unknown, GET %s: %d %s; want a retryable 503 for every workspace alike", path, st, b)
			}
		}
	}
}
