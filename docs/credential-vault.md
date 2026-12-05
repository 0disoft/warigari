# Encrypted credential vault

Connect both devices to the same private GitHub catalog repository and branch.
GitHub CLI must be signed in to the account selected in Warigari. Use a local,
trusted terminal for recovery and credential prompts.

## First device

```text
warigari vault init
warigari vault import openai --from-env
warigari vault import cloudflare --from-env
warigari vault upload --yes
```

Save the recovery code somewhere separate from the GitHub repository. The
initialization command shows it once and asks you to re-enter it. The code
unlocks both the current vault and its encrypted history.

`--from-env` imports only the selected variable from the current process
environment. OpenAI uses `OPENAI_API_KEY`. Cloudflare uses
`CLOUDFLARE_API_TOKEN`. Omit the flag for a hidden input prompt.
After you enter the recovery code, `warigari vault unlock` optionally remembers
the key for the current OS user using Windows DPAPI, macOS Keychain, or Linux
Secret Service. Linux requires a desktop D-Bus session and the `secret-tool`
helper. If your session has no supported store, including typical headless or
WSL setups, use the recovery code. Run `warigari vault lock` to forget the
remembered key on that device.

## Another device

```text
warigari vault download
warigari vault status
```

Enter the same recovery code. Use `warigari vault unlock` there to enable optional key storage. Vault transfers are explicit.

```text
warigari vault run cloudflare -- bun x wrangler whoami
warigari vault run openai -- your-openai-client your-arguments
warigari vault run SERVICE_API_TOKEN -- your-local-program
```

Warigari shows the program and arguments before asking you to type `run`.
The approved program and its descendants receive the selected credential in
their environment. Warigari filters other known vault entry names from the
inherited environment. Only approve programs you trust. Use
`warigari vault status --json` for automation that only needs vault status.

## Manage entries in the dashboard

Open **Credential vault** in the local dashboard, enter the recovery code, and
load entry names. Use **Add entry**, **Edit**, or **Delete** to make local
changes. The edit form leaves the value field empty so you can rename an entry
while keeping its current value. Use **Upload vault** to publish your encrypted
changes. The dashboard offers key storage when a supported OS store is available.

Entry names use uppercase environment variable names such as
`SERVICE_API_TOKEN`. Update other devices to a version that supports named
entries before downloading a vault containing custom names. The two built-in
provider names remain compatible with the original vault format. The dashboard
warns before sharing the custom-entry format and checks that the local vault
still matches the version you reviewed before upload.

## Manage entries from the CLI

For non-interactive writes, first run `warigari vault unlock` for your OS user.
The calling process must already have the environment variable. If a credential
store is unavailable, use `--recovery-stdin` with a trusted input pipe
that supplies one recovery code and closes. The examples use explicit
mutation confirmation.

```text
warigari vault list --json
warigari vault add SERVICE_API_TOKEN --from-env --yes --json
warigari vault update SERVICE_API_TOKEN --from-env --yes --json
warigari vault update SERVICE_API_TOKEN --name SERVICE_TOKEN --yes --json
warigari vault remove SERVICE_TOKEN --yes --json
```

`add` preserves an existing entry with the same name. `update` requires an
existing entry, and a rename preserves the destination if that name is in use.
Combine `--name` and `--from-env` to rename and replace the value in one
operation using the variable with the new name. The CLI returns names and
status. Use a hidden terminal prompt for manual value entry.

## Conflicting updates and rotation

Update one device and upload, then download on your other devices. If both
devices edited the vault, open **Review vault changes** or run:

```text
warigari vault merge-preview --json
warigari vault merge --review <review-from-preview> --choose BOTH_EDITED_TOKEN=local --yes
```

The review lists entry names and changes on each side. Warigari combines
independent changes. Choose `local` or `remote` for every entry with conflicting
changes, including edits on one device and deletion on the other. Omit `--choose`
if there are no conflicts. Warigari checks the local revision and GitHub branch
head before applying the merge locally. Review and confirm a separate upload
to publish it.

Warigari saves the last accepted encrypted version after a successful
transfer. On a device upgrading from an earlier release, download while the
local and remote versions agree to establish this baseline. If a common
version cannot be verified, use **Back up and download** or run
`warigari vault download --keep-backup --yes` to accept the remote version
while preserving an encrypted copy of your local edits. To recover one entry while
keeping all other entries in the downloaded version, run
`warigari vault restore openai <backup-name> --yes` with the filename returned
by the download. Upload the resolved vault when ready.

Replace a credential with `vault import`. Delete a current entry with
`vault remove <provider> --yes`, then upload the result. Revoke retired or
compromised credentials at the provider. Git history can retain previous
encrypted vault documents.
