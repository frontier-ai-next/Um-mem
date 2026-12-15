package mcpserver

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/frontier-ai-next/Um-mem/internal/catalog"
	"github.com/frontier-ai-next/Um-mem/internal/engine"
	"github.com/frontier-ai-next/Um-mem/memory"
)

func viewEngine(t *testing.T, root string) *engine.Engine {
	t.Helper()
	e, err := engine.Open(engine.Config{RepoRoot: root, WorkspaceID: "lab", ProfileID: "team", BackendID: "mnemosyne"})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func viewNote(t *testing.T, e *engine.Engine, project, text string) catalog.ViewRef {
	t.Helper()
	x, err := e.RememberCandidate(t.Context(), engine.CandidateRequest{Content: text, ProjectID: project, SessionID: "first", RunID: "first", RequestedBlockID: "project_scope_stable_project_facts", EvidenceKind: "agent_tool_claim"})
	if err != nil || !x.Saved {
		t.Fatalf("write: %+v %v", x, err)
	}
	rec, err := e.ReadStored(t.Context(), x.RecordID)
	if err != nil || rec == nil {
		t.Fatal("missing record", err)
	}
	return catalog.ViewRef{RecordID: x.RecordID, RevisionID: rec.RevisionID}
}

func viewCall(t *testing.T, e *engine.Engine, a MemoryViewArgs) map[string]any {
	t.Helper()
	result, err := MemoryViewPayload(t.Context(), e, a, "p", "next", "")
	if err != nil {
		t.Fatalf("action %s: %v", a.Action, err)
	}
	return result
}

func viewLease(t *testing.T, e *engine.Engine, query string) map[string]any {
	t.Helper()
	out, err := ActiveMaskPayload(t.Context(), e, ResolveActiveMaskArgs{ProjectView: true, PromptQuery: query}, "lab", "mnemosyne", "next", "", []string{"project:p"})
	if err != nil {
		t.Fatal(err)
	}
	return out["lease"].(map[string]any)
}

func TestProjectViewAcrossSessions(t *testing.T) {
	root := t.TempDir()
	e := viewEngine(t, root)
	a := viewNote(t, e, "p", "Never cache responses except static icons.")
	b := viewNote(t, e, "p", "Juniper build requires minifier version 31.")
	foreign := viewNote(t, e, "other", "Private Juniper number 42.")
	zero, one, two := 0, 1, 2
	v := catalog.ProjectView{Focus: []catalog.ViewRef{a}, SearchPercent: 50, Forecast: &catalog.Forecast{Benefit: 0.6, Harm: 0.1}}
	q := "Juniper minifier"
	preview := viewCall(t, e, MemoryViewArgs{Action: "preview", View: &v, Query: q})
	rendered := preview["rendered_context"].(string)
	if !strings.Contains(rendered, "static icons") || !strings.Contains(rendered, "version 31") || strings.Contains(rendered, "42.") {
		t.Fatalf("bad preview: %+v", preview)
	}
	if state := viewCall(t, e, MemoryViewArgs{Action: "inspect"}); state["revision"] != 0 || len(state["recent"].([]map[string]any)) != 0 {
		t.Fatal("preview was persisted")
	}
	for _, bad := range []catalog.ProjectView{{Focus: []catalog.ViewRef{foreign}}, {SearchPercent: 101}, {Forecast: &catalog.Forecast{Benefit: 1, Harm: 0.1}}} {
		if _, err := MemoryViewPayload(t.Context(), e, MemoryViewArgs{Action: "apply", View: &bad, ExpectedRevision: &zero}, "p", "next", ""); err == nil {
			t.Fatal("invalid edit accepted")
		}
	}
	apply := MemoryViewArgs{Action: "apply", View: &v, ExpectedRevision: &zero}
	viewCall(t, e, apply)
	if retry := viewCall(t, e, apply); retry["revision"] != 1 {
		t.Fatal("retry changed revision")
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	e = viewEngine(t, root)
	defer func() {
		if err := e.Close(); err != nil {
			t.Error(err)
		}
	}()
	lease := viewLease(t, e, q)
	if lease["rendered_context"] != rendered {
		t.Fatalf("preview differed: %+v", lease)
	}
	trace := lease["trace"].(map[string]any)
	if trace["decision_id"] == nil || trace["decision_id"] == "" || trace["application"] != "unknown" {
		t.Fatalf("invalid decision: %+v", trace)
	}
	eventID := trace["event_id"].(string)
	action := MemoryViewArgs{Action: "review", EventID: eventID, Review: "unchanged"}
	if viewCall(t, e, action)["event_id"] != viewCall(t, e, action)["event_id"] {
		t.Fatal("retry failed")
	}
	state := viewCall(t, e, MemoryViewArgs{Action: "inspect"})
	recent := state["recent"].([]map[string]any)
	if len(recent) != 1 || recent[0]["review"] != "unchanged" {
		t.Fatalf("bad review: %+v", recent)
	}
	replay := MemoryViewArgs{Action: "replay", EventID: eventID, View: &catalog.ProjectView{Focus: []catalog.ViewRef{b}}}
	if result := viewCall(t, e, replay); result["original_context"] != rendered || strings.Contains(result["rendered_context"].(string), "static icons") {
		t.Fatal("replay did not use frozen versions")
	}
	later := viewNote(t, e, "p", "A later answer")
	replay.View.Focus = []catalog.ViewRef{later}
	if _, err := MemoryViewPayload(t.Context(), e, replay, "p", "next", ""); err == nil {
		t.Fatal("late answer leaked")
	}
	if _, err := MemoryViewPayload(t.Context(), e, MemoryViewArgs{Action: "clear", ExpectedRevision: &zero}, "p", "next", ""); err == nil {
		t.Fatal("lost update")
	}
	viewCall(t, e, MemoryViewArgs{Action: "clear", ExpectedRevision: &one})
	if viewLease(t, e, q)["trace"].(map[string]any)["mode"] != "active_mask" {
		t.Fatal("legacy fallback not restored")
	}
	viewCall(t, e, MemoryViewArgs{Action: "restore", Revision: 1, ExpectedRevision: &two})
	if viewLease(t, e, q)["rendered_context"] != rendered {
		t.Fatal("restore changed output")
	}
}

func viewLink(t *testing.T, e *engine.Engine, a, b catalog.ViewRef) {
	t.Helper()
	_, err := e.AddEdge(t.Context(), engine.AddEdgeRequest{SrcID: a.RecordID, DstID: b.RecordID, EdgeType: "derived_from", Weight: json.Number("1"), Reason: "author summary",
		EvidenceRefs: []memory.EvidenceRef{{RefType: "tool_result", RefID: "observation", ProducedBy: "agent", ProducerID: "agent"}}})
	if err != nil {
		t.Fatal(err)
	}
}

func TestProjectViewTransitiveCorrection(t *testing.T) {
	e := viewEngine(t, t.TempDir())
	defer func() {
		if err := e.Close(); err != nil {
			t.Error(err)
		}
	}()
	a := viewNote(t, e, "p", "The timeout is 10 ms except during cold starts.")
	b := viewNote(t, e, "p", "Normal mode uses 10 ms.")
	c := viewNote(t, e, "p", "Quick guide: 10 ms.")
	viewLink(t, e, b, a)
	viewLink(t, e, c, b)
	zero := 0
	viewCall(t, e, MemoryViewArgs{Action: "apply", ExpectedRevision: &zero, View: &catalog.ProjectView{Focus: []catalog.ViewRef{c}}})
	expand := MemoryViewArgs{Action: "expand", Record: &c, Quote: "10 ms"}
	if out := viewCall(t, e, expand); out["quote_verified"] != true || len(out["sources"].([]catalog.ViewRef)) != 2 {
		t.Fatalf("missing witnesses: %+v", out)
	}
	if !strings.Contains(viewLease(t, e, "unrelated")["rendered_context"].(string), "Quick guide") {
		t.Fatal("startup missing")
	}
	update := "Timeout is now 80 ms."
	_, err := e.Amend(context.Background(), engine.AmendRequest{MemoryID: a.RecordID, ExpectedRevision: a.RevisionID, Content: &update, Reason: "correct duration"})
	if err != nil {
		t.Fatal(err)
	}
	if viewLease(t, e, "")["rendered_context"] != "" {
		t.Fatal("stale overview survived correction")
	}
	if viewCall(t, e, expand)["text"] != nil {
		t.Fatal("stale overview expanded")
	}
	old := viewCall(t, e, MemoryViewArgs{Action: "expand", Record: &a})
	if old["text"] != nil {
		t.Fatal("outdated pin returned")
	}
	live := catalog.ViewRef{RecordID: a.RecordID}
	if got := viewCall(t, e, MemoryViewArgs{Action: "expand", Record: &live}); got["text"] != update {
		t.Fatalf("lost successor: %+v", got)
	}
	history := MemoryViewArgs{Action: "history", Record: &a}
	prior := viewCall(t, e, history)
	if prior["status"] != "historical" || !strings.Contains(prior["text"].(string), "cold starts") {
		t.Fatalf("authorized history missing: %+v", prior)
	}
	now := prior["current"].(catalog.ViewRef)
	if _, err := e.Forget(t.Context(), engine.ForgetRequest{MemoryID: now.RecordID, Reason: "withdrawn"}); err != nil {
		t.Fatal(err)
	}
	if viewCall(t, e, history)["text"] != nil {
		t.Fatal("withdrawn history returned")
	}
}
