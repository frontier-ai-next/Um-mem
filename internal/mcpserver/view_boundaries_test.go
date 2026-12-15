package mcpserver

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/frontier-ai-next/Um-mem/internal/catalog"
	"github.com/frontier-ai-next/Um-mem/internal/engine"
	"github.com/frontier-ai-next/Um-mem/memory"
)

func TestViewBudgetPreservesExceptionsAndDeduplicates(t *testing.T) {
	card := func(id, body string) engine.ViewItem {
		return engine.ViewItem{Record: memory.MemoryRecord{BlockID: id, RevisionID: "rev_" + id, BlockMembership: &memory.RecordBlockMembership{PrimaryBlockID: "leaf"},
			Status: "candidate", TrustLevel: "agent_reported", VerificationStatus: "unverified", Content: body, ContentMode: "full", Sensitivity: "internal", OperationalRisk: "low"}}
	}
	long := card("source", "Allow 50 ms "+strings.Repeat("only ", 500)+"except offline")
	short := card("form", "Allow 50 ms except offline")
	short.Sources = []catalog.ViewRef{long.Ref()}
	other := card("other", "Topic B constraint")
	for _, tt := range []struct {
		percent      int
		wantA, wantB bool
	}{{0, true, false}, {50, true, true}, {100, false, true}} {
		p, err := packView([]engine.ViewItem{short, long}, []engine.ViewItem{other, other}, tt.percent, 512)
		if err != nil {
			t.Fatal(err)
		}
		text := p.Payload.RenderedContext
		if strings.Contains(text, "50 ms except offline") != tt.wantA || strings.Contains(text, "Topic B") != tt.wantB || strings.Count(text, "Topic B") > 1 || p.Payload.EstimatedTokens > 512 || p.Payload.TruncatedItemCount > 0 {
			t.Fatalf("bad allocation: %+v %q", tt, text)
		}
		if tt.wantA && len(p.Covered) != 1 {
			t.Fatal("overview did not replace its witness")
		}
	}
	for _, budget := range []int{0, 1, 55, 180, 512} {
		p, err := packView([]engine.ViewItem{long}, nil, 0, budget)
		if err != nil || p.Payload.EstimatedTokens > budget || strings.Contains(p.Payload.RenderedContext, "50 ms") {
			t.Fatalf("partial statement under %d tokens", budget)
		}
		if budget >= 180 && len(p.Addresses) != 1 {
			t.Fatal("no reference to long note")
		}
	}
}

func TestViewRejectsForeignWitnessAndCycle(t *testing.T) {
	e := viewEngine(t, t.TempDir())
	defer func() {
		if err := e.Close(); err != nil {
			t.Error(err)
		}
	}()
	foreign := viewNote(t, e, "other", "Hidden text")
	summary := viewNote(t, e, "p", "Cross-boundary overview")
	viewLink(t, e, summary, foreign)
	result := viewCall(t, e, MemoryViewArgs{Action: "expand", Record: &summary})
	data, err := json.Marshal(result)
	if err != nil || strings.Contains(string(data), foreign.RecordID) || result["text"] != nil {
		t.Fatal("disclosed unauthorized witness")
	}
	one := viewNote(t, e, "p", "Cycle A")
	two := viewNote(t, e, "p", "Cycle B")
	viewLink(t, e, one, two)
	_, err = e.AddEdge(t.Context(), engine.AddEdgeRequest{SrcID: two.RecordID, DstID: one.RecordID, EdgeType: "derived_from", Weight: json.Number("1"), Reason: "circular reference",
		EvidenceRefs: []memory.EvidenceRef{{RefType: "tool_result", RefID: "observation", ProducedBy: "agent", ProducerID: "agent"}}})
	if err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("expected cycle rejection, got %v", err)
	}
}

func TestLinkSuggestionHasNoSideEffects(t *testing.T) {
	e := viewEngine(t, t.TempDir())
	defer func() {
		if err := e.Close(); err != nil {
			t.Error(err)
		}
	}()
	a := viewNote(t, e, "p", "Juniper release version checks")
	b := viewNote(t, e, "p", "Juniper release version checks and tests")
	viewNote(t, e, "other", "Juniper release version checks and tests")
	for range 2 {
		suggested, err := e.SuggestLink(t.Context(), b.RecordID, 0.01)
		if err != nil || suggested["dst_id"] != a.RecordID || suggested["linked"] != false || suggested["suggested"] != true {
			t.Fatalf("suggestion: %+v %v", suggested, err)
		}
	}
}
