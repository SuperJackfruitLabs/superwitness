package source

import "context"

// EvidenceWorkspace says which workspace the sources answer for. SuperPipeline and the hub show
// superwitness's own credential one workspace's runs and no other's, so what Fetch, ListSpans,
// ListLogs and the transcript reads return belongs to that workspace alone. It is an error when
// the workspace cannot be told; nothing is then shown to anyone.
type EvidenceWorkspace func(ctx context.Context) (string, error)

// FixedWorkspace is an EvidenceWorkspace that always answers workspace.
func FixedWorkspace(workspace string) EvidenceWorkspace {
	return func(context.Context) (string, error) { return workspace, nil }
}

// Shows reports whether a caller of workspace may be shown what the sources answer: only when
// it is the workspace they answer for. A nil EvidenceWorkspace, or an empty workspace on either
// side, shows nobody anything.
func (f EvidenceWorkspace) Shows(ctx context.Context, workspace string) (bool, error) {
	if f == nil || workspace == "" {
		return false, nil
	}
	owner, err := f(ctx)
	if err != nil {
		return false, err
	}
	return owner != "" && owner == workspace, nil
}
