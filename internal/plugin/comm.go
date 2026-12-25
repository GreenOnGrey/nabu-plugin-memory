package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// CommStore is the communications memory moved from nabu-core
// (FTR.NAB.CMN-0003, FTR.NAB.MEM-0004): notes, tags and commitments. Every
// query runs in a transaction with nabu.user_id set, so the RLS policies of the
// plugin database hide other users.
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

// TagRef is a person or a topic of a note.
type TagRef struct {
	ID    uuid.UUID `json:"id"`
	Kind  string    `json:"kind"`
	Label string    `json:"label"`
	Email string    `json:"email,omitempty"`
	Days  int       `json:"days,omitempty"`
	Notes int       `json:"notes,omitempty"`
}

// Appended is what the collector added to a note the user had edited.
type Appended struct {
	At   time.Time `json:"at"`
	Text string    `json:"text"`
}

// NoteMsg is a source message of a note: never its text.
type NoteMsg struct {
	ID     string     `json:"id"`
	Author string     `json:"author"`
	SentAt *time.Time `json:"sentAt"`
	Title  string     `json:"title"`
	URL    string     `json:"url"`
	Key    bool       `json:"key"`
}

// NoteView is a note as the Memory table and the note window show it.
type NoteView struct {
	ID              uuid.UUID  `json:"id"`
	Title           string     `json:"title"`
	Excerpt         string     `json:"excerpt"`
	Source          string     `json:"source"`
	ItemID          uuid.UUID  `json:"itemId"`
	FirstAt         time.Time  `json:"firstAt"`
	LastAt          time.Time  `json:"lastAt"`
	TimePrecision   string     `json:"timePrecision"`
	MessageCount    int        `json:"messageCount"`
	People          []TagRef   `json:"people"`
	Topics          []TagRef   `json:"topics"`
	OpenCommitments int        `json:"openCommitments"`
	UserEdited      bool       `json:"userEdited"`
	Level           string     `json:"level"`
	PeriodFrom      string     `json:"periodFrom"`
	PeriodTo        string     `json:"periodTo"`
	Days            int        `json:"days"`
	SourceURL       string     `json:"sourceUrl"`
	CompactedFrom   *int       `json:"compactedFrom"`
	CompactedAt     *time.Time `json:"compactedAt"`
	Summary         *string    `json:"summary,omitempty"`
	Appended        []Appended `json:"appended,omitempty"`
	Messages        []NoteMsg  `json:"messages"`
	Commitments     []Commit   `json:"commitments"`
}

// Commit is an obligation found in a note.
type Commit struct {
	ID             uuid.UUID  `json:"id"`
	Text           string     `json:"text"`
	Direction      string     `json:"direction"`
	Person         *TagRef    `json:"person"`
	Topics         []TagRef   `json:"topics"`
	Due            *string    `json:"due"`
	Overdue        bool       `json:"overdue"`
	State          string     `json:"state"`
	ClosedBy       *string    `json:"closedBy"`
	ClosedAt       *time.Time `json:"closedAt"`
	Origin         string     `json:"origin"`
	NoteID         *uuid.UUID `json:"noteId"`
	NoteTitle      string     `json:"noteTitle"`
	ConversationID *uuid.UUID `json:"conversationId"`
	BasisURL       string     `json:"basisUrl"`
	CloseBasisURL  string     `json:"closeBasisUrl,omitempty"`
	CreatedAt      time.Time  `json:"createdAt"`
}

type noteFilter struct {
	q      string
	source string
	person *uuid.UUID
	topic  *uuid.UUID
	from   *time.Time
	to     *time.Time
}

func queryUUIDParam(r *http.Request, name string) (*uuid.UUID, error) {
	v := strings.TrimSpace(r.URL.Query().Get(name))
	if v == "" {
		return nil, nil
	}
	id, err := uuid.Parse(v)
	if err != nil {
		return nil, badCode(http.StatusBadRequest, "invalid_"+name, name+" is not an id")
	}
	return &id, nil
}

func queryTimeParam(r *http.Request, name string) (*time.Time, error) {
	v := strings.TrimSpace(r.URL.Query().Get(name))
	if v == "" {
		return nil, nil
	}
	for _, layout := range []string{time.RFC3339, time.RFC3339Nano, dateOnly} {
		if t, err := time.Parse(layout, v); err == nil {
			return &t, nil
		}
	}
	return nil, badCode(http.StatusBadRequest, "invalid_"+name, name+" is a date or an RFC 3339 time")
}

const dateOnly = "2006-01-02"

func parseNoteFilter(r *http.Request) (noteFilter, error) {
	f := noteFilter{q: strings.TrimSpace(r.URL.Query().Get("q")), source: strings.TrimSpace(r.URL.Query().Get("source"))}
	var err error
	if f.person, err = queryUUIDParam(r, "person"); err != nil {
		return f, err
	}
	if f.topic, err = queryUUIDParam(r, "topic"); err != nil {
		return f, err
	}
	if f.from, err = queryTimeParam(r, "from"); err != nil {
		return f, err
	}
	if f.to, err = queryTimeParam(r, "to"); err != nil {
		return f, err
	}
	return f, nil
}

func (f noteFilter) where(args *[]any) string {
	var b strings.Builder
	add := func(cond string, v any) {
		*args = append(*args, v)
		b.WriteString(" AND " + strings.ReplaceAll(cond, "?", fmt.Sprintf("$%d", len(*args))))
	}
	if f.person != nil {
		add(`EXISTS (SELECT 1 FROM comm_note_tags t WHERE t.user_id = n.user_id AND t.note_id = n.id AND t.kind = 'person' AND t.tag_id = ?)`, *f.person)
	}
	if f.topic != nil {
		add(`EXISTS (SELECT 1 FROM comm_note_tags t WHERE t.user_id = n.user_id AND t.note_id = n.id AND t.kind = 'topic' AND t.tag_id = ?)`, *f.topic)
	}
	if f.source != "" {
		add(`n.source = ?`, f.source)
	}
	if f.from != nil {
		add(`n.period_to >= (?::timestamptz AT TIME ZONE 'UTC')::date`, *f.from)
	}
	if f.to != nil {
		add(`n.period_from <= ((?::timestamptz AT TIME ZONE 'UTC')::date)`, *f.to)
	}
	return b.String()
}

const noteCols = `n.id, n.title, left(n.summary, 240), n.source, n.item_id, n.first_at, n.last_at, n.time_precision, n.message_count, n.user_edited,
	(SELECT count(*) FROM commitments c WHERE c.user_id = n.user_id AND c.note_id = n.id AND c.state = 'open'),
	n.level, COALESCE(to_char(n.period_from, 'YYYY-MM-DD'), ''), COALESCE(to_char(n.period_to, 'YYYY-MM-DD'), ''), n.days,
	n.compacted_from, n.compacted_at, n.thread_key,
	COALESCE((SELECT m.url FROM comm_note_messages m WHERE m.user_id = n.user_id AND m.note_id = n.id AND m.url IS NOT NULL
		ORDER BY m.sent_at DESC NULLS LAST LIMIT 1), '')`

func scanNote(row pgx.Row) (*NoteView, error) {
	var n NoteView
	var threadKey string
	if err := row.Scan(&n.ID, &n.Title, &n.Excerpt, &n.Source, &n.ItemID, &n.FirstAt, &n.LastAt, &n.TimePrecision, &n.MessageCount, &n.UserEdited,
		&n.OpenCommitments, &n.Level, &n.PeriodFrom, &n.PeriodTo, &n.Days, &n.CompactedFrom, &n.CompactedAt, &threadKey, &n.SourceURL); err != nil {
		return nil, err
	}
	_ = threadKey
	if n.Level == "" {
		n.Level = "day"
	}
	n.People, n.Topics = []TagRef{}, []TagRef{}
	n.Messages, n.Commitments = []NoteMsg{}, []Commit{}
	return &n, nil
}

func (s *CommStore) tagsOf(ctx context.Context, tx pgx.Tx, uid, noteID uuid.UUID, n *NoteView) error {
	if n.People == nil {
		n.People = []TagRef{}
	}
	if n.Topics == nil {
		n.Topics = []TagRef{}
	}
	rows, err := tx.Query(ctx, `SELECT t.kind, t.tag_id, COALESCE(NULLIF(p.name,''), p.email, tp.name, ''), COALESCE(p.email, '')
		FROM comm_note_tags t
		LEFT JOIN comm_people p ON t.kind='person' AND p.id=t.tag_id
		LEFT JOIN comm_topics tp ON t.kind='topic' AND tp.id=t.tag_id
		WHERE t.user_id=$1 AND t.note_id=$2 ORDER BY 3`, uid, noteID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var kind, label, email string
		var id uuid.UUID
		if err := rows.Scan(&kind, &id, &label, &email); err != nil {
			return err
		}
		t := TagRef{ID: id, Kind: kind, Label: label, Email: email}
		if kind == "person" {
			n.People = append(n.People, t)
		} else {
			n.Topics = append(n.Topics, t)
		}
	}
	return rows.Err()
}

func (s *CommStore) ListNotesHTTP(w http.ResponseWriter, r *http.Request) error {
	uid := userID(claimsFrom(r.Context()))
	f, err := parseNoteFilter(r)
	if err != nil {
		return err
	}
	limit := 50
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 200 {
			return badCode(http.StatusBadRequest, "invalid_limit", "limit is between 1 and 200")
		}
		limit = n
	}
	var vec []float32
	var embModel string
	semantic := false
	if f.q != "" {
		vec, embModel, semantic = s.queryVector(r.Context(), uid, f.q)
	}
	items := []NoteView{}
	err = s.asUser(r.Context(), uid, func(tx pgx.Tx) error {
		args := []any{uid}
		cond := f.where(&args)
		order := ` ORDER BY n.last_at DESC, n.id DESC`
		if f.q != "" {
			if semantic && len(vec) > 0 {
				args = append(args, embModel, vectorLiteral(vec), f.q)
				mi, vi, qi := len(args)-2, len(args)-1, len(args)
				cond += fmt.Sprintf(` AND (n.search_vector @@ plainto_tsquery('simple', $%d) OR `+foldE("n.title")+` LIKE '%%' || `+foldE(fmt.Sprintf("$%d", qi))+` || '%%'
					OR `+foldE("n.summary")+` LIKE '%%' || `+foldE(fmt.Sprintf("$%d", qi))+` || '%%' OR EXISTS (SELECT 1 FROM comm_note_vectors v WHERE v.user_id=n.user_id
					AND v.note_id=n.id AND v.model=$%d AND v.embedding IS NOT NULL))`, qi, mi)
				order = fmt.Sprintf(` ORDER BY COALESCE((SELECT v.embedding <=> $%d::halfvec FROM comm_note_vectors v WHERE v.user_id=n.user_id AND v.note_id=n.id AND v.model=$%d), 2), n.last_at DESC, n.id DESC`, vi, mi)
			} else {
				args = append(args, f.q)
				qi := len(args)
				cond += fmt.Sprintf(` AND (n.search_vector @@ plainto_tsquery('simple', $%d) OR `+foldE("n.title")+` LIKE '%%' || `+foldE(fmt.Sprintf("$%d", qi))+` || '%%'
					OR `+foldE("n.summary")+` LIKE '%%' || `+foldE(fmt.Sprintf("$%d", qi))+` || '%%')`, qi)
			}
		}
		args = append(args, limit)
		li := len(args)
		rows, err := tx.Query(r.Context(), `SELECT `+noteCols+` FROM comm_notes n WHERE n.user_id=$1`+cond+order+fmt.Sprintf(` LIMIT $%d`, li), args...)
		if err != nil {
			return err
		}
		for rows.Next() {
			n, err := scanNote(rows)
			if err != nil {
				rows.Close()
				return err
			}
			items = append(items, *n)
		}
		rows.Close()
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
	writeJSON(w, map[string]any{"items": items, "nextCursor": nil})
	return nil
}

func getNote(ctx context.Context, tx pgx.Tx, s *CommStore, uid, id uuid.UUID) (*NoteView, error) {
	n, err := scanNote(tx.QueryRow(ctx, `SELECT `+noteCols+` FROM comm_notes n WHERE n.user_id=$1 AND n.id=$2`, uid, id))
	if err == pgx.ErrNoRows {
		return nil, badCode(http.StatusNotFound, "not_found", "note not found")
	}
	if err != nil {
		return nil, err
	}
	var summary string
	var appendedRaw []byte
	if err := tx.QueryRow(ctx, `SELECT summary, COALESCE(appended, '[]'::jsonb) FROM comm_notes WHERE user_id=$1 AND id=$2`, uid, id).Scan(&summary, &appendedRaw); err != nil {
		return nil, err
	}
	n.Summary = &summary
	if len(appendedRaw) > 0 {
		_ = json.Unmarshal(appendedRaw, &n.Appended)
	}
	if err := s.tagsOf(ctx, tx, uid, id, n); err != nil {
		return nil, err
	}
	n.Messages = []NoteMsg{}
	rows, err := tx.Query(ctx, `SELECT message_id, COALESCE(author,''), sent_at, COALESCE(title,''), COALESCE(url,''), key
		FROM comm_note_messages WHERE user_id=$1 AND note_id=$2 ORDER BY key DESC, sent_at NULLS LAST, message_id`, uid, id)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var m NoteMsg
		if err := rows.Scan(&m.ID, &m.Author, &m.SentAt, &m.Title, &m.URL, &m.Key); err != nil {
			rows.Close()
			return nil, err
		}
		n.Messages = append(n.Messages, m)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	cs, err := listCommitments(ctx, tx, uid, commitmentFilter{state: "all", note: &id}, 200, time.Now())
	if err != nil {
		return nil, err
	}
	n.Commitments = cs
	return n, nil
}

func (s *CommStore) GetNoteHTTP(w http.ResponseWriter, r *http.Request) error {
	uid := userID(claimsFrom(r.Context()))
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return bad(http.StatusBadRequest, "invalid id")
	}
	var n *NoteView
	err = s.asUser(r.Context(), uid, func(tx pgx.Tx) error {
		var err error
		n, err = getNote(r.Context(), tx, s, uid, id)
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(w, n)
	return nil
}

type tagRefIn struct {
	Kind string     `json:"kind"`
	ID   *uuid.UUID `json:"id"`
	Name string     `json:"name"`
}

func resolveTagRef(ctx context.Context, tx pgx.Tx, uid uuid.UUID, r tagRefIn) (uuid.UUID, error) {
	switch r.Kind {
	case "topic":
		if r.ID != nil {
			var ok bool
			_ = tx.QueryRow(ctx, `SELECT true FROM comm_topics WHERE user_id=$1 AND id=$2`, uid, *r.ID).Scan(&ok)
			if !ok {
				return uuid.Nil, badCode(http.StatusNotFound, "not_found", "topic not found")
			}
			return *r.ID, nil
		}
		name := clipRunes(strings.Join(strings.Fields(r.Name), " "), 80)
		if name == "" {
			return uuid.Nil, badCode(http.StatusUnprocessableEntity, "invalid_tag", "a topic needs id or name")
		}
		var id uuid.UUID
		err := tx.QueryRow(ctx, `INSERT INTO comm_topics (user_id,name,name_key) VALUES ($1,$2,$3)
			ON CONFLICT (user_id,name_key) DO UPDATE SET name=comm_topics.name RETURNING id`, uid, name, looseKey(name)).Scan(&id)
		return id, err
	case "person":
		if r.ID != nil {
			var ok bool
			_ = tx.QueryRow(ctx, `SELECT true FROM comm_people WHERE user_id=$1 AND id=$2`, uid, *r.ID).Scan(&ok)
			if !ok {
				return uuid.Nil, badCode(http.StatusNotFound, "not_found", "person not found")
			}
			return *r.ID, nil
		}
		email := strings.ToLower(strings.TrimSpace(r.Name))
		if !strings.Contains(email, "@") {
			return uuid.Nil, badCode(http.StatusUnprocessableEntity, "invalid_tag", "a person is added by id or email")
		}
		return upsertPerson(ctx, tx, uid, email, "")
	}
	return uuid.Nil, badCode(http.StatusUnprocessableEntity, "invalid_tag", "kind is person or topic")
}

func (s *CommStore) PatchNoteHTTP(w http.ResponseWriter, r *http.Request) error {
	uid := userID(claimsFrom(r.Context()))
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return bad(http.StatusBadRequest, "invalid id")
	}
	var in struct {
		Title      *string    `json:"title"`
		Summary    *string    `json:"summary"`
		AddTags    []tagRefIn `json:"addTags"`
		RemoveTags []tagRefIn `json:"removeTags"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		return bad(http.StatusBadRequest, "invalid JSON body")
	}
	var n *NoteView
	err = s.asUser(r.Context(), uid, func(tx pgx.Tx) error {
		if _, err := getNote(r.Context(), tx, s, uid, id); err != nil {
			return err
		}
		if in.Title != nil {
			t := clipRunes(strings.TrimSpace(*in.Title), 300)
			if t == "" {
				return badCode(http.StatusUnprocessableEntity, "invalid_note", "the title is required")
			}
			if _, err := tx.Exec(r.Context(), `UPDATE comm_notes SET title=$3, updated_at=now() WHERE user_id=$1 AND id=$2`, uid, id, t); err != nil {
				return err
			}
		}
		if in.Summary != nil {
			t := strings.TrimSpace(*in.Summary)
			if t == "" || len([]rune(t)) > 4000 {
				return badCode(http.StatusUnprocessableEntity, "invalid_note", "the summary is required, up to 4000 characters")
			}
			if _, err := tx.Exec(r.Context(), `UPDATE comm_notes SET summary=$3, user_edited=true, updated_at=now() WHERE user_id=$1 AND id=$2`, uid, id, t); err != nil {
				return err
			}
		}
		for _, ref := range in.RemoveTags {
			if ref.ID == nil || (ref.Kind != "person" && ref.Kind != "topic") {
				return badCode(http.StatusUnprocessableEntity, "invalid_tag", "a tag to remove needs kind and id")
			}
			if _, err := tx.Exec(r.Context(), `DELETE FROM comm_note_tags WHERE user_id=$1 AND note_id=$2 AND kind=$3 AND tag_id=$4`,
				uid, id, ref.Kind, *ref.ID); err != nil {
				return err
			}
			if _, err := tx.Exec(r.Context(), `INSERT INTO comm_tag_removals (user_id,item_id,source,thread_key,kind,tag_id)
				SELECT user_id,item_id,source,thread_key,$3,$4 FROM comm_notes WHERE user_id=$1 AND id=$2`,
				uid, id, ref.Kind, *ref.ID); err != nil {
				return err
			}
		}
		for _, ref := range in.AddTags {
			tagID, err := resolveTagRef(r.Context(), tx, uid, ref)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(r.Context(), `INSERT INTO comm_note_tags (user_id,note_id,kind,tag_id) VALUES ($1,$2,$3,$4) ON CONFLICT DO NOTHING`,
				uid, id, ref.Kind, tagID); err != nil {
				return err
			}
			if _, err := tx.Exec(r.Context(), `DELETE FROM comm_tag_removals r USING comm_notes n WHERE n.user_id=$1 AND n.id=$2
				AND r.user_id=n.user_id AND r.item_id=n.item_id AND r.source=n.source AND r.thread_key=n.thread_key AND r.kind=$3 AND r.tag_id=$4`,
				uid, id, ref.Kind, tagID); err != nil {
				return err
			}
		}
		if len(in.AddTags)+len(in.RemoveTags) > 0 {
			if _, err := tx.Exec(r.Context(), `UPDATE comm_notes SET user_edited=true, updated_at=now() WHERE user_id=$1 AND id=$2`, uid, id); err != nil {
				return err
			}
		}
		if err := refreshNotes(r.Context(), tx, uid, id); err != nil {
			return err
		}
		var err error
		n, err = getNote(r.Context(), tx, s, uid, id)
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
		days, err := daysOfNotes(r.Context(), tx, uid, id)
		if err != nil {
			return err
		}
		err = tx.QueryRow(r.Context(), `DELETE FROM comm_notes WHERE user_id=$1 AND id=$2
			RETURNING item_id, source, thread_key, day_key`, uid, id).Scan(&item, &source, &thread, &day)
		if err == pgx.ErrNoRows {
			return bad(http.StatusNotFound, "note not found")
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `INSERT INTO comm_tombstones (user_id, item_id, source, thread_key, day_key)
			VALUES ($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, uid, item, source, thread, day); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `UPDATE comm_settings SET notes_count=GREATEST(notes_count-1,0), updated_at=now() WHERE user_id=$1`, uid); err != nil {
			return err
		}
		return refreshDays(r.Context(), tx, uid, days)
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

const commitmentCols = `c.id, c.text, c.direction, c.due, c.state, c.closed_by, c.closed_at, c.note_id, COALESCE(n.title, ''), c.created_at,
	c.origin, c.conversation_id,
	p.id, COALESCE(NULLIF(p.name,''), p.email, ''), COALESCE(p.email, ''),
	COALESCE(NULLIF(CASE WHEN c.origin = 'meeting' AND c.note_id IS NOT NULL THEN
		'/plugins/memory?tab=comm&note=' || c.note_id || '&t=' || COALESCE(NULLIF(split_part(c.basis_message_id, ':', 2), ''),
			(SELECT p->>'at' FROM jsonb_array_elements(mm.proposals) p WHERE p->>'text' = c.text LIMIT 1), '0') END, ''),
		(SELECT m.url FROM comm_note_messages m WHERE m.user_id = c.user_id AND m.note_id = c.note_id AND m.message_id = c.basis_message_id), ''),
	COALESCE((SELECT m.url FROM comm_note_messages m WHERE m.user_id = c.user_id AND m.message_id = c.close_basis_message_id
		ORDER BY (m.note_id = c.note_id) DESC LIMIT 1), '')`

const commitmentFrom = ` FROM commitments c LEFT JOIN comm_notes n ON n.user_id = c.user_id AND n.id = c.note_id
	LEFT JOIN comm_people p ON p.id = c.person_id
	LEFT JOIN comm_meetings mm ON mm.user_id = c.user_id AND mm.note_id = c.note_id`

func scanCommitment(row pgx.Row, today time.Time) (*Commit, error) {
	var c Commit
	var due *time.Time
	var pid *uuid.UUID
	var pLabel, pEmail string
	if err := row.Scan(&c.ID, &c.Text, &c.Direction, &due, &c.State, &c.ClosedBy, &c.ClosedAt, &c.NoteID, &c.NoteTitle, &c.CreatedAt,
		&c.Origin, &c.ConversationID, &pid, &pLabel, &pEmail, &c.BasisURL, &c.CloseBasisURL); err != nil {
		return nil, err
	}
	if due != nil {
		d := due.UTC().Format(dateOnly)
		c.Due = &d
		c.Overdue = c.State == "open" && !today.IsZero() && d < today.Format(dateOnly)
	}
	if pid != nil {
		c.Person = &TagRef{ID: *pid, Kind: "person", Label: pLabel, Email: pEmail}
	}
	c.Topics = []TagRef{}
	return &c, nil
}

type commitmentFilter struct {
	state     string
	direction string
	person    *uuid.UUID
	topic     *uuid.UUID
	note      *uuid.UUID
}

func commitmentDirections(v string) ([]string, error) {
	var out []string
	for _, d := range strings.Split(v, ",") {
		switch d = strings.TrimSpace(d); d {
		case "":
		case "mine", "theirs", "subordinate":
			dup := false
			for _, x := range out {
				dup = dup || x == d
			}
			if !dup {
				out = append(out, d)
			}
		default:
			return nil, badCode(http.StatusBadRequest, "invalid_direction", "direction is mine, theirs or subordinate")
		}
	}
	return out, nil
}

func listCommitments(ctx context.Context, tx pgx.Tx, uid uuid.UUID, f commitmentFilter, limit int, today time.Time) ([]Commit, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	args := []any{uid}
	var cond strings.Builder
	add := func(c string, v any) {
		args = append(args, v)
		cond.WriteString(" AND " + strings.ReplaceAll(c, "?", fmt.Sprintf("$%d", len(args))))
	}
	switch f.state {
	case "", "open":
		cond.WriteString(` AND c.state = 'open'`)
	case "closed":
		cond.WriteString(` AND c.state <> 'open'`)
	case "all":
	default:
		return nil, badCode(http.StatusBadRequest, "invalid_state", "state is open, closed or all")
	}
	ds, err := commitmentDirections(f.direction)
	if err != nil {
		return nil, err
	}
	if len(ds) == 1 {
		add(`c.direction = ?`, ds[0])
	} else if len(ds) > 1 {
		add(`c.direction = ANY(?)`, ds)
	}
	if f.person != nil {
		add(`c.person_id = ?`, *f.person)
	}
	if f.topic != nil {
		add(`EXISTS (SELECT 1 FROM comm_note_tags t WHERE t.user_id = c.user_id AND t.note_id = c.note_id AND t.kind = 'topic' AND t.tag_id = ?)`, *f.topic)
	}
	if f.note != nil {
		add(`c.note_id = ?`, *f.note)
	}
	args = append(args, limit)
	rows, err := tx.Query(ctx, `SELECT `+commitmentCols+commitmentFrom+` WHERE c.user_id = $1`+cond.String()+
		fmt.Sprintf(` ORDER BY (c.state <> 'open'), c.due NULLS LAST, c.created_at, c.id LIMIT $%d`, len(args)), args...)
	if err != nil {
		return nil, err
	}
	out := []Commit{}
	by := map[uuid.UUID][]int{}
	for rows.Next() {
		c, err := scanCommitment(rows, today)
		if err != nil {
			rows.Close()
			return nil, err
		}
		if c.NoteID != nil {
			by[*c.NoteID] = append(by[*c.NoteID], len(out))
		}
		out = append(out, *c)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(by) == 0 {
		return out, err
	}
	notes := make([]uuid.UUID, 0, len(by))
	for id := range by {
		notes = append(notes, id)
	}
	trows, err := tx.Query(ctx, `SELECT t.note_id, tp.id, tp.name FROM comm_note_tags t JOIN comm_topics tp ON tp.id = t.tag_id
		WHERE t.user_id = $1 AND t.kind = 'topic' AND t.note_id = ANY($2) ORDER BY tp.name`, uid, notes)
	if err != nil {
		return nil, err
	}
	defer trows.Close()
	for trows.Next() {
		var nid uuid.UUID
		t := TagRef{Kind: "topic"}
		if err := trows.Scan(&nid, &t.ID, &t.Label); err != nil {
			return nil, err
		}
		for _, i := range by[nid] {
			out[i].Topics = append(out[i].Topics, t)
		}
	}
	return out, trows.Err()
}

func (s *CommStore) ListCommitmentsHTTP(w http.ResponseWriter, r *http.Request) error {
	uid := userID(claimsFrom(r.Context()))
	f := commitmentFilter{state: r.URL.Query().Get("state"), direction: r.URL.Query().Get("direction")}
	var err error
	if f.person, err = queryUUIDParam(r, "person"); err != nil {
		return err
	}
	if f.topic, err = queryUUIDParam(r, "topic"); err != nil {
		return err
	}
	if f.note, err = queryUUIDParam(r, "note"); err != nil {
		return err
	}
	var out []Commit
	err = s.asUser(r.Context(), uid, func(tx pgx.Tx) error {
		var err error
		out, err = listCommitments(r.Context(), tx, uid, f, 200, time.Now())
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
		State *string         `json:"state"`
		Due   json.RawMessage `json:"due"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		return bad(http.StatusBadRequest, "invalid JSON body")
	}
	if in.State != nil && *in.State != "open" && *in.State != "done" && *in.State != "cancelled" {
		return badCode(http.StatusUnprocessableEntity, "invalid_state", "state is open, done or cancelled")
	}
	setDue := len(in.Due) > 0
	var due *string
	if setDue && string(in.Due) != "null" {
		var s string
		if err := json.Unmarshal(in.Due, &s); err != nil {
			return badCode(http.StatusUnprocessableEntity, "invalid_due", "due is a date or null")
		}
		s = strings.TrimSpace(s)
		if s != "" {
			if _, err := time.Parse(dateOnly, s); err != nil {
				return badCode(http.StatusUnprocessableEntity, "invalid_due", "due is YYYY-MM-DD or null")
			}
			due = &s
		}
	}
	var out *Commit
	err = s.asUser(r.Context(), uid, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `UPDATE commitments SET state=COALESCE($3,state),
			due=CASE WHEN $4 THEN $5::date ELSE due END,
			closed_by=CASE WHEN $3='done' THEN COALESCE(closed_by,'user') WHEN $3='cancelled' THEN NULL WHEN $3='open' THEN NULL ELSE closed_by END,
			closed_at=CASE WHEN $3 IN ('done','cancelled') THEN COALESCE(closed_at,now()) WHEN $3='open' THEN NULL ELSE closed_at END,
			updated_at=now() WHERE user_id=$1 AND id=$2`, uid, id, in.State, setDue, due); err != nil {
			return err
		}
		var exists bool
		_ = tx.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM commitments WHERE user_id=$1 AND id=$2)`, uid, id).Scan(&exists)
		if !exists {
			return badCode(http.StatusNotFound, "not_found", "commitment not found")
		}
		rows, err := tx.Query(r.Context(), `SELECT `+commitmentCols+commitmentFrom+` WHERE c.user_id=$1 AND c.id=$2`, uid, id)
		if err != nil {
			return err
		}
		for rows.Next() {
			c, err := scanCommitment(rows, time.Now())
			if err != nil {
				rows.Close()
				return err
			}
			out = c
		}
		rows.Close()
		if out == nil {
			return badCode(http.StatusNotFound, "not_found", "commitment not found")
		}
		if out.NoteID != nil {
			trows, err := tx.Query(r.Context(), `SELECT tp.id, tp.name FROM comm_note_tags t JOIN comm_topics tp ON tp.id=t.tag_id
				WHERE t.user_id=$1 AND t.note_id=$2 AND t.kind='topic' ORDER BY tp.name`, uid, *out.NoteID)
			if err == nil {
				for trows.Next() {
					var t TagRef
					t.Kind = "topic"
					if trows.Scan(&t.ID, &t.Label) == nil {
						out.Topics = append(out.Topics, t)
					}
				}
				trows.Close()
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	writeJSON(w, out)
	return nil
}
