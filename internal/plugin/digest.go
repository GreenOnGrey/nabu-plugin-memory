package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type digestCommitment struct {
	id        uuid.UUID
	text      string
	direction string
	due       *time.Time
	state     string
	noteID    *uuid.UUID
	noteTitle string
	personID  *uuid.UUID
	person    string
	email     string
	group     string
}

func (d digestCommitment) item(start int) map[string]any {
	var person any
	if d.personID != nil {
		person = map[string]any{"id": *d.personID, "kind": "person", "label": d.person, "email": d.email}
	}
	var due any
	if d.due != nil {
		due = d.due.Format(time.DateOnly)
	}
	var noteID any
	if d.noteID != nil {
		noteID = d.noteID.String()
	}
	return map[string]any{
		"commitmentId": d.id.String(), "text": d.text, "direction": d.direction, "group": d.group,
		"person": person, "topics": []any{}, "due": due, "state": d.state, "noteId": noteID, "url": "",
	}
}

func (s *Server) runDigestJob(w http.ResponseWriter, r *http.Request, in jobRequest) error {
	if in.UserID == nil || *in.UserID == uuid.Nil {
		return bad(http.StatusUnprocessableEntity, "userId is required for memory.digest")
	}
	uid := *in.UserID
	period := "day"
	if len(in.Payload) > 0 {
		var p struct {
			Kind   string `json:"kind"`
			Period string `json:"period"`
		}
		if err := json.Unmarshal(in.Payload, &p); err != nil {
			return bad(http.StatusBadRequest, "payload is invalid JSON")
		}
		if p.Kind == "digest_week" || p.Period == "week" {
			period = "week"
		}
	}
	today := time.Now().UTC().Truncate(24 * time.Hour)
	end := today
	if period == "week" {
		end = today.AddDate(0, 0, (7-int(today.Weekday()))%7)
	}
	all := []digestCommitment{}
	err := s.comm.asUser(r.Context(), uid, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `SELECT c.id, c.text, c.direction, c.due, c.state, c.note_id,
			COALESCE(n.title,''), p.id, COALESCE(NULLIF(p.name,''), p.email, ''), COALESCE(p.email,'')
			FROM commitments c
			LEFT JOIN comm_notes n ON n.user_id=c.user_id AND n.id=c.note_id
			LEFT JOIN comm_people p ON p.user_id=c.user_id AND p.id=c.person_id
			WHERE c.user_id=$1 AND c.state='open' ORDER BY c.due NULLS LAST, c.created_at, c.id`, uid)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var d digestCommitment
			if err := rows.Scan(&d.id, &d.text, &d.direction, &d.due, &d.state, &d.noteID, &d.noteTitle, &d.personID, &d.person, &d.email); err != nil {
				return err
			}
			all = append(all, d)
		}
		return rows.Err()
	})
	if err != nil {
		return err
	}
	groups := map[string][]digestCommitment{}
	for _, c := range all {
		var g string
		switch {
		case c.direction == "subordinate":
			if c.due != nil && c.due.After(end) {
				continue
			}
			if c.due == nil && period != "week" {
				continue
			}
			g = "subordinate"
		case c.due == nil:
			if period != "week" {
				continue
			}
			g = "undated"
		case c.due.After(end):
			continue
		case c.direction == "theirs":
			g = "theirs"
		case c.due.Before(today):
			g = "overdue"
		default:
			g = "due"
		}
		c.group = g
		groups[g] = append(groups[g], c)
	}
	sort.SliceStable(groups["subordinate"], func(i, j int) bool {
		a, b := groups["subordinate"][i].due, groups["subordinate"][j].due
		switch {
		case a == nil:
			return false
		case b == nil:
			return true
		default:
			return a.Before(*b)
		}
	})
	ordered := []digestCommitment{}
	for _, g := range []string{"overdue", "due", "theirs", "undated", "subordinate"} {
		ordered = append(ordered, groups[g]...)
	}
	groupTitles := map[string]string{"overdue": "Overdue", "due": "Today", "theirs": "Owed to me", "undated": "No due date", "subordinate": "Owed by my subordinates"}
	if period == "week" {
		groupTitles["due"] = "This week"
	}
	title := "Daily digest"
	if period == "week" {
		title = "Weekly digest"
	}
	var b strings.Builder
	b.WriteString("**" + title + "**\n")
	items := make([]map[string]any, 0, len(ordered))
	lastGroup := ""
	for i, c := range ordered {
		if c.group != lastGroup {
			lastGroup = c.group
			b.WriteString("\n**" + groupTitles[c.group] + "**\n")
		}
		fmt.Fprintf(&b, "%d. %s", i+1, c.text)
		var tail []string
		if c.person != "" {
			tail = append(tail, c.person)
		}
		if c.due != nil {
			tail = append(tail, "by "+c.due.Format("02.01"))
		}
		if len(tail) > 0 {
			b.WriteString(" — " + strings.Join(tail, ", "))
		}
		b.WriteString("\n")
		items = append(items, c.item(i))
	}
	card, _ := json.Marshal(map[string]any{"type": "digest", "period": period, "items": items})
	if s.cfg.CoreURL == "" || s.cfg.Secret == "" {
		return bad(http.StatusServiceUnavailable, "core message delivery is not configured")
	}
	body, _ := json.Marshal(map[string]any{"userId": uid, "title": title, "text": b.String(), "card": json.RawMessage(card)})
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		strings.TrimRight(s.cfg.CoreURL, "/")+"/internal/v1/plugins/memory/messages", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+s.cfg.Secret)
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return bad(http.StatusBadGateway, "core message delivery: "+err.Error())
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		return bad(http.StatusBadGateway, fmt.Sprintf("core message delivery returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw))))
	}
	writeJSON(w, map[string]any{"result": "ok", "sent": 1, "items": len(items), "period": period})
	return nil
}
