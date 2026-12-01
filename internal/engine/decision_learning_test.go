package engine

import (
	"context"
	"crypto/sha256"
	"fmt"
	"testing"

	"github.com/frontier-ai-next/Um-mem/memory"
)

func TestLearningAcrossSessions(t *testing.T) {
	ctx := context.Background()
	cfg := Config{RepoRoot: t.TempDir(), WorkspaceID: "lab", ProfileID: "default", BackendID: "mnemosyne"}
	e, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	topic, err := e.GrowAgentTopic(ctx, []string{"Sensors"}, "")
	if err != nil {
		t.Fatal(err)
	}
	note, err := e.RememberCandidate(ctx, CandidateRequest{Kind: "hypothesis", Content: "The reading rises after calibration.", RequestedBlockID: topic.BlockID})
	if err != nil || !note.Saved {
		t.Fatalf("note: %v %v", note, err)
	}
	child, err := e.GrowAgentTopic(ctx, []string{"Sensors", "Calibration"}, "")
	if err != nil || child.BlockID == topic.BlockID {
		t.Fatalf("grow: %v %v", child, err)
	}
	old, err := e.GrowAgentTopic(ctx, []string{"Sensors"}, "")
	if err != nil || old.BlockID != topic.BlockID {
		t.Fatalf("lost topic %v %v", old, err)
	}
	n, err := e.ReadStored(ctx, note.RecordID)
	if err != nil || n == nil || n.BlockMembership.PrimaryBlockID != topic.BlockID {
		t.Fatal("lost original note", err)
	}
	snapshot := func(sequence int64, raw string) *memory.Snapshot {
		digest := fmt.Sprintf("%x", sha256.Sum256([]byte(raw)))
		return &memory.Snapshot{Stream: "meter", Sequence: sequence, JSON: raw, Ref: memory.EvidenceRef{RefType: "file_snapshot",
			RefID: fmt.Sprint("observation-", sequence), Hash: &digest, ProducedBy: "harness", ProducerID: "meter"}}
	}
	a, b := snapshot(2, `{"reading":1}`), snapshot(3, `{"reading":2}`)
	digest := "sha256:" + *a.Ref.Hash
	d := memory.MemoryDecisionEvent{ProfileID: "default", WorkspaceID: "lab", DecisionID: "turn-1", RunID: "trial", TaskSignature: "measure",
		ActionTraceID: "turn-1", Action: "recall", CanonicalSnapshotSHA256: digest, ContextSnapshotSHA256: digest, LiveStateSnapshotSHA256: digest,
		LiveTrigger: "observation", PolicyRevision: "1", CatalogRevision: "1", DownstreamOutcome: "pending", CandidateIDs: []string{note.RecordID},
		SelectedCandidateIDs: []string{note.RecordID}, EvidenceRefs: []memory.EvidenceRef{a.Ref}, Intent: "Calibrate", Reasons: map[string]string{note.RecordID: "Test the saved prediction."},
		Prediction: &memory.Prediction{Note: note.RecordID, Revision: n.RevisionID, Stream: "meter", Producer: "meter", Sequence: 2, Operator: "increases", Path: []string{"reading"}}}
	if _, err := e.RecordMemoryDecision(ctx, d); err != nil {
		t.Fatal(err)
	}
	r := CompleteDecisionRequest{DecisionID: d.DecisionID, Before: a, After: b, Evidence: []memory.EvidenceRef{b.Ref}}
	if _, err := e.RecordMemoryUsageEvent(ctx, memory.MemoryUsageEvent{DecisionID: d.DecisionID, EventID: "use", WorkspaceID: "lab", ActionTraceID: d.ActionTraceID,
		MemoryID: note.RecordID, TaskSignature: "measure", UsageType: "applied", EvidenceRefs: r.Evidence}); err != nil {
		t.Fatal(err)
	}
	fresh, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	res, err := fresh.CompleteDecision(ctx, r)
	if err != nil || res.Check.Status != "supported" || res.RecordID == "" {
		t.Fatalf("check: %+v %v", res, err)
	}
	replay, err := e.CompleteDecision(ctx, r)
	if err != nil || replay.RecordID != res.RecordID {
		t.Fatalf("replay: %+v %v", replay, err)
	}
	turns, err := fresh.LearningTurns(ctx, 5)
	if err != nil || len(turns) != 1 || len(turns[0].Outcomes) != 1 || turns[0].Outcomes[0].VerifierResult != "passed" || len(turns[0].Usage) != 1 {
		t.Fatalf("missing trace: %+v %v", turns, err)
	}
	r.After = a
	if _, err := e.CompleteDecision(ctx, r); err == nil {
		t.Fatal("overwrote a completed measurement")
	}
	d.Prediction.Operator = "decreases"
	if _, err := e.RecordMemoryDecision(ctx, d); err == nil {
		t.Fatal("changed the preregistered prediction")
	}
}
