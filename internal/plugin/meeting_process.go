package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type meetingTranscript struct {
	Text     string  `json:"text"`
	Language string  `json:"language"`
	Engine   string  `json:"engine"`
	Model    string  `json:"model"`
	Duration float64 `json:"duration"`
}

type meetingSummary struct {
	Title   string   `json:"title"`
	Summary string   `json:"summary"`
	Topics  []string `json:"topics"`
}

func (s *CommStore) transcribeMeeting(ctx context.Context, uid, meetingID uuid.UUID, filename, language string) (*meetingTranscript, error) {
	var content []byte
	if err := s.asUser(ctx, uid, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT content FROM comm_meeting_audio WHERE user_id=$1 AND meeting_id=$2`, uid, meetingID).Scan(&content)
	}); err != nil {
		return nil, err
	}
	if s.CoreURL == "" || s.Secret == "" {
		return nil, fmt.Errorf("core ASR API is not configured")
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("audio_file", filename)
	_, _ = fw.Write(content)
	_ = mw.WriteField("language", language)
	_ = mw.WriteField("key", fmt.Sprintf("%s/1", meetingID))
	_ = mw.Close()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		strings.TrimRight(s.CoreURL, "/")+"/internal/v1/plugins/memory/meetings/transcribe", &buf)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+s.Secret)
	resp, err := (&http.Client{Timeout: 30 * time.Minute}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("core transcription returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var out meetingTranscript
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// processMeeting turns a queued recording into a meeting note through the core
// recogniser and model gateway (FTR.NAB.MEM-0003 R1–R5).
func (s *CommStore) processMeeting(ctx context.Context, uid, id uuid.UUID) {
	fail := func(class string, err error) {
		_ = s.asUser(context.WithoutCancel(ctx), uid, func(tx pgx.Tx) error {
			_, e := tx.Exec(context.WithoutCancel(ctx), `UPDATE comm_meetings SET status='failed', error_class=$3, error_text=$4,
				finished_at=now(), updated_at=now() WHERE user_id=$1 AND id=$2 AND status<>'cancelled'`, uid, id, class, clipRunes(err.Error(), 300))
			return e
		})
	}
	var m *Meeting
	if err := s.asUser(ctx, uid, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE comm_meetings SET status='transcribing', started_at=now(), updated_at=now()
			WHERE user_id=$1 AND id=$2 AND status='queued'`, uid, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return badCode(http.StatusConflict, "meeting_not_queued", "not queued")
		}
		m, err = s.getMeeting(ctx, tx, uid, id)
		return err
	}); err != nil {
		return
	}
	tr, err := s.transcribeMeeting(ctx, uid, id, "recording.mp3", m.Language)
	if err != nil {
		fail("asr", err)
		return
	}
	if strings.TrimSpace(tr.Text) == "" {
		fail("asr", fmt.Errorf("no words recognized"))
		return
	}
	settings, err := (&MemoryStore{Pool: s.Pool}).commSettings(ctx)
	if err != nil {
		fail("model", err)
		return
	}
	choice := settings.CompactModel
	if choice == nil {
		choice = settings.Model
	}
	if choice == nil {
		fail("model", fmt.Errorf("the model of the memory is not set"))
		return
	}
	transcript := tr.Text
	if len([]rune(transcript)) > 24000 {
		transcript = string([]rune(transcript)[:24000])
	}
	ans, err := coreChat(ctx, s.CoreURL, s.Secret, choice.ConnectionID, choice.Model, settings.ThinkingOff,
		`Summarize the meeting transcript into JSON only: {"title":"...","summary":"...","topics":["..."]}. Keep decisions and agreements; do not invent facts.`, transcript, true)
	if err != nil {
		fail("model", err)
		return
	}
	var sum meetingSummary
	sText := strings.TrimSpace(ans.Text)
	if i, j := strings.Index(sText, "{"), strings.LastIndex(sText, "}"); i >= 0 && j > i {
		sText = sText[i : j+1]
	}
	if err := json.Unmarshal([]byte(sText), &sum); err != nil || strings.TrimSpace(sum.Title) == "" || strings.TrimSpace(sum.Summary) == "" {
		fail("model", fmt.Errorf("the model answer is not a meeting summary"))
		return
	}
	sum.Title = clipRunes(masked(strings.TrimSpace(sum.Title)), 300)
	sum.Summary = masked(strings.TrimSpace(sum.Summary))
	err = s.asUser(ctx, uid, func(tx pgx.Tx) error {
		var status string
		if err := tx.QueryRow(ctx, `SELECT status FROM comm_meetings WHERE user_id=$1 AND id=$2`, uid, id).Scan(&status); err != nil {
			return err
		}
		if status == "cancelled" {
			return nil
		}
		var noteID uuid.UUID
		day := m.MeetingAt.Format(time.DateOnly)
		if err := tx.QueryRow(ctx, `INSERT INTO comm_notes (user_id, item_id, source, thread_key, day_key, title, summary, first_at, last_at, level, period_from, period_to, days)
			VALUES ($1,$2,'meeting',$3,$4,$5,$6,$7,$7,'meeting',$8,$8,1) RETURNING id`,
			uid, id, "meeting:"+id.String(), day, sum.Title, sum.Summary, m.MeetingAt, m.MeetingAt.Format(time.DateOnly)).Scan(&noteID); err != nil {
			return err
		}
		for _, name := range sum.Topics {
			name = clipRunes(masked(strings.TrimSpace(name)), 80)
			if name == "" {
				continue
			}
			var tid uuid.UUID
			if err := tx.QueryRow(ctx, `INSERT INTO comm_topics (user_id, name, name_key) VALUES ($1,$2,$3)
				ON CONFLICT (user_id, name_key) DO UPDATE SET name=comm_topics.name RETURNING id`, uid, name, looseKey(name)).Scan(&tid); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO comm_note_tags (user_id,note_id,kind,tag_id) VALUES ($1,$2,'topic',$3) ON CONFLICT DO NOTHING`, uid, noteID, tid); err != nil {
				return err
			}
		}
		if err := refreshNotes(ctx, tx, uid, noteID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO comm_settings (user_id, notes_count) VALUES ($1, 1)
			ON CONFLICT (user_id) DO UPDATE SET notes_count=comm_settings.notes_count+1, updated_at=now()`, uid); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE comm_meetings SET status='ready', note_id=$3, title=$4, engine=$5, model=$6,
			duration_seconds=CASE WHEN $7::int > 0 THEN $7::int ELSE duration_seconds END, finished_at=now(), updated_at=now()
			WHERE user_id=$1 AND id=$2`, uid, id, noteID, clipRunes(strings.TrimSpace(sum.Title), 300), tr.Engine, tr.Model, int(tr.Duration))
		return err
	})
	if err != nil {
		fail("model", err)
		return
	}
}
