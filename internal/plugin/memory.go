package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// MemoryStore is the long-term memory facts of users (FTR.NAB.CMN-0001 R6,
// FTR.NAB.MEM-0004, FTR.NAB.MEM-0005 R5).
type MemoryStore struct {
	Pool    *pgxpool.Pool
	CoreURL string
	Secret  string
}

// MemoryHighlight is a rune interval of the snippet that matched the query.
type MemoryHighlight struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

// Record is one memory record.
type Record struct {
	ID         uuid.UUID         `json:"id"`
	Text       string            `json:"text"`
	Source     string            `json:"source"`
	Pinned     bool              `json:"pinned"`
	Score      *float64          `json:"score,omitempty"`
	Snippet    string            `json:"snippet,omitempty"`
	Highlights []MemoryHighlight `json:"highlights,omitempty"`
	CreatedAt  time.Time         `json:"createdAt"`
	UpdatedAt  time.Time         `json:"updatedAt"`
}

type httpError struct {
	status int
	code   string
	msg    string
}

func (e *httpError) Error() string   { return e.msg }
func (e *httpError) StatusCode() int { return e.status }
func (e *httpError) ErrorCode() string {
	if e.code != "" {
		return e.code
	}
	return "invalid_request"
}

func bad(status int, msg string) error { return &httpError{status: status, msg: msg} }
func badCode(status int, code, msg string) error {
	return &httpError{status: status, code: code, msg: msg}
}

func cleanText(text string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", bad(http.StatusUnprocessableEntity, "the text is required")
	}
	if len([]rune(text)) > 2000 {
		return "", bad(http.StatusUnprocessableEntity, "the text is longer than 2000 characters")
	}
	return text, nil
}

// factQuery turns the user's words into a safe tsquery: all words are
// required, the last word is a prefix, earlier words are whole lexemes.
func factQuery(q string) (string, error) {
	q = strings.TrimSpace(q)
	if utf8.RuneCountInString(q) > 500 {
		return "", badCode(http.StatusUnprocessableEntity, "invalid_query", "the query is longer than 500 characters")
	}
	q = strings.ToLower(strings.ReplaceAll(q, "ё", "е"))
	var words []string
	for _, raw := range strings.Fields(q) {
		var b strings.Builder
		for _, r := range raw {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				b.WriteRune(r)
			}
		}
		if b.Len() > 0 {
			words = append(words, b.String())
		}
	}
	if len(words) == 0 {
		return "", badCode(http.StatusUnprocessableEntity, "invalid_query", "the query has no words")
	}
	parts := make([]string, len(words))
	for i, w := range words {
		parts[i] = w
		if i == len(words)-1 {
			parts[i] = w + ":*"
		}
	}
	return strings.Join(parts, " & "), nil
}

func parseHeadline(marked string) (string, []MemoryHighlight) {
	var b strings.Builder
	var out []MemoryHighlight
	runePos := 0
	start := -1
	rs := []rune(marked)
	for i := 0; i < len(rs); i++ {
		if i+1 < len(rs) && rs[i] == '[' && rs[i+1] == '[' {
			start = runePos
			i++
			continue
		}
		if i+1 < len(rs) && rs[i] == ']' && rs[i+1] == ']' {
			if start >= 0 && runePos > start {
				out = append(out, MemoryHighlight{Start: start, End: runePos})
			}
			start = -1
			i++
			continue
		}
		b.WriteRune(rs[i])
		runePos++
	}
	return b.String(), out
}

func queryInt(r *http.Request, name string, def, min, max int) (int, error) {
	raw := strings.TrimSpace(r.URL.Query().Get(name))
	if raw == "" {
		return def, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < min || n > max {
		return 0, badCode(http.StatusUnprocessableEntity, "invalid_query", name+" is out of range")
	}
	return n, nil
}

func (s *MemoryStore) list(ctx context.Context, uid uuid.UUID, q string, limit, offset int) ([]Record, int, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	q = strings.TrimSpace(q)
	out := []Record{}
	if q == "" {
		var total int
		if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM memories WHERE user_id=$1`, uid).Scan(&total); err != nil {
			return nil, 0, err
		}
		rows, err := s.Pool.Query(ctx, `SELECT id, text, source, pinned, created_at, updated_at FROM memories
			WHERE user_id=$1 ORDER BY updated_at DESC, id DESC LIMIT $2 OFFSET $3`, uid, limit, offset)
		if err != nil {
			return nil, 0, err
		}
		defer rows.Close()
		for rows.Next() {
			var r Record
			if err := rows.Scan(&r.ID, &r.Text, &r.Source, &r.Pinned, &r.CreatedAt, &r.UpdatedAt); err != nil {
				return nil, 0, err
			}
			out = append(out, r)
		}
		return out, total, rows.Err()
	}
	tsq, err := factQuery(q)
	if err != nil {
		return nil, 0, err
	}
	var total int
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM memories
		WHERE user_id=$1 AND search_fts @@ to_tsquery('memory_fts', $2)`, uid, tsq).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT m.id, m.text, m.source, m.pinned, m.created_at, m.updated_at,
		       ts_rank_cd(m.search_fts, q.query, 32) AS score,
		       ts_headline('memory_fts', m.text, q.query,
		         'MaxWords=24,MinWords=8,StartSel=[[,StopSel=]]') AS snippet
		FROM memories m
		JOIN LATERAL (SELECT to_tsquery('memory_fts', $2) AS query) q ON true
		WHERE m.user_id=$1 AND m.search_fts @@ q.query
		ORDER BY score DESC, m.pinned DESC, m.updated_at DESC, m.id
		LIMIT $3 OFFSET $4`, uid, tsq, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var r Record
		var marked string
		if err := rows.Scan(&r.ID, &r.Text, &r.Source, &r.Pinned, &r.CreatedAt, &r.UpdatedAt, &r.Score, &marked); err != nil {
			return nil, 0, err
		}
		r.Snippet, r.Highlights = parseHeadline(marked)
		out = append(out, r)
	}
	return out, total, rows.Err()
}

func (s *MemoryStore) add(ctx context.Context, uid uuid.UUID, text, source string, pinned bool) (*Record, error) {
	text, err := cleanText(text)
	if err != nil {
		return nil, err
	}
	var r Record
	err = s.Pool.QueryRow(ctx, `INSERT INTO memories (user_id, text, source, pinned) VALUES ($1,$2,$3,$4)
		RETURNING id, text, source, pinned, created_at, updated_at`, uid, text, source, pinned).
		Scan(&r.ID, &r.Text, &r.Source, &r.Pinned, &r.CreatedAt, &r.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (s *MemoryStore) update(ctx context.Context, uid, id uuid.UUID, text *string, pinned *bool) (*Record, error) {
	if text != nil {
		t, err := cleanText(*text)
		if err != nil {
			return nil, err
		}
		text = &t
	}
	var r Record
	err := s.Pool.QueryRow(ctx, `UPDATE memories SET text=COALESCE($3,text), pinned=COALESCE($4,pinned), updated_at=now()
		WHERE user_id=$1 AND id=$2 RETURNING id, text, source, pinned, created_at, updated_at`, uid, id, text, pinned).
		Scan(&r.ID, &r.Text, &r.Source, &r.Pinned, &r.CreatedAt, &r.UpdatedAt)
	if err != nil {
		return nil, bad(http.StatusNotFound, "record not found")
	}
	return &r, nil
}

func (s *MemoryStore) del(ctx context.Context, uid, id uuid.UUID) error {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM memories WHERE user_id=$1 AND id=$2`, uid, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return bad(http.StatusNotFound, "record not found")
	}
	return nil
}

func (s *MemoryStore) ListHTTP(w http.ResponseWriter, r *http.Request) error {
	uid := userID(claimsFrom(r.Context()))
	limit, err := queryInt(r, "limit", 50, 1, 200)
	if err != nil {
		return err
	}
	offset, err := queryInt(r, "offset", 0, 0, 10000)
	if err != nil {
		return err
	}
	q := r.URL.Query().Get("q")
	items, total, err := s.list(r.Context(), uid, q, limit, offset)
	if err != nil {
		return err
	}
	var next any
	if strings.TrimSpace(q) != "" && offset+len(items) < total {
		next = offset + len(items)
	} else if strings.TrimSpace(q) == "" && offset+len(items) < total {
		next = offset + len(items)
	}
	writeJSON(w, map[string]any{"items": items, "total": total, "limit": limit, "offset": offset, "nextOffset": next})
	return nil
}

func (s *MemoryStore) AddHTTP(w http.ResponseWriter, r *http.Request) error {
	uid := userID(claimsFrom(r.Context()))
	var in struct {
		Text   string `json:"text"`
		Pinned bool   `json:"pinned"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		return bad(http.StatusBadRequest, "invalid JSON body")
	}
	rec, err := s.add(r.Context(), uid, in.Text, "user", in.Pinned)
	if err != nil {
		return err
	}
	writeJSON(w, rec)
	return nil
}

func (s *MemoryStore) UpdateHTTP(w http.ResponseWriter, r *http.Request) error {
	uid := userID(claimsFrom(r.Context()))
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return bad(http.StatusBadRequest, "invalid id")
	}
	var in struct {
		Text   *string `json:"text"`
		Pinned *bool   `json:"pinned"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		return bad(http.StatusBadRequest, "invalid JSON body")
	}
	rec, err := s.update(r.Context(), uid, id, in.Text, in.Pinned)
	if err != nil {
		return err
	}
	writeJSON(w, rec)
	return nil
}

func (s *MemoryStore) DeleteHTTP(w http.ResponseWriter, r *http.Request) error {
	uid := userID(claimsFrom(r.Context()))
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return bad(http.StatusBadRequest, "invalid id")
	}
	if err := s.del(r.Context(), uid, id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *MemoryStore) ClearHTTP(w http.ResponseWriter, r *http.Request) error {
	uid := userID(claimsFrom(r.Context()))
	var in struct {
		Confirm string `json:"confirm"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	if in.Confirm != "all" {
		return bad(http.StatusBadRequest, `send {"confirm":"all"} to clear the memory`)
	}
	if _, err := s.Pool.Exec(r.Context(), `DELETE FROM memories WHERE user_id=$1`, uid); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// MCPCall executes one of the memory tools.
func (s *MemoryStore) MCPCall(ctx context.Context, uid uuid.UUID, name string, args json.RawMessage) (string, bool) {
	switch name {
	case "memory_save":
		var in struct {
			Text   string `json:"text"`
			Pinned bool   `json:"pinned"`
		}
		if json.Unmarshal(args, &in) != nil {
			return "invalid arguments", true
		}
		rec, err := s.add(ctx, uid, in.Text, "agent", in.Pinned)
		if err != nil {
			return err.Error(), true
		}
		return fmt.Sprintf("Saved to memory (id %s): %s", rec.ID, rec.Text), false
	case "memory_search":
		var in struct {
			Query  string `json:"query"`
			Limit  int    `json:"limit"`
			Offset int    `json:"offset"`
		}
		if err := json.Unmarshal(args, &in); err != nil || strings.TrimSpace(in.Query) == "" {
			return "invalid arguments: query is required", true
		}
		if in.Limit <= 0 {
			in.Limit = 10
		}
		if in.Limit > 50 {
			return "invalid arguments: limit is up to 50", true
		}
		if in.Offset < 0 || in.Offset > 10000 {
			return "invalid arguments: offset is out of range", true
		}
		items, total, err := s.list(ctx, uid, in.Query, in.Limit, in.Offset)
		if err != nil {
			return err.Error(), true
		}
		var next any
		if in.Offset+len(items) < total {
			next = in.Offset + len(items)
		}
		payload, _ := json.Marshal(map[string]any{
			"total": total, "limit": in.Limit, "offset": in.Offset, "nextOffset": next, "items": items,
		})
		return string(payload), false
	case "memory_delete":
		var in struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(args, &in)
		id, err := uuid.Parse(in.ID)
		if err != nil {
			return "invalid id", true
		}
		if err := s.del(ctx, uid, id); err != nil {
			return err.Error(), true
		}
		return "Deleted.", false
	}
	return "unknown tool " + name, true
}
