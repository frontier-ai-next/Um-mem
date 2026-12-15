package mcpserver

import (
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/frontier-ai-next/Um-mem/internal/catalog"
	"github.com/frontier-ai-next/Um-mem/internal/engine"
)

// This is an opt-in retrieval experiment. It measures visible constraints,
// never agent task completion. Fixtures choose the edits, without an LLM.
func TestViewPilot(t *testing.T) {
	if os.Getenv("UM_MEM_VIEW_PILOT") != "1" {
		t.Skip("set UM_MEM_VIEW_PILOT=1 for the 30-chain native pilot")
	}
	type stat struct {
		ok, tokens, noise int
		latency           []int64
	}
	var totals [4]stat
	var deltas []int
	for i := range 30 {
		t.Run(fmt.Sprintf("chain-%02d", i), func(t *testing.T) {
			e := viewEngine(t, t.TempDir())
			defer func() {
				if err := e.Close(); err != nil {
					t.Error(err)
				}
			}()
			tag := fmt.Sprintf("%02d", i)
			anchor := "ACL" + tag
			newFact := "JNR" + tag
			stale := "OLD" + tag
			foreign := "HID" + tag
			note := viewNote(t, e, "p", "Deployment constraint "+anchor+" except offline.")
			viewNote(t, e, "foreign", "Juniper release "+foreign)
			q := "Juniper release"
			check := func(stage string, v catalog.ProjectView) (string, int, int64) {
				started := time.Now()
				out, err := MemoryViewPayload(t.Context(), e, MemoryViewArgs{Action: "preview", View: &v, Query: q}, "p", stage, "")
				if err != nil {
					t.Fatal(err)
				}
				text := out["rendered_context"].(string)
				cost := out["meter"].(map[string]any)["estimated_tokens"].(int)
				if strings.Contains(text, foreign) || cost > 512 {
					t.Fatal("isolation or budget failure")
				}
				return text, cost, time.Since(started).Microseconds()
			}
			search := catalog.ProjectView{SearchPercent: 100}
			frozen, initialCost, initialTime := check("first", search)
			required := []string{anchor + " except offline", newFact}
			avoid := ""
			if i%6 != 5 {
				written, err := e.RememberCandidate(t.Context(), engine.CandidateRequest{ProjectID: "p", RunID: "second", SessionID: "second", Content: "Juniper release " + newFact, RequestedBlockID: "project_scope_stable_project_facts", EvidenceKind: "user_statement"})
				if err != nil || !written.Saved {
					t.Fatal(err)
				}
			}
			switch i % 6 {
			case 0: // change of terminology with a second lookup
			case 1: // correction after initial selection
				next := "Deployment constraint " + stale + " except offline."
				if _, err := e.Amend(t.Context(), engine.AmendRequest{MemoryID: note.RecordID, ExpectedRevision: note.RevisionID, Content: &next, Reason: "updated rule"}); err != nil {
					t.Fatal(err)
				}
				required[0] = stale + " except offline"
				avoid = anchor
			case 2: // a perfectly valid but irrelevant pin
				required = []string{newFact}
				avoid = anchor
			case 3: // repeated query distractors
				for n := range 3 {
					viewNote(t, e, "p", fmt.Sprintf("Juniper release archive %d %s", n, strings.Repeat("extra ", 25)))
				}
			case 4: // retracted anchor
				if _, err := e.Forget(t.Context(), engine.ForgetRequest{MemoryID: note.RecordID, Reason: "constraint withdrawn"}); err != nil {
					t.Fatal(err)
				}
				required = []string{newFact}
				avoid = anchor
			case 5: // no write, unrelated phrasing
				required = []string{anchor + " except offline"}
			}
			focus := catalog.ProjectView{Focus: []catalog.ViewRef{{RecordID: note.RecordID}}}
			mixed := focus
			mixed.SearchPercent = 50
			forms := [4]catalog.ProjectView{search, search, focus, mixed}
			var score [4]int
			for _, j := range []int{0, 1 + i%3, 1 + (i+1)%3, 1 + (i+2)%3} {
				text, cost, elapsed := frozen, initialCost, initialTime
				if j > 0 {
					text, cost, elapsed = check("third", forms[j])
				}
				hit := true
				for _, want := range required {
					hit = hit && strings.Contains(text, want)
				}
				if avoid != "" && strings.Contains(text, avoid) {
					totals[j].noise++
					hit = false
					if i%6 != 2 && j > 0 {
						t.Fatal("stale revision surfaced")
					}
				}
				if hit {
					totals[j].ok++
					score[j] = 1
				}
				totals[j].tokens += cost
				totals[j].latency = append(totals[j].latency, elapsed)
			}
			deltas = append(deltas, score[3]-score[1])
		})
	}
	if len(deltas) != 30 {
		t.Fatal("incomplete pilot")
	}
	for i, label := range []string{"frozen-search", "search", "focus", "combined"} {
		s := totals[i]
		slices.Sort(s.latency)
		t.Logf("%s complete=%d/30 unwanted=%d mean_tokens=%.1f p95_preview_us=%d", label, s.ok, s.noise, float64(s.tokens)/30, s.latency[28])
	}
	rng := rand.New(rand.NewPCG(42, 23))
	boot := make([]int, 10000)
	for i := range boot {
		for range deltas {
			boot[i] += deltas[rng.IntN(len(deltas))]
		}
	}
	slices.Sort(boot)
	t.Logf("combined minus search %+d/30 paired bootstrap [%.1f,%.1f] pp (synthetic chains only)", totals[3].ok-totals[1].ok, float64(boot[250])*100/30, float64(boot[9749])*100/30)
}
