# ledo/ — Ledo's additions to Fleet

This directory holds everything the Ledo fork adds to Fleet: one module,
`ledo/patch`, its Updates page in `frontend/ledo/patch`, and the CI that keeps
the fork small. All of it is MIT-licensed, written from scratch against
Fleet's MIT code. **Nothing under `ee/` is read, copied, changed or called**,
and the build fails if that changes (`ledo/ci/footprint.sh`).

## What `ledo/patch` does

It installs Windows updates and a short allowlist of apps on hosts enrolled in
Fleet Free, through the agent's own script channel. Admins and named operators
get an **Updates** page; nobody gets free-form scripts.

| Action | On the host |
|---|---|
| `apply-policy` | Writes the Windows Update for Business policy for the host's ring (deadline and grace days, active hours, deferral, optional release pin) plus Chrome/Edge relaunch policy. If WSUS or another policy already sets those values, changes nothing and reports a conflict. Runs daily and whenever the policy changes. |
| `windows-update-now` | Searches, downloads and installs pending updates through the Windows Update Agent. Restart outside working hours (default), or five minutes after installing. |
| `winget-upgrade` | Upgrades allowlisted apps with winget as SYSTEM: download, check the installer's Authenticode signer against the allowlist, then install that exact version. Skips an app while it is open, until its `force_after_days`. Runs daily. |
| `remove-policy` | Deletes exactly the values `apply-policy` wrote and nothing else. The exit path to another management tool. |

The scripts are fixed templates in `ledo/patch/scripts/`. The server fills in
one JSON parameter block, validated on both sides, and every script ends with a
`LEDOPATCH:{...}` line the server parses. They are ASCII-only (Windows
PowerShell 5.1 reads BOM-less files as ANSI) and stay inside Fleet's own
10,000-character limit for ad-hoc scripts; tests enforce both.

### The lockdown

Server-to-agent content is not signed, so control has to sit on the server.
Once an agent runs with scripts enabled, stock Fleet lets any admin or
maintainer run arbitrary code on it as SYSTEM. This build refuses that. It
wraps `fleet.Service` and refuses these for every user, with no switch to turn
the refusal off:

- `RunHostScript`, `BatchScriptExecute`;
- `NewScript`, `UpdateScript`, `BatchSetScripts` with any scripts,
  `SetSetupExperienceScript`;
- `InstallSoftwareTitle` and the self-service install calls.

Saved scripts or installers that already exist could still run through policy
automations, so the Updates page warns while any are present.

### Who can do what

`ledo/patch/authz.rego`, evaluated with OPA:

- **read** (the page, status, history): any user with a global role.
- **patch** (queue actions): global admins, plus the emails listed under
  `operators` in the policy file.

Every action is recorded twice: in Fleet's activity feed ("ran a script",
attributed to the user, for manual actions) and in `ledo_patch_requests` with
the SHA-256 of the exact script sent.

## Configuration

The server reads a YAML file named by `LEDO_PATCH_CONFIG`, re-read within a
minute of changing. It is read-only in the UI on purpose, so every change is
reviewed wherever the file lives. A complete example with every field is in
[`patch/testdata/patch-policy.yaml`](patch/testdata/patch-policy.yaml).

Rings map to Fleet labels. A host's ring is the first ring, in file order,
whose label it carries. `deadline` rings install automatically and restart by
the deadline; `notify` rings (servers) only download and notify.

Without the variable, the module still starts and the lockdown still applies;
nothing is scheduled.

Agents need scripts enabled (`--enable-scripts`, or `ENABLE_SCRIPTS=True` in
the MSI) and a script timeout that allows Windows Update to finish
(`script_execution_timeout: 3600` in agent options).

## Data

Three tables, all named `ledo_patch_*`, with their own goose status table
(`ledo_migration_status`), so upstream migrations never see them. They carry
no foreign keys into upstream tables. Upstream tables are written only through
`fleet.Datastore`. **Going back to the stock image needs no database change**:
it ignores the extra tables, and the queued scripts are ordinary Fleet script
executions.

## Footprint

Upstream files the fork changes, and nothing else outside `ledo/` and
`frontend/ledo/`:

| File | Change |
|---|---|
| `cmd/fleet/serve.go` | Construct the module, wrap the service, start its cron, add its routes |
| `frontend/router/index.tsx` | One lazy route, `/updates` |
| `frontend/components/top_nav/SiteTopNav/navItems.ts` | One nav item |
| `frontend/index.scss` | One glob import for `frontend/ledo` styles |
| `.github/workflows/build-patch.yml` | The build |

`ledo/ci/footprint.sh <upstream-tag>` fails if any other upstream file
differs, if anything under `ee/` differs, if a `ledo` package imports `ee/`
directly, or if a licence-bypass commit is in the history. Upstream's own
`server/fleet` links two `ee/` packages; that is upstream's dependency, the
same one Fleet's Free image has, and the check allows it.

## Following upstream

The branch is cut from an upstream **release tag** and only ever merged with
release tags, never `main`. To move to a new release, merge the new tag into
the branch (or aggregate the tag and this branch with git-aggregator), fix any
conflict in the five files above, and run:

```sh
CGO_ENABLED=0 go test ./ledo/...
MYSQL_TEST=1 go test ./ledo/...     # needs `docker compose up -d mysql_test`
ledo/ci/footprint.sh fleet-vX.Y.Z
yarn jest --config ./frontend/test/jest.config.js frontend/ledo
```

The upstream APIs the module depends on are listed in one narrow interface
(`Datastore` in `patch/store.go`) plus the SQL in `store.go`, which the
integration test runs against a real schema, so drift fails there first.

## Building

`.github/workflows/build-patch.yml`, dispatched by hand with the upstream tag.
It runs the checks above, builds `ledo/build/Dockerfile` (frontend, static Go
binary, Alpine runtime, non-root), writes a CycloneDX SBOM and a Trivy report,
fails on fixable criticals, pushes to the private registry and records build
provenance. Verify before promoting:

```sh
gh attestation verify oci://<registry>/<image>@<digest> --repo ledoent/fleet
```

## Risks this does not remove

- Whoever controls the Fleet server or its database can run code as SYSTEM on
  hosts with scripts enabled. That is true of every RMM. Typed actions, the
  lockdown and the audit trail narrow it; only signing actions with a key kept
  off the server would remove it.
- winget manifests are community-reviewed. Signer pinning bounds that; an app
  with `signer: none` is a deliberate, reviewed exception.
- winget as SYSTEM cannot upgrade per-user installs; those show as skipped.
