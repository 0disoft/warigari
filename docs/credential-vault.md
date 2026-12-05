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
`CLOUDFLARE_API_TOKEN`. Omit the flag for a hidden input prompt. On Windows,
`warigari vault unlock` can remember the key for the current OS user after
you enter the recovery code. Use `warigari vault lock` to forget it on that
device. Linux and macOS prompt for the recovery code when needed.

## Another device

```text
warigari vault download
warigari vault status
```

Enter the same recovery code. Use `warigari vault unlock` on Windows if you
want to remember it on that device as well. Vault transfers are explicit.

```text
warigari vault run cloudflare -- bun x wrangler whoami
warigari vault run openai -- your-openai-client your-arguments
```

Warigari shows the program and arguments before asking you to type `run`.
The approved program and its descendants receive the selected credential in
their environment and can access it. Only approve programs you trust. Use
`warigari vault status --json` for automation that only needs vault status.

## Manage entries in the dashboard

Open **Credential vault** in the local dashboard, enter the recovery code, and
load entry names. Use **Add entry**, **Edit**, or **Delete** to make local
changes. The edit form leaves the value field empty so you can rename an entry
while keeping its current value. Use **Upload vault** to publish your encrypted
changes. On Windows, you can remember the key for your OS user from the dashboard.

Entry names use uppercase environment variable names such as
`SERVICE_API_TOKEN`. Update other devices to a version that supports named
entries before downloading a vault containing custom names. The two built-in
provider names remain compatible with the original vault format. The dashboard
warns before sharing the custom-entry format and checks that the local vault
still matches the version you reviewed before upload.

## Manage entries from the CLI

On Windows, run `warigari vault unlock` once to enable non-interactive writes
for your OS user. The calling process must already have the environment
variable. On other systems, use `--recovery-stdin` with a trusted input pipe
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
devices edited the vault, Warigari preserves both versions. To accept the
remote version and save an encrypted copy of your local edits, run
`warigari vault download --keep-backup --yes`. To recover one entry while
keeping all other entries in the downloaded version, run
`warigari vault restore openai <backup-name> --yes` with the filename returned
by the download. Upload the resolved vault when ready.

Replace a credential with `vault import`. Delete a current entry with
`vault remove <provider> --yes`, then upload the result. Revoke retired or
compromised credentials at the provider. Git history can retain previous
encrypted vault documents.
