package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Meeting is a recording of a meeting as the UI shows it (FTR.NAB.MEM-0003 tech §3).
type Meeting struct {
	ID              uuid.UUID       `json:"id"`
	Title           string          `json:"title"`
	Status          string          `json:"status"`
	Position        int             `json:"position"`
	MeetingAt       time.Time       `json:"meetingAt"`
	QueuedAt        time.Time       `json:"queuedAt"`
	StartedAt       *time.Time      `json:"startedAt,omitempty"`
	FinishedAt      *time.Time      `json:"finishedAt,omitempty"`
	DurationSeconds int             `json:"durationSeconds"`
	Language        string          `json:"language"`
	AudioSize       int64           `json:"audioSize"`
	AudioMime       string          `json:"audioMime"`
	Engine          string          `json:"engine,omitempty"`
	Model           string          `json:"model,omitempty"`
	ErrorClass      string          `json:"errorClass,omitempty"`
	NoteID          *uuid.UUID      `json:"noteId,omitempty"`
	Proposals       json.RawMessage `json:"proposals"`
	CostUSD         float64         `json:"costUsd"`
	CreatedAt       time.Time       `json:"createdAt"`
}

const meetingCols = `id, title, status, meeting_at, queued_at, started_at, finished_at, COALESCE(duration_seconds,0),
	language, audio_size, audio_mime, COALESCE(engine,''), COALESCE(model,''), COALESCE(error_class,''), note_id,
	proposals, cost_usd::float8, created_at`

func scanMeeting(row pgx.Row) (*Meeting, error) {
	var m Meeting
	if err := row.Scan(&m.ID, &m.Title, &m.Status, &m.MeetingAt, &m.QueuedAt, &m.StartedAt, &m.FinishedAt, &m.DurationSeconds,
		&m.Language, &m.AudioSize, &m.AudioMime, &m.Engine, &m.Model, &m.ErrorClass, &m.NoteID, &m.Proposals, &m.CostUSD, &m.CreatedAt); err != nil {
		return nil, err
	}
	if len(m.Proposals) == 0 {
		m.Proposals = json.RawMessage(`[]`)
	}
	return &m, nil
}

func (s *CommStore) listMeetings(ctx context.Context, tx pgx.Tx, uid uuid.UUID, status string) ([]Meeting, error) {
	cond := `status IN ('queued','transcribing','summarizing','failed')`
	if status == "all" || status == "" {
		cond = `TRUE`
	} else if status != "active" {
		return nil, badCode(http.StatusBadRequest, "invalid_status", "status is active or all")
	}
	rows, err := tx.Query(ctx, `SELECT `+meetingCols+` FROM comm_meetings WHERE user_id=$1 AND `+cond+` ORDER BY queued_at DESC LIMIT 50`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Meeting{}
	for rows.Next() {
		m, err := scanMeeting(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *m)
	}
	return out, rows.Err()
}

func (s *CommStore) getMeeting(ctx context.Context, tx pgx.Tx, uid, id uuid.UUID) (*Meeting, error) {
	m, err := scanMeeting(tx.QueryRow(ctx, `SELECT `+meetingCols+` FROM comm_meetings WHERE user_id=$1 AND id=$2`, uid, id))
	if err == pgx.ErrNoRows {
		return nil, badCode(http.StatusNotFound, "meeting_not_found", "meeting not found")
	}
	return m, err
}

func (s *CommStore) MeetingsHTTP(w http.ResponseWriter, r *http.Request) error {
	if r.Method == http.MethodPost {
		return s.uploadMeetingHTTP(w, r)
	}
	if r.Method != http.MethodGet {
		return badCode(http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
	}
	uid := userID(claimsFrom(r.Context()))
	var out []Meeting
	err := s.asUser(r.Context(), uid, func(tx pgx.Tx) error {
		var err error
		out, err = s.listMeetings(r.Context(), tx, uid, r.URL.Query().Get("status"))
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(w, map[string]any{"items": out})
	return nil
}

func (s *CommStore) uploadMeetingHTTP(w http.ResponseWriter, r *http.Request) error {
	uid := userID(claimsFrom(r.Context()))
	r.Body = http.MaxBytesReader(w, r.Body, 100<<20)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		return bad(http.StatusBadRequest, "invalid_multipart: send the recording as multipart form field file")
	}
	file, head, err := r.FormFile("file")
	if err != nil {
		return badCode(http.StatusBadRequest, "invalid_file", "the field file is required")
	}
	defer file.Close()
	content, err := io.ReadAll(file)
	if err != nil {
		return err
	}
	if len(content) == 0 {
		return badCode(http.StatusUnprocessableEntity, "invalid_file", "the recording is empty")
	}
	language := strings.ToLower(strings.TrimSpace(r.FormValue("language")))
	if language == "" {
		language = "auto"
	}
	if language != "auto" && language != "ru" && language != "en" {
		return badCode(http.StatusUnprocessableEntity, "meeting_language", "the language of a meeting is ru, en or auto")
	}
	title := clipRunes(strings.Join(strings.Fields(r.FormValue("title")), " "), 300)
	if title == "" {
		base := filepath.Base(head.Filename)
		title = clipRunes(strings.TrimSuffix(base, filepath.Ext(base)), 300)
	}
	if title == "" {
		title = "Meeting"
	}
	at := time.Now().UTC()
	if v := strings.TrimSpace(r.FormValue("meetingAt")); v != "" {
		parsed, err := time.Parse(time.RFC3339, v)
		if err != nil {
			return badCode(http.StatusBadRequest, "invalid_meeting_at", "meetingAt is RFC3339")
		}
		at = parsed
	}
	mimeType := head.Header.Get("Content-Type")
	if mimeType == "" || mimeType == "application/octet-stream" {
		mimeType = mime.TypeByExtension(strings.ToLower(filepath.Ext(head.Filename)))
	}
	if mimeType == "" {
		mimeType = http.DetectContentType(content)
	}
	var m *Meeting
	err = s.asUser(r.Context(), uid, func(tx pgx.Tx) error {
		var id uuid.UUID
		if err := tx.QueryRow(r.Context(), `INSERT INTO comm_meetings (user_id, status, title, meeting_at, language, audio_path, audio_mime, audio_size)
			VALUES ($1,'queued',$2,$3,$4,'db',$5,$6) RETURNING id`, uid, title, at, language, mimeType, int64(len(content))).Scan(&id); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `UPDATE comm_meetings SET audio_path=$3 WHERE user_id=$1 AND id=$2`, uid, id, "meetings/"+id.String()+"/recording"); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `INSERT INTO comm_meeting_audio (user_id, meeting_id, content) VALUES ($1,$2,$3)`, uid, id, content); err != nil {
			return err
		}
		var err error
		m, err = s.getMeeting(r.Context(), tx, uid, id)
		return err
	})
	if err != nil {
		return err
	}
	if s.CoreURL != "" && s.Secret != "" {
		go s.processMeeting(context.Background(), uid, m.ID)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusAccepted)
	writeJSON(w, map[string]any{"meeting": m})
	return nil
}

// MeetingAudioHTTP serves the recording of a meeting for the player.
func (s *CommStore) MeetingAudioHTTP(w http.ResponseWriter, r *http.Request) error {
	uid := userID(claimsFrom(r.Context()))
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return bad(http.StatusBadRequest, "invalid id")
	}
	var content []byte
	var mimeType string
	err = s.asUser(r.Context(), uid, func(tx pgx.Tx) error {
		return tx.QueryRow(r.Context(), `SELECT a.content, m.audio_mime FROM comm_meeting_audio a
			JOIN comm_meetings m ON m.user_id=a.user_id AND m.id=a.meeting_id
			WHERE a.user_id=$1 AND a.meeting_id=$2`, uid, id).Scan(&content, &mimeType)
	})
	if err == pgx.ErrNoRows {
		return badCode(http.StatusNotFound, "meeting_not_found", "recording not found")
	}
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", mimeType)
	http.ServeContent(w, r, id.String(), time.Now(), bytes.NewReader(content))
	return nil
}

func (s *CommStore) MeetingHTTP(w http.ResponseWriter, r *http.Request) error {
	uid := userID(claimsFrom(r.Context()))
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return bad(http.StatusBadRequest, "invalid id")
	}
	var m *Meeting
	err = s.asUser(r.Context(), uid, func(tx pgx.Tx) error {
		var err error
		m, err = s.getMeeting(r.Context(), tx, uid, id)
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(w, m)
	return nil
}

func (s *CommStore) CancelMeetingHTTP(w http.ResponseWriter, r *http.Request) error {
	uid := userID(claimsFrom(r.Context()))
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return bad(http.StatusBadRequest, "invalid id")
	}
	err = s.asUser(r.Context(), uid, func(tx pgx.Tx) error {
		tag, err := tx.Exec(r.Context(), `UPDATE comm_meetings SET status='cancelled', finished_at=now(), updated_at=now()
			WHERE user_id=$1 AND id=$2 AND status IN ('queued','transcribing','summarizing')`, uid, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			if _, err := s.getMeeting(r.Context(), tx, uid, id); err != nil {
				return err
			}
			return badCode(http.StatusConflict, "meeting_not_active", "the meeting is not queued or running")
		}
		_, err = tx.Exec(r.Context(), `DELETE FROM comm_meeting_audio WHERE user_id=$1 AND meeting_id=$2`, uid, id)
		return err
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *CommStore) RetryMeetingHTTP(w http.ResponseWriter, r *http.Request) error {
	uid := userID(claimsFrom(r.Context()))
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return bad(http.StatusBadRequest, "invalid id")
	}
	var m *Meeting
	err = s.asUser(r.Context(), uid, func(tx pgx.Tx) error {
		tag, err := tx.Exec(r.Context(), `UPDATE comm_meetings SET status='queued', error_class=NULL, error_text=NULL,
			started_at=NULL, finished_at=NULL, available_at=now(), updated_at=now()
			WHERE user_id=$1 AND id=$2 AND status='failed'`, uid, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			if _, err := s.getMeeting(r.Context(), tx, uid, id); err != nil {
				return err
			}
			return badCode(http.StatusConflict, "meeting_not_failed", "only a failed meeting can be retried")
		}
		m, err = s.getMeeting(r.Context(), tx, uid, id)
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(w, m)
	return nil
}

type confirmItem struct {
	ProposalIndex int        `json:"proposalIndex"`
	Text          string     `json:"text"`
	Owe           string     `json:"owe"`
	PersonID      *uuid.UUID `json:"personId"`
	PersonName    string     `json:"personName"`
	Due           *string    `json:"due"`
}

func (s *CommStore) ConfirmMeetingCommitmentsHTTP(w http.ResponseWriter, r *http.Request) error {
	uid := userID(claimsFrom(r.Context()))
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return bad(http.StatusBadRequest, "invalid id")
	}
	var in struct {
		Items []confirmItem `json:"items"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		return bad(http.StatusBadRequest, "invalid JSON body")
	}
	var out *Meeting
	err = s.asUser(r.Context(), uid, func(tx pgx.Tx) error {
		m, err := s.getMeeting(r.Context(), tx, uid, id)
		if err != nil {
			return err
		}
		if len(in.Items) > 0 && m.NoteID == nil {
			return badCode(http.StatusConflict, "meeting_not_ready", "the meeting has no note yet")
		}
		for _, it := range in.Items {
			text := clipRunes(masked(strings.TrimSpace(it.Text)), 2000)
			if text == "" {
				return badCode(http.StatusUnprocessableEntity, "invalid_commitment", "the text is required")
			}
			if it.Owe != "mine" && it.Owe != "person" {
				return badCode(http.StatusUnprocessableEntity, "invalid_owe", "owe is mine or person")
			}
			direction := "theirs"
			if it.Owe == "mine" {
				direction = "mine"
			}
			var personID *uuid.UUID
			if it.Owe == "person" {
				if it.PersonID != nil {
					var exists bool
					if err := tx.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM comm_people WHERE user_id=$1 AND id=$2)`, uid, *it.PersonID).Scan(&exists); err != nil {
						return err
					}
					if !exists {
						return badCode(http.StatusUnprocessableEntity, "invalid_person", "the person is not in the memory")
					}
					personID = it.PersonID
				} else if pn := strings.TrimSpace(it.PersonName); pn != "" {
					var pid uuid.UUID
					if strings.Contains(pn, "@") {
						pid, err = upsertPerson(r.Context(), tx, uid, pn, "")
					} else {
						pid, err = upsertPersonNamed(r.Context(), tx, uid, pn)
					}
					if err != nil {
						return err
					}
					personID = &pid
				}
			}
			var due *string
			if it.Due != nil && strings.TrimSpace(*it.Due) != "" {
				v := strings.TrimSpace(*it.Due)
				if _, err := time.Parse("2006-01-02", v); err != nil {
					return badCode(http.StatusUnprocessableEntity, "invalid_due", "due is a date")
				}
				due = &v
			}
			if _, err := tx.Exec(r.Context(), `INSERT INTO commitments (user_id, note_id, text, direction, person_id, due, origin)
				VALUES ($1,$2,$3,$4,$5,$6::date,'meeting')`, uid, m.NoteID, text, direction, personID, due); err != nil {
				return err
			}
		}
		out, err = s.getMeeting(r.Context(), tx, uid, id)
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(w, out)
	return nil
}
