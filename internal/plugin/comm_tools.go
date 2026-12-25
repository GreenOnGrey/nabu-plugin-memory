package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func mcpSchema(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func commToolDefs() []map[string]any {
	return []map[string]any{
		{
			"name":        "comm_search",
			"description": "Search the notes of the user's work communications (mail threads and chats collected into memory): what was discussed and agreed, with whom and on what topic.",
			"inputSchema": mcpSchema(map[string]any{
				"query":  map[string]any{"type": "string", "description": "What to look for, in the user's words"},
				"person": map[string]any{"type": "string", "description": "A name or an email of a participant"},
				"topic":  map[string]any{"type": "string", "description": "A topic"},
				"source": map[string]any{"type": "string", "description": "A source, e.g. gmail"},
				"from":   map[string]any{"type": "string", "description": "From this date, YYYY-MM-DD"},
				"to":     map[string]any{"type": "string", "description": "Before this date, YYYY-MM-DD"},
				"limit":  map[string]any{"type": "integer", "description": "Up to 20, default 8"},
			}),
		},
		{
			"name":        "commitment_list",
			"description": "List the user's commitments found in their communications: what the user owes (mine), what is owed to the user (theirs) and what the chosen subordinates owe (subordinate), with due days.",
			"inputSchema": mcpSchema(map[string]any{
				"state":     map[string]any{"type": "string", "enum": []string{"open", "closed", "all"}, "description": "Default open"},
				"direction": map[string]any{"type": "string", "enum": []string{"mine", "theirs", "subordinate"}},
				"person":    map[string]any{"type": "string", "description": "A name or an email"},
				"dueBefore": map[string]any{"type": "string", "description": "Due before this date, YYYY-MM-DD"},
			}),
		},
		{
			"name":        "commitment_update",
			"description": "Close, cancel or reopen a commitment of the user, or change its due day. Find the id with commitment_list first; after the change name what you changed.",
			"inputSchema": mcpSchema(map[string]any{
				"id":    map[string]any{"type": "string"},
				"state": map[string]any{"type": "string", "enum": []string{"open", "done", "cancelled"}},
				"due":   map[string]any{"type": "string", "description": "A new due day YYYY-MM-DD, or an empty string for no due day"},
			}, "id"),
		},
		{
			"name":        "commitment_create",
			"description": "Save a new commitment of the user from this conversation: something the user promised to do (mine) or someone promised the user (theirs). Ask the user first unless they asked to remember it.",
			"inputSchema": mcpSchema(map[string]any{
				"text":      map[string]any{"type": "string", "description": "What to do, one sentence"},
				"direction": map[string]any{"type": "string", "enum": []string{"mine", "theirs"}, "description": "mine when the user owes it, theirs when it is owed to the user"},
				"person":    map[string]any{"type": "string", "description": "The other side: a name or an email; omit when there is none"},
				"due":       map[string]any{"type": "string", "description": "The due day YYYY-MM-DD; omit when there is none"},
			}, "text", "direction"),
		},
	}
}

func (s *CommStore) Consented(ctx context.Context, uid uuid.UUID) bool {
	var ok bool
	_ = s.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM comm_settings WHERE user_id=$1 AND consent_at IS NOT NULL)`, uid).Scan(&ok)
	return ok
}

func (s *CommStore) MCPCall(ctx context.Context, uid uuid.UUID, name string, args json.RawMessage) (string, bool) {
	if !s.Consented(ctx, uid) {
		return "the memory of communications is not enabled for the user", true
	}
	switch name {
	case "comm_search":
		return s.mcpCommSearch(ctx, uid, args)
	case "commitment_list":
		return s.mcpCommitmentList(ctx, uid, args)
	case "commitment_update":
		return s.mcpCommitmentUpdate(ctx, uid, args)
	case "commitment_create":
		return s.mcpCommitmentCreate(ctx, uid, args)
	case "comm_topic_find":
		return s.mcpCommTopicFind(ctx, uid, args)
	case "comm_note_save":
		return s.mcpCommNoteSave(ctx, uid, args)
	case "commitment_save":
		return s.mcpCommitmentSave(ctx, uid, args)
	case "commitment_close":
		return s.mcpCommitmentClose(ctx, uid, args)
	}
	return "unknown tool " + name, true
}

func parseDay(v string) (time.Time, error) {
	return time.Parse("2006-01-02", strings.TrimSpace(v))
}

func (s *CommStore) findTagID(ctx context.Context, tx pgx.Tx, uid uuid.UUID, kind, name string) (*uuid.UUID, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, nil
	}
	var id uuid.UUID
	var err error
	if kind == "person" {
		err = tx.QueryRow(ctx, `SELECT id FROM comm_people WHERE user_id=$1
			AND (`+foldE("COALESCE(name,'')")+`=`+foldE("$2")+` OR `+foldE("COALESCE(email,'')")+`=`+foldE("$2")+`) LIMIT 1`, uid, name).Scan(&id)
		if err == pgx.ErrNoRows {
			err = tx.QueryRow(ctx, `SELECT id FROM comm_people WHERE user_id=$1
				AND (`+foldE("COALESCE(name,'')")+` LIKE '%'||`+foldE("$2")+`||'%' OR `+foldE("COALESCE(email,'')")+` LIKE '%'||`+foldE("$2")+`||'%')
				ORDER BY id LIMIT 1`, uid, name).Scan(&id)
		}
	} else {
		err = tx.QueryRow(ctx, `SELECT id FROM comm_topics WHERE user_id=$1 AND `+foldE("name")+`=`+foldE("$2")+` LIMIT 1`, uid, name).Scan(&id)
		if err == pgx.ErrNoRows {
			err = tx.QueryRow(ctx, `SELECT id FROM comm_topics WHERE user_id=$1 AND `+foldE("name")+` LIKE '%'||`+foldE("$2")+`||'%' ORDER BY id LIMIT 1`, uid, name).Scan(&id)
		}
	}
	if err == pgx.ErrNoRows {
		return nil, fmt.Errorf("no %s like %q in the collected communications", kind, name)
	}
	if err != nil {
		return nil, err
	}
	return &id, nil
}

func (s *CommStore) mcpCommSearch(ctx context.Context, uid uuid.UUID, raw json.RawMessage) (string, bool) {
	var in struct {
		Query, Person, Topic, Source, From, To string
		Limit                                  int
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return "invalid arguments", true
	}
	if in.Limit <= 0 || in.Limit > 20 {
		in.Limit = 8
	}
	vec, embModel, semantic := s.queryVector(ctx, uid, in.Query)
	var out strings.Builder
	err := s.asUser(ctx, uid, func(tx pgx.Tx) error {
		args := []any{uid, strings.TrimSpace(in.Query), strings.TrimSpace(in.Source), in.Limit}
		cond := ` AND ($2='' OR n.search_vector @@ plainto_tsquery('simple',$2) OR ` + foldE("n.title") + ` LIKE '%'||` + foldE("$2") + `||'%' OR ` + foldE("n.summary") + ` LIKE '%'||` + foldE("$2") + `||'%')
			AND ($3='' OR n.source=$3)`
		from := `FROM comm_notes n`
		order := `n.last_at DESC, n.id DESC`
		if semantic {
			args = append(args, embModel, vectorLiteral(vec))
			from += fmt.Sprintf(` LEFT JOIN comm_note_vectors v ON v.user_id=n.user_id AND v.note_id=n.id AND v.model=$%d`, len(args)-1)
			cond = ` AND ($2='' OR n.search_vector @@ plainto_tsquery('simple',$2) OR ` + foldE("n.title") + ` LIKE '%'||` + foldE("$2") + `||'%' OR ` + foldE("n.summary") + ` LIKE '%'||` + foldE("$2") + `||'%' OR v.embedding IS NOT NULL)
			AND ($3='' OR n.source=$3)`
			order = fmt.Sprintf(`CASE WHEN $2='' THEN 0 ELSE COALESCE(v.embedding <=> $%d::halfvec, 2) END, n.last_at DESC, n.id DESC`, len(args))
		}
		if pid, err := s.findTagID(ctx, tx, uid, "person", in.Person); err != nil {
			return err
		} else if pid != nil {
			args = append(args, *pid)
			cond += fmt.Sprintf(` AND EXISTS (SELECT 1 FROM comm_note_tags t WHERE t.user_id=n.user_id AND t.note_id=n.id AND t.kind='person' AND t.tag_id=$%d)`, len(args))
		}
		if tid, err := s.findTagID(ctx, tx, uid, "topic", in.Topic); err != nil {
			return err
		} else if tid != nil {
			args = append(args, *tid)
			cond += fmt.Sprintf(` AND EXISTS (SELECT 1 FROM comm_note_tags t WHERE t.user_id=n.user_id AND t.note_id=n.id AND t.kind='topic' AND t.tag_id=$%d)`, len(args))
		}
		if in.From != "" {
			t, err := parseDay(in.From)
			if err != nil {
				return fmt.Errorf("dates are YYYY-MM-DD")
			}
			args = append(args, t)
			cond += fmt.Sprintf(` AND n.last_at >= $%d`, len(args))
		}
		if in.To != "" {
			t, err := parseDay(in.To)
			if err != nil {
				return fmt.Errorf("dates are YYYY-MM-DD")
			}
			args = append(args, t)
			cond += fmt.Sprintf(` AND n.last_at < $%d`, len(args))
		}
		rows, err := tx.Query(ctx, `SELECT n.id, n.title, n.summary, n.source, n.level, COALESCE(n.period_from::text,''), COALESCE(n.period_to::text,''), n.days, n.message_count `+from+` WHERE n.user_id=$1`+cond+` ORDER BY `+order+` LIMIT $4`, args...)
		if err != nil {
			return err
		}
		type noteRow struct {
			id             uuid.UUID
			title, summary string
			source, level  string
			from, to       string
			days, messages int
		}
		var notes []noteRow
		for rows.Next() {
			var n noteRow
			if err := rows.Scan(&n.id, &n.title, &n.summary, &n.source, &n.level, &n.from, &n.to, &n.days, &n.messages); err != nil {
				rows.Close()
				return err
			}
			notes = append(notes, n)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if len(notes) == 0 {
			return nil
		}
		for _, n := range notes {
			fmt.Fprintf(&out, "## %s\n%s %s–%s · %s · days: %d · messages: %d\n", n.title, n.level, n.from, n.to, n.source, n.days, n.messages)
			var people, topics []string
			trows, err := tx.Query(ctx, `SELECT t.kind, COALESCE(p.name, p.email, tp.name, '')
				FROM comm_note_tags t LEFT JOIN comm_people p ON t.kind='person' AND p.id=t.tag_id
				LEFT JOIN comm_topics tp ON t.kind='topic' AND tp.id=t.tag_id
				WHERE t.user_id=$1 AND t.note_id=$2`, uid, n.id)
			if err != nil {
				return err
			}
			for trows.Next() {
				var kind, label string
				if err := trows.Scan(&kind, &label); err != nil {
					trows.Close()
					return err
				}
				if kind == "person" {
					people = append(people, label)
				} else {
					topics = append(topics, label)
				}
			}
			trows.Close()
			if len(people) > 0 {
				out.WriteString("People: " + strings.Join(people, ", ") + "\n")
			}
			if len(topics) > 0 {
				out.WriteString("Topics: " + strings.Join(topics, ", ") + "\n")
			}
			out.WriteString(n.summary + "\n")
			crows, err := tx.Query(ctx, `SELECT id, text, direction, due::text, state FROM commitments WHERE user_id=$1 AND note_id=$2 AND state='open'`, uid, n.id)
			if err != nil {
				return err
			}
			for crows.Next() {
				var cid uuid.UUID
				var text, direction string
				var due *string
				var state string
				if err := crows.Scan(&cid, &text, &direction, &due, &state); err != nil {
					crows.Close()
					return err
				}
				fmt.Fprintf(&out, "Open commitment: [%s] %s — %s, %s\n", cid, text, direction, dueText(due))
			}
			crows.Close()
			out.WriteString("Note: /plugins/memory?tab=comm&note=" + n.id.String() + "\n\n")
		}
		return nil
	})
	if err != nil {
		return err.Error(), true
	}
	if out.Len() == 0 {
		return "No notes found.", false
	}
	return out.String(), false
}

func dueText(due *string) string {
	if due == nil || *due == "" {
		return "no due day"
	}
	return "due " + *due
}

func (s *CommStore) mcpCommitmentList(ctx context.Context, uid uuid.UUID, raw json.RawMessage) (string, bool) {
	var in struct{ State, Direction, Person, DueBefore string }
	if err := json.Unmarshal(raw, &in); err != nil {
		return "invalid arguments", true
	}
	if in.State == "" {
		in.State = "open"
	}
	var out strings.Builder
	err := s.asUser(ctx, uid, func(tx pgx.Tx) error {
		args := []any{uid}
		cond := ``
		switch in.State {
		case "open":
			cond += ` AND c.state='open'`
		case "closed":
			cond += ` AND c.state<>'open'`
		case "all":
		default:
			return fmt.Errorf("state is open, closed or all")
		}
		if in.Direction != "" {
			if in.Direction != "mine" && in.Direction != "theirs" && in.Direction != "subordinate" {
				return fmt.Errorf("direction is mine, theirs or subordinate")
			}
			args = append(args, in.Direction)
			cond += fmt.Sprintf(` AND c.direction=$%d`, len(args))
		}
		if pid, err := s.findTagID(ctx, tx, uid, "person", in.Person); err != nil {
			return err
		} else if pid != nil {
			args = append(args, *pid)
			cond += fmt.Sprintf(` AND c.person_id=$%d`, len(args))
		}
		if in.DueBefore != "" {
			d, err := parseDay(in.DueBefore)
			if err != nil {
				return fmt.Errorf("dueBefore is YYYY-MM-DD")
			}
			args = append(args, d)
			cond += fmt.Sprintf(` AND c.due < $%d`, len(args))
		}
		rows, err := tx.Query(ctx, `SELECT c.id, c.text, c.direction, COALESCE(NULLIF(p.name,''), p.email, ''), c.due::text, c.state, c.closed_by
			FROM commitments c LEFT JOIN comm_people p ON p.id=c.person_id AND p.user_id=c.user_id
			WHERE c.user_id=$1`+cond+` ORDER BY (c.state<>'open'), c.due NULLS LAST, c.created_at, c.id LIMIT 100`, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id uuid.UUID
			var text, direction, person, state string
			var due, closedBy *string
			if err := rows.Scan(&id, &text, &direction, &person, &due, &state, &closedBy); err != nil {
				return err
			}
			line := fmt.Sprintf("- [%s] %s — %s", id, text, direction)
			if person != "" {
				line += ", with " + person
			}
			line += ", " + dueText(due)
			if state != "open" {
				line += fmt.Sprintf(" (%s)", state)
				if closedBy != nil && *closedBy != "" {
					line += " by " + *closedBy
				}
			}
			out.WriteString(line + "\n")
		}
		return rows.Err()
	})
	if err != nil {
		return err.Error(), true
	}
	if out.Len() == 0 {
		return "No commitments.", false
	}
	return out.String(), false
}

func (s *CommStore) mcpCommitmentUpdate(ctx context.Context, uid uuid.UUID, raw json.RawMessage) (string, bool) {
	var in struct {
		ID    string  `json:"id"`
		State *string `json:"state"`
		Due   *string `json:"due"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return "invalid arguments", true
	}
	id, err := uuid.Parse(in.ID)
	if err != nil {
		return "invalid id", true
	}
	if in.State != nil && *in.State != "open" && *in.State != "done" && *in.State != "cancelled" {
		return "state is open, done or cancelled", true
	}
	var due *string
	setDue := in.Due != nil
	if setDue && strings.TrimSpace(*in.Due) != "" {
		if _, err := parseDay(*in.Due); err != nil {
			return "due is YYYY-MM-DD", true
		}
		v := strings.TrimSpace(*in.Due)
		due = &v
	}
	var c Commit
	err = s.asUser(ctx, uid, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `UPDATE commitments SET state=COALESCE($3,state),
			due=CASE WHEN $4 THEN $5::date ELSE due END,
			closed_by=CASE WHEN $3='done' THEN 'agent' WHEN $3 IN ('cancelled','open') THEN NULL ELSE closed_by END,
			closed_at=CASE WHEN $3 IN ('done','cancelled') THEN COALESCE(closed_at,now()) WHEN $3='open' THEN NULL ELSE closed_at END,
			updated_at=now()
			WHERE user_id=$1 AND id=$2
			RETURNING id, note_id, text, direction, due::text, state, closed_by, closed_at, origin, created_at`,
			uid, id, in.State, setDue, due).Scan(&c.ID, &c.NoteID, &c.Text, &c.Direction, &c.Due, &c.State, &c.ClosedBy, &c.ClosedAt, &c.Origin, &c.CreatedAt)
		if err == pgx.ErrNoRows {
			return badCode(404, "not_found", "commitment not found")
		}
		return err
	})
	if err != nil {
		return err.Error(), true
	}
	return fmt.Sprintf("Updated: %s — %s, %s, %s", c.Text, c.Direction, dueText(c.Due), c.State), false
}

func (s *CommStore) mcpCommitmentCreate(ctx context.Context, uid uuid.UUID, raw json.RawMessage) (string, bool) {
	var in struct{ Text, Direction, Person, Due string }
	if err := json.Unmarshal(raw, &in); err != nil {
		return "invalid arguments", true
	}
	text := clipRunes(masked(strings.TrimSpace(in.Text)), 2000)
	if text == "" {
		return "the text is required", true
	}
	if in.Direction != "mine" && in.Direction != "theirs" {
		return "direction is mine or theirs", true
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
		var personID *uuid.UUID
		p := strings.TrimSpace(in.Person)
		if p != "" {
			if strings.Contains(p, "@") {
				pid, err := upsertPerson(ctx, tx, uid, p, "")
				if err != nil {
					return err
				}
				personID = &pid
			} else {
				pid, err := s.findTagID(ctx, tx, uid, "person", p)
				if err != nil {
					// No such person: save a person known only by the name (FTR.NAB.MEM-0003 R6).
					if !strings.Contains(err.Error(), "no person like") {
						return err
					}
				}
				if pid != nil {
					personID = pid
				} else {
					nid, err := upsertPersonNamed(ctx, tx, uid, p)
					if err != nil {
						return err
					}
					personID = &nid
				}
			}
		}
		return tx.QueryRow(ctx, `INSERT INTO commitments (user_id, text, direction, person_id, due, origin)
			VALUES ($1,$2,$3,$4,$5::date,'chat') RETURNING id`, uid, text, in.Direction, personID, due).Scan(&id)
	})
	if err != nil {
		return err.Error(), true
	}
	return fmt.Sprintf("Saved [%s]: %s — %s, %s, open", id, text, in.Direction, dueText(due)), false
}
