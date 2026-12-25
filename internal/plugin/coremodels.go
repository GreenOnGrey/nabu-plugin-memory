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
)

type embeddingsAnswer struct {
	Embeddings [][]float32 `json:"embeddings"`
	Model      string      `json:"model"`
}

func (s *Server) coreEmbeddings(ctx context.Context, connectionID, model string, thinkingOff bool, userID string, input []string) (*embeddingsAnswer, error) {
	return coreEmbeddings(ctx, s.cfg.CoreURL, s.cfg.Secret, connectionID, model, thinkingOff, userID, input)
}

// coreEmbeddings calls the core model gateway (FTR.NAB.MEM-0004 tech §3.5):
// the provider key stays in the core, the plugin gets only vectors and model name.
func coreEmbeddings(ctx context.Context, coreURL, secret, connectionID, model string, thinkingOff bool, userID string, input []string) (*embeddingsAnswer, error) {
	if coreURL == "" {
		return nil, bad(http.StatusServiceUnavailable, "NABU_CORE_URL is not configured")
	}
	if secret == "" {
		return nil, bad(http.StatusServiceUnavailable, "PLUGIN_SECRET is not configured")
	}
	payload := map[string]any{
		"connectionId": connectionID,
		"model":        model,
		"thinkingOff":  thinkingOff,
		"input":        input,
	}
	if userID != "" {
		payload["userId"] = userID
	}
	body, _ := json.Marshal(payload)
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		strings.TrimRight(coreURL, "/")+"/internal/v1/plugins/memory/models/embeddings", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+secret)
	resp, err := (&http.Client{Timeout: 5 * time.Minute}).Do(req)
	if err != nil {
		return nil, bad(http.StatusBadGateway, "core model gateway: "+err.Error())
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if resp.StatusCode >= 400 {
		return nil, bad(http.StatusBadGateway, fmt.Sprintf("core model gateway returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw))))
	}
	var out embeddingsAnswer
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, bad(http.StatusBadGateway, "core model gateway answer is not JSON")
	}
	if len(out.Embeddings) != len(input) {
		return nil, bad(http.StatusBadGateway, fmt.Sprintf("core model gateway returned %d vectors for %d inputs", len(out.Embeddings), len(input)))
	}
	if out.Model == "" {
		out.Model = model
	}
	return &out, nil
}

func vectorLiteral(v []float32) string {
	var b strings.Builder
	b.Grow(len(v) * 8)
	b.WriteByte('[')
	for i, x := range v {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(fmt.Sprintf("%g", x))
	}
	b.WriteByte(']')
	return b.String()
}

type chatAnswer struct {
	Text    string  `json:"text"`
	CostUSD float64 `json:"costUsd"`
}

// coreChat calls the core model gateway (FTR.NAB.MEM-0004 tech §3.5): the
// provider key stays in the core; the plugin receives the answer and cost.
func coreChat(ctx context.Context, coreURL, secret, connectionID, model string, thinkingOff bool, userID, system, user string, jsonMode bool) (*chatAnswer, error) {
	if coreURL == "" {
		return nil, bad(http.StatusServiceUnavailable, "NABU_CORE_URL is not configured")
	}
	if secret == "" {
		return nil, bad(http.StatusServiceUnavailable, "PLUGIN_SECRET is not configured")
	}
	payload := map[string]any{
		"connectionId": connectionID,
		"model":        model,
		"thinkingOff":  thinkingOff,
		"system":       system,
		"user":         user,
		"json":         jsonMode,
	}
	if userID != "" {
		payload["userId"] = userID
	}
	body, _ := json.Marshal(payload)
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		strings.TrimRight(coreURL, "/")+"/internal/v1/plugins/memory/models/chat", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+secret)
	resp, err := (&http.Client{Timeout: 5 * time.Minute}).Do(req)
	if err != nil {
		return nil, bad(http.StatusBadGateway, "core model gateway: "+err.Error())
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode >= 400 {
		return nil, bad(http.StatusBadGateway, fmt.Sprintf("core model gateway returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw))))
	}
	var out chatAnswer
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, bad(http.StatusBadGateway, "core model gateway answer is not JSON")
	}
	return &out, nil
}
