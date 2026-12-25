package plugin

import (
	"encoding/json"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type completeSelection struct {
	Direction string     `json:"direction"`
	PersonID  *uuid.UUID `json:"personId"`
	TopicID   *uuid.UUID `json:"topicId"`
	Q         string     `json:"q"`
}

type completeBody struct {
	completeSelection
	ExpectedCount *int `json:"expectedCount"`
}

func (b *completeBody) where(uid uuid.UUID) (string, []any, error) {
	args := []any{uid}
	cond := ""
	add := func(c string, v any) {
		args = append(args, v)
		cond += " AND " + replaceQuestion(c, len(args))
	}
	if b.Direction != "" {
		ds, err := commitmentDirections(b.Direction)
		if err != nil || len(ds) != 1 {
			return "", nil, badCode(http.StatusUnprocessableEntity, "invalid_direction", "direction is mine, theirs or subordinate")
		}
		add(`c.direction = ?`, ds[0])
	}
	if b.PersonID != nil {
		add(`c.person_id = ?`, *b.PersonID)
	}
	if b.TopicID != nil {
		add(`EXISTS (SELECT 1 FROM comm_note_tags t WHERE t.user_id=c.user_id AND t.note_id=c.note_id AND t.kind='topic' AND t.tag_id = ?)`, *b.TopicID)
	}
	return cond, args, nil
}

func replaceQuestion(c string, n int) string {
	out := ""
	for i := 0; i < len(c); i++ {
		if c[i] == '?' {
			out += "$" + itoa(n)
			continue
		}
		out += string(c[i])
	}
	return out
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func decodeComplete(r *http.Request) (completeBody, error) {
	var in completeBody
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		return in, bad(http.StatusBadRequest, "invalid JSON body")
	}
	return in, nil
}

// CommitmentsCompletePreviewHTTP serves POST /commitments/complete/preview.
func (s *CommStore) CommitmentsCompletePreviewHTTP(w http.ResponseWriter, r *http.Request) error {
	uid := userID(claimsFrom(r.Context()))
	in, err := decodeComplete(r)
	if err != nil {
		return err
	}
	cond, args, err := in.where(uid)
	if err != nil {
		return err
	}
	var count int
	err = s.asUser(r.Context(), uid, func(tx pgx.Tx) error {
		return tx.QueryRow(r.Context(), `SELECT count(*) FROM commitments c WHERE c.user_id=$1 AND c.state='open'`+cond, args...).Scan(&count)
	})
	if err != nil {
		return err
	}
	writeJSON(w, map[string]any{"count": count})
	return nil
}

// CommitmentsCompleteHTTP serves POST /commitments/complete.
func (s *CommStore) CommitmentsCompleteHTTP(w http.ResponseWriter, r *http.Request) error {
	uid := userID(claimsFrom(r.Context()))
	in, err := decodeComplete(r)
	if err != nil {
		return err
	}
	if in.ExpectedCount == nil || *in.ExpectedCount < 0 {
		return badCode(http.StatusUnprocessableEntity, "invalid_request", "expectedCount is required")
	}
	cond, args, err := in.where(uid)
	if err != nil {
		return err
	}
	current := 0
	err = s.asUser(r.Context(), uid, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `SELECT c.id FROM commitments c WHERE c.user_id=$1 AND c.state='open'`+cond+` ORDER BY c.id FOR UPDATE`, args...)
		if err != nil {
			return err
		}
		ids := []uuid.UUID{}
		for rows.Next() {
			var id uuid.UUID
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		current = len(ids)
		if current != *in.ExpectedCount {
			return nil
		}
		if len(ids) == 0 {
			return nil
		}
		_, err = tx.Exec(r.Context(), `UPDATE commitments SET state='done', closed_by='user', closed_at=now(), updated_at=now()
			WHERE user_id=$1 AND id=ANY($2) AND state='open'`, uid, ids)
		return err
	})
	if err != nil {
		return err
	}
	if current != *in.ExpectedCount {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusConflict)
		writeJSON(w, map[string]any{"error": map[string]any{
			"code": "selection_changed", "message": "the selection has changed",
			"details": map[string]any{"currentCount": current}, "currentCount": current,
		}})
		return nil
	}
	writeJSON(w, map[string]any{"completed": current})
	return nil
}
