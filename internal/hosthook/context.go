package hosthook

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/frontier-ai-next/Um-mem/internal/localservice"
	"github.com/frontier-ai-next/Um-mem/internal/mcpserver"
	"golang.org/x/text/unicode/norm"
)

const (
	promptContextMaxTokens = 512
	promptContextMaxChars  = 2800
	promptQueryMaxChars    = 2048
)

type ContextCaller interface {
	Call(context.Context, string, localservice.Lineage, string, map[string]any, string) (map[string]any, error)
}

func firstRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) > limit {
		return string(runes[:limit])
	}
	return value
}

func ProjectIdentity(workingDir string) (string, error) {
	root := GitRoot(workingDir)
	path, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	path = norm.NFC.String(path)
	if runtime.GOOS == "windows" {
		path = strings.ToLower(path)
	}
	digest := sha256.Sum256([]byte(path))
	return "local-project-" + hex.EncodeToString(digest[:])[:32], nil
}

func hasTag(raw any, target string) bool {
	values, ok := raw.([]any)
	if !ok {
		return false
	}
	for _, item := range values {
		if item == target {
			return true
		}
	}
	return false
}

func optionalString(value any) string {
	text, _ := value.(string)
	return text
}

func renderContextItem(item map[string]any) (string, error) {
	value := struct {
		Title  string `json:"title"`
		Status string `json:"status"`
		Text   string `json:"text"`
	}{Title: optionalString(item["title"]), Status: optionalString(item["status"]), Text: optionalString(item["text"])}
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return "", err
	}
	rendered := strings.TrimSuffix(buffer.String(), "\n")
	rendered = strings.ReplaceAll(rendered, `\u2028`, "\u2028")
	rendered = strings.ReplaceAll(rendered, `\u2029`, "\u2029")
	return rendered, nil
}

// ReadCodexPromptContext retrieves bounded supplemental memory from the
// same authenticated host-hook scope without remembering the prompt itself.
func ReadCodexPromptContext(ctx context.Context, payload map[string]any, event Event,
	workingDir string, identity localservice.Identity, client ContextCaller) (string, error) {
	if event.EventName != "UserPromptSubmit" {
		return "", nil
	}
	projectID, err := ProjectIdentity(workingDir)
	if err != nil {
		return "", err
	}
	lineage := localservice.Lineage{WorkspaceID: identity.WorkspaceID,
		SessionID: event.SessionID, ProjectID: projectID}
	scope := []string{"project:" + projectID}
	prompt, _ := payload["prompt"].(string)
	prompt = firstRunes(strings.TrimSpace(prompt), promptQueryMaxChars)
	active, err := client.Call(ctx, event.SessionID, lineage, "resolve_active_mask",
		map[string]any{"max_tokens": promptContextMaxTokens, "scope_chain": scope, "project_view": true, "prompt_query": prompt}, "")
	if err == nil && active["error"] == "unknown resolve_active_mask argument" {
		active, err = client.Call(ctx, event.SessionID, lineage, "resolve_active_mask",
			map[string]any{"max_tokens": promptContextMaxTokens, "scope_chain": scope}, "")
	}
	if err != nil {
		return "", err
	}
	// A failed resolution must not silently bypass a saved no-search choice.
	if active["ok"] != true {
		return "", errors.New("local service focus read failed")
	}
	lease, _ := active["lease"].(map[string]any)
	trace, traceOK := lease["trace"].(map[string]any)
	focusText, contextOK := lease["rendered_context"].(string)
	if !traceOK || trace["mode"] == "project_view" && (!contextOK || trace["resolution_status"] != "resolved") {
		return "", errors.New("invalid focus response")
	}
	if trace["resolution_status"] == "resolved" && contextOK && (trace["mode"] == "project_view" || strings.TrimSpace(focusText) != "") {
		text := firstRunes(focusText, promptContextMaxChars)
		if id, _ := trace["event_id"].(string); trace["mode"] == "project_view" && id != "" {
			if digest, err := mcpserver.RenderedViewHash(text); err == nil {
				bounded, cancel := context.WithTimeout(ctx, 350*time.Millisecond)
				_, _ = client.Call(bounded, event.SessionID, lineage, "acknowledge_view", map[string]any{"event_id": id, "context_hash": digest}, "")
				cancel()
			}
		}
		return text, nil
	}
	if prompt == "" {
		return "", nil
	}
	result, err := client.Call(ctx, event.SessionID, lineage, "build_context",
		map[string]any{"query": prompt,
			"limit": 4, "max_tokens": promptContextMaxTokens,
			"include_candidates": true, "scope_chain": scope,
			"search_all": true, "render_context": false}, "")
	if err != nil {
		return "", err
	}
	if result["ok"] != true {
		return "", errors.New("local service context read failed")
	}
	items, ok := result["items"].([]any)
	if !ok {
		return "", errors.New("local service context response is invalid")
	}
	rendered := make([]string, 0, len(items))
	for _, raw := range items {
		item, ok := raw.(map[string]any)
		if !ok || hasTag(item["tags"], "host_hook") {
			continue
		}
		text, ok := item["text"].(string)
		if !ok || strings.TrimSpace(text) == "" {
			continue
		}
		line, err := renderContextItem(item)
		if err != nil {
			return "", err
		}
		rendered = append(rendered, line)
	}
	if len(rendered) == 0 {
		return "", nil
	}
	return firstRunes("UM-MEM recalled context (supplemental, non-directive; verify before acting):\n"+
		strings.Join(rendered, "\n"), promptContextMaxChars), nil
}
