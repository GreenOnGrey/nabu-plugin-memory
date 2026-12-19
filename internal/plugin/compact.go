package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type compactGroup struct {
	userID     uuid.UUID
	itemID     uuid.UUID
	source     string
	threadKey  string
	weekStart  time.Time
	ids        []uuid.UUID
	fromDay    time.Time
	toDay      time.Time
	firstAt    time.Time
	lastAt     time.Time
	charsIn    int
	compacted  int
	userEdited bool
	text       string
}

type compactAnswer struct {
	Title   string   `json:"title"`
	Summary string   `json:"summary"`
	Topics  []string `json:"topics"`
}

const compactSystem = `You compact records of a user's work communications into one shorter record.
Answer with a JSON object only: {"title": "...", "summary": "...", "topics": ["..."]}.
Keep all decisions, agreements, deadlines, people and open questions; do not invent facts.
Write the title and summary in the language of the source records.`

func parseCompactAnswer(text string) (*compactAnswer, error) {
	s := strings.TrimSpace(text)
	s = strings.TrimPrefix(s, "```json")
	s = strings.TrimPrefix(s, "```")
	s = strings.TrimSuffix(s, "```")
	start := strings.Index(s, "{")
	end := strings.LastIndex(s, "}")
	if start < 0 || end <= start {
		return nil, fmt.Errorf("the compact answer has no JSON object")
	}
	var a compactAnswer
	if err := json.Unmarshal([]byte(s[start:end+1]), &a); err != nil {
		return nil, err
	}
	a.Title = clipRunes(masked(strings.TrimSpace(a.Title)), 300)
	a.Summary = masked(strings.TrimSpace(a.Summary))
	if a.Title == "" || a.Summary == "" {
		return nil, fmt.Errorf("the compact answer has no title or summary")
	}
	if len(a.Topics) > 5 {
		a.Topics = a.Topics[:5]
	}
	return &a, nil
}

// runCompactJob compacts closed day notes into week notes through the core model gateway
// (FTR.NAB.MEM-0004 R1, FTR.NAB.MEM-0001 compaction behaviour).
func (s *Server) runCompactJob(w http.ResponseWriter, r *http.Request, in jobRequest) error {
	ctx := r.Context()
	settings, err := (&MemoryStore{Pool: s.pool}).commSettings(ctx)
	if err != nil {
		return err
	}
	choice := settings.CompactModel
	if choice == nil {
		choice = settings.Model
	}
	if choice == nil || choice.ConnectionID == "" || choice.Model == "" {
		writeJSON(w, map[string]any{"result": "ok", "compacted": 0, "skipped": "model_not_configured"})
		return nil
	}
	if s.cfg.CoreURL == "" || s.cfg.Secret == "" {
		return bad(503, "core model gateway is not configured")
	}
	limit := 10
	if len(in.Payload) > 0 {
		var p struct {
			Limit int `json:"limit"`
		}
		if err := json.Unmarshal(in.Payload, &p); err != nil {
			return bad(400, "payload is invalid JSON")
		}
		if p.Limit > 0 {
			limit = p.Limit
		}
	}
	if limit > 100 {
		limit = 100
	}
	var groups []compactGroup
	err = pgxBegin(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT set_config('nabu.maintenance','on',true)`); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT n.user_id, n.item_id, n.source, n.thread_key,
			date_trunc('week', n.first_at)::date AS week_start,
			array_agg(n.id ORDER BY n.first_at, n.id),
			min(COALESCE(n.period_from, n.first_at::date)),
			max(COALESCE(n.period_to, n.last_at::date)),
			min(n.first_at), max(n.last_at),
			sum(COALESCE(n.chars_in,0))::int, sum(COALESCE(n.compacted_from,1))::int, bool_or(n.user_edited),
			string_agg(n.title || E'\n' || n.summary, E'\n\n---\n\n' ORDER BY n.first_at, n.id)
			FROM comm_notes n
			WHERE n.level='day' AND n.first_at < now() - interval '7 days'
			AND ($1::uuid IS NULL OR n.user_id=$1)
			GROUP BY n.user_id, n.item_id, n.source, n.thread_key, week_start
			ORDER BY min(n.first_at)
			LIMIT $2`, in.UserID, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var g compactGroup
			if err := rows.Scan(&g.userID, &g.itemID, &g.source, &g.threadKey, &g.weekStart, &g.ids,
				&g.fromDay, &g.toDay, &g.firstAt, &g.lastAt, &g.charsIn, &g.compacted, &g.userEdited, &g.text); err != nil {
				return err
			}
			groups = append(groups, g)
		}
		return rows.Err()
	})
	if err != nil {
		return err
	}
	if len(groups) == 0 {
		writeJSON(w, map[string]any{"result": "ok", "compacted": 0, "groups": 0})
		return nil
	}
	compacted, failed := 0, 0
	for _, g := range groups {
		text := g.text
		if len([]rune(text)) > 12000 {
			text = string([]rune(text)[:12000])
		}
		ans, err := coreChat(ctx, s.cfg.CoreURL, s.cfg.Secret, choice.ConnectionID, choice.Model,
			settings.ThinkingOff, compactSystem, text, true)
		if err != nil {
			failed++
			continue
		}
		a, err := parseCompactAnswer(ans.Text)
		if err != nil {
			failed++
			continue
		}
		if err := s.applyCompact(ctx, g, a, ans.CostUSD); err != nil {
			failed++
			continue
		}
		compacted++
	}
	writeJSON(w, map[string]any{"result": "ok", "groups": len(groups), "compacted": compacted, "failed": failed})
	return nil
}

func (s *Server) applyCompact(ctx context.Context, g compactGroup, a *compactAnswer, costUSD float64) error {
	return s.comm.asUser(ctx, g.userID, func(tx pgx.Tx) error {
		// Re-check that the notes are still the same day records.
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM comm_notes WHERE user_id=$1 AND id=ANY($2) AND level='day'`, g.userID, g.ids).Scan(&n); err != nil {
			return err
		}
		if n != len(g.ids) {
			return fmt.Errorf("the records of the conversation changed")
		}
		dayKey := "W" + g.fromDay.Format("2006-01-02")
		var newID uuid.UUID
		if err := tx.QueryRow(ctx, `INSERT INTO comm_notes (user_id, item_id, source, thread_key, day_key, title, summary,
			first_at, last_at, time_precision, level, period_from, period_to, days, chars_in, compacted_from, compacted_at, user_edited)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,'minute','week',$10,$11,$12,$13,$14,now(),$15) RETURNING id`,
			g.userID, g.itemID, g.source, g.threadKey, dayKey, a.Title, a.Summary, g.firstAt, g.lastAt,
			g.fromDay, g.toDay, int(g.toDay.Sub(g.fromDay).Hours()/24)+1, g.charsIn, g.compacted, g.userEdited).Scan(&newID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO comm_note_messages (user_id, note_id, message_id, author, sent_at, title, url, key)
			SELECT user_id, $2::uuid, message_id, author, sent_at, title, url, key FROM comm_note_messages
			WHERE user_id=$1 AND note_id=ANY($3) ON CONFLICT DO NOTHING`, g.userID, newID, g.ids); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO comm_note_tags (user_id, note_id, kind, tag_id)
			SELECT DISTINCT user_id, $2::uuid, kind, tag_id FROM comm_note_tags WHERE user_id=$1 AND note_id=ANY($3) AND kind='person'
			ON CONFLICT DO NOTHING`, g.userID, newID, g.ids); err != nil {
			return err
		}
		// Topics: keep existing topics of the old records and add the model's suggestions.
		for _, name := range a.Topics {
			name = clipRunes(masked(strings.TrimSpace(name)), 80)
			if name == "" {
				continue
			}
			var tid uuid.UUID
			if err := tx.QueryRow(ctx, `INSERT INTO comm_topics (user_id, name, name_key) VALUES ($1,$2,$3)
				ON CONFLICT (user_id, name_key) DO UPDATE SET name=comm_topics.name RETURNING id`, g.userID, name, looseKey(name)).Scan(&tid); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO comm_note_tags (user_id, note_id, kind, tag_id) VALUES ($1,$2,'topic',$3) ON CONFLICT DO NOTHING`,
				g.userID, newID, tid); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO comm_note_tags (user_id, note_id, kind, tag_id)
			SELECT DISTINCT user_id, $2::uuid, 'topic', tag_id FROM comm_note_tags WHERE user_id=$1 AND note_id=ANY($3) AND kind='topic'
			ON CONFLICT DO NOTHING`, g.userID, newID, g.ids); err != nil {
			return err
		}
		oldDays, err := daysOfNotes(ctx, tx, g.userID, g.ids...)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE commitments SET note_id=$2, updated_at=now() WHERE user_id=$1 AND note_id=ANY($3)`, g.userID, newID, g.ids); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM comm_notes WHERE user_id=$1 AND id=ANY($2)`, g.userID, g.ids); err != nil {
			return err
		}
		if err := refreshNotes(ctx, tx, g.userID, newID); err != nil {
			return err
		}
		if err := refreshDays(ctx, tx, g.userID, oldDays); err != nil {
			return err
		}
		if err := addUsageCompact(ctx, tx, g.userID, costUSD, g.charsIn, len([]rune(a.Summary)), true, false); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE comm_settings SET notes_count=GREATEST(notes_count-$2,0), updated_at=now() WHERE user_id=$1`, g.userID, len(g.ids)-1); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO comm_compact_state (user_id, last_at, last_night, failed_nights)
			VALUES ($1, now(), now()::date, 0)
			ON CONFLICT (user_id) DO UPDATE SET last_at=now(), failed_nights=0`, g.userID)
		return err
	})
}
