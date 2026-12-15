package engine

import (
	"reflect"
	"testing"

	"github.com/frontier-ai-next/Um-mem/memory"
)

func TestTargetedWithdrawalMatchesGraph(t *testing.T) {
	ctx := t.Context()
	e, err := Open(Config{RepoRoot: t.TempDir(), WorkspaceID: "lab", ProfileID: "default", BackendID: "mnemosyne"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := e.Close(); err != nil {
			t.Error(err)
		}
	}()
	x, err := e.RememberCandidate(ctx, CandidateRequest{Content: "original", RequestedBlockID: "stable_project_facts"})
	if err != nil || !x.Saved {
		t.Fatal(err)
	}
	first, err := e.ReadStored(ctx, x.RecordID)
	if err != nil || first == nil {
		t.Fatal(err)
	}
	update := "amended"
	changed, err := e.Amend(ctx, AmendRequest{MemoryID: first.BlockID, ExpectedRevision: first.RevisionID, Content: &update, Reason: "correct source"})
	if err != nil {
		t.Fatal(err)
	}
	next, err := e.ReadStored(ctx, changed["new_id"].(string))
	if err != nil || next == nil {
		t.Fatal(err)
	}
	for i := range 2 {
		if i == 1 {
			if _, err := e.Forget(ctx, ForgetRequest{MemoryID: next.BlockID, Reason: "retire"}); err != nil {
				t.Fatal(err)
			}
		}
		want, err := e.WithdrawnIDs(ctx)
		if err != nil {
			t.Fatal(err)
		}
		got, err := e.index.SupersededAmong(ctx, []memory.MemoryRecord{*first, *next})
		if err != nil || !reflect.DeepEqual(got, want) || len(got) != i+1 {
			t.Fatalf("withdrawn IDs %v, full graph %v, err %v", got, want, err)
		}
	}
}
