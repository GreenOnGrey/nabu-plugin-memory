package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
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
					AND ($2='' OR ` + foldE("COALESCE(p.name,'')") + ` LIKE '%' || ` + foldE("$2") + ` || '%' OR ` + foldE("COALESCE(p.email,'')") + ` LIKE '%' || ` + foldE("$2") + ` || '%')
					AND ($4::uuid IS NULL OR p.id=$4) AND (NOT $5 OR COALESCE(p.email,'') <> '')
					ORDER BY 4 DESC, 2 LIMIT $3`
			} else {
				sql = `SELECT p.id, p.name, '',
					(SELECT count(DISTINCT d.day) FROM comm_tag_days d WHERE d.user_id=p.user_id AND d.kind='topic' AND d.tag_id=p.id) AS days
					FROM comm_topics p WHERE p.user_id=$1
					AND ($2='' OR ` + foldE("p.name") + ` LIKE '%' || ` + foldE("$2") + ` || '%')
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
		err := tx.QueryRow(ctx, `SELECT id FROM comm_people WHERE user_id=$1 AND name_key=$2 AND email IS NULL LIMIT 1`, uid, personKey(name)).Scan(&id)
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
	err := tx.QueryRow(ctx, `SELECT id FROM comm_people WHERE user_id=$1 AND name_key=$2 AND email IS NULL ORDER BY id LIMIT 1`, uid, personKey(name)).Scan(&id)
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
		key := looseKey(name)
		err := tx.QueryRow(r.Context(), `SELECT id FROM comm_topics WHERE user_id=$1 AND name_key=$2 AND id<>$3 LIMIT 1`, uid, key, id).Scan(&other)
		if err == nil {
			return badCode(http.StatusConflict, "topic_exists", "a topic with this name exists: merge the topics instead")
		}
		if err != pgx.ErrNoRows {
			return err
		}
		tag, err := tx.Exec(r.Context(), `UPDATE comm_topics SET name=$3, name_key=$4 WHERE user_id=$1 AND id=$2`, uid, id, name, key)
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

// GraphHTTP serves GET /comm/graph: people and topics over the filtered records.
func (s *CommStore) GraphHTTP(w http.ResponseWriter, r *http.Request) error {
	uid := userID(claimsFrom(r.Context()))
	f, err := parseNoteFilter(r)
	if err != nil {
		return err
	}
	minLinks := 0
	if v := r.URL.Query().Get("minLinks"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return badCode(http.StatusBadRequest, "invalid_min_links", "minLinks is a non-negative integer")
		}
		minLinks = n
	}
	const maxNodes, perNode, maxEdges = 150, 8, 600
	type pair struct{ a, b string }
	nodes := map[string]*GraphNode{}
	edges := map[pair]int{}
	path := "live"
	if f.person == nil && f.topic == nil && f.q == "" {
		path = "aggregate"
	}
	err = s.asUser(r.Context(), uid, func(tx pgx.Tx) error {
		args := []any{uid}
		var tagSQL, pairSQL string
		if path == "aggregate" {
			cond := ""
			add := func(c string, v any) {
				args = append(args, v)
				cond += " AND " + strings.ReplaceAll(c, "?", fmt.Sprintf("$%d", len(args)))
			}
			if f.source != "" {
				add("d.source = ?", f.source)
			}
			if f.from != nil {
				add("d.day >= (?::timestamptz AT TIME ZONE 'UTC')::date", *f.from)
			}
			if f.to != nil {
				add("d.day <= ((?::timestamptz - interval '1 microsecond') AT TIME ZONE 'UTC')::date", *f.to)
			}
			tagSQL = `SELECT d.kind, d.tag_id, count(DISTINCT d.day) FROM comm_tag_days d WHERE d.user_id = $1` + cond + ` GROUP BY 1, 2`
			pairSQL = `SELECT d.a, d.b, count(DISTINCT d.day) FROM comm_pair_days d WHERE d.user_id = $1` + cond + ` GROUP BY 1, 2`
		} else {
			cond := f.where(&args)
			if f.q != "" {
				args = append(args, f.q)
				qi := len(args)
				cond += fmt.Sprintf(` AND (n.search_vector @@ plainto_tsquery('simple', $%d) OR `+foldE("n.title")+` LIKE '%%' || `+foldE(fmt.Sprintf("$%d", qi))+` || '%%'
					OR `+foldE("n.summary")+` LIKE '%%' || `+foldE(fmt.Sprintf("$%d", qi))+` || '%%')`, qi)
			}
			days := ""
			if f.from != nil {
				args = append(args, *f.from)
				days += fmt.Sprintf(" AND day >= ($%d::timestamptz AT TIME ZONE 'UTC')::date", len(args))
			}
			if f.to != nil {
				args = append(args, *f.to)
				days += fmt.Sprintf(" AND day <= (($%d::timestamptz - interval '1 microsecond') AT TIME ZONE 'UTC')::date", len(args))
			}
			scope := `WITH t AS (SELECT t.kind, t.tag_id, t.note_id FROM comm_note_tags t JOIN comm_notes n ON n.user_id = t.user_id AND n.id = t.note_id
				WHERE t.user_id = $1` + cond + `), d AS (SELECT note_id, day FROM comm_note_days WHERE user_id = $1 AND note_id IN (SELECT note_id FROM t)` + days + `) `
			tagSQL = scope + `SELECT t.kind, t.tag_id, count(DISTINCT d.day) FROM t JOIN d USING (note_id) GROUP BY 1, 2`
			pairSQL = scope + `SELECT a.tag_id, b.tag_id, count(DISTINCT d.day) FROM t a JOIN t b ON a.note_id = b.note_id AND (a.kind, a.tag_id) < (b.kind, b.tag_id)
				JOIN d ON d.note_id = a.note_id GROUP BY 1, 2`
		}
		rows, err := tx.Query(r.Context(), tagSQL, args...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var kind string
			var id uuid.UUID
			var n int
			if err := rows.Scan(&kind, &id, &n); err != nil {
				rows.Close()
				return err
			}
			nodes[id.String()] = &GraphNode{ID: id.String(), Kind: kind, Days: n, Notes: n}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		rows, err = tx.Query(r.Context(), pairSQL, args...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var a, b uuid.UUID
			var n int
			if err := rows.Scan(&a, &b, &n); err != nil {
				rows.Close()
				return err
			}
			edges[pair{a.String(), b.String()}] = n
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		ids := make([]uuid.UUID, 0, len(nodes))
		for id := range nodes {
			if u, err := uuid.Parse(id); err == nil {
				ids = append(ids, u)
			}
		}
		rows, err = tx.Query(r.Context(), `SELECT id, COALESCE(NULLIF(name,''), email) FROM comm_people WHERE user_id = $1 AND id = ANY($2)
			UNION ALL SELECT id, name FROM comm_topics WHERE user_id = $1 AND id = ANY($2)`, uid, ids)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id uuid.UUID
			var label string
			if err := rows.Scan(&id, &label); err != nil {
				return err
			}
			if n := nodes[id.String()]; n != nil {
				n.Label = label
			}
		}
		return rows.Err()
	})
	if err != nil {
		return err
	}
	for p := range edges {
		if a, b := nodes[p.a], nodes[p.b]; a != nil && b != nil {
			a.Links++
			b.Links++
		}
	}
	all := []GraphNode{}
	for _, n := range nodes {
		if n.Links >= minLinks {
			all = append(all, *n)
		}
	}
	sort.Slice(all, func(i, j int) bool {
		a, b := all[i], all[j]
		if a.Links != b.Links {
			return a.Links > b.Links
		}
		if a.Days != b.Days {
			return a.Days > b.Days
		}
		return a.ID < b.ID
	})
	if len(all) > maxNodes {
		all = all[:maxNodes]
	}
	keep := map[string]bool{}
	for _, n := range all {
		keep[n.ID] = true
	}
	between := []GraphEdge{}
	for e := range edges {
		if keep[e.a] && keep[e.b] {
			n := edges[e]
			between = append(between, GraphEdge{A: e.a, B: e.b, Days: n, Notes: n})
		}
	}
	totalEdges := len(between)
	between = capGraphEdges(between, perNode, maxEdges)
	writeJSON(w, map[string]any{"nodes": all, "edges": between, "totalNodes": len(nodes), "totalEdges": totalEdges})
	return nil
}

func capGraphEdges(edges []GraphEdge, perNode, total int) []GraphEdge {
	sort.SliceStable(edges, func(i, j int) bool {
		if edges[i].Days != edges[j].Days {
			return edges[i].Days > edges[j].Days
		}
		if edges[i].A != edges[j].A {
			return edges[i].A < edges[j].A
		}
		return edges[i].B < edges[j].B
	})
	keep := make([]bool, len(edges))
	if perNode > 0 {
		count := map[string]int{}
		for i, e := range edges {
			if count[e.A] < perNode || count[e.B] < perNode {
				keep[i] = true
			}
			count[e.A]++
			count[e.B]++
		}
	} else {
		for i := range keep {
			keep[i] = true
		}
	}
	out := make([]GraphEdge, 0, len(edges))
	for i, e := range edges {
		if keep[i] {
			out = append(out, e)
		}
	}
	if total > 0 && len(out) > total {
		out = out[:total]
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].A != out[j].A {
			return out[i].A < out[j].A
		}
		return out[i].B < out[j].B
	})
	return out
}
