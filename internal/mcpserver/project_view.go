package mcpserver

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/frontier-ai-next/Um-mem/internal/catalog"
	"github.com/frontier-ai-next/Um-mem/internal/engine"
	"github.com/frontier-ai-next/Um-mem/memory"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type MemoryViewArgs struct {
	Action           string               `json:"action"`
	View             *catalog.ProjectView `json:"view,omitempty"`
	ExpectedRevision *int                 `json:"expected_revision,omitempty"`
	Revision         int                  `json:"revision,omitempty"`
	Query            string               `json:"query,omitempty"`
	MaxTokens        *int                 `json:"max_tokens,omitempty"`
	Record           *catalog.ViewRef     `json:"record,omitempty"`
	Quote            string               `json:"quote,omitempty"`
	EventID          string               `json:"event_id,omitempty"`
	Review           string               `json:"review,omitempty"`
}

func addMemoryViewTool(server *mcp.Server, e *engine.Engine, workspace, backend string, lineage map[string]string) {
	mcp.AddTool(server, &mcp.Tool{Name: "memory_view", Description: "Optional project context. inspect revision, questions and recent receipts. " +
		"preview ordered focus, on_request and search_percent (0..100), then apply with expected_revision (0 initially). Omit revision_id to follow corrections. " +
		"Use remember for prose and derived_from for sources. on_request keeps a note and its summaries out of automatic delivery. expand once or pin the note explicitly in the current mask. " +
		"expand can check a quote. history opens an older primary source by record_id and revision_id. replay an event_id with a proposed view or a single rendered record to withhold. " +
		"review an event_id (unchanged, deferred, closed, reopen, missed or distracting with record). restore a revision or clear with expected_revision. Forecast benefit/harm for the next independent task."},
		func(ctx context.Context, _ *mcp.CallToolRequest, args MemoryViewArgs) (*mcp.CallToolResult, map[string]any, error) {
			payload, err := MemoryViewPayload(ctx, e, args, lineage["project_id"], lineage["session_id"], lineage["task_id"])
			if err != nil {
				return nil, responseError(err, workspace, backend), nil
			}
			return nil, payload, nil
		})
}

func viewBudget(raw *int) (int, error) {
	if raw == nil {
		return 512, nil
	}
	if *raw < 0 || *raw > 8192 {
		return 0, errors.New("view budget must be between 0 and 8192")
	}
	return *raw, nil
}

func checkView(v catalog.ProjectView) error {
	if v.SearchPercent < 0 || v.SearchPercent > 100 || len(v.Focus) > 24 || len(v.OnRequest) > 24 || len(v.Questions) > 16 ||
		v.Disabled && (v.SearchPercent != 0 || len(v.Focus)+len(v.OnRequest)+len(v.Questions) != 0 || v.Forecast != nil) {
		return errors.New("invalid view, use search_percent 0..100, at most 24 focus, 24 on_request and 16 question references")
	}
	if f := v.Forecast; f != nil && (f.Benefit < 0 || f.Harm < 0 || f.Benefit+f.Harm > 1) {
		return errors.New("benefit and harm are mutually exclusive probabilities")
	}
	for _, refs := range [][]catalog.ViewRef{slices.Concat(v.Focus, v.OnRequest), v.Questions} {
		ids := map[string]bool{}
		for _, ref := range refs {
			if ids[ref.RecordID] || ref.RecordID == "" || len(ref.RecordID) > 256 || len(ref.RevisionID) > 256 {
				return errors.New("invalid or duplicate project reference")
			}
			ids[ref.RecordID] = true
		}
	}
	return nil
}

type resolvedView struct {
	focus, search, questions []engine.ViewItem
	onRequest                []engine.ViewItem
	status                   string
	refreshed                bool
	viewPack
}

func resolveView(ctx context.Context, e *engine.Engine, r *engine.ProjectReader, v catalog.ProjectView, task string, budget int, strict bool) (resolvedView, error) {
	var result resolvedView
	if err := checkView(v); err != nil {
		return result, err
	}
	focus, status, err := r.Resolve(ctx, v.Focus)
	if err != nil {
		return result, err
	}
	// A correction must never accidentally turn a deferred note into an
	// automatic one. Hold the live chain, validating an optional revision
	// on save and flagging a changed exact reference on subsequent reads.
	live := slices.Clone(v.OnRequest)
	for i := range live {
		live[i].RevisionID = ""
	}
	held, hStatus, err := r.Resolve(ctx, live)
	if err != nil {
		return result, err
	}
	if hStatus == "valid" {
		for i, item := range held {
			ref := v.OnRequest[i]
			if ref.RevisionID != "" && item.Ref() != ref {
				hStatus = "unavailable"
			}
			if item.Ref().RecordID != ref.RecordID {
				result.refreshed = true
			}
		}
	}
	if status == "valid" || hStatus == "incomplete" {
		status = hStatus
	}
	if strict {
		check := deferredSet(held)
		for _, item := range focus {
			if check.hides(item) {
				return result, errors.New("focus includes an on_request note or one of its summaries")
			}
		}
	}
	questions, qStatus, err := r.Resolve(ctx, v.Questions)
	if err != nil {
		return result, err
	}
	if status == "valid" || qStatus == "incomplete" {
		status = qStatus
	}
	if strict && status != "valid" {
		return result, errors.New("project reference or dependency " + status)
	}
	result.status, result.focus, result.questions = status, focus, questions
	if status == "valid" {
		for i, ref := range v.Focus {
			if focus[i].Record.BlockID != ref.RecordID {
				result.refreshed = true
			}
		}
	}
	var activated map[string]bool
	if !v.Disabled && v.SearchPercent < 100 && budget > 0 {
		mask, err := e.ResolveActiveMask(ctx, engine.ActiveMaskRequest{MaxTokens: &budget, SessionID: r.Plan.RunID, TaskID: task, ScopeChain: r.Plan.ScopeChain})
		if err != nil {
			return result, err
		}
		if mask.Status == "resolved" {
			activated = map[string]bool{}
			refs := []catalog.ViewRef{}
			remaining := mask.TokenBudget
			waiting := deferredSet(held)
			for _, rec := range mask.Records {
				if waiting[rec.BlockID] && !mask.ExplicitPins[rec.BlockID] {
					continue
				}
				cost := memory.EstimateTokens(rec.Content)
				if cost > remaining {
					continue
				}
				remaining -= cost
				if mask.ExplicitPins[rec.BlockID] {
					activated[rec.BlockID] = true
				}
				refs = append(refs, catalog.ViewRef{RecordID: rec.BlockID, RevisionID: rec.RevisionID})
				if len(refs) >= 24 {
					break
				}
			}
			extra, _, err := r.Resolve(ctx, refs)
			if err != nil {
				return result, err
			}
			result.focus = append(result.focus, extra...)
		}
	}
	for _, item := range held {
		if !activated[item.Record.BlockID] {
			result.onRequest = append(result.onRequest, item)
		}
	}
	if v.SearchPercent > 0 && budget > 0 {
		result.search, err = r.Search(ctx, len(result.onRequest))
		if err != nil {
			return result, err
		}
	}
	result.viewPack, err = packViewWithDeferrals(result.focus, result.search, result.onRequest, v.SearchPercent, budget)
	return result, err
}

func MemoryViewPayload(ctx context.Context, e *engine.Engine, a MemoryViewArgs, project, session, task string) (map[string]any, error) {
	r, err := e.ProjectReader(project, session, a.Query)
	if err != nil {
		return nil, err
	}
	budget, err := viewBudget(a.MaxTokens)
	if err != nil {
		return nil, err
	}
	if a.Revision < 0 || a.Revision != 0 && a.Action != "restore" && a.Action != "inspect" {
		return nil, errors.New("invalid view revision")
	}
	switch a.Action {
	case "history":
		if a.Record == nil {
			return nil, errors.New("history requires a record and revision")
		}
		old, live, err := r.HistoricalSource(ctx, *a.Record)
		if err != nil {
			return nil, err
		}
		if old == nil {
			return map[string]any{"ok": true, "status": "unavailable"}, nil
		}
		return map[string]any{"ok": true, "status": "historical", "record": *a.Record, "current": live,
			"authority": "non_directive", "text": old.Content, "recorded_at": old.RecordedAt}, nil
	case "expand":
		return expandView(ctx, r, a)
	case "review", "replay":
		return revisitView(ctx, r, a)
	case "preview", "apply", "restore", "clear", "inspect":
	default:
		return nil, errors.New("unknown memory_view action")
	}
	version, err := r.Version(ctx, a.Revision)
	if err != nil {
		return nil, err
	}
	save := a.Action == "apply" || a.Action == "restore" || a.Action == "clear"
	if save && (a.ExpectedRevision == nil || *a.ExpectedRevision < 0) {
		return nil, errors.New("expected_revision is required")
	}
	v := version.View
	switch a.Action {
	case "preview", "apply":
		if a.View == nil || a.View.Disabled {
			return nil, errors.New("provide a view or use clear")
		}
		v = *a.View
	case "restore":
		if a.Revision == 0 {
			return nil, errors.New("restore requires a positive revision")
		}
		// A new trial needs an explicitly renewed forecast.
		v.Forecast = nil
	case "clear":
		v = catalog.ProjectView{Disabled: true}
	}
	resolved, err := resolveView(ctx, e, r, v, task, budget, save)
	if err != nil {
		return nil, err
	}
	if save {
		version, err = r.Save(ctx, *a.ExpectedRevision, v)
		if err != nil {
			return nil, err
		}
	}
	out := map[string]any{"ok": true, "revision": version.Revision, "created_at": version.CreatedAt, "action": a.Action,
		"meter": resolved.meter(), "rendered_context": resolved.Payload.RenderedContext, "followed_correction": resolved.refreshed,
		"focus": viewRefs(resolved.visibleFocus), "search": viewRefs(resolved.visibleSearch), "on_request": viewRefs(resolved.onRequest), "questions": viewRefs(resolved.questions), "status": resolved.status}
	if resolved.status == "valid" {
		out["view"] = v
	}
	if a.Action == "inspect" {
		// Titles are available on explicit inspection only. Remember may
		// generate a title from the first line. Don't echo such a line here.
		index := make([]map[string]any, 0, len(resolved.onRequest))
		for _, item := range resolved.onRequest {
			rec := item.Record
			entry := map[string]any{"record": item.Ref(), "logical_block_id": rec.BlockMembership.PrimaryBlockID, "authority": "non_directive"}
			title := strings.TrimSpace(rec.Title)
			if title != "" && len([]rune(title)) <= 120 && !strings.HasPrefix(strings.TrimSpace(rec.Content), title) {
				entry["title"] = title
			}
			index = append(index, entry)
		}
		out["on_request_index"] = index
		out["recent"], err = recentViews(ctx, e, r)
	}
	return out, err
}

func expandView(ctx context.Context, r *engine.ProjectReader, a MemoryViewArgs) (map[string]any, error) {
	if a.Record == nil {
		return nil, errors.New("expand requires a record")
	}
	items, status, err := r.Resolve(ctx, []catalog.ViewRef{*a.Record})
	if err != nil {
		return nil, err
	}
	if len(items) != 1 {
		return map[string]any{"ok": true, "status": status}, nil
	}
	item := items[0]
	out := map[string]any{"ok": true, "status": "valid", "record": item.Ref(), "text": item.Record.Content,
		"sources": item.Sources, "authority": "non_directive", "updated_at": item.Record.UpdatedAt}
	if a.Quote != "" {
		if strings.TrimSpace(a.Quote) == "" {
			return nil, errors.New("empty quote")
		}
		witnesses, _, err := r.Resolve(ctx, item.Sources)
		if err != nil {
			return nil, err
		}
		var matched []catalog.ViewRef
		for _, w := range witnesses {
			if strings.Contains(w.Record.Content, a.Quote) {
				matched = append(matched, w.Ref())
			}
		}
		out["quote_sources"] = matched
		out["quote_verified"] = len(matched) > 0 && strings.Contains(item.Record.Content, a.Quote)
	}
	return out, nil
}

// Only the host path records a handoff. No assertion about model visibility or use.
func deliverView(ctx context.Context, e *engine.Engine, r *engine.ProjectReader, version catalog.ViewVersion, task string, budget int) (map[string]any, error) {
	started := time.Now()
	v, err := resolveView(ctx, e, r, version.View, task, budget, false)
	if err != nil {
		return nil, err
	}
	eventID, err := newOperationID()
	if err != nil {
		return nil, err
	}
	event := catalog.ViewEvent{EventID: eventID, Kind: "prepared", Revision: version.Revision, Focus: viewRefs(v.focus), Search: viewRefs(v.search),
		OnRequest: viewRefs(v.onRequest), Rendered: append(slices.Clone(v.Full), v.Addresses...), Tokens: v.Payload.EstimatedTokens, Budget: budget}
	event.ContextHash, err = contextSnapshot(v.Payload.RenderedContext)
	if err != nil {
		return nil, err
	}
	event.QueryHash, err = contextSnapshot(r.Plan.Query)
	if err != nil {
		return nil, err
	}
	event.SessionHash, err = contextSnapshot(r.Plan.RunID)
	if err != nil {
		return nil, err
	}
	// Candidate pool in the decision is limited to authorized records.
	var records []memory.MemoryRecord
	candidates := []string{}
	for _, group := range [][]engine.ViewItem{v.visibleFocus, v.visibleSearch} {
		for _, item := range group {
			candidates = appendUniqueID(candidates, item.Record.BlockID)
		}
	}
	for _, rec := range v.Picked {
		rec.Metadata = map[string]any{"candidate_pool_ids": candidates}
		records = append(records, rec)
	}
	event.DecisionID, err = recordContextDecision(ctx, e, r.Plan, records, v.Payload, time.Since(started))
	trace := map[string]any{"mode": "project_view", "resolution_status": "resolved", "revision": version.Revision, "status": v.status,
		"followed_correction": v.refreshed,
		"meter":               v.meter(), "context_hash": event.ContextHash, "model_delivery": "unknown", "application": "unknown", "observation": "unknown"}
	if err != nil {
		trace["decision_status"] = "unavailable"
	} else {
		trace["decision_id"] = event.DecisionID
	}
	if err := r.Log(ctx, event); err == nil {
		trace["event_id"] = eventID
	} else {
		trace["receipt_status"] = "unavailable"
	}
	return map[string]any{"ok": true, "lease": map[string]any{"lease_id": eventID, "items": v.Payload.Items, "trace": trace, "token_budget": budget,
		"estimated_tokens": event.Tokens, "rendered_context": v.Payload.RenderedContext}}, nil
}
