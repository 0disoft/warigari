package domain

import (
	"reflect"
	"slices"
	"testing"
)

func TestLocalStateCanonicalKeepsIndependentMetadata(t *testing.T) {
	active, target, accepted, remote, identity := "second", "target", "accepted", "remote", "directory"
	retryable := true
	state := LocalState{
		ActiveID: &active,
		Sync:     &Sync{AcceptedRevision: &accepted, RemoteRevision: &remote},
		Workspaces: []LocalWorkspace{
			{WorkspaceID: "second", TargetRevision: &target, Bindings: []Binding{
				{EntityID: "b"},
				{EntityID: "a", AppliedRevision: &target, DirectoryIdentity: &identity},
			}, Diagnostics: []Diagnostic{{Code: "fixture", Retryable: &retryable}}},
			{WorkspaceID: "first", Bindings: []Binding{}},
		},
	}
	original := Clone(state)
	want := Clone(state)
	slices.Reverse(want.Workspaces)
	slices.Reverse(want.Workspaces[1].Bindings)
	canonical := state.Canonical()
	if !reflect.DeepEqual(canonical, want) || Hash(canonical) != Hash(want) {
		t.Fatalf("local canonical state differs from the sorted JSON copy: %+v", canonical)
	}

	*canonical.ActiveID = "changed"
	*canonical.Sync.AcceptedRevision = "changed"
	*canonical.Sync.RemoteRevision = "changed"
	workspace := &canonical.Workspaces[1]
	*workspace.TargetRevision = "changed"
	*workspace.Bindings[0].AppliedRevision = "changed"
	*workspace.Bindings[0].DirectoryIdentity = "changed"
	*workspace.Diagnostics[0].Retryable = false
	workspace.Bindings[1].EntityID = "changed"
	workspace.Diagnostics[0].Code = "changed"
	workspace.WorkspaceID = "changed"
	if !reflect.DeepEqual(state, original) {
		t.Fatalf("editing the canonical copy changed its input: %+v", state)
	}
}
