package plugin

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// CommStore is the first slice of the communications memory moved from
// nabu-core (FTR.NAB.CMN-0003, FTR.NAB.MEM-0004): notes and commitments.
// Every query runs in a transaction with nabu.user_id set, so the RLS
// policies of the plugin database hide other users.
type CommStore struct {
	Pool    *pgxpool.Pool
	CoreURL string
	Secret  string
}

func (s *CommStore) asUser(ctx context.Context, uid uuid.UUID, fn func(pgx.Tx) error) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT set_config('nabu.user_id', $1, true)`, uid.String()); err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// NoteView is a note as the Memory table shows it.
type NoteView struct {
	ID            uuid.UUID `json:"id"`
	Title         string    `json:"title"`
	Summary       string    `json:"summary,omitempty"`
	Source        string    `json:"source"`
	ItemID        uuid.UUID `json:"itemId"`
	ThreadKey     string    `json:"threadKey,omitempty"`
	DayKey        string    `json:"dayKey,omitempty"`
	FirstAt       time.Time `json:"firstAt"`
	LastAt        time.Time `json:"lastAt"`
	TimePrecision string    `json:"timePrecision"`
	MessageCount  int       `json:"messageCount"`
	UserEdited    bool      `json:"userEdited"`
	Messages      []NoteMsg `json:"messages"`
	People        []TagRef  `json:"people"`
	Topics        []TagRef  `json:"topics"`
	Commitments   []Commit  `json:"commitments"`
}

type NoteMsg struct {
	ID     string     `json:"id"`
	Author *string    `json:"author,omitempty"`
	SentAt *time.Time `json:"sentAt,omitempty"`
	Title  *string    `json:"title,omitempty"`
	URL    *string    `json:"url,omitempty"`
}

type TagRef struct {
	ID    uuid.UUID `json:"id"`
	Label string    `json:"label"`
}

type Commit struct {
	ID        uuid.UUID  `json:"id"`
	NoteID    *uuid.UUID `json:"noteId,omitempty"`
	Text      string     `json:"text"`
	Direction string     `json:"direction"`
	Due       *string    `json:"due,omitempty"`
	State     string     `json:"state"`
	ClosedBy  *string    `json:"closedBy,omitempty"`
	ClosedAt  *time.Time `json:"closedAt,omitempty"`
	Origin    string     `json:"origin,omitempty"`
	CreatedAt time.Time  `json:"createdAt"`
}

func (s *CommStore) ListNotesHTTP(w http.ResponseWriter, r *http.Request) error {
	uid := userID(claimsFrom(r.Context()))
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	source := strings.TrimSpace(r.URL.Query().Get("source"))
	vec, embModel, semantic := s.queryVector(r.Context(), q)
	items := []NoteView{}
	err := s.asUser(r.Context(), uid, func(tx pgx.Tx) error {
		query := `SELECT id, title, source, item_id, thread_key, day_key, first_at, last_at,
			time_precision, message_count, user_edited
			FROM comm_notes WHERE user_id=$1 AND ($2='' OR source=$2)
			AND ($3='' OR search_vector @@ plainto_tsquery('simple', $3) OR lower(title) LIKE '%' || lower($3) || '%' OR lower(summary) LIKE '%' || lower($3) || '%')
			ORDER BY last_at DESC, id DESC LIMIT 100`
		args := []any{uid, source, q}
		if semantic {
			query = `SELECT n.id, n.title, n.source, n.item_id, n.thread_key, n.day_key, n.first_at, n.last_at,
				n.time_precision, n.message_count, n.user_edited
				FROM comm_notes n
				LEFT JOIN comm_note_vectors v ON v.user_id=n.user_id AND v.note_id=n.id AND v.model=$4
				WHERE n.user_id=$1 AND ($2='' OR n.source=$2)
				AND ($3='' OR n.search_vector @@ plainto_tsquery('simple', $3) OR lower(n.title) LIKE '%' || lower($3) || '%'
					OR lower(n.summary) LIKE '%' || lower($3) || '%' OR v.embedding IS NOT NULL)
				ORDER BY CASE WHEN $3='' THEN 0 ELSE COALESCE(v.embedding <=> $5::halfvec, 2) END, n.last_at DESC, n.id DESC LIMIT 100`
			args = append(args, embModel, vectorLiteral(vec))
		}
		rows, err := tx.Query(r.Context(), query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var n NoteView
			if err := rows.Scan(&n.ID, &n.Title, &n.Source, &n.ItemID, &n.ThreadKey, &n.DayKey, &n.FirstAt, &n.LastAt,
				&n.TimePrecision, &n.MessageCount, &n.UserEdited); err != nil {
				return err
			}
			items = append(items, n)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		for i := range items {
			if err := s.tagsOf(r.Context(), tx, uid, items[i].ID, &items[i]); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	writeJSON(w, map[string]any{"items": items})
	return nil
}

func (s *CommStore) tagsOf(ctx context.Context, tx pgx.Tx, uid, noteID uuid.UUID, n *NoteView) error {
	if n.People == nil {
		n.People = []TagRef{}
	}
	if n.Topics == nil {
		n.Topics = []TagRef{}
	}
	rows, err := tx.Query(ctx, `SELECT t.kind, t.tag_id,
		COALESCE(p.name, p.email, tp.name, '')
		FROM comm_note_tags t
		LEFT JOIN comm_people p ON t.kind='person' AND p.id=t.tag_id
		LEFT JOIN comm_topics tp ON t.kind='topic' AND tp.id=t.tag_id
		WHERE t.user_id=$1 AND t.note_id=$2`, uid, noteID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var kind string
		var id uuid.UUID
		var label string
		if err := rows.Scan(&kind, &id, &label); err != nil {
			return err
		}
		if kind == "person" {
			n.People = append(n.People, TagRef{ID: id, Label: label})
		} else {
			n.Topics = append(n.Topics, TagRef{ID: id, Label: label})
		}
	}
	return rows.Err()
}

func (s *CommStore) GetNoteHTTP(w http.ResponseWriter, r *http.Request) error {
	uid := userID(claimsFrom(r.Context()))
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return bad(http.StatusBadRequest, "invalid id")
	}
	var n NoteView
	err = s.asUser(r.Context(), uid, func(tx pgx.Tx) error {
		err := tx.QueryRow(r.Context(), `SELECT id, title, summary, source, item_id, thread_key, day_key, first_at, last_at,
			time_precision, message_count, user_edited FROM comm_notes WHERE user_id=$1 AND id=$2`, uid, id).
			Scan(&n.ID, &n.Title, &n.Summary, &n.Source, &n.ItemID, &n.ThreadKey, &n.DayKey, &n.FirstAt, &n.LastAt,
				&n.TimePrecision, &n.MessageCount, &n.UserEdited)
		if err == pgx.ErrNoRows {
			return bad(http.StatusNotFound, "note not found")
		}
		if err != nil {
			return err
		}
		if err := s.tagsOf(r.Context(), tx, uid, id, &n); err != nil {
			return err
		}
		n.Messages = []NoteMsg{}
		rows, err := tx.Query(r.Context(), `SELECT message_id, author, sent_at, title, url FROM comm_note_messages
			WHERE user_id=$1 AND note_id=$2 ORDER BY sent_at NULLS LAST, message_id LIMIT 500`, uid, id)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var m NoteMsg
			if err := rows.Scan(&m.ID, &m.Author, &m.SentAt, &m.Title, &m.URL); err != nil {
				return err
			}
			n.Messages = append(n.Messages, m)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		cs, err := s.commitments(r.Context(), tx, uid, "AND note_id=$2", id)
		if err != nil {
			return err
		}
		if cs == nil {
			cs = []Commit{}
		}
		n.Commitments = cs
		return nil
	})
	if err != nil {
		return err
	}
	writeJSON(w, n)
	return nil
}

func (s *CommStore) PatchNoteHTTP(w http.ResponseWriter, r *http.Request) error {
	uid := userID(claimsFrom(r.Context()))
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return bad(http.StatusBadRequest, "invalid id")
	}
	var in struct {
		Title   *string `json:"title"`
		Summary *string `json:"summary"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		return bad(http.StatusBadRequest, "invalid JSON body")
	}
	if in.Summary != nil && len([]rune(*in.Summary)) > 4000 {
		return bad(http.StatusUnprocessableEntity, "summary is longer than 4000 characters")
	}
	var n NoteView
	err = s.asUser(r.Context(), uid, func(tx pgx.Tx) error {
		err := tx.QueryRow(r.Context(), `UPDATE comm_notes SET title=COALESCE($3,title), summary=COALESCE($4,summary),
			user_edited=CASE WHEN $4::text IS NOT NULL THEN true ELSE user_edited END, updated_at=now()
			WHERE user_id=$1 AND id=$2 RETURNING id, title, summary, source, item_id, thread_key, day_key, first_at, last_at,
			time_precision, message_count, user_edited`, uid, id, in.Title, in.Summary).
			Scan(&n.ID, &n.Title, &n.Summary, &n.Source, &n.ItemID, &n.ThreadKey, &n.DayKey, &n.FirstAt, &n.LastAt,
				&n.TimePrecision, &n.MessageCount, &n.UserEdited)
		if err == pgx.ErrNoRows {
			return bad(http.StatusNotFound, "note not found")
		}
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(w, n)
	return nil
}

func (s *CommStore) DeleteNoteHTTP(w http.ResponseWriter, r *http.Request) error {
	uid := userID(claimsFrom(r.Context()))
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return bad(http.StatusBadRequest, "invalid id")
	}
	err = s.asUser(r.Context(), uid, func(tx pgx.Tx) error {
		var item uuid.UUID
		var source, thread, day string
		err := tx.QueryRow(r.Context(), `DELETE FROM comm_notes WHERE user_id=$1 AND id=$2
			RETURNING item_id, source, thread_key, day_key`, uid, id).Scan(&item, &source, &thread, &day)
		if err == pgx.ErrNoRows {
			return bad(http.StatusNotFound, "note not found")
		}
		if err != nil {
			return err
		}
		_, err = tx.Exec(r.Context(), `INSERT INTO comm_tombstones (user_id, item_id, source, thread_key, day_key)
			VALUES ($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, uid, item, source, thread, day)
		return err
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *CommStore) commitments(ctx context.Context, tx pgx.Tx, uid uuid.UUID, extra string, args ...any) ([]Commit, error) {
	q := `SELECT id, note_id, text, direction, due::text, state, closed_by, closed_at, origin, created_at
		FROM commitments WHERE user_id=$1 ` + extra + ` ORDER BY created_at DESC LIMIT 200`
	all := append([]any{uid}, args...)
	rows, err := tx.Query(ctx, q, all...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Commit{}
	for rows.Next() {
		var c Commit
		if err := rows.Scan(&c.ID, &c.NoteID, &c.Text, &c.Direction, &c.Due, &c.State, &c.ClosedBy, &c.ClosedAt, &c.Origin, &c.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *CommStore) ListCommitmentsHTTP(w http.ResponseWriter, r *http.Request) error {
	uid := userID(claimsFrom(r.Context()))
	state := r.URL.Query().Get("state")
	if state == "" {
		state = "open"
	}
	direction := r.URL.Query().Get("direction")
	var out []Commit
	err := s.asUser(r.Context(), uid, func(tx pgx.Tx) error {
		var err error
		out, err = s.commitments(r.Context(), tx, uid, `AND ($2='all' OR state=$2) AND ($3='' OR direction=$3)`, state, direction)
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(w, map[string]any{"items": out})
	return nil
}

func (s *CommStore) PatchCommitmentHTTP(w http.ResponseWriter, r *http.Request) error {
	uid := userID(claimsFrom(r.Context()))
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return bad(http.StatusBadRequest, "invalid id")
	}
	var in struct {
		State *string `json:"state"`
		Due   *string `json:"due"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		return bad(http.StatusBadRequest, "invalid JSON body")
	}
	if in.State != nil && *in.State != "open" && *in.State != "done" && *in.State != "cancelled" {
		return bad(http.StatusUnprocessableEntity, "state is open, done or cancelled")
	}
	var c Commit
	err = s.asUser(r.Context(), uid, func(tx pgx.Tx) error {
		err := tx.QueryRow(r.Context(), `UPDATE commitments SET state=COALESCE($3,state),
			due=COALESCE($4::date,due),
			closed_by=CASE WHEN $3='done' THEN COALESCE(closed_by,'user') WHEN $3='cancelled' THEN NULL WHEN $3='open' THEN NULL ELSE closed_by END,
			closed_at=CASE WHEN $3 IN ('done','cancelled') THEN COALESCE(closed_at,now()) ELSE NULL END, updated_at=now()
			WHERE user_id=$1 AND id=$2 RETURNING id, note_id, text, direction, due::text, state, closed_by, closed_at, origin, created_at`,
			uid, id, in.State, in.Due).Scan(&c.ID, &c.NoteID, &c.Text, &c.Direction, &c.Due, &c.State, &c.ClosedBy, &c.ClosedAt, &c.Origin, &c.CreatedAt)
		if err == pgx.ErrNoRows {
			return bad(http.StatusNotFound, "commitment not found")
		}
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(w, c)
	return nil
}
