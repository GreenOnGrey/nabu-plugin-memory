package plugin

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// TagList is a person or a topic with its number of days of communication.
type TagList struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Label string `json:"label"`
	Email string `json:"email,omitempty"`
	Days  int    `json:"days"`
	Notes int    `json:"notes"`
}

func clipRunes(s string, max int) string {
	r := []rune(s)
	if len(r) > max {
		return string(r[:max])
	}
	return s
}

func normalizeName(name string) string {
	return clipRunes(strings.Join(strings.Fields(name), " "), 120)
}

func (s *CommStore) TagsHTTP(kind string) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		uid := userID(claimsFrom(r.Context()))
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		limit := 200
		if v := r.URL.Query().Get("limit"); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 50 {
				return bad(http.StatusBadRequest, "limit is between 1 and 50")
			}
			limit = n
		}
		var id *uuid.UUID
		if v := r.URL.Query().Get("id"); v != "" {
			parsed, err := uuid.Parse(v)
			if err != nil {
				return bad(http.StatusBadRequest, "invalid id")
			}
			id = &parsed
		}
		hasEmail := r.URL.Query().Get("hasEmail") == "true"
		out := []TagList{}
		err := s.asUser(r.Context(), uid, func(tx pgx.Tx) error {
			var sql string
			if kind == "person" {
				sql = `SELECT p.id, COALESCE(NULLIF(p.name,''), COALESCE(p.email,'')), COALESCE(p.email,''),
					(SELECT count(DISTINCT d.day) FROM comm_tag_days d WHERE d.user_id=p.user_id AND d.kind='person' AND d.tag_id=p.id) AS days
					FROM comm_people p WHERE p.user_id=$1
					AND ($2='' OR lower(COALESCE(p.name,'')) LIKE '%' || lower($2) || '%' OR lower(COALESCE(p.email,'')) LIKE '%' || lower($2) || '%')
					AND ($4::uuid IS NULL OR p.id=$4) AND (NOT $5 OR COALESCE(p.email,'') <> '')
					ORDER BY 4 DESC, 2 LIMIT $3`
			} else {
				sql = `SELECT p.id, p.name, '',
					(SELECT count(DISTINCT d.day) FROM comm_tag_days d WHERE d.user_id=p.user_id AND d.kind='topic' AND d.tag_id=p.id) AS days
					FROM comm_topics p WHERE p.user_id=$1
					AND ($2='' OR lower(p.name) LIKE '%' || lower($2) || '%')
					AND ($4::uuid IS NULL OR p.id=$4) AND (NOT $5 OR TRUE)
					ORDER BY 4 DESC, 2 LIMIT $3`
			}
			rows, err := tx.Query(r.Context(), sql, uid, q, limit, id, hasEmail)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var tid uuid.UUID
				var t TagList
				if err := rows.Scan(&tid, &t.Label, &t.Email, &t.Days); err != nil {
					return err
				}
				t.ID = tid.String()
				t.Kind = kind
				t.Notes = t.Days
				out = append(out, t)
			}
			return rows.Err()
		})
		if err != nil {
			return err
		}
		writeJSON(w, map[string]any{"items": out})
		return nil
	}
}

func upsertPerson(ctx context.Context, tx pgx.Tx, uid uuid.UUID, email, name string) (uuid.UUID, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	name = normalizeName(name)
	if name != "" {
		var id uuid.UUID
		err := tx.QueryRow(ctx, `SELECT id FROM comm_people WHERE user_id=$1 AND name_key=lower(replace($2,'ё','е')) AND email IS NULL LIMIT 1`, uid, name).Scan(&id)
		if err == nil {
			_, err := tx.Exec(ctx, `UPDATE comm_people SET email=$3, name=COALESCE(NULLIF(name,''), $4) WHERE user_id=$1 AND id=$2`, uid, id, email, name)
			return id, err
		}
		if err != pgx.ErrNoRows {
			return uuid.Nil, err
		}
	}
	var id uuid.UUID
	err := tx.QueryRow(ctx, `INSERT INTO comm_people (user_id, email, name) VALUES ($1,$2,NULLIF($3,''))
		ON CONFLICT (user_id, email) DO UPDATE SET name=COALESCE(NULLIF(comm_people.name,''), EXCLUDED.name) RETURNING id`, uid, email, name).Scan(&id)
	return id, err
}

func upsertPersonNamed(ctx context.Context, tx pgx.Tx, uid uuid.UUID, name string) (uuid.UUID, error) {
	name = normalizeName(name)
	if name == "" {
		return uuid.Nil, bad(http.StatusUnprocessableEntity, "the name is required")
	}
	var id uuid.UUID
	err := tx.QueryRow(ctx, `SELECT id FROM comm_people WHERE user_id=$1 AND name_key=lower(replace($2,'ё','е')) AND email IS NULL ORDER BY id LIMIT 1`, uid, name).Scan(&id)
	if err == nil {
		return id, nil
	}
	if err != pgx.ErrNoRows {
		return uuid.Nil, err
	}
	err = tx.QueryRow(ctx, `INSERT INTO comm_people (user_id, email, name) VALUES ($1, NULL, $2) RETURNING id`, uid, name).Scan(&id)
	return id, err
}

// CreatePersonHTTP serves POST /comm/people (FTR.NAB.MEM-0003 R6).
func (s *CommStore) CreatePersonHTTP(w http.ResponseWriter, r *http.Request) error {
	uid := userID(claimsFrom(r.Context()))
	var in struct {
		Name  string `json:"name"`
		Email string `json:"email"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		return bad(http.StatusBadRequest, "invalid JSON body")
	}
	name := normalizeName(in.Name)
	email := strings.ToLower(strings.TrimSpace(in.Email))
	if name == "" && email == "" {
		return badCode(http.StatusUnprocessableEntity, "invalid_person", "the name or the email is required")
	}
	var tag TagList
	err := s.asUser(r.Context(), uid, func(tx pgx.Tx) error {
		var id uuid.UUID
		var err error
		if email != "" {
			if strings.Contains(email, "@") == false {
				return badCode(http.StatusUnprocessableEntity, "invalid_person", "the email is invalid")
			}
			id, err = upsertPerson(r.Context(), tx, uid, email, name)
		} else {
			id, err = upsertPersonNamed(r.Context(), tx, uid, name)
		}
		if err != nil {
			return err
		}
		tag = TagList{ID: id.String(), Kind: "person"}
		return tx.QueryRow(r.Context(), `SELECT COALESCE(NULLIF(name,''), COALESCE(email,'')), COALESCE(email,'') FROM comm_people WHERE user_id=$1 AND id=$2`, uid, id).
			Scan(&tag.Label, &tag.Email)
	})
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusCreated)
	writeJSON(w, tag)
	return nil
}

type txAdapter struct{ tx pgx.Tx }

func (a txAdapter) QueryRow(sql string, args ...any) pgx.Row {
	return a.tx.QueryRow(context.Background(), sql, args...)
}
func (a txAdapter) Exec(sql string, args ...any) (interface{ RowsAffected() int64 }, error) {
	tag, err := a.tx.Exec(context.Background(), sql, args...)
	return tag, err
}

// RenameTopicHTTP serves PATCH /comm/topics/{id} (FTR.NAB.CMN-0003 R9).
func (s *CommStore) RenameTopicHTTP(w http.ResponseWriter, r *http.Request) error {
	uid := userID(claimsFrom(r.Context()))
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return bad(http.StatusBadRequest, "invalid id")
	}
	var in struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		return bad(http.StatusBadRequest, "invalid JSON body")
	}
	name := strings.Join(strings.Fields(clipRunes(in.Name, 80)), " ")
	if name == "" {
		return badCode(http.StatusUnprocessableEntity, "invalid_topic", "the name is required")
	}
	err = s.asUser(r.Context(), uid, func(tx pgx.Tx) error {
		var other uuid.UUID
		err := tx.QueryRow(r.Context(), `SELECT id FROM comm_topics WHERE user_id=$1 AND lower(replace(name,'ё','е'))=lower(replace($2,'ё','е')) AND id<>$3 LIMIT 1`, uid, name, id).Scan(&other)
		if err == nil {
			return badCode(http.StatusConflict, "topic_exists", "a topic with this name exists: merge the topics instead")
		}
		if err != pgx.ErrNoRows {
			return err
		}
		tag, err := tx.Exec(r.Context(), `UPDATE comm_topics SET name=$3, name_key=lower(replace($3,'ё','е')) WHERE user_id=$1 AND id=$2`, uid, id, name)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return badCode(http.StatusNotFound, "not_found", "topic not found")
		}
		return nil
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// MergeTopicHTTP serves POST /comm/topics/{id}/merge.
func (s *CommStore) MergeTopicHTTP(w http.ResponseWriter, r *http.Request) error {
	uid := userID(claimsFrom(r.Context()))
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return bad(http.StatusBadRequest, "invalid id")
	}
	var in struct {
		Into uuid.UUID `json:"into"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Into == uuid.Nil {
		return bad(http.StatusBadRequest, "into is required")
	}
	if id == in.Into {
		return badCode(http.StatusUnprocessableEntity, "invalid_topic", "a topic cannot be merged into itself")
	}
	err = s.asUser(r.Context(), uid, func(tx pgx.Tx) error {
		var n int
		if err := tx.QueryRow(r.Context(), `SELECT count(*) FROM comm_topics WHERE user_id=$1 AND id IN ($2,$3)`, uid, id, in.Into).Scan(&n); err != nil {
			return err
		}
		if n != 2 {
			return badCode(http.StatusNotFound, "not_found", "topic not found")
		}
		if _, err := tx.Exec(r.Context(), `INSERT INTO comm_note_tags (user_id, note_id, kind, tag_id)
			SELECT user_id, note_id, kind, $3 FROM comm_note_tags WHERE user_id=$1 AND kind='topic' AND tag_id=$2 ON CONFLICT DO NOTHING`, uid, id, in.Into); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `DELETE FROM comm_note_tags WHERE user_id=$1 AND kind='topic' AND tag_id=$2`, uid, id); err != nil {
			return err
		}
		_, err := tx.Exec(r.Context(), `DELETE FROM comm_topics WHERE user_id=$1 AND id=$2`, uid, id)
		return err
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// DeleteTopicHTTP serves DELETE /comm/topics/{id}; notes stay without the topic.
func (s *CommStore) DeleteTopicHTTP(w http.ResponseWriter, r *http.Request) error {
	uid := userID(claimsFrom(r.Context()))
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return bad(http.StatusBadRequest, "invalid id")
	}
	err = s.asUser(r.Context(), uid, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `DELETE FROM comm_note_tags WHERE user_id=$1 AND kind='topic' AND tag_id=$2`, uid, id); err != nil {
			return err
		}
		tag, err := tx.Exec(r.Context(), `DELETE FROM comm_topics WHERE user_id=$1 AND id=$2`, uid, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return badCode(http.StatusNotFound, "not_found", "topic not found")
		}
		return nil
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

type GraphNode struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Label string `json:"label"`
	Days  int    `json:"days"`
	Notes int    `json:"notes"`
	Links int    `json:"links"`
}

type GraphEdge struct {
	A     string `json:"a"`
	B     string `json:"b"`
	Days  int    `json:"days"`
	Notes int    `json:"notes"`
}

// GraphHTTP serves GET /comm/graph: people and topics over the filtered notes.
func (s *CommStore) GraphHTTP(w http.ResponseWriter, r *http.Request) error {
	uid := userID(claimsFrom(r.Context()))
	from := r.URL.Query().Get("from")
	to := r.URL.Query().Get("to")
	source := r.URL.Query().Get("source")
	nodes := []GraphNode{}
	edges := []GraphEdge{}
	err := s.asUser(r.Context(), uid, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `SELECT nt.tag_id::text, nt.kind,
			CASE WHEN nt.kind='person' THEN COALESCE(p.name,p.email,tp.name,'') ELSE tp.name END AS label,
			count(DISTINCT nt.note_id) AS notes
			FROM comm_note_tags nt JOIN comm_notes n ON n.user_id=nt.user_id AND n.id=nt.note_id
			LEFT JOIN comm_people p ON p.id=nt.tag_id AND nt.kind='person'
			LEFT JOIN comm_topics tp ON tp.id=nt.tag_id AND nt.kind='topic'
			WHERE nt.user_id=$1 AND ($2='' OR n.source=$2)
			AND ($3='' OR n.last_at >= $3::timestamptz) AND ($4='' OR n.last_at < $4::timestamptz)
			GROUP BY nt.tag_id, nt.kind, label ORDER BY notes DESC LIMIT 150`, uid, source, from, to)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var n GraphNode
			if err := rows.Scan(&n.ID, &n.Kind, &n.Label, &n.Days); err != nil {
				return err
			}
			n.Notes = n.Days
			nodes = append(nodes, n)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		rows, err = tx.Query(r.Context(), `SELECT a.tag_id::text, b.tag_id::text, count(DISTINCT a.note_id)
			FROM comm_note_tags a JOIN comm_note_tags b ON a.user_id=b.user_id AND a.note_id=b.note_id AND a.tag_id < b.tag_id
			JOIN comm_notes n ON n.user_id=a.user_id AND n.id=a.note_id
			WHERE a.user_id=$1 AND ($2='' OR n.source=$2)
			AND ($3='' OR n.last_at >= $3::timestamptz) AND ($4='' OR n.last_at < $4::timestamptz)
			GROUP BY a.tag_id, b.tag_id ORDER BY 3 DESC LIMIT 600`, uid, source, from, to)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var e GraphEdge
			if err := rows.Scan(&e.A, &e.B, &e.Days); err != nil {
				return err
			}
			e.Notes = e.Days
			edges = append(edges, e)
		}
		return rows.Err()
	})
	if err != nil {
		return err
	}
	links := map[string]int{}
	for _, e := range edges {
		links[e.A]++
		links[e.B]++
	}
	for i := range nodes {
		nodes[i].Links = links[nodes[i].ID]
	}
	writeJSON(w, map[string]any{"nodes": nodes, "edges": edges, "totalNodes": len(nodes), "totalEdges": len(edges)})
	return nil
}
