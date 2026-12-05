package storage

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"strings"
	"warigari/internal/domain"
)

const vaultTreeQuery = `query($owner:String!, $repo:String!, $ref:String!) {
  repository(owner:$owner, name:$repo) {
    nameWithOwner isPrivate
    ref(qualifiedName:$ref) { target { ... on Commit { oid tree { entries { name mode oid } } } } }
  }
}`

const vaultBlobQuery = `query($owner:String!, $repo:String!, $oid:GitObjectID!) {
  repository(owner:$owner, name:$repo) {
    nameWithOwner isPrivate
    object(oid:$oid) { ... on Blob { oid text byteSize isTruncated isBinary } }
  }
}`

const vaultWriteMutation = `mutation($input:CreateCommitOnBranchInput!) {
  createCommitOnBranch(input:$input) { commit { oid } }
}`

type vaultRemote struct {
	head     string
	document []byte
}

func (s *Store) vaultGraphQL(ctx context.Context, query string, variables map[string]any, result any) error {
	// The request file contains only metadata and already-encrypted bytes.
	file, err := os.CreateTemp("", "warigari-vault-request-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	err = json.NewEncoder(file).Encode(map[string]any{"query": query, "variables": variables})
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	raw, err := s.gitClient().Run(ctx, "gh", "", "api", "graphql", "--method", "POST", "--input", file.Name())
	if err != nil {
		return err
	}
	reply := struct {
		Data   any
		Errors []json.RawMessage
	}{Data: result}
	if json.Unmarshal(raw, &reply) != nil || len(reply.Errors) != 0 || reply.Data == nil {
		return domain.Fail("VAULT_REMOTE_FAILED", "GitHub did not confirm the encrypted vault operation.")
	}
	return nil
}

func (s *Store) observeVault(ctx context.Context, c domain.Sync, write bool) (vaultRemote, error) {
	if err := s.syncAccess(ctx, c, write); err != nil {
		return vaultRemote{}, err
	}
	name := c.Repository.Owner + "/" + c.Repository.Name
	var tree struct {
		Repository struct {
			NameWithOwner string
			IsPrivate     bool
			Ref           struct {
				Target struct {
					OID  string
					Tree struct {
						Entries *[]struct {
							Name string
							Mode int
							OID  string
						}
					}
				}
			}
		}
	}
	variables := map[string]any{"owner": c.Repository.Owner, "repo": c.Repository.Name, "ref": "refs/heads/" + c.Branch}
	if err := s.vaultGraphQL(ctx, vaultTreeQuery, variables, &tree); err != nil {
		return vaultRemote{}, err
	}
	if !tree.Repository.IsPrivate || !strings.EqualFold(tree.Repository.NameWithOwner, name) {
		return vaultRemote{}, domain.Fail("SYNC_NOT_PRIVATE", "GitHub did not confirm the private vault repository.")
	}
	target := tree.Repository.Ref.Target
	if !objectID.MatchString(target.OID) || target.Tree.Entries == nil {
		return vaultRemote{}, domain.Fail("VAULT_REMOTE_FAILED", "GitHub did not confirm the vault branch and its root tree.")
	}
	remote := vaultRemote{head: target.OID}
	for _, entry := range *target.Tree.Entries {
		if entry.Name != remoteVaultFile {
			continue
		}
		if (entry.Mode != 0100644 && entry.Mode != 0100755) || !objectID.MatchString(entry.OID) {
			return vaultRemote{}, domain.Fail("SCHEMA_INVALID", "The remote vault path must be an ordinary Git file.")
		}
		document, err := s.readVaultBlob(ctx, c, entry.OID)
		remote.document = document
		return remote, err
	}
	return remote, nil
}

func (s *Store) readVaultBlob(ctx context.Context, c domain.Sync, oid string) ([]byte, error) {
	var blob struct {
		Repository struct {
			NameWithOwner string
			IsPrivate     bool
			Object        struct {
				OID         string
				Text        *string
				ByteSize    int
				IsTruncated bool
				IsBinary    *bool
			}
		}
	}
	variables := map[string]any{"owner": c.Repository.Owner, "repo": c.Repository.Name, "oid": oid}
	if err := s.vaultGraphQL(ctx, vaultBlobQuery, variables, &blob); err != nil {
		return nil, err
	}
	if !blob.Repository.IsPrivate || !strings.EqualFold(blob.Repository.NameWithOwner, c.Repository.Owner+"/"+c.Repository.Name) {
		return nil, domain.Fail("SYNC_NOT_PRIVATE", "GitHub did not confirm the private vault repository.")
	}
	object := blob.Repository.Object
	if object.OID != oid || object.Text == nil || object.IsTruncated || object.IsBinary == nil || *object.IsBinary ||
		object.ByteSize <= 0 || object.ByteSize > vaultFileLimit || object.ByteSize != len(*object.Text) {
		return nil, domain.Fail("SCHEMA_INVALID", "The remote encrypted vault is missing or invalid.")
	}
	return []byte(*object.Text), nil
}

func (s *Store) publishVault(ctx context.Context, c domain.Sync, head string, data []byte) error {
	input := map[string]any{
		"branch":          map[string]string{"repositoryNameWithOwner": c.Repository.Owner + "/" + c.Repository.Name, "branchName": c.Branch},
		"expectedHeadOid": head,
		"message":         map[string]string{"headline": "Update Warigari encrypted vault"},
		"fileChanges": map[string]any{"additions": []map[string]string{{
			"path": remoteVaultFile, "contents": base64.StdEncoding.EncodeToString(data),
		}}},
	}
	var result struct {
		CreateCommitOnBranch struct {
			Commit struct{ OID string }
		}
	}
	if err := s.vaultGraphQL(ctx, vaultWriteMutation, map[string]any{"input": input}, &result); err != nil {
		return domain.Fail("VAULT_UPLOAD_UNCONFIRMED", "GitHub did not confirm the write. Retry vault upload to check for an existing result or a conflict.")
	}
	if !objectID.MatchString(result.CreateCommitOnBranch.Commit.OID) {
		return domain.Fail("VAULT_UPLOAD_UNCONFIRMED", "GitHub did not confirm the commit. Retry vault upload to check its outcome.")
	}
	return nil
}

func (s *Store) syncVault(ctx context.Context, root *os.Root, c domain.Sync, state *localVault, request VaultRequest) (VaultStatus, error) {
	upload := request.Action == "upload"
	localRevision := vaultDigest(state.Document)
	if upload && request.ExpectedRevision != "" && request.ExpectedRevision != localRevision {
		return VaultStatus{}, domain.Fail("PLAN_STALE", "The vault changed. Review the current vault before uploading.")
	}
	remote, err := s.observeVault(ctx, c, upload)
	if err != nil {
		return VaultStatus{}, err
	}
	remoteRevision := vaultDigest(remote.document)
	if request.MergeReview != "" && request.MergeReview != vaultReview(state, remote) {
		return VaultStatus{}, staleVaultReview()
	}
	if localRevision == remoteRevision {
		if localRevision == "" {
			return VaultStatus{}, domain.Fail("VAULT_NOT_FOUND", "No encrypted vault has been uploaded to this catalog.")
		}
		outcome := "unchanged"
		if state.RemoteBase != remoteRevision {
			// Recover from an upload that committed before the local receipt was saved.
			outcome = "confirmed"
		}
		if err := state.acceptVaultBase(root, remote.document); err != nil {
			return VaultStatus{}, err
		}
		return state.status(outcome), nil
	}
	if upload && state.RemoteBase != remoteRevision {
		return VaultStatus{}, domain.Fail("VAULT_CONFLICT", "The remote vault changed. Review the vault changes before uploading.")
	}
	if !upload && remoteRevision == "" {
		return VaultStatus{}, domain.Fail("VAULT_NOT_FOUND", "No encrypted vault was found. The local vault was preserved.")
	}
	dirty := localRevision != state.RemoteBase
	if !upload && dirty && !request.KeepBackup {
		return VaultStatus{}, domain.Fail("VAULT_CONFLICT", "The local vault has unpublished changes. Review the vault changes, or use vault download --keep-backup --yes to preserve an encrypted backup.")
	}
	key, err := state.key(ctx, request)
	if err != nil {
		return VaultStatus{}, err
	}
	defer clear(key)
	document := remote.document
	if upload {
		document = state.Document
	}
	secrets, err := decodeVault(state.Scope, key, document)
	if err != nil {
		return VaultStatus{}, err
	}
	defer secrets.clear()
	if upload {
		if err := s.publishVault(ctx, c, remote.head, document); err != nil {
			return VaultStatus{}, err
		}
		if err := state.acceptVaultBase(root, document); err != nil {
			return VaultStatus{}, err
		}
		return state.entriesStatus("uploaded", &secrets), nil
	}
	if request.MergeReview != "" {
		if err := s.verifyVaultReview(ctx, c, state, request.MergeReview); err != nil {
			return VaultStatus{}, err
		}
	}
	backup := ""
	if dirty {
		backup, err = saveVaultBackup(root, state.Document)
		if err != nil {
			return VaultStatus{}, err
		}
	}
	state.Document = document
	if err := state.acceptVaultBase(root, document); err != nil {
		return VaultStatus{}, err
	}
	result := state.entriesStatus("downloaded", &secrets)
	result.EncryptedBackup = backup
	return result, nil
}

func saveVaultBackup(root *os.Root, document []byte) (string, error) {
	name := "credential-vault-backup-" + domain.ID("op") + ".json"
	return name, atomic(root, name, document)
}
