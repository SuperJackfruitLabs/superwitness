package auth

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMiddleware(t *testing.T) {
	var seen Principal
	h := Middleware(DevAuthenticator{})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen, _ = PrincipalFrom(r.Context())
		w.WriteHeader(204)
	}))

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/v1/x", nil))
	if rec.Code != 401 || rec.Header().Get("WWW-Authenticate") == "" || !strings.Contains(rec.Body.String(), `"unauthenticated"`) {
		t.Errorf("no token: %d %q", rec.Code, rec.Body.String())
	}

	req := httptest.NewRequest("GET", "/v1/x", nil)
	req.Header.Set("Authorization", "Bearer dev:prn_canary:service")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 204 || seen.Kind != KindService {
		t.Errorf("service (the canary) must be admitted: %d %+v", rec.Code, seen)
	}

	req = httptest.NewRequest("GET", "/v1/x", nil)
	req.Header.Set("Authorization", "Bearer garbage")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 401 {
		t.Errorf("garbage token: %d", rec.Code)
	}

	req = httptest.NewRequest("GET", "/v1/x", nil)
	req.Header.Set("Authorization", "Bearer dev:prn_agent01:agent")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 204 || seen.ID != "prn_agent01" || seen.Kind != KindAgent {
		t.Errorf("agent: %d %+v", rec.Code, seen)
	}
}

func TestDevAuthenticatorRejectsMalformed(t *testing.T) {
	for _, tok := range []string{"", "dev", "dev::agent", "dev:prn_a:robot", "prod:prn_a:agent",
		"dev:prn_a:agent:", "dev:prn_a:agent:runs:write,,x"} {
		if _, err := (DevAuthenticator{}).Verify(t.Context(), tok); err == nil {
			t.Errorf("%q accepted", tok)
		}
	}
}

func TestDevAuthenticatorScopes(t *testing.T) {
	p, err := (DevAuthenticator{}).Verify(t.Context(), "dev:prn_reporter01:service:runs:write,evidence:read")
	if err != nil {
		t.Fatal(err)
	}
	if p.ID != "prn_reporter01" || p.Kind != KindService || !p.HasScope("runs:write") || !p.HasScope("evidence:read") {
		t.Errorf("got %+v", p)
	}
	p, err = (DevAuthenticator{}).Verify(t.Context(), "dev:prn_reporter01:service")
	if err != nil || p.HasScope("runs:write") {
		t.Errorf("no scopes segment: %+v %v", p, err)
	}
}

type notEnabled struct{}

func (notEnabled) Verify(context.Context, string) (Principal, error) {
	return Principal{}, &NotEnabledError{Org: "org_01"}
}

func TestMiddlewareAnswersProductNotEnabled(t *testing.T) {
	h := Middleware(notEnabled{})(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }))
	req := httptest.NewRequestWithContext(t.Context(), "GET", "/v1/x", nil)
	req.Header.Set("Authorization", "Bearer anything")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 403 || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("%d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if got := strings.TrimSpace(rec.Body.String()); got != `{"error":"product_not_enabled","org":"org_01"}` {
		t.Errorf("body = %s; want the contract's exact shape", got)
	}
}

type fixedPrincipal Principal

func (p fixedPrincipal) Verify(context.Context, string) (Principal, error) { return Principal(p), nil }

// Every record belongs to the caller's workspace, so a verified token that names none is refused.
func TestMiddlewareRefusesATokenWithNoWorkspace(t *testing.T) {
	reached := false
	next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true })
	req := httptest.NewRequestWithContext(t.Context(), "GET", "/v1/x", nil)
	req.Header.Set("Authorization", "Bearer anything")
	rec := httptest.NewRecorder()
	Middleware(fixedPrincipal{ID: "prn_human01", Kind: KindHuman})(next).ServeHTTP(rec, req)
	if rec.Code != 401 || reached {
		t.Errorf("no workspace: %d, handler reached=%v; want 401 and not reached", rec.Code, reached)
	}
	rec = httptest.NewRecorder()
	Middleware(fixedPrincipal{ID: "prn_human01", Kind: KindHuman, Tenant: "org_000000000000000000aa"})(next).ServeHTTP(rec, req)
	if rec.Code != 200 || !reached {
		t.Errorf("with a workspace: %d, handler reached=%v", rec.Code, reached)
	}
}

func TestGateRefusesASessionWithNoWorkspace(t *testing.T) {
	reached := false
	g := Gate{Bearer: DevAuthenticator{}, Sessions: sessions{"nowhere": {ID: "prn_human01", Kind: KindHuman}}, Cookie: "sw_session", Origin: origin}
	h := g.Middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	if rec := send(h, "GET", "", "nowhere", ""); rec.Code != 401 || reached {
		t.Errorf("a session with no workspace: %d, handler reached=%v; want 401 and not reached", rec.Code, reached)
	}
}

func TestOwnWorkspace(t *testing.T) {
	jwt := func(payload string) string {
		return "eyJhbGciOiJFZERTQSJ9." + base64.RawURLEncoding.EncodeToString([]byte(payload)) + ".c2ln"
	}
	for name, c := range map[string]struct{ token, want string }{
		"plane org":          {jwt(`{"org":"org_000000000000000000aa","sub":"prn_x"}`), "org_000000000000000000aa"},
		"hub tenant":         {jwt(`{"tenant":"fleet_01"}`), "fleet_01"},
		"org wins":           {jwt(`{"org":"org_000000000000000000aa","tenant":"fleet_01"}`), "org_000000000000000000aa"},
		"no workspace":       {jwt(`{"sub":"prn_x"}`), ""},
		"org not a string":   {jwt(`{"org":7}`), ""},
		"not a JWT":          {"svc-token", ""},
		"payload not JSON":   {"a." + base64.RawURLEncoding.EncodeToString([]byte("nope")) + ".c", ""},
		"payload not b64":    {"a.!!!.c", ""},
		"payload not object": {jwt(`["org"]`), ""},
	} {
		got, err := OwnWorkspace(c.token)
		if got != c.want || (c.want == "") != (err != nil) {
			t.Errorf("%s: %q %v; want %q", name, got, err, c.want)
		}
	}
	// SourceWorkspace reads the token source's current token, and fails with it.
	ts := &StaticTokenSource{Value: jwt(`{"org":"org_000000000000000000aa"}`)}
	if ws, err := SourceWorkspace(ts)(t.Context()); err != nil || ws != "org_000000000000000000aa" {
		t.Errorf("SourceWorkspace: %q %v", ws, err)
	}
	if ws, err := SourceWorkspace(&StaticTokenSource{Err: ErrTokenRejected})(t.Context()); err == nil || ws != "" {
		t.Errorf("SourceWorkspace with no token: %q %v; want an error", ws, err)
	}
}
