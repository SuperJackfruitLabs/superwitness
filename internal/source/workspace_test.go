package source

import (
	"context"
	"errors"
	"testing"
)

func TestEvidenceWorkspaceShowsOnlyItsOwnWorkspace(t *testing.T) {
	ctx := context.Background()
	owner := FixedWorkspace("org_000000000000000000aa")
	for name, c := range map[string]struct {
		f    EvidenceWorkspace
		ws   string
		want bool
	}{
		"the workspace the sources answer for": {owner, "org_000000000000000000aa", true},
		"another workspace":                    {owner, "org_000000000000000000bb", false},
		"a prefix of it":                       {owner, "org_000000000000000000a", false},
		"no workspace":                         {owner, "", false},
		"no owner known":                       {nil, "org_000000000000000000aa", false},
		"an empty owner":                       {FixedWorkspace(""), "", false},
		"an empty owner, a named caller":       {FixedWorkspace(""), "org_000000000000000000aa", false},
	} {
		if got, err := c.f.Shows(ctx, c.ws); err != nil || got != c.want {
			t.Errorf("%s: %v %v; want %v", name, got, err, c.want)
		}
	}
	down := errors.New("issuer unreachable")
	failing := EvidenceWorkspace(func(context.Context) (string, error) { return "", down })
	if got, err := failing.Shows(ctx, "org_000000000000000000aa"); got || !errors.Is(err, down) {
		t.Errorf("an owner that cannot be told: %v %v; want false and the error", got, err)
	}
}
