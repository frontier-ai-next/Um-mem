package engine

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/frontier-ai-next/Um-mem/memory"
)

type CompleteDecisionRequest struct {
	DecisionID  string               `json:"decision_id"`
	Before      *memory.Snapshot     `json:"before,omitempty"`
	After       *memory.Snapshot     `json:"after,omitempty"`
	Evidence    []memory.EvidenceRef `json:"evidence_refs"`
	Observation string               `json:"observation,omitempty"`
}

type DecisionCompletion struct {
	Check    memory.PredictionOutcome `json:"check"`
	RecordID string                   `json:"record_id,omitempty"`
}

// CompleteDecision records what followed a declared application. A matched
// prediction is evidence about this episode. It alone cannot establish that
// the cited memory caused the outcome or promote a general procedure.
func (engine *Engine) CompleteDecision(ctx context.Context, r CompleteDecisionRequest) (DecisionCompletion, error) {
	var result DecisionCompletion
	trace, err := engine.MemoryDecisionTrace(ctx, r.DecisionID)
	if err != nil {
		return result, err
	}
	d := trace.Decision
	if d.ProfileID != engine.config.ProfileID || len(r.Evidence) == 0 || len(r.Observation) > 4096 {
		return result, errors.New("completion requires matching profile and host evidence")
	}
	refs := append([]memory.EvidenceRef{}, r.Evidence...)
	description := strings.TrimSpace(r.Observation)
	if description == "" {
		description = "Input completed; no measured effect supplied."
	}
	result.Check = memory.PredictionOutcome{Status: "observed", Description: description}
	if d.Prediction != nil {
		result.Check, err = d.Prediction.Evaluate(r.Before, r.After)
		if err != nil {
			return result, err
		}
		if r.Before != nil && r.After != nil {
			refs = append(refs, r.Before.Ref, r.After.Ref)
		}
	}
	credit := memory.OutcomeCreditEvent{CreditID: "completion:" + d.DecisionID, DecisionID: d.DecisionID,
		WorkspaceID: d.WorkspaceID, TaskSignature: d.TaskSignature, ActionTraceID: d.ActionTraceID,
		TaskFamily: "agent-decision", Stage: "observation", ProjectID: d.WorkspaceID, HostID: "observation-host", ProfileID: d.ProfileID,
		IndependenceDomain: "host-observation", Outcome: "neutral", AttributionBasis: "insufficient_linkage",
		Reason: result.Check.Status + " — " + result.Check.Description, EvidenceRefs: refs, MemoryIDs: []string{}, AppliedUsageEventIDs: []string{}}
	for _, u := range trace.UsageEvents {
		if u.UsageType == "applied" {
			if !slices.Contains(credit.MemoryIDs, u.MemoryID) {
				credit.MemoryIDs = append(credit.MemoryIDs, u.MemoryID)
			}
			credit.AppliedUsageEventIDs = append(credit.AppliedUsageEventIDs, u.EventID)
		}
	}
	switch result.Check.Status {
	case "supported":
		credit.VerifierResult = "passed"
	case "contradicted":
		credit.VerifierResult = "failed"
	case "inconclusive":
		credit.VerifierResult = "inconclusive"
	}
	if _, err = engine.RecordOutcomeCredit(ctx, credit); err != nil {
		return result, err
	}
	if p := d.Prediction; p != nil {
		n, err := engine.ReadStored(ctx, p.Note)
		if err != nil {
			return result, err
		}
		if n == nil || n.BlockMembership == nil || n.RevisionID != p.Revision {
			return result, errors.New("prediction note revision unavailable")
		}
		saved, err := engine.RememberCandidate(ctx, CandidateRequest{OperationID: "observation:" + d.DecisionID, Kind: "prediction-result",
			Title: n.Title + " · " + result.Check.Status, Content: credit.Reason, RequestedBlockID: n.BlockMembership.PrimaryBlockID,
			EvidenceRefs: refs, EvidenceKind: "tool_output", Metadata: map[string]any{"decision_id": d.DecisionID, "tested_note": p.Note,
				"tested_revision": p.Revision, "test_status": result.Check.Status}})
		if err != nil {
			return result, err
		}
		if !saved.Saved {
			return result, errors.New("observation could not be retained")
		}
		result.RecordID = saved.RecordID
		relation := "derived_from"
		if result.Check.Status == "supported" {
			relation = "supports"
		} else if result.Check.Status == "contradicted" {
			relation = "contradicts"
		}
		_, err = engine.AddEdge(ctx, AddEdgeRequest{SrcID: saved.RecordID, DstID: p.Note, EdgeType: relation, Reason: credit.Reason, EvidenceRefs: refs})
		if err != nil {
			return result, err
		}
	}
	return result, nil
}

type LearningTurn struct {
	Decision memory.MemoryDecisionEvent  `json:"decision"`
	Usage    []memory.MemoryUsageEvent   `json:"usage"`
	Outcomes []memory.OutcomeCreditEvent `json:"outcomes"`
}

func (engine *Engine) LearningTurns(ctx context.Context, limit int) ([]LearningTurn, error) {
	ids, err := engine.index.RecentLearningDecisions(ctx, limit)
	if err != nil {
		return nil, err
	}
	turns := make([]LearningTurn, 0, len(ids))
	for _, id := range ids {
		trace, err := engine.MemoryDecisionTrace(ctx, id)
		if err != nil {
			return nil, err
		}
		credits, err := engine.OutcomeCredits(ctx, id)
		if err != nil {
			return nil, err
		}
		if trace.Decision.ProfileID == engine.config.ProfileID {
			turns = append(turns, LearningTurn{trace.Decision, trace.UsageEvents, credits})
		}
	}
	return turns, nil
}
