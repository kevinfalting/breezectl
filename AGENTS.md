# Workspace guidance

For live Breeze ChMS lookups, reports, investigations, or requested record changes, use `breezectl` and read the repo-local [Breeze ChMS skill](skills/breeze-chms/SKILL.md).

## Maintain the CLI

- Use Go 1.25 or newer. Run `go test ./...` from the repository root. The tests use fixtures and a local test relay and require no Breeze credentials. If the managed shell blocks writes to the Go cache, run `GOCACHE="$(mktemp -d)" go test ./...`.
- Define command options in `commands.go` or `writes.go`. The CLI generates its help from those definitions, and `route` enforces the operation and parameter allowlist on the relay. Update the [README](README.md) or skill when a change affects their examples or workflows.
- Keep credentials in the user-started relay. Breeze uses HTTP GET for writes too, so preserve the relay's read-only default and its write allowlist checks. Use fixture responses to verify write behavior during development.
