package mcpserver

import (
	"strings"
	"testing"

	"github.com/frontier-ai-next/Um-mem/internal/catalog"
	"github.com/frontier-ai-next/Um-mem/internal/engine"
	"github.com/frontier-ai-next/Um-mem/memory"
)

func requestTestEngine(t *testing.T) *engine.Engine {
	t.Helper()
	e := viewEngine(t, t.TempDir())
	t.Cleanup(func() {
		if err := e.Close(); err != nil {
			t.Error(err)
		}
	})
	return e
}

func taskContext(t *testing.T, e *engine.Engine, session, task, query string) string {
	t.Helper()
	payload, err := ActiveMaskPayload(t.Context(), e, ResolveActiveMaskArgs{ProjectView: true, PromptQuery: query}, "lab", "mnemosyne", session, task, []string{"project:p"})
	if err != nil {
		t.Fatal(err)
	}
	return payload["lease"].(map[string]any)["rendered_context"].(string)
}

func TestOnRequestIdenticalQueryDifferentAgentIntent(t *testing.T) {
	e := requestTestEngine(t)
	ctx := t.Context()
	rule := viewNote(t, e, "p", "Deployment constraint ACL except offline.")
	viewNote(t, e, "p", "Juniper release JNR")
	q := "Juniper release"
	zero := 0
	view := catalog.ProjectView{OnRequest: []catalog.ViewRef{{RecordID: rule.RecordID}}, SearchPercent: 50}
	viewCall(t, e, MemoryViewArgs{Action: "apply", View: &view, ExpectedRevision: &zero})
	check := func(session, task string, want bool) {
		t.Helper()
		text := taskContext(t, e, session, task, q)
		if !strings.Contains(text, "JNR") || strings.Contains(text, "ACL except offline") != want {
			t.Fatalf("session=%s task=%s: %s", session, task, text)
		}
	}
	check("s1", "notes", false)
	if got := viewCall(t, e, MemoryViewArgs{Action: "expand", Record: &rule}); !strings.Contains(got["text"].(string), "ACL except offline") {
		t.Fatal("manual read lost exception")
	}
	check("s1", "notes", false)
	block := "project_scope_stable_project_facts"
	mask := memory.ActiveMemoryMask{SelectedBlockIDs: []string{block}, ActivationReason: "inspect this topic", TokenBudget: 512}
	if _, err := e.SetActiveMask(ctx, mask, "s1", "browse"); err != nil {
		t.Fatal(err)
	}
	check("s1", "browse", false)
	mask.Selectors = []memory.ActiveMemorySelector{{BlockID: block, SelectorType: "pinned_records", RecordIDs: []string{rule.RecordID}}}
	pinned, err := e.SetActiveMask(ctx, mask, "s1", "ship")
	if err != nil {
		t.Fatal(err)
	}
	check("s1", "ship", true)
	check("s1", "notes", false)
	check("s2", "ship", false)
	if _, err := e.TransitionActiveMask(ctx, pinned.MaskID, pinned.Revision, "deactivate", "finished", "s1", "ship"); err != nil {
		t.Fatal(err)
	}
	check("s1", "ship", false)
	if state := viewCall(t, e, MemoryViewArgs{Action: "inspect"}); state["revision"] != 1 {
		t.Fatal("temporary focus changed project settings")
	}
}

func TestOnRequestSuppressesSearchAndTransitiveSummaries(t *testing.T) {
	e := requestTestEngine(t)
	source := viewNote(t, e, "p", "Cedar protocol requires KEY123.")
	mid := viewNote(t, e, "p", "Cedar protocol alias KEY123.")
	top := viewNote(t, e, "p", "Cedar protocol digest KEY123.")
	viewLink(t, e, mid, source)
	viewLink(t, e, top, mid)
	other := viewNote(t, e, "p", "Cedar protocol manual PAGE77.")
	v := catalog.ProjectView{OnRequest: []catalog.ViewRef{source}, SearchPercent: 100}
	zero := 0
	q := "Cedar protocol"
	before := viewCall(t, e, MemoryViewArgs{Action: "preview", View: &catalog.ProjectView{SearchPercent: 100}, Query: q})
	if !strings.Contains(before["rendered_context"].(string), "KEY123") {
		t.Fatal("test requires a matching search hit")
	}
	preview := viewCall(t, e, MemoryViewArgs{Action: "preview", View: &v, Query: q})
	viewCall(t, e, MemoryViewArgs{Action: "apply", ExpectedRevision: &zero, View: &v})
	lease := viewLease(t, e, q)
	text := lease["rendered_context"].(string)
	if text != preview["rendered_context"] || strings.Contains(text, "KEY123") || !strings.Contains(text, "PAGE77") {
		t.Fatalf("unexpected view: %s", text)
	}
	if search := preview["search"].([]catalog.ViewRef); len(search) != 1 || search[0] != other {
		t.Fatalf("unfiltered hits: %+v", search)
	}
	event := lease["trace"].(map[string]any)["event_id"].(string)
	replay := viewCall(t, e, MemoryViewArgs{Action: "replay", EventID: event, View: &catalog.ProjectView{SearchPercent: 100}})
	if replay["original_context"] != text || !strings.Contains(replay["rendered_context"].(string), "KEY123") {
		t.Fatal("replay did not preserve the agent's original deferral")
	}
	if viewLease(t, e, q)["rendered_context"] != text {
		t.Fatal("replay changed live view")
	}
	update := "Cedar protocol requires NEW888."
	if _, err := e.Amend(t.Context(), engine.AmendRequest{MemoryID: source.RecordID, ExpectedRevision: source.RevisionID, Content: &update, Reason: "rotation"}); err != nil {
		t.Fatal(err)
	}
	changed := viewLease(t, e, q)
	if body := changed["rendered_context"].(string); strings.Contains(body, "NEW888") || strings.Contains(body, "KEY123") {
		t.Fatal("correction bypassed deferral")
	}
	if changed["trace"].(map[string]any)["status"] != "unavailable" {
		t.Fatal("expected stale exact reference to require review")
	}
	if _, err := MemoryViewPayload(t.Context(), e, MemoryViewArgs{Action: "replay", EventID: event, View: &v}, "p", "next", ""); err == nil {
		t.Fatal("stale replay allowed")
	}
}

func TestDistractingIsFeedbackOnly(t *testing.T) {
	e := requestTestEngine(t)
	x := viewNote(t, e, "p", "Kite migration rule applies to staging only.")
	y := viewNote(t, e, "p", "Kite changelog is stored in the repository.")
	z := viewNote(t, e, "p", "A separate note.")
	zero := 0
	v := catalog.ProjectView{Focus: []catalog.ViewRef{x, y}, SearchPercent: 50}
	viewCall(t, e, MemoryViewArgs{Action: "apply", View: &v, ExpectedRevision: &zero})
	lease := viewLease(t, e, "Kite migration")
	id := lease["trace"].(map[string]any)["event_id"].(string)
	for _, action := range []string{"review", "replay"} {
		invalid := MemoryViewArgs{Action: action, EventID: id, Review: "distracting", Record: &z}
		if _, err := MemoryViewPayload(t.Context(), e, invalid, "p", "next", ""); err == nil {
			t.Fatal("unseen note was reported as distracting")
		}
	}
	feedback := MemoryViewArgs{Action: "review", Review: "distracting", EventID: id, Record: &x}
	if viewCall(t, e, feedback)["event_id"] != viewCall(t, e, feedback)["event_id"] {
		t.Fatal("feedback not idempotent")
	}
	out := viewCall(t, e, MemoryViewArgs{Action: "replay", EventID: id, Record: &x})
	after := out["rendered_context"].(string)
	if out["original_context"] != lease["rendered_context"] || strings.Contains(after, "staging") || !strings.Contains(after, "changelog") {
		t.Fatal("counterfactual changed unrelated focus or reintroduced the note via search")
	}
	state := viewCall(t, e, MemoryViewArgs{Action: "inspect"})
	recent := state["recent"].([]map[string]any)
	if len(recent) != 1 || recent[0]["review"] != "distracting" || recent[0]["application"] != "unknown" || state["revision"] != 1 {
		t.Fatalf("feedback changed live state: %+v", state)
	}
	if viewLease(t, e, "Kite migration")["rendered_context"] != lease["rendered_context"] {
		t.Fatal("feedback silently changed live context")
	}
}

func TestOnRequestAuthorCanLeaveACueWithoutDisclosingTheBody(t *testing.T) {
	e := requestTestEngine(t)
	x, err := e.RememberCandidate(t.Context(), engine.CandidateRequest{
		ProjectID: "p", RunID: "first", SessionID: "first", Title: "Only when shipping a new release",
		Content: "Stage the rollout in region C.", EvidenceKind: "agent_tool_claim", RequestedBlockID: "project_scope_stable_project_facts",
	})
	if err != nil || !x.Saved {
		t.Fatal(err)
	}
	y := viewNote(t, e, "p", "This entire first line is content")
	zero := 0
	v := catalog.ProjectView{OnRequest: []catalog.ViewRef{{RecordID: x.RecordID}, y}, SearchPercent: 50}
	viewCall(t, e, MemoryViewArgs{Action: "apply", View: &v, ExpectedRevision: &zero})
	if text := taskContext(t, e, "s1", "notes", "rollout"); text != "" {
		t.Fatalf("automatic disclosure %q", text)
	}
	index := viewCall(t, e, MemoryViewArgs{Action: "inspect"})["on_request_index"].([]map[string]any)
	if len(index) != 2 || index[0]["title"] != "Only when shipping a new release" || index[0]["text"] != nil || index[1]["title"] != nil {
		t.Fatalf("unexpected index %+v", index)
	}
}

func TestOnRequestRejectsConflictingAndForeignChoices(t *testing.T) {
	e := requestTestEngine(t)
	x := viewNote(t, e, "p", "Settings for account A.")
	y := viewNote(t, e, "p", "A summary of settings.")
	z := viewNote(t, e, "q", "Another project.")
	viewLink(t, e, y, x)
	zero := 0
	for _, v := range []catalog.ProjectView{
		{Focus: []catalog.ViewRef{x}, OnRequest: []catalog.ViewRef{x}},
		{Focus: []catalog.ViewRef{y}, OnRequest: []catalog.ViewRef{x}},
		{OnRequest: []catalog.ViewRef{z}},
		{OnRequest: []catalog.ViewRef{x, x}},
	} {
		if _, err := MemoryViewPayload(t.Context(), e, MemoryViewArgs{Action: "apply", ExpectedRevision: &zero, View: &v}, "p", "first", ""); err == nil {
			t.Fatal("unsafe or contradictory selection")
		}
	}
	if inspect := viewCall(t, e, MemoryViewArgs{Action: "inspect"}); inspect["revision"] != 0 {
		t.Fatal("rejected changes persisted")
	}
}
