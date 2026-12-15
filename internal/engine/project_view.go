package engine

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/frontier-ai-next/Um-mem/internal/catalog"
	"github.com/frontier-ai-next/Um-mem/internal/store"
	"github.com/frontier-ai-next/Um-mem/memory"
)

// ProjectReader is request-local. Never cache resolved text between prompts.
type ProjectReader struct {
	engine  *Engine
	project string
	Plan    memory.RecallPlan
	blocks  map[string]bool
}

type ViewItem struct {
	Record  memory.MemoryRecord
	Sources []catalog.ViewRef
}

func (item ViewItem) Ref() catalog.ViewRef {
	return catalog.ViewRef{RecordID: item.Record.BlockID, RevisionID: item.Record.RevisionID}
}

func (e *Engine) ProjectReader(project, session, query string) (*ProjectReader, error) {
	if strings.TrimSpace(project) == "" || strings.TrimSpace(session) == "" || strings.TrimSpace(project) != project || len(project) > 256 || strings.ContainsAny(project, "\x00\r\n") || len([]rune(query)) > 2048 {
		return nil, errors.New("project view requires host project and session identities and at most 2048 query characters")
	}
	plan := memory.NewRecallPlan(strings.TrimSpace(query))
	plan.NormalizedQuery = memory.NormalizeRecallQuery(query)
	plan.WorkspaceID, plan.ProfileID = e.Scope()
	plan.ScopeChain = []string{"project:" + project}
	plan.RunID = session
	plan.IncludeCandidates, plan.SearchAll = true, true
	plan.SourceHorizon = "durable"
	plan.MaxTokens, plan.Limit = 8192, 4
	return &ProjectReader{engine: e, project: project, Plan: plan, blocks: map[string]bool{}}, nil
}

func (r *ProjectReader) Version(ctx context.Context, rev int) (catalog.ViewVersion, error) {
	return r.engine.topology.ProjectView(ctx, r.project, rev)
}

func (r *ProjectReader) Save(ctx context.Context, expected int, view catalog.ProjectView) (catalog.ViewVersion, error) {
	return r.engine.topology.SaveProjectView(ctx, r.project, expected, view)
}

func (r *ProjectReader) Events(ctx context.Context) ([]catalog.ViewEvent, error) {
	return r.engine.topology.ViewEvents(ctx, r.project)
}

func (r *ProjectReader) Log(ctx context.Context, event catalog.ViewEvent) error {
	return r.engine.topology.RecordViewEvent(ctx, r.project, event)
}

func (r *ProjectReader) permitted(ctx context.Context, row store.ProjectionRow) (bool, error) {
	x := row.Record
	if row.Status != "committed" || row.Backend != r.engine.recordNativeStore(x) ||
		(x.Status != "candidate" && x.Status != "accepted") ||
		x.Scope != "project" || x.Retention != "durable" || x.BlockMembership == nil || x.ContentMode != "full" ||
		(x.DeliveryPolicy != "always_on" && x.DeliveryPolicy != "working_set" && x.DeliveryPolicy != "on_demand") ||
		(x.Sensitivity != "public" && x.Sensitivity != "internal") || slices.Contains(x.Tags, "host_hook") ||
		!memory.EligibleAcrossRuns(x, r.Plan, time.Now().UTC()) {
		return false, nil
	}
	id := x.BlockMembership.PrimaryBlockID
	if active, ok := r.blocks[id]; ok {
		return active, nil
	}
	state, err := r.engine.topology.GetBlock(ctx, id)
	if err != nil {
		return false, err
	}
	if state != nil {
		r.blocks[id] = state.Status == "active" && state.Block.Scope == "project" && !state.Block.IndexOnly && !state.Protected
	} else {
		r.blocks[id] = slices.ContainsFunc(r.engine.Blocks(), func(b memory.Block) bool { return b.BlockID == id && !b.IndexOnly && b.Scope == "project" })
	}
	return r.blocks[id], nil
}

// Resolve follows a canonical head only for an unversioned reference. Validate
// every transitive witness for current visibility before exposing even a summary.
func (r *ProjectReader) Resolve(ctx context.Context, refs []catalog.ViewRef) ([]ViewItem, string, error) {
	ids := make([]string, 0, len(refs))
	for _, ref := range refs {
		ids = append(ids, ref.RecordID)
	}
	rows, err := r.engine.index.ProjectionRowsForIDs(ctx, ids)
	if err != nil {
		return nil, "", err
	}
	byID := map[string]store.ProjectionRow{}
	heads := map[string]store.ProjectionRow{}
	for _, row := range rows {
		byID[row.Record.BlockID] = row
		if row.Current && row.Record.CanonicalKey != "" {
			heads[row.Record.CanonicalKey] = row
		}
	}
	result := []ViewItem{}
	status := "valid"
	for _, ref := range refs {
		row := byID[ref.RecordID]
		key, scopeErr := row.Record.ScopeKey()
		if scopeErr != nil || key != r.Plan.ScopeChain[0] || ref.RevisionID != "" && row.Record.RevisionID != ref.RevisionID {
			continue
		}
		if ref.RevisionID == "" && row.Record.CanonicalKey != "" {
			row = heads[row.Record.CanonicalKey]
		}
		ok, err := r.permitted(ctx, row)
		if err != nil {
			return nil, "", err
		}
		if !ok || !row.Current {
			continue
		}
		dep, err := r.engine.index.ValidateDependencies(ctx, row.Record.BlockID, store.DependencyOptions{})
		if err != nil {
			return nil, "", err
		}
		if dep.Status != "valid" {
			if dep.Status == "incomplete" {
				status = "incomplete"
			}
			continue
		}
		item := ViewItem{Record: row.Record}
		if len(dep.CheckedRecordIDs) > 1 {
			witnesses, err := r.engine.index.ProjectionRowsForIDs(ctx, dep.CheckedRecordIDs)
			if err != nil {
				return nil, "", err
			}
			wanted := map[string]bool{}
			for _, id := range dep.CheckedRecordIDs {
				wanted[id] = true
			}
			for _, w := range witnesses {
				if !wanted[w.Record.BlockID] {
					continue
				}
				allowed, err := r.permitted(ctx, w)
				if err != nil {
					return nil, "", err
				}
				if !allowed || !w.Current {
					break
				}
				delete(wanted, w.Record.BlockID)
				if w.Record.BlockID != row.Record.BlockID {
					item.Sources = append(item.Sources, catalog.ViewRef{RecordID: w.Record.BlockID, RevisionID: w.Record.RevisionID})
				}
			}
			if len(wanted) != 0 {
				continue
			}
		}
		result = append(result, item)
	}
	if len(result) != len(refs) && status == "valid" {
		status = "unavailable"
	}
	return result, status, nil
}

// HistoricalSource is explicit drill-down only. A retired summary cannot be
// used to reconstruct withdrawn witnesses. Require a still-visible live head
// and restrict this path to primary notes without derivation edges.
func (r *ProjectReader) HistoricalSource(ctx context.Context, ref catalog.ViewRef) (*memory.MemoryRecord, catalog.ViewRef, error) {
	var empty catalog.ViewRef
	if ref.RecordID == "" || ref.RevisionID == "" {
		return nil, empty, errors.New("historical source requires both identifiers")
	}
	live, _, err := r.Resolve(ctx, []catalog.ViewRef{{RecordID: ref.RecordID}})
	if err != nil || len(live) != 1 {
		return nil, empty, err
	}
	rows, err := r.engine.index.ProjectionRowsForIDs(ctx, []string{ref.RecordID})
	if err != nil {
		return nil, empty, err
	}
	for _, row := range rows {
		rec := row.Record
		if rec.BlockID != ref.RecordID || rec.RevisionID != ref.RevisionID || row.Current || rec.CanonicalKey == "" || rec.CanonicalKey != live[0].Record.CanonicalKey {
			continue
		}
		allowed, err := r.permitted(ctx, row)
		if err != nil || !allowed {
			return nil, empty, err
		}
		edges, err := r.engine.index.EdgesFor(ctx, rec.BlockID)
		if err != nil {
			return nil, empty, err
		}
		for _, edge := range edges {
			if edge.SrcID == rec.BlockID && edge.EdgeType == "derived_from" {
				return nil, empty, nil
			}
		}
		return &rec, live[0].Ref(), nil
	}
	return nil, empty, nil
}

func (r *ProjectReader) Search(ctx context.Context, deferred int) ([]ViewItem, error) {
	if r.Plan.Query == "" {
		return nil, nil
	}
	// Fetch bounded replacements so parked hits do not consume all four slots.
	plan := r.Plan
	plan.Limit += min(deferred, 24)
	if err := plan.Validate(); err != nil {
		return nil, err
	}
	records, err := r.engine.Recall(ctx, plan)
	if err != nil {
		return nil, err
	}
	refs := []catalog.ViewRef{}
	for _, x := range records {
		if x.Status != "withdrawn" {
			refs = append(refs, catalog.ViewRef{RecordID: x.BlockID, RevisionID: x.RevisionID})
		}
	}
	items, _, err := r.Resolve(ctx, refs)
	return items, err
}
