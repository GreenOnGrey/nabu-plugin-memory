package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func collectorToolDefs() []map[string]any {
	return []map[string]any{
		{
			"name":        "comm_topic_find",
			"description": "Find the user's existing topics like the key subjects you named for a thread. Returns matching topics and a suggestion per name.",
			"inputSchema": mcpSchema(map[string]any{
				"names": map[string]any{"type": "array", "description": "1 to 5 key subjects of a thread", "items": map[string]any{"type": "string"}},
			}, "names"),
		},
		{
			"name":        "comm_note_save",
			"description": "Save the note of a thread of the batch: what was discussed, decided and left open. Topics are the suggestions of comm_topic_find or new names.",
			"inputSchema": mcpSchema(map[string]any{
				"threadKey": map[string]any{"type": "string"},
				"dayKey":    map[string]any{"type": "string"},
				"title":     map[string]any{"type": "string"},
				"summary":   map[string]any{"type": "string"},
				"people": map[string]any{"type": "array", "items": map[string]any{"type": "object",
					"properties": map[string]any{"email": map[string]any{"type": "string"}, "name": map[string]any{"type": "string"}}, "required": []string{"email"}}},
				"topics": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			}, "threadKey", "title", "summary", "topics"),
		},
		{
			"name":        "commitment_save",
			"description": "Save a commitment found in a thread of the batch, after its note is saved. direction is mine, theirs or subordinate.",
			"inputSchema": mcpSchema(map[string]any{
				"threadKey":      map[string]any{"type": "string"},
				"dayKey":         map[string]any{"type": "string"},
				"text":           map[string]any{"type": "string"},
				"direction":      map[string]any{"type": "string", "enum": []string{"mine", "theirs", "subordinate"}},
				"personEmail":    map[string]any{"type": "string"},
				"due":            map[string]any{"type": "string", "description": "YYYY-MM-DD"},
				"basisMessageId": map[string]any{"type": "string"},
				"sameAs":         map[string]any{"type": "string", "description": "Open commitment from the chat to link to the thread"},
			}, "threadKey", "text", "direction"),
		},
		{
			"name":        "commitment_close",
			"description": "Close an open commitment from the batch's list when a new message shows it is done; name the message.",
			"inputSchema": mcpSchema(map[string]any{
				"commitmentId":   map[string]any{"type": "string"},
				"basisMessageId": map[string]any{"type": "string"},
			}, "commitmentId", "basisMessageId"),
		},
	}
}

func isCommTool(name string) bool {
	switch name {
	case "comm_search", "commitment_list", "commitment_update", "commitment_create",
		"comm_topic_find", "comm_note_save", "commitment_save", "commitment_close":
		return true
	}
	return false
}

func looseKey(s string) string {
	var b strings.Builder
	space := true
	for _, r := range strings.ToLower(strings.ReplaceAll(s, "ё", "е")) {
		if r >= 'a' && r <= 'z' || r >= 'а' && r <= 'я' || r >= '0' && r <= '9' {
			b.WriteRune(r)
			space = false
		} else if !space {
			b.WriteByte(' ')
			space = true
		}
	}
	return strings.TrimSpace(b.String())
}

func topicStems(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(looseKey(s)) {
		r := []rune(w)
		if len(r) > 5 {
			w = string(r[:5])
		}
		out[w] = true
	}
	return out
}

func topicScore(a, b string) float64 {
	if looseKey(a) == looseKey(b) {
		return 1
	}
	sa, sb := topicStems(a), topicStems(b)
	shared := 0
	for w := range sa {
		if sb[w] {
			shared++
		}
	}
	if shared == 0 {
		return 0
	}
	union := len(sa) + len(sb) - shared
	shorter := min(len(sa), len(sb))
	jaccard := float64(shared) / float64(union)
	contained := 0.9 * float64(shared) / float64(shorter)
	if shorter == 1 && union > 1 {
		contained = 0.6
	}
	return math.Max(jaccard, contained)
}

func (s *CommStore) mcpCommTopicFind(ctx context.Context, uid uuid.UUID, raw json.RawMessage) (string, bool) {
	var in struct{ Names []string }
	if err := json.Unmarshal(raw, &in); err != nil {
		return "invalid arguments", true
	}
	if len(in.Names) == 0 {
		return `{"results":[]}`, false
	}
	if len(in.Names) > 5 {
		in.Names = in.Names[:5]
	}
	type topic struct {
		id    uuid.UUID
		name  string
		notes int
	}
	var all []topic
	err := s.asUser(ctx, uid, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT p.id, p.name,
			(SELECT count(*) FROM comm_note_tags t WHERE t.user_id=p.user_id AND t.kind='topic' AND t.tag_id=p.id)
			FROM comm_topics p WHERE p.user_id=$1 ORDER BY 3 DESC, p.name, p.id`, uid)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var t topic
			if err := rows.Scan(&t.id, &t.name, &t.notes); err != nil {
				return err
			}
			all = append(all, t)
		}
		return rows.Err()
	})
	if err != nil {
		return "topics_unreadable: the topics could not be read", true
	}
	type match struct {
		ID    uuid.UUID `json:"id"`
		Name  string    `json:"name"`
		Notes int       `json:"notes"`
		Score float64   `json:"score"`
	}
	type found struct {
		Query      string  `json:"query"`
		Matches    []match `json:"matches"`
		Suggestion *string `json:"suggestion"`
	}
	results := []found{}
	for _, name := range in.Names {
		f := found{Query: name, Matches: []match{}}
		best := 0.0
		var suggestion *string
		for _, t := range all {
			score := topicScore(name, t.name)
			if score >= 0.5 {
				f.Matches = append(f.Matches, match{ID: t.id, Name: t.name, Notes: t.notes, Score: math.Floor(score*100) / 100})
				if score > best {
					best = score
					n := t.name
					suggestion = &n
				}
			}
		}
		if best < 0.75 {
			suggestion = nil
		}
		sort.SliceStable(f.Matches, func(i, j int) bool { return f.Matches[i].Score > f.Matches[j].Score })
		if len(f.Matches) > 5 {
			f.Matches = f.Matches[:5]
		}
		f.Suggestion = suggestion
		results = append(results, f)
	}
	out, _ := json.Marshal(map[string]any{"results": results})
	return string(out), false
}

func (s *CommStore) mcpCommNoteSave(ctx context.Context, uid uuid.UUID, raw json.RawMessage) (string, bool) {
	var in struct {
		ThreadKey, DayKey, Title, Summary string
		People                            []struct {
			Email string `json:"email"`
			Name  string `json:"name"`
		} `json:"people"`
		Topics []string `json:"topics"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return "invalid arguments", true
	}
	in.ThreadKey = strings.TrimSpace(in.ThreadKey)
	in.Title = clipRunes(masked(strings.TrimSpace(in.Title)), 300)
	in.Summary = masked(strings.TrimSpace(in.Summary))
	if in.ThreadKey == "" || in.Title == "" || in.Summary == "" {
		return "threadKey, title and summary are required", true
	}
	if len([]rune(in.Summary)) > 4000 {
		return "summary is longer than 4000 characters", true
	}
	if len(in.Topics) > 5 {
		in.Topics = in.Topics[:5]
	}
	var noteID uuid.UUID
	err := s.asUser(ctx, uid, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `SELECT id FROM comm_notes WHERE user_id=$1 AND thread_key=$2 AND day_key=$3 ORDER BY created_at DESC LIMIT 1`,
			uid, in.ThreadKey, in.DayKey).Scan(&noteID)
		if err == pgx.ErrNoRows {
			itemID := uuid.NewSHA1(uuid.NameSpaceURL, []byte("nabu:memory:"+uid.String()+":"+in.ThreadKey+":"+in.DayKey))
			now := time.Now().UTC()
			err = tx.QueryRow(ctx, `INSERT INTO comm_notes (user_id, item_id, source, thread_key, day_key, title, summary, first_at, last_at, time_precision)
				VALUES ($1,$2,'memory',$3,$4,$5,$6,$7,$8,'minute') RETURNING id`,
				uid, itemID, in.ThreadKey, in.DayKey, in.Title, in.Summary, now, now).Scan(&noteID)
			if err != nil {
				return err
			}
		} else if err != nil {
			return err
		} else {
			if _, err := tx.Exec(ctx, `UPDATE comm_notes SET title=$3, summary=$4, user_edited=true, updated_at=now() WHERE user_id=$1 AND id=$2`,
				uid, noteID, in.Title, in.Summary); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `DELETE FROM comm_note_tags WHERE user_id=$1 AND note_id=$2`, uid, noteID); err != nil {
			return err
		}
		for _, p := range in.People {
			email := strings.ToLower(strings.TrimSpace(p.Email))
			if !strings.Contains(email, "@") {
				continue
			}
			pid, err := upsertPerson(ctx, tx, uid, email, p.Name)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO comm_note_tags (user_id, note_id, kind, tag_id) VALUES ($1,$2,'person',$3) ON CONFLICT DO NOTHING`,
				uid, noteID, pid); err != nil {
				return err
			}
		}
		for _, name := range in.Topics {
			name = clipRunes(masked(strings.TrimSpace(name)), 80)
			if name == "" {
				continue
			}
			var tid uuid.UUID
			err := tx.QueryRow(ctx, `INSERT INTO comm_topics (user_id, name, name_key) VALUES ($1,$2,$3)
				ON CONFLICT (user_id, name_key) DO UPDATE SET name=comm_topics.name RETURNING id`, uid, name, looseKey(name)).Scan(&tid)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO comm_note_tags (user_id, note_id, kind, tag_id) VALUES ($1,$2,'topic',$3) ON CONFLICT DO NOTHING`,
				uid, noteID, tid); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err.Error(), true
	}
	return fmt.Sprintf("Saved the note of %s.", in.ThreadKey), false
}

func (s *CommStore) noteForThread(ctx context.Context, tx pgx.Tx, uid uuid.UUID, threadKey, dayKey string) (uuid.UUID, error) {
	var noteID uuid.UUID
	err := tx.QueryRow(ctx, `SELECT id FROM comm_notes WHERE user_id=$1 AND thread_key=$2 AND ($3='' OR day_key=$3) ORDER BY created_at DESC LIMIT 1`,
		uid, strings.TrimSpace(threadKey), dayKey).Scan(&noteID)
	if err == pgx.ErrNoRows {
		return uuid.Nil, fmt.Errorf("note_missing: save the note of the thread first: comm_note_save with threadKey %q", threadKey)
	}
	return noteID, err
}

func (s *CommStore) mcpCommitmentSave(ctx context.Context, uid uuid.UUID, raw json.RawMessage) (string, bool) {
	var in struct {
		ThreadKey, DayKey, Text, Direction, PersonEmail, Due, BasisMessageID, SameAs string
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return "invalid arguments", true
	}
	text := clipRunes(masked(strings.TrimSpace(in.Text)), 2000)
	if text == "" {
		return "the text is required", true
	}
	if in.Direction != "mine" && in.Direction != "theirs" && in.Direction != "subordinate" {
		return "direction is mine, theirs or subordinate", true
	}
	var due *string
	if strings.TrimSpace(in.Due) != "" {
		if _, err := parseDay(in.Due); err != nil {
			return "due is YYYY-MM-DD", true
		}
		v := strings.TrimSpace(in.Due)
		due = &v
	}
	var id uuid.UUID
	err := s.asUser(ctx, uid, func(tx pgx.Tx) error {
		noteID, err := s.noteForThread(ctx, tx, uid, in.ThreadKey, in.DayKey)
		if err != nil {
			return err
		}
		if in.SameAs != "" {
			sameID, err := uuid.Parse(in.SameAs)
			if err != nil {
				return fmt.Errorf("invalid_same_as: sameAs is not a commitment id")
			}
			err = tx.QueryRow(ctx, `UPDATE commitments SET note_id=$3, basis_message_id=COALESCE(NULLIF($4,''), basis_message_id), updated_at=now()
				WHERE user_id=$1 AND id=$2 AND state='open' RETURNING id`, uid, sameID, noteID, in.BasisMessageID).Scan(&id)
			if err == pgx.ErrNoRows {
				return fmt.Errorf("invalid_same_as: sameAs is not an open commitment of the user")
			}
			return err
		}
		var personID *uuid.UUID
		if email := strings.ToLower(strings.TrimSpace(in.PersonEmail)); strings.Contains(email, "@") {
			pid, err := upsertPerson(ctx, tx, uid, email, "")
			if err != nil {
				return err
			}
			personID = &pid
		}
		return tx.QueryRow(ctx, `INSERT INTO commitments (user_id, note_id, text, direction, person_id, due, basis_message_id, origin)
			VALUES ($1,$2,$3,$4,$5,$6::date,$7,'collected') RETURNING id`,
			uid, noteID, text, in.Direction, personID, due, in.BasisMessageID).Scan(&id)
	})
	if err != nil {
		return err.Error(), true
	}
	if in.SameAs != "" {
		return "Linked the commitment " + id.String() + " from the chat to the thread.", false
	}
	return "Saved the commitment " + id.String() + ".", false
}

func (s *CommStore) mcpCommitmentClose(ctx context.Context, uid uuid.UUID, raw json.RawMessage) (string, bool) {
	var in struct{ CommitmentID, BasisMessageID string }
	if err := json.Unmarshal(raw, &in); err != nil {
		return "invalid arguments", true
	}
	id, err := uuid.Parse(in.CommitmentID)
	if err != nil {
		return "invalid commitmentId", true
	}
	if strings.TrimSpace(in.BasisMessageID) == "" {
		return "basisMessageId is required", true
	}
	var text string
	err = s.asUser(ctx, uid, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `UPDATE commitments SET state='done', closed_by='collector', closed_at=now(),
			close_basis_message_id=$3, updated_at=now() WHERE user_id=$1 AND id=$2 AND state='open' RETURNING text`,
			uid, id, in.BasisMessageID).Scan(&text)
		if err == pgx.ErrNoRows {
			return fmt.Errorf("commitment_not_open: the commitment is not open")
		}
		return err
	})
	if err != nil {
		return err.Error(), true
	}
	return "Closed: " + text, false
}
