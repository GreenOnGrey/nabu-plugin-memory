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
	if r.Method != http.MethodGet {
		return badCode(http.StatusNotImplemented, "meeting_upload_unavailable", "meeting upload is not moved yet")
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
		return nil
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
			text := clipRunes(strings.TrimSpace(it.Text), 2000)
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
