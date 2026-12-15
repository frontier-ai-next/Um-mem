# Agent-authored project context

A project view is optional. The working agent can keep a small set of durable
project notes in focus, search on the next prompt, combine both, or leave
the default behavior in place. All outputs are advisory. A view cannot approve
an action, promote a fact or decide whether a task succeeded.

## Try a change

1. Call `memory_view` with `{"action":"inspect"}`. Revision zero means the
   project has no view. Use `block_map` and `remember` to write an ordinary
   note in a project leaf such as `project_scope_stable_project_facts`.
   Keep the returned memory ID. Only eligible cross-session records can be
   pinned. Use real evidence and keep exceptions and units in the note.
2. To create a shorter form, write another project note. Call `add_edge`
   from the shorter record to each exact source record with `edge_type` set
   to `derived_from`, a reason and typed evidence references. Check the
   edges before selecting the form. Repeat for additional levels. Sources
   remain stored when their summary is shown. This does not consolidate or
   publish a procedure.
3. Preview the next context. Substitute an actual record ID.

```json
{
  "action": "preview",
  "query": "Prepare the next deployment",
  "max_tokens": 512,
  "view": {
    "focus": [{"record_id": "<memory_id>"}],
    "search_percent": 50,
    "forecast": {"benefit": 0.4, "harm": 0.1}
  }
}
```

4. Try a second query where the pinned rule might distract the agent. Compare
   `meter.full`, `addresses`, `omitted` and `covered_by_overview`. Read
   `rendered_context`. Preview uses the same packer as delivery and writes no
   project revision, context decision or delivery receipt. Native searches
   still incur work and normal retrieval telemetry.
5. To persist the choice, change the action to `apply` and add
   `"expected_revision": 0` using the current revision from inspection.
   A competing edit fails the revision check. An identical immediate retry
   reuses the saved revision. To restore revision 1 while revision 3 is
   current use `{"action":"restore","revision":1,"expected_revision":3}`.
   This creates revision 4 without reusing an old prediction. Use `clear`
   with the current `expected_revision` to return to the original host path.
   An explicitly enabled view with zero search and no focus produces silence
   when no mask is active.

The CLI accepts the same object via `um-memory memory-view --project-id ID
--session-id ID --request-file FILE` with the usual store, workspace, profile
and backend flags. Use the project and session supplied by the host. MCP
does not accept them in tool arguments. Managed local MCP derives the project
from the working directory when no explicit `UM_MEM_PROJECT_ID` is supplied.
The nearest Git root, real path and platform normalization must agree with the
hook. For a manually configured MCP server, bind the host identities explicitly.

## Keep occasional notes available

The same project and query may occur while drafting a changelog and while
deploying a build. A deployment rule matters in only one of those tasks.
The agent can move the rule from `focus` to `on_request` and leave shared
constraints in `focus`. No classifier infers the task from the prompt.

```json
{
  "action": "preview",
  "query": "Juniper release",
  "view": {
    "focus": [{"record_id": "<shared-note>"}],
    "on_request": [{"record_id": "<deployment-rule>"}],
    "search_percent": 50
  }
}
```

- Inspect `on_request_index` for current references, owning blocks and
  short titles. An author can use the title to say when a rule applies.
  Titles copied from the start of the body and titles over 120 characters
  are omitted from this index. The index is available on explicit inspection.
- Use `expand` for a single read. For recurring use within one task, explicitly
  pin the record with `pinned_record_ids` or a `pinned_records` selector in
  the active mask covering the owning block. Keep some focus budget.
  At 100 percent search, mask focus is disabled. A mask lasts within its
  host bindings. When the host supplies only a session, deactivate the mask
  on task change. An explicit pin in another session cannot activate the note.
- The project view withholds the note and linked summaries from automatic
  search and broad mask selectors. This includes indirect `derived_from`
  dependencies. Other copies of the same words without provenance links
  remain independent. Manual reads still use existing access checks.
  Up to 24 on-request references are allowed. A note or a summary of it
  cannot simultaneously be an unconditional focus entry.
- Deferral follows the current head even if a pinned revision goes stale.
  The stale binding reports `unavailable` for review. A correction cannot
  accidentally reactivate the note. On-request references are exposed as
  IDs in inspection. `meter.withheld_by_choice` lists filtered candidates.
  The search may fetch up to one extra candidate per deferred entry before
  keeping at most four eligible search hits.

## Presentation and inspection

- A focus entry with only `record_id` follows the current canonical head.
  `followed_correction` indicates a newer head. Including `revision_id` pins
  that exact version. A superseded pin drops out of live delivery. Use
  `{"action":"expand","record":{"record_id":"..."}}` to inspect the live note
  and transitive source references. An optional `quote` checks a literal
  substring in the note and its visible sources. It cannot certify meaning.
  `history` with both IDs opens a retired primary source only while its
  current head is accessible. Historical text is excluded from delivery.
- A retracted source, an inaccessible dependency or a stale derived note
  suppresses the affected form. Repair the underlying note or create a new
  form with current source links. An exhausted walk reports `incomplete`.
  Missing or unauthorized references share one `unavailable` status.
  Historical settings contain references only. Governed erasure and canonical
  evidence retention follow the existing backend-specific rules.
- A view accepts 24 ordered focus entries and 16 `questions` as ordinary
  project record references. Questions appear on inspection. They do not
  add text to the prompt. Active mask entries come from the current host
  session and task and are never copied to the project settings.
- Search accepts up to 2,048 characters and four hits. The host chooses
  a ceiling up to 8,192 estimated tokens. Codex and Hermes use 512. OpenCode
  uses its configured limit. Zero and 100 percent disable search and focus,
  respectively. Under intermediate percentages each gets a reservation.
  Unused space goes to remaining whole cards, then exact focus addresses.
  The estimate includes evidence headers and excludes outer host framing.
- The agent can try `--suggest-link` on CLI candidate writes and on
  `auto-link`. The flag suppresses automatic linking for that call.
  Only the agent chooses whether to add the proposed relation.

## Learning from a miss

Inspect `recent` for up to eight recent preparations from a rolling window
of 64 project events. Receipts store IDs, revisions, hashes and costs. No
prompt or note body is copied into these tables. A Codex or Hermes hook can
acknowledge the exact received context. This proves transfer to the adapter.
Model visibility stays unknown. Only explicit usage and outcome events
populate application and observation. See `decision-trace`, `record-usage`
and `complete-decision`. Showing an item grants no trust credit.

Use `{"action":"review","event_id":"...","review":"unchanged"}` to record
a deliberate no-change decision. Other choices are `deferred`, `closed`,
`reopen` and `missed`. For a miss supply a manually found `record` reference.
For an irrelevant item, use `review: "distracting"` with a `record` that
was actually rendered in this event. To check the alternative before
editing anything, supply the original event and the record to replay.

```json
{
  "action": "replay",
  "event_id": "<event-id>",
  "record": {"record_id": "<memory-id>", "revision_id": "<revision-id>"}
}
```

The comparison preserves the other focus choices, original candidate pool,
search allocation and ceiling. It excludes the record and linked summaries
from both paths. It measures the change in presentation. Task outcomes
require separate host evidence. The latest review choice wins. Reviewing
writes a receipt and no memory note. Only explicit edits change the settings.
By default the Codex Stop hook records the boundary and lets the turn end.
Set `UM_MEM_STOP_REVIEW=1` in the hook environment to request one optional
review on a fresh accepted turn with explicit `stop_hook_active=false`.
Repeated, unsupported or failed events pass through. The agent can always
review context during ordinary work and may leave memory unchanged.

Use `{"action":"replay","event_id":"...","view":{"focus":[],"search_percent":100}}`
to compare with search only. Replay holds the original search order, candidates
and budget fixed and checks the original context hash. It cannot inject
a later answer or a newly found candidate. If the original candidates
are unavailable, try a separate `preview` and label it as a new probe.
Review may end without any change. A different project can never adopt a
session's mask through this tool.

## Evaluation

Run the deterministic retrieval pilot from the repository root in PowerShell.

```powershell
$env:UM_MEM_VIEW_PILOT = "1"
go test ./internal/mcpserver -run '^TestViewPilot$' -v -count=1
go test ./internal/store -run '^$' -bench '^BenchmarkProjectionSelection$' -benchtime=1x -benchmem
```

The pilot uses isolated Mnemosyne stores and six synthetic case types with
five identifier variations each. Its score requires all target literals and
no forbidden literal. Cases cover unrelated wording, corrections, distractors,
a valid but irrelevant pin, withdrawal and a step with no write. The variants
are scripted. The shared templates limit how far the bootstrap interval can
be generalized. The projection benchmark times the SQL read and decoding of
two selected records versus a full scan, excluding setup and native search.

### Independent paired tasks

A forecast saved with an edit predicts whether the next independent task
changes from failure to success or success to failure relative to the old
presentation. The remaining probability means unchanged. Freeze the edit
before revealing the task. Execute both presentations on isolated copies
of the same source facts. Keep the model, host, backend, prompt and budget
fixed, randomize order and collect a separate host verdict for each arm.
Charge review, retrieval and maintenance to the relevant arm. Never score
a retrieval hit as a solved task.

Run `node scripts/score-memory-views.mjs trials.jsonl` on private measurements
outside the checkout. Each line contains one independent chain with fields
`chain`, `revision`, `committed_at`, `task_revealed_at`, `forecast`, `before`
and `after`. Use ISO timestamps. Each arm includes the following fields.

| Fields | Meaning |
| --- | --- |
| `model`, `host`, `backend`, `budget` | Fixed configuration and context ceiling |
| `facts_hash`, `task_hash` | SHA-256 digests prefixed with `sha256:` over identical facts and test input |
| `first_pass`, `verifier_receipt`, `scope_violation` | Boolean success, receipt ID and explicit isolation check |
| `tokens`, `context_tokens`, `calls`, `latency_ms` | Total cost including preparation, delivered context, calls and time |
| `repeated_errors`, `false_transfers`, `reprompts` | Counts of repeated errors, misapplied knowledge and repeated user prompts |

The scorer checks comparability and rejects reported scope violations. The
host is responsible for validating evidence, timestamps and isolation. Output
includes paired success differences with a 95% bootstrap interval, token cost
per successful task, p95 latency and separate Brier scores for predicted benefit
and harm. Lower Brier scores indicate smaller probability errors. Compare with
a fixed forecast on held-out families. See the [research plan](../proposals/agent-authored-memory.ru.md).
