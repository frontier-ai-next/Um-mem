# UM-MEM

UM-MEM gives an agent durable, scoped memory across tasks and sessions. It
stores records in a canonical SQLite journal, projects them into one selected
native backend, and returns bounded advisory evidence when a host asks for it.
The agent decides what is worth saving and how records relate; the runtime
checks scope, revisions, provenance, and delivery limits.

The runtime, CLI, MCP server, service, and lifecycle hooks are written in Go.
The OpenCode adapter remains TypeScript, and the local panel remains
JavaScript. Each `(workspace, profile)` has its own logical tree and records.
Sessions and tasks further narrow candidate recall and active focus.

## Agent learning

With a host-bound project, the optional [memory_view tool](docs/um-mem/project_views.md)
lets the agent preview a future prompt, choose a balance between durable notes and
live search, and revise or undo that choice. Start with `{"action":"inspect"}`.
Place occasional notes in `on_request` to open them individually or pin them
for one task. The agent can replay a delivery without one distracting item.
Without a saved view, existing focus and search behavior stays in place.

Use `agent-topics` with `{"path":["Sensors","Calibration"],"grow":true}` to develop
a topic containing records. Its original writable block and native partition keep
their identities. The earlier path continues to accept records. Existing
revision-checked split and merge operations can reorganize the resulting tree.

A host records a decision **before** sending an action. Alongside the normal
`record-decision` fields it can supply `profile_id`, `intent`, `selection_reasons`
(keyed by selected memory ID), and a `prediction`. The latter names a retained
note and revision, a JSON key path, an operator (`equals`, `increases`, or
`decreases`), and the host observation's stream, sequence and producer.
`equals` takes the expected scalar encoded as `expected_json`.

After dispatch the host records actual use with `record-usage`, then calls
`complete-decision --request-file FILE` with the decision ID, evidence refs and
the before/after snapshots. Each snapshot supplies the original JSON bytes as a
string, its evidence ref and SHA-256, stream and sequence. Only hosts supply
measurements. The runtime checks the declared field, retains the result in the
note's topic and links the evidence to that revision. Missing or incomparable
measurements yield an inconclusive result. Replaying a completed decision reuses
the receipt. A matched prediction establishes what happened in that episode.
General procedures still require the regular promotion and attribution checks.

`learning-turns` and the atlas context view show delivered records, declared
reasons for selecting them, actual application events and observed outcomes.
The atlas can filter records by type, verification and individual test outcome.

## Install

Download the launchers from the public release, then install the verified Go binaries.

For v0.8.0, use the commands below once the package appears in
[GitHub Releases](https://github.com/frontier-ai-next/Um-mem/releases).
For an earlier release, use its matching installation command.

```console
npm install -g https://github.com/frontier-ai-next/Um-mem/releases/download/v0.8.0/um-mem-cli-0.8.0.tgz
um-memory install
```

Node.js 18 or newer is required for the launchers. The release provides Windows,
Linux and macOS binaries for amd64 and arm64; no Go compiler or GitLab token is
needed. Downloads are verified against `SHA256SUMS` before activation.

To build from a checkout, use Go 1.27 or newer:

```console
go build -tags purego -o ./bin/um-memory ./cmd/um-memory
go build -tags purego -o ./bin/um-memory-mcp ./cmd/um-memory-mcp
go build -tags purego -o ./bin/um-memory-service ./cmd/um-memory-service
go build -tags purego -o ./bin/um-memory-hook ./cmd/um-memory-hook
```

On Windows, give each output an `.exe` suffix. Keep all four programs in one
directory so the CLI and MCP server can start their sibling service.
Alternatively, run `npm install -g ./npm` followed by `um-memory install --from .`.

The public Go module is `github.com/frontier-ai-next/Um-mem`. The optional
OpenCode adapter requires Node.js 24 or newer. See the
[release notes](docs/releases/v0.7.0.md) for the upgrade from the previous Python package.

## Select a store and backend

Use an absolute store path and a stable workspace ID. Keep the same profile
and backend for every command and host connection to that workspace.

```console
um-memory health --repo-root /absolute/path/to/memory-store --workspace my-project --profile default --backend mnemosyne
```

`mnemosyne` uses local BEAM-compatible SQLite partitions. `mempalace` uses
local palace files and a MiniLM model. `hindsight` talks to a selected
Hindsight service. `zvec` uses its native Go library and model assets. The
selected backend must pass `health`; the canonical sidecar is not a silent
fallback if its native projection is unavailable.

Open an existing store with its original path, workspace, profile, and
backend. Check `health` and `reconcile --dry-run` on a copy before allowing
new writes.

## Connect a host

The MCP installer supports Codex, Claude Code, and Hermes:

```console
um-memory install-mcp --host codex --repo-root /absolute/path/to/memory-store --workspace my-project --profile default --backend mnemosyne
um-memory mcp-status --host codex
```

Use `--host claude` or `--host hermes` for those hosts. MCP provides explicit
memory tools. To capture lifecycle events and deliver bounded context at host
boundaries, also install the Go hook:

```console
um-memory-hook --install --host codex --repo-root /absolute/path/to/memory-store --workspace my-project --profile default --backend mnemosyne --project-dir /absolute/path/to/project
um-memory-hook --status --host codex --project-dir /absolute/path/to/project
```

The [OpenCode TypeScript plugin](integrations/opencode/README.md) connects to
the Go MCP server separately. Do not configure a second `um_mem` MCP entry
beside the plugin. Configuration proves only that a host can load tools;
verify a write, recall, correction, and no-write task in the actual host.

## Use Go directly

The root `ummem` package embeds the same engine used by the CLI and MCP
server. This example writes a candidate and recalls it from one logical
block:

```go
client, err := ummem.Open(ummem.Config{
    RepoRoot: storePath, WorkspaceID: "alpha",
    ProfileID: "default", BackendID: "mnemosyne",
})
if err != nil { return err }
defer client.Close()

saved, err := client.RememberCandidate(ctx, ummem.CandidateRequest{
    Content: "The release rule is R7Q.",
    RequestedBlockID: "stable_project_facts",
    EvidenceKind: "user_statement",
})
if err != nil { return err }

plan := ummem.NewRecallPlan("release rule")
plan.WorkspaceID, plan.ProfileID = "alpha", "default"
plan.ScopeChain = []string{"workspace:alpha"}
plan.LogicalBlockIDs = []string{"stable_project_facts"}
plan.IncludeCandidates = true
hits, err := client.Recall(ctx, plan)
_ = saved
_ = hits
return err
```

Candidates remain advisory. Promotion to directive authority requires
evidence and review. A retrieved record does not authorize a host action or
prove that an agent completed its task.

## Development

```console
go test ./...
go vet ./...
```

The npm installer tests run from `npm/` with `npm test`; set
`UM_MEM_GO_TEST_SOURCE=1` to include a source build. The OpenCode tests run
from `integrations/opencode/` with `npm test`; set
`UM_MEM_OPENCODE_NATIVE_TEST=1` to include its native Go journey.

See the [installation guide](docs/um-mem/install.md),
[quickstart](docs/um-mem/quickstart.md), and
[architecture](docs/um-mem/memory_architecture.md) for more detail.
