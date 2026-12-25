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

	"github.com/GreenOnGrey/nabu-plugin-memory/internal/collect"
)

type collectedCommitment struct {
	Text           string `json:"text"`
	Direction      string `json:"direction"`
	PersonEmail    string `json:"personEmail"`
	PersonName     string `json:"personName"`
	Due            string `json:"due"`
	BasisMessageID string `json:"basisMessageId"`
}

type collectedNote struct {
	Title       string                `json:"title"`
	Summary     string                `json:"summary"`
	Topics      []string              `json:"topics"`
	Commitments []collectedCommitment `json:"commitments"`
}

type queueBatch struct {
	id                 uuid.UUID
	itemID             uuid.UUID
	source             string
	threads            []collect.Thread
	collectCommitments bool
}

func (s *CommStore) queuedBatches(ctx context.Context, uid uuid.UUID, limit int) ([]queueBatch, error) {
	out := []queueBatch{}
	err := s.asUser(ctx, uid, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id, item_id, source, threads, collect_commitments FROM comm_batches
			WHERE user_id=$1 AND status='queued' ORDER BY created_at LIMIT $2`, uid, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var b queueBatch
			var raw []byte
			if err := rows.Scan(&b.id, &b.itemID, &b.source, &raw, &b.collectCommitments); err != nil {
				return err
			}
			_ = json.Unmarshal(raw, &b.threads)
			out = append(out, b)
		}
		return rows.Err()
	})
	return out, err
}

// processQueuedCollection processes prepared batches with the collector
// instructions and the core model gateway, writing notes and commitments into
// the plugin database through the same rules as the plugin MCP tools.
func (s *CommStore) processQueuedCollection(ctx context.Context, uid uuid.UUID, limit int) (notes, commitments, messages int, err error) {
	if s.CoreURL == "" || s.Secret == "" {
		return 0, 0, 0, nil
	}
	settings, err := (&MemoryStore{Pool: s.Pool}).commSettings(ctx)
	if err != nil {
		return 0, 0, 0, err
	}
	choice := settings.Model
	if choice == nil {
		return 0, 0, 0, nil
	}
	batches, err := s.queuedBatches(ctx, uid, limit)
	if err != nil {
		return 0, 0, 0, err
	}
	for _, b := range batches {
		if err := s.asUser(ctx, uid, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `UPDATE comm_batches SET status='running', started_at=now()
				WHERE user_id=$1 AND id=$2 AND status='queued'`, uid, b.id)
			return err
		}); err != nil {
			return notes, commitments, messages, err
		}
		ad, ok := adapterForSource(b.source)
		if !ok {
			s.failBatch(ctx, uid, b.id, "source_unavailable")
			continue
		}
		failed := ""
		batchCost := 0.0
		for _, t := range b.threads {
			rc := ad.ReadCall(b.source, t)
			caller := func(cctx context.Context, tool string, args any) (json.RawMessage, error) {
				return s.callSourceTool(cctx, uid, b.itemID, tool, args)
			}
			rawAnswer, rerr := caller(ctx, rc.Tool, rc.Args)
			if rerr != nil {
				failed = "source_access"
				break
			}
			content := string(rawAnswer)
			if len([]rune(content)) > 24000 {
				content = string([]rune(content)[:24000])
			}
			prompt, _ := json.Marshal(map[string]any{"threadKey": t.Key, "dayKey": t.DayKey, "source": b.source, "today": time.Now().UTC().Format(time.DateOnly), "people": t.Names, "contents": content})
			instructions := collectorInstructions
			shape := "\n\nReturn one JSON object only: {\"title\":\"...\",\"summary\":\"...\",\"topics\":[\"...\"],\"commitments\":[{\"text\":\"...\",\"direction\":\"mine|theirs|subordinate\",\"personEmail\":\"...\",\"personName\":\"...\",\"due\":\"YYYY-MM-DD\",\"basisMessageId\":\"...\"}]}. Never call tools in this step."
			if !b.collectCommitments {
				instructions = collectorInstructionsNoCommitments
				shape = "\n\nReturn one JSON object only: {\"title\":\"...\",\"summary\":\"...\",\"topics\":[\"...\"],\"commitments\":[]}. Never call tools in this step."
			}
			ans, err := coreChat(ctx, s.CoreURL, s.Secret, choice.ConnectionID, choice.Model, settings.ThinkingOff, uid.String(),
				instructions+shape, string(prompt), true)
			if err != nil {
				failed = "model"
				break
			}
			batchCost += ans.CostUSD
			sText := strings.TrimSpace(ans.Text)
			if i, j := strings.Index(sText, "{"), strings.LastIndex(sText, "}"); i >= 0 && j > i {
				sText = sText[i : j+1]
			}
			var note collectedNote
			if err := json.Unmarshal([]byte(sText), &note); err != nil || strings.TrimSpace(note.Title) == "" || strings.TrimSpace(note.Summary) == "" {
				failed = "model"
				break
			}
			n, c, m, err := s.saveCollected(ctx, uid, b, t, note)
			if err != nil {
				failed = "storage"
				break
			}
			notes += n
			commitments += c
			messages += m
		}
		if err := s.asUser(ctx, uid, func(tx pgx.Tx) error {
			return addUsageCollectRun(ctx, tx, uid, batchCost)
		}); err != nil {
			return notes, commitments, messages, err
		}
		if failed != "" {
			s.failBatch(ctx, uid, b.id, failed)
			continue
		}
		if err := s.asUser(ctx, uid, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `UPDATE comm_batches SET status='done', finished_at=now() WHERE user_id=$1 AND id=$2`, uid, b.id); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `UPDATE comm_cursors SET cursor=COALESCE(pending_cursor,cursor), pending_cursor=NULL, last_success_at=now()
				WHERE user_id=$1 AND item_id=$2 AND source=$3`, uid, b.itemID, b.source)
			return err
		}); err != nil {
			return notes, commitments, messages, err
		}
	}
	return notes, commitments, messages, nil
}

func (s *CommStore) failBatch(ctx context.Context, uid, id uuid.UUID, class string) {
	_ = s.asUser(ctx, uid, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE comm_batches SET status='failed', error_class=$3, finished_at=now() WHERE user_id=$1 AND id=$2`, uid, id, class)
		return err
	})
}

func (s *CommStore) saveCollected(ctx context.Context, uid uuid.UUID, b queueBatch, t collect.Thread, note collectedNote) (int, int, int, error) {
	note.Title = masked(strings.TrimSpace(note.Title))
	note.Summary = masked(strings.TrimSpace(note.Summary))
	if len([]rune(note.Summary)) > 4000 {
		note.Summary = string([]rune(note.Summary)[:4000])
	}
	notes, commitments, messages := 0, 0, 0
	err := s.asUser(ctx, uid, func(tx pgx.Tx) error {
		var noteID uuid.UUID
		var created bool
		err := tx.QueryRow(ctx, `SELECT id FROM comm_notes WHERE user_id=$1 AND item_id=$2 AND source=$3 AND thread_key=$4 AND day_key=$5 FOR UPDATE`,
			uid, b.itemID, b.source, t.Key, t.DayKey).Scan(&noteID)
		if err == pgx.ErrNoRows {
			created = true
			first, last := time.Now().UTC(), time.Now().UTC()
			for _, m := range t.Messages {
				if m.SentAt != nil {
					if m.SentAt.Before(first) {
						first = *m.SentAt
					}
					if m.SentAt.After(last) {
						last = *m.SentAt
					}
				}
			}
			level := "day"
			if t.DayKey == "" {
				level = "thread"
			}
			if err := tx.QueryRow(ctx, `INSERT INTO comm_notes (user_id,item_id,source,thread_key,day_key,title,summary,first_at,last_at,time_precision,level,chars_in)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,'minute',$10,char_length($7)) RETURNING id`,
				uid, b.itemID, b.source, t.Key, t.DayKey, clipRunes(note.Title, 300), note.Summary, first, last, level).Scan(&noteID); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO comm_settings (user_id, notes_count) VALUES ($1,1)
				ON CONFLICT (user_id) DO UPDATE SET notes_count=comm_settings.notes_count+1`, uid); err != nil {
				return err
			}
			notes = 1
		} else if err != nil {
			return err
		} else {
			if _, err := tx.Exec(ctx, `UPDATE comm_notes SET title=$3, summary=$4 WHERE user_id=$1 AND id=$2`, uid, noteID, clipRunes(note.Title, 300), note.Summary); err != nil {
				return err
			}
		}
		for _, m := range t.Messages {
			tag, err := tx.Exec(ctx, `INSERT INTO comm_note_messages (user_id,note_id,message_id,author,sent_at,url)
				VALUES ($1,$2,$3,NULLIF($4,''),$5,NULLIF($6,'')) ON CONFLICT DO NOTHING`,
				uid, noteID, m.ID, clipRunes(m.Author, 200), m.SentAt, m.URL)
			if err != nil {
				return err
			}
			messages += int(tag.RowsAffected())
		}
		for _, email := range t.Participants {
			email = strings.ToLower(strings.TrimSpace(email))
			if !strings.Contains(email, "@") {
				continue
			}
			pid, err := upsertPerson(ctx, tx, uid, email, t.Names[email])
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO comm_note_tags (user_id,note_id,kind,tag_id) VALUES ($1,$2,'person',$3) ON CONFLICT DO NOTHING`, uid, noteID, pid); err != nil {
				return err
			}
		}
		for _, name := range note.Topics {
			name = clipRunes(masked(strings.TrimSpace(name)), 80)
			if name == "" {
				continue
			}
			var tid uuid.UUID
			if err := tx.QueryRow(ctx, `INSERT INTO comm_topics (user_id,name,name_key) VALUES ($1,$2,$3)
				ON CONFLICT (user_id,name_key) DO UPDATE SET name=comm_topics.name RETURNING id`, uid, name, looseKey(name)).Scan(&tid); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO comm_note_tags (user_id,note_id,kind,tag_id) VALUES ($1,$2,'topic',$3) ON CONFLICT DO NOTHING`, uid, noteID, tid); err != nil {
				return err
			}
		}
		if !b.collectCommitments {
			note.Commitments = nil
		}
		for _, c := range note.Commitments {
			text := clipRunes(masked(strings.TrimSpace(c.Text)), 2000)
			if text == "" {
				continue
			}
			if c.Direction != "mine" && c.Direction != "theirs" && c.Direction != "subordinate" {
				continue
			}
			var personID *uuid.UUID
			if email := strings.ToLower(strings.TrimSpace(c.PersonEmail)); strings.Contains(email, "@") {
				name := c.PersonName
				if explicit := t.Names[email]; explicit != "" {
					name = explicit
				}
				pid, err := upsertPerson(ctx, tx, uid, email, name)
				if err != nil {
					return err
				}
				personID = &pid
			} else if strings.TrimSpace(c.PersonName) != "" {
				pid, err := upsertPersonNamed(ctx, tx, uid, c.PersonName)
				if err != nil {
					return err
				}
				personID = &pid
			}
			var due *string
			if strings.TrimSpace(c.Due) != "" {
				if _, err := parseDay(c.Due); err == nil {
					v := strings.TrimSpace(c.Due)
					due = &v
				}
			}
			tag, err := tx.Exec(ctx, `INSERT INTO commitments (user_id,note_id,text,direction,person_id,due,basis_message_id,origin)
				SELECT $1,$2,$3,$4,$5,$6::date,$7,'collected'
				WHERE NOT EXISTS (SELECT 1 FROM commitments WHERE user_id=$1 AND note_id=$2 AND text=$3 AND direction=$4 AND state='open')`,
				uid, noteID, clipRunes(text, 2000), c.Direction, personID, due, c.BasisMessageID)
			if err != nil {
				return err
			}
			commitments += int(tag.RowsAffected())
		}
		if err := refreshNotes(ctx, tx, uid, noteID); err != nil {
			return err
		}
		if created {
			if err := addUsageCreatedNotes(ctx, tx, uid, 1); err != nil {
				return err
			}
		}
		if err := addUsageSourceMessages(ctx, tx, uid, b.itemID, b.source, messages); err != nil {
			return err
		}
		return nil
	})
	return notes, commitments, messages, err
}

var _ = fmt.Sprintf
var _ = http.StatusOK
