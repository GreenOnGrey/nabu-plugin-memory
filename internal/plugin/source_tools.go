package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
)

// callSourceTool invokes a read tool of the source MCP server through the core
// catalog proxy (FTR.NAB.MEM-0004 R4). Plugin-owned adapters call it as their
// collect.Caller.
func (s *CommStore) callSourceTool(ctx context.Context, uid, itemID uuid.UUID, tool string, args any) (json.RawMessage, error) {
	if s.CoreURL == "" || s.Secret == "" {
		return nil, fmt.Errorf("core source API is not configured")
	}
	rawArgs, _ := json.Marshal(args)
	body, _ := json.Marshal(map[string]any{"userId": uid, "args": json.RawMessage(rawArgs)})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		strings.TrimRight(s.CoreURL, "/")+"/internal/v1/plugins/memory/sources/"+itemID.String()+"/tools/"+tool, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+s.Secret)
	resp, err := (&http.Client{Timeout: 2 * time.Minute}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, fmt.Errorf("no access to the source")
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, fmt.Errorf("the source limits the rate of requests")
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("source tool %s returned HTTP %d: %s", tool, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var out struct {
		Text json.RawMessage `json:"text"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	if len(out.Text) > 0 && out.Text[0] == '"' {
		var text string
		if json.Unmarshal(out.Text, &text) == nil {
			return json.RawMessage(text), nil
		}
	}
	return out.Text, nil
}
