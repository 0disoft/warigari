# Repository instructions

- Keep documentation, code comments, and public interfaces in English.
- Read `docs/requirements.md`, `docs/architecture.md`, and
  `docs/development-plan.md` before implementation. Record phase completion
  honestly; a documented command is not an implemented command.
- Keep filesystem, Git, synchronization, and validation behavior in the shared
  Go core. UI and CLI adapters must not implement competing domain rules.
- Never overwrite a destination, force-push, auto-stash, auto-merge, auto-rebase,
  or silently delete a local folder to resolve a conflict.
- Test filesystem mutations in temporary directories, never in the user's
  actual workspaces. Use explicit fixtures for interrupted and partial work.
- Preserve unknown or unreadable data. Unsupported versions block writes.
- Phase 1 uses a development-only contract validator. The future Go validator
  must pass the same corpus; it must not invoke Node.js for domain validation.
- Use Bun for development dependencies and keep `bun.lock` committed. Run
  `bun run check` after contract or documentation changes.
- Do not publish packages, create remotes, or push unless requested.
