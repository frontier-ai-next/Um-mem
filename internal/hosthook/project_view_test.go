package hosthook

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/frontier-ai-next/Um-mem/internal/catalog"
	"github.com/frontier-ai-next/Um-mem/internal/engine"
	"github.com/frontier-ai-next/Um-mem/internal/localservice"
	"github.com/frontier-ai-next/Um-mem/internal/mcpserver"
)

type viewAdapter struct {
	identity localservice.Identity
	dispatch localservice.Dispatcher
}

func (client viewAdapter) Call(ctx context.Context, _ string, lineage localservice.Lineage, tool string, args map[string]any, _ string) (map[string]any, error) {
	exchange := func(body map[string]any) map[string]any {
		encoded, err := json.Marshal(body)
		if err != nil {
			panic(err)
		}
		var decoded map[string]any
		if err := json.Unmarshal(encoded, &decoded); err != nil {
			panic(err)
		}
		return decoded
	}
	caller := localservice.Caller{Identity: client.identity, Role: "host_hook", Lineage: lineage}
	result := client.dispatch(ctx, caller, tool, exchange(args))
	return exchange(result), nil
}

func TestCodexProjectViewHandoff(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	project, err := ProjectIdentity(root)
	if err != nil {
		t.Fatal(err)
	}
	e, err := engine.Open(engine.Config{RepoRoot: root, WorkspaceID: "lab", ProfileID: "default", BackendID: "mnemosyne"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := e.Close(); err != nil {
			t.Error(err)
		}
	}()
	record, err := e.RememberCandidate(ctx, engine.CandidateRequest{RequestedBlockID: "project_scope_stable_project_facts", ProjectID: project, RunID: "first", SessionID: "first", Content: "Pine checklist G7L except offline mode", EvidenceKind: "user_statement"})
	if err != nil || !record.Saved {
		t.Fatal(err)
	}
	zero, one := 0, 1
	view := catalog.ProjectView{Focus: []catalog.ViewRef{{RecordID: record.RecordID}}}
	change := mcpserver.MemoryViewArgs{Action: "apply", View: &view, ExpectedRevision: &zero}
	if _, err := mcpserver.MemoryViewPayload(ctx, e, change, project, "first", ""); err != nil {
		t.Fatal(err)
	}
	adapter := viewAdapter{localservice.Identity{RepoRoot: root, WorkspaceID: "lab", ProfileID: "default", Backend: "mnemosyne"}, localservice.EngineDispatcher(e)}
	event := Event{EventName: "UserPromptSubmit", SessionID: "second"}
	prompt := func(q string) string {
		text, err := ReadCodexPromptContext(ctx, map[string]any{"prompt": q}, event, root, adapter.identity, adapter)
		if err != nil {
			t.Fatal(err)
		}
		return text
	}
	if text := prompt("check the release"); !strings.Contains(text, "G7L except offline") {
		t.Fatalf("missing project memory: %q", text)
	}
	inspect, err := mcpserver.MemoryViewPayload(ctx, e, mcpserver.MemoryViewArgs{Action: "inspect"}, project, "second", "")
	if err != nil {
		t.Fatal(err)
	}
	recent := inspect["recent"].([]map[string]any)
	if len(recent) != 1 || recent[0]["host_receipt"] != "received" || recent[0]["application"] != "unknown" || recent[0]["model_delivery"] != "unknown" {
		t.Fatalf("unexpected handoff: %+v", recent)
	}
	receipt := recent[0]["receipt"].(catalog.ViewEvent)
	if _, err := mcpserver.AcknowledgeView(ctx, e, project, "third", receipt.EventID, receipt.ContextHash); err == nil {
		t.Fatal("cross-session acknowledgement")
	}
	if _, err := mcpserver.AcknowledgeView(ctx, e, project, "second", receipt.EventID, "wrong"); err == nil {
		t.Fatal("wrong context acknowledged")
	}
	view.Focus = nil
	change.ExpectedRevision = &one
	if _, err := mcpserver.MemoryViewPayload(ctx, e, change, project, "second", ""); err != nil {
		t.Fatal(err)
	}
	if text := prompt("Pine checklist"); text != "" {
		t.Fatalf("empty choice bypassed by legacy fallback: %s", text)
	}
}
