package storage

import (
	"os"

	"warigari/internal/adapters/fileops"
	"warigari/internal/domain"
)

func binding(local *domain.LocalWorkspace, id string) *domain.Binding {
	for i := range local.Bindings {
		if local.Bindings[i].EntityID == id {
			return &local.Bindings[i]
		}
	}
	return nil
}

func bindingsByID(local *domain.LocalWorkspace) map[string]*domain.Binding {
	if local == nil {
		return nil
	}
	bindings := make(map[string]*domain.Binding, len(local.Bindings))
	for i := range local.Bindings {
		b := &local.Bindings[i]
		bindings[b.EntityID] = b
	}
	return bindings
}

func hasRecordedPlacement(b *domain.Binding, desired string) bool {
	return b != nil && b.ActualPath == desired && b.AppliedRevision != nil
}

func placementIdentityVerified(root *os.Root, b *domain.Binding) bool {
	if root == nil || b == nil || b.DirectoryIdentity == nil {
		return false
	}
	actual, err := fileops.ID(root, b.ActualPath)
	return err == nil && matchesNativeDirectoryIdentity(b, actual)
}

func matchesDirectoryDigest(b *domain.Binding, digest string) bool {
	return b != nil && b.DirectoryIdentity != nil && *b.DirectoryIdentity == digest
}

func matchesNativeDirectoryIdentity(b *domain.Binding, identity string) bool {
	return matchesDirectoryDigest(b, domain.Digest([]byte(identity)))
}
