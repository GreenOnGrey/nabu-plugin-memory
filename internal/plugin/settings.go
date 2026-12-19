package plugin

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
)

// CommSettings are the instance settings of the memory of communications
// (FTR.NAB.CMN-0003 R29, FTR.NAB.MEM-0004 R5). thinkingOff is only a toggle;
// the way to switch thinking off belongs to the model connection.
type CommSettings struct {
	Enabled         bool    `json:"enabled"`
	RetentionMonths int     `json:"retentionMonths"`
	RetentionDays   int     `json:"retentionDays,omitempty"`
	MonthlyLimitUSD float64 `json:"monthlyLimitUsd"`
	ThinkingOff     bool    `json:"thinkingOff"`
}

func defaultCommSettings() CommSettings {
	return CommSettings{Enabled: true, RetentionMonths: 12, RetentionDays: 360}
}

func (s *MemoryStore) commSettings(ctx context.Context) (CommSettings, error) {
	st := defaultCommSettings()
	var raw []byte
	err := s.Pool.QueryRow(ctx, `SELECT value FROM plugin_settings WHERE key='comm'`).Scan(&raw)
	if err == pgx.ErrNoRows {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		return st, err
	}
	if st.RetentionMonths <= 0 {
		st.RetentionMonths = 12
	}
	st.RetentionDays = st.RetentionMonths * 30
	return st, nil
}

// GetSettingsHTTP serves GET /settings/comm.
func (s *MemoryStore) GetSettingsHTTP(w http.ResponseWriter, r *http.Request) error {
	st, err := s.commSettings(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, st)
	return nil
}

// PatchSettingsHTTP serves PATCH /settings/comm.
func (s *MemoryStore) PatchSettingsHTTP(w http.ResponseWriter, r *http.Request) error {
	st, err := s.commSettings(r.Context())
	if err != nil {
		return err
	}
	var in struct {
		Enabled         *bool    `json:"enabled"`
		RetentionMonths *int     `json:"retentionMonths"`
		MonthlyLimitUSD *float64 `json:"monthlyLimitUsd"`
		ThinkingOff     *bool    `json:"thinkingOff"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		return bad(http.StatusBadRequest, "invalid JSON body")
	}
	if in.Enabled != nil {
		st.Enabled = *in.Enabled
	}
	if in.RetentionMonths != nil {
		if *in.RetentionMonths < 1 || *in.RetentionMonths > 60 {
			return bad(http.StatusUnprocessableEntity, "retentionMonths is between 1 and 60")
		}
		st.RetentionMonths = *in.RetentionMonths
		st.RetentionDays = st.RetentionMonths * 30
	}
	if in.MonthlyLimitUSD != nil {
		if *in.MonthlyLimitUSD < 0 {
			return bad(http.StatusUnprocessableEntity, "monthlyLimitUsd is not negative")
		}
		st.MonthlyLimitUSD = *in.MonthlyLimitUSD
	}
	if in.ThinkingOff != nil {
		st.ThinkingOff = *in.ThinkingOff
	}
	raw, _ := json.Marshal(st)
	if _, err := s.Pool.Exec(r.Context(), `INSERT INTO plugin_settings (key, value) VALUES ('comm', $1)
		ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value, updated_at=now()`, raw); err != nil {
		return err
	}
	writeJSON(w, st)
	return nil
}

// CommStateHTTP serves GET /comm/state (FTR.NAB.CMN-0003 tech §3.1).
func (s *CommStore) CommStateHTTP(w http.ResponseWriter, r *http.Request) error {
	uid := userID(claimsFrom(r.Context()))
	settings, err := (&MemoryStore{Pool: s.Pool}).commSettings(r.Context())
	if err != nil {
		return err
	}
	var consentAt any
	notes, open := 0, 0
	err = s.asUser(r.Context(), uid, func(tx pgx.Tx) error {
		var at any
		_ = tx.QueryRow(r.Context(), `SELECT consent_at FROM comm_settings WHERE user_id=$1`, uid).Scan(&at)
		consentAt = at
		if err := tx.QueryRow(r.Context(), `SELECT count(*) FROM comm_notes WHERE user_id=$1`, uid).Scan(&notes); err != nil {
			return err
		}
		return tx.QueryRow(r.Context(), `SELECT count(*) FROM commitments WHERE user_id=$1 AND state='open'`, uid).Scan(&open)
	})
	if err != nil {
		return err
	}
	writeJSON(w, map[string]any{
		"allowed": settings.Enabled, "available": settings.Enabled || consentAt != nil,
		"consentAt": consentAt, "retentionMonths": settings.RetentionMonths, "retentionDays": settings.RetentionDays,
		"semantic": false, "sources": []any{}, "collect": map[string]any{"status": "off"},
		"counts":  map[string]int{"notes": notes, "openCommitments": open},
		"compact": map[string]any{"lastAt": nil}, "subordinates": map[string]any{"enabled": false, "count": 0},
		"meetings": map[string]any{"enabled": false, "active": 0, "queued": 0},
	})
	return nil
}

type TagList struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Label string `json:"label"`
	Notes int    `json:"notes"`
}

func (s *CommStore) TagsHTTP(kind string) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		uid := userID(claimsFrom(r.Context()))
		q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
		out := []TagList{}
		err := s.asUser(r.Context(), uid, func(tx pgx.Tx) error {
			table, label, where := "comm_topics", "t.name", "t.name_key"
			if kind == "person" {
				table, label, where = "comm_people", "COALESCE(t.name, t.email)", "lower(COALESCE(t.name, t.email))"
			}
			rows, err := tx.Query(r.Context(), `SELECT t.id, `+label+`, count(nt.note_id)
				FROM `+table+` t LEFT JOIN comm_note_tags nt ON nt.tag_id=t.id AND nt.kind=$2
				WHERE t.user_id=$1 AND ($3='' OR `+where+` LIKE '%' || $3 || '%')
				GROUP BY t.id, `+label+` ORDER BY count(nt.note_id) DESC, `+label+` LIMIT 200`, uid, kind, q)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var t TagList
				if err := rows.Scan(&t.ID, &t.Label, &t.Notes); err != nil {
					return err
				}
				t.Kind = kind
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

type GraphNode struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Label string `json:"label"`
	Notes int    `json:"notes"`
	Links int    `json:"links"`
}

type GraphEdge struct {
	A     string `json:"a"`
	B     string `json:"b"`
	Notes int    `json:"notes"`
}

// GraphHTTP serves GET /comm/graph: an aggregate of people and topics over notes.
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
			if err := rows.Scan(&n.ID, &n.Kind, &n.Label, &n.Notes); err != nil {
				return err
			}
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
			if err := rows.Scan(&e.A, &e.B, &e.Notes); err != nil {
				return err
			}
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
	writeJSON(w, map[string]any{"nodes": nodes, "edges": edges, "totalNodes": len(nodes)})
	return nil
}
