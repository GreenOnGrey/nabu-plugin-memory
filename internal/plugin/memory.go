package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// MemoryStore is the long-term memory facts of users (FTR.NAB.CMN-0001 R6,
// FTR.NAB.MEM-0004). It is the first domain slice moved from nabu-core.
type MemoryStore struct {
	Pool    *pgxpool.Pool
	CoreURL string
	Secret  string
}

// Record is one memory record.
type Record struct {
	ID        uuid.UUID `json:"id"`
	Text      string    `json:"text"`
	Source    string    `json:"source"`
	Pinned    bool      `json:"pinned"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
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

func (s *MemoryStore) list(ctx context.Context, uid uuid.UUID, q string, limit int) ([]Record, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	rows, err := s.Pool.Query(ctx, `SELECT id, text, source, pinned, created_at, updated_at FROM memories
		WHERE user_id=$1 AND ($2='' OR search_vector @@ plainto_tsquery('simple', $2) OR `+foldE("text")+` LIKE '%' || `+foldE("$2")+` || '%')
		ORDER BY updated_at DESC, id DESC LIMIT $3`, uid, strings.TrimSpace(q), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Record{}
	for rows.Next() {
		var r Record
		if err := rows.Scan(&r.ID, &r.Text, &r.Source, &r.Pinned, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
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
	items, err := s.list(r.Context(), uid, r.URL.Query().Get("q"), 100)
	if err != nil {
		return err
	}
	writeJSON(w, map[string]any{"items": items})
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

// MCPCall executes one of the moved memory tools.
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
			Query string `json:"query"`
		}
		_ = json.Unmarshal(args, &in)
		items, err := s.list(ctx, uid, in.Query, 20)
		if err != nil {
			return err.Error(), true
		}
		if len(items) == 0 {
			return "No records found.", false
		}
		var b strings.Builder
		for _, rec := range items {
			fmt.Fprintf(&b, "- [%s] %s\n", rec.ID, rec.Text)
		}
		return b.String(), false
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
