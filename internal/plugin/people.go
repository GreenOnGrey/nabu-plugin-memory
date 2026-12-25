package plugin

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// PersonTopic is one topic of a person with the number of notes and the last mention.
type PersonTopic struct {
	ID     uuid.UUID `json:"id"`
	Name   string    `json:"name"`
	Count  int       `json:"count"`
	LastAt time.Time `json:"lastAt"`
}

// PersonSummary is a row of the People tab.
type PersonSummary struct {
	ID           uuid.UUID     `json:"id"`
	Name         string        `json:"name"`
	PrimaryEmail string        `json:"primaryEmail,omitempty"`
	LastAt       time.Time     `json:"lastAt"`
	Topics       []PersonTopic `json:"topics"`
}

type peoplePage struct {
	Items      []PersonSummary `json:"items"`
	NextCursor *string         `json:"nextCursor"`
}

// PersonReview is the state of the communication review shown in the card.
type PersonReview struct {
	Status               string     `json:"status"`
	Summary              string     `json:"summary,omitempty"`
	UpdatedAt            *time.Time `json:"updatedAt,omitempty"`
	Error                string     `json:"error,omitempty"`
	CanRefresh           bool       `json:"canRefresh"`
	RefreshBlockedReason string     `json:"refreshBlockedReason,omitempty"`
}

type personCounts struct {
	Notes       int `json:"notes"`
	Topics      int `json:"topics"`
	Commitments int `json:"commitments"`
	Emails      int `json:"emails"`
}

// SimilarPerson is a merge candidate with the explainable reason.
type SimilarPerson struct {
	Person struct {
		ID           uuid.UUID `json:"id"`
		Name         string    `json:"name"`
		PrimaryEmail string    `json:"primaryEmail,omitempty"`
	} `json:"person"`
	Reason string        `json:"reason"`
	Counts *personCounts `json:"counts,omitempty"`
}

// PersonDetail is the right-hand card of one person.
type PersonDetail struct {
	ID          uuid.UUID       `json:"id"`
	Name        string          `json:"name"`
	Emails      []string        `json:"emails"`
	LastAt      *time.Time      `json:"lastAt,omitempty"`
	Topics      []PersonTopic   `json:"topics"`
	Review      PersonReview    `json:"review"`
	Suggestions []SimilarPerson `json:"suggestions"`
	Counts      personCounts    `json:"counts"`
}

type personCursor struct {
	LastAt time.Time `json:"lastAt"`
	ID     uuid.UUID `json:"id"`
}

func encodePersonCursor(t time.Time, id uuid.UUID) string {
	raw, _ := json.Marshal(personCursor{LastAt: t, ID: id})
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodePersonCursor(raw string) (*personCursor, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return nil, badCode(http.StatusUnprocessableEntity, "invalid_cursor", "cursor is invalid")
	}
	var c personCursor
	if err := json.Unmarshal(b, &c); err != nil || c.ID == uuid.Nil || c.LastAt.IsZero() {
		return nil, badCode(http.StatusUnprocessableEntity, "invalid_cursor", "cursor is invalid")
	}
	return &c, nil
}

func foldPerson(s string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(s)), "ё", "е")
}

func personWords(name string) []string {
	name = foldPerson(name)
	fields := strings.FieldsFunc(name, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	out := make([]string, 0, len(fields))
	for _, w := range fields {
		if w != "" {
			out = append(out, w)
		}
	}
	return out
}

func fullNameKey(name string) string {
	w := personWords(name)
	sort.Strings(w)
	return strings.Join(w, " ")
}

type personComparable struct {
	ID         uuid.UUID
	Name       string
	Words      []string
	WordSet    map[string]bool
	Full       string
	Emails     map[string]bool
	LocalParts map[string]bool
}

var genericEmailParts = map[string]bool{
	"info": true, "mail": true, "admin": true, "support": true, "sales": true,
	"hr": true, "office": true, "noreply": true, "no-reply": true,
}

func buildComparable(id uuid.UUID, name string, emails []string) personComparable {
	c := personComparable{ID: id, Name: name, Words: personWords(name), WordSet: map[string]bool{},
		Full: fullNameKey(name), Emails: map[string]bool{}, LocalParts: map[string]bool{}}
	for _, w := range c.Words {
		c.WordSet[w] = true
	}
	for _, e := range emails {
		e = foldPerson(e)
		if e == "" {
			continue
		}
		c.Emails[e] = true
		if i := strings.IndexByte(e, '@'); i > 0 {
			local := e[:i]
			if len([]rune(local)) >= 4 && !genericEmailParts[local] {
				c.LocalParts[local] = true
			}
		}
	}
	return c
}

// initialsKeys gives, for every token treated as a surname, the surname and
// the initials of the other tokens: "Иванов Иван Петрович" gives "иванов:ип"
// and "иванов:и" (a single given name is a compatible prefix of two initials).
func initialsKeys(words []string) map[string][]string {
	out := map[string][]string{}
	for i, surname := range words {
		var letters []string
		for j, w := range words {
			if i == j || w == "" {
				continue
			}
			rs := []rune(w)
			letters = append(letters, string(rs[0]))
		}
		if len(letters) == 0 {
			continue
		}
		sort.Strings(letters)
		out[surname] = append(out[surname], strings.Join(letters, ""))
	}
	return out
}

func compatibleInitials(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	ra, rb := []rune(a), []rune(b)
	if ra[0] != rb[0] {
		return false
	}
	return strings.HasPrefix(a, b) || strings.HasPrefix(b, a)
}

func similarReason(a, b personComparable) (string, bool) {
	if a.ID == b.ID {
		return "", false
	}
	for e := range a.Emails {
		if b.Emails[e] {
			return "same_email", true
		}
	}
	if a.Full != "" && a.Full == b.Full {
		return "same_name", true
	}
	ia, ib := initialsKeys(a.Words), initialsKeys(b.Words)
	for surname, xs := range ia {
		ys, ok := ib[surname]
		if !ok {
			continue
		}
		for _, x := range xs {
			for _, y := range ys {
				if compatibleInitials(x, y) {
					return "same_initials", true
				}
			}
		}
	}
	sharedWord := false
	for w := range a.WordSet {
		if b.WordSet[w] {
			sharedWord = true
			break
		}
	}
	if sharedWord {
		for lp := range a.LocalParts {
			if b.LocalParts[lp] {
				return "same_email_part", true
			}
		}
	}
	return "", false
}

func reasonRank(r string) int {
	switch r {
	case "same_email":
		return 0
	case "same_name":
		return 1
	case "same_initials":
		return 2
	case "same_email_part":
		return 3
	}
	return 9
}

func (s *CommStore) loadPersonEmails(ctx context.Context, tx pgx.Tx, uid, pid uuid.UUID) ([]string, error) {
	rows, err := tx.Query(ctx, `SELECT value FROM comm_person_identities
		WHERE user_id=$1 AND person_id=$2 AND kind='email' ORDER BY created_at, value`, uid, pid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		var legacy string
		_ = tx.QueryRow(ctx, `SELECT COALESCE(email,'') FROM comm_people WHERE user_id=$1 AND id=$2`, uid, pid).Scan(&legacy)
		if strings.TrimSpace(legacy) != "" {
			out = append(out, legacy)
		}
	}
	return out, nil
}

func (s *CommStore) personTopics(ctx context.Context, tx pgx.Tx, uid, pid uuid.UUID) ([]PersonTopic, error) {
	rows, err := tx.Query(ctx, `
		SELECT tp.id, tp.name, count(DISTINCT n.id), max(n.last_at)
		FROM comm_note_tags t
		JOIN comm_notes n ON n.user_id=t.user_id AND n.id=t.note_id
		JOIN comm_note_tags tt ON tt.user_id=n.user_id AND tt.note_id=n.id AND tt.kind='topic'
		JOIN comm_topics tp ON tp.user_id=tt.user_id AND tp.id=tt.tag_id
		WHERE t.user_id=$1 AND t.kind='person' AND t.tag_id=$2
		GROUP BY tp.id, tp.name
		ORDER BY max(n.last_at) DESC, tp.name`, uid, pid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PersonTopic{}
	for rows.Next() {
		var t PersonTopic
		if err := rows.Scan(&t.ID, &t.Name, &t.Count, &t.LastAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func personTopicRows(ctx context.Context, tx pgx.Tx, uid uuid.UUID, ids []uuid.UUID) (map[uuid.UUID][]PersonTopic, error) {
	out := map[uuid.UUID][]PersonTopic{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := tx.Query(ctx, `
		SELECT x.person_id, tp.id, tp.name, count(DISTINCT x.note_id), max(x.last_at)
		FROM (
			SELECT t.tag_id AS person_id, t.note_id, n.last_at
			FROM comm_note_tags t JOIN comm_notes n ON n.user_id=t.user_id AND n.id=t.note_id
			WHERE t.user_id=$1 AND t.kind='person' AND t.tag_id=ANY($2)
		) x
		JOIN comm_note_tags tt ON tt.user_id=$1 AND tt.note_id=x.note_id AND tt.kind='topic'
		JOIN comm_topics tp ON tp.user_id=$1 AND tp.id=tt.tag_id
		GROUP BY x.person_id, tp.id, tp.name
		ORDER BY x.person_id, max(x.last_at) DESC, tp.name`, uid, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var pid uuid.UUID
		var t PersonTopic
		if err := rows.Scan(&pid, &t.ID, &t.Name, &t.Count, &t.LastAt); err != nil {
			return nil, err
		}
		if len(out[pid]) < 5 {
			out[pid] = append(out[pid], t)
		}
	}
	return out, rows.Err()
}

// PeopleHTTP serves GET /people.
func (s *CommStore) PeopleHTTP(w http.ResponseWriter, r *http.Request) error {
	uid := userID(claimsFrom(r.Context()))
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len([]rune(q)) > 200 {
		return badCode(http.StatusUnprocessableEntity, "invalid_query", "q is longer than 200 characters")
	}
	limit, err := queryInt(r, "limit", 50, 1, 100)
	if err != nil {
		return err
	}
	cur, err := decodePersonCursor(r.URL.Query().Get("cursor"))
	if err != nil {
		return err
	}
	out := peoplePage{Items: []PersonSummary{}}
	err = s.asUser(r.Context(), uid, func(tx pgx.Tx) error {
		var curAt *time.Time
		var curID *uuid.UUID
		if cur != nil {
			curAt, curID = &cur.LastAt, &cur.ID
		}
		rows, err := tx.Query(r.Context(), `
			WITH agg AS (
				SELECT p.id, COALESCE(NULLIF(p.name,''), p.name, COALESCE(p.email,''), '') AS name,
					COALESCE((SELECT i.value FROM comm_person_identities i
						WHERE i.user_id=p.user_id AND i.person_id=p.id AND i.kind='email'
						ORDER BY i.created_at, i.value LIMIT 1), COALESCE(p.email,'')) AS email,
					max(n.last_at) AS last_at
				FROM comm_people p
				JOIN comm_note_tags t ON t.user_id=p.user_id AND t.kind='person' AND t.tag_id=p.id
				JOIN comm_notes n ON n.user_id=t.user_id AND n.id=t.note_id
				WHERE p.user_id=$1
				  AND ($2='' OR `+foldE("COALESCE(p.name,'')")+` LIKE '%'||`+foldE("$2")+`||'%'
				       OR `+foldE("COALESCE(p.email,'')")+` LIKE '%'||`+foldE("$2")+`||'%'
				       OR EXISTS (SELECT 1 FROM comm_person_identities i WHERE i.user_id=p.user_id AND i.person_id=p.id AND i.kind='email' AND `+foldE("i.value")+` LIKE '%'||`+foldE("$2")+`||'%'))
				GROUP BY p.id, p.name, p.email
			)
			SELECT id, name, email, last_at FROM agg
			WHERE ($4::timestamptz IS NULL OR (last_at, id) < ($4, $5::uuid))
			ORDER BY last_at DESC, id DESC LIMIT $3`, uid, q, limit+1, curAt, curID)
		if err != nil {
			return err
		}
		var summaries []PersonSummary
		for rows.Next() {
			var p PersonSummary
			if err := rows.Scan(&p.ID, &p.Name, &p.PrimaryEmail, &p.LastAt); err != nil {
				rows.Close()
				return err
			}
			p.Topics = []PersonTopic{}
			summaries = append(summaries, p)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if len(summaries) > limit {
			summaries = summaries[:limit]
			last := summaries[len(summaries)-1]
			next := encodePersonCursor(last.LastAt, last.ID)
			out.NextCursor = &next
		}
		ids := make([]uuid.UUID, len(summaries))
		for i := range summaries {
			ids[i] = summaries[i].ID
		}
		topics, err := personTopicRows(r.Context(), tx, uid, ids)
		if err != nil {
			return err
		}
		for i := range summaries {
			if t := topics[summaries[i].ID]; t != nil {
				summaries[i].Topics = t
			}
		}
		out.Items = summaries
		return nil
	})
	if err != nil {
		return err
	}
	writeJSON(w, out)
	return nil
}

func (s *CommStore) adminSettings(ctx context.Context) (CommSettings, error) {
	return (&MemoryStore{Pool: s.Pool}).commSettings(ctx)
}

func (s *CommStore) personDetailTx(ctx context.Context, tx pgx.Tx, uid, pid uuid.UUID, settings CommSettings) (*PersonDetail, error) {
	var d PersonDetail
	var legacyEmail string
	err := tx.QueryRow(ctx, `SELECT id, COALESCE(NULLIF(name,''), COALESCE(email,''), ''), COALESCE(email,'')
		FROM comm_people WHERE user_id=$1 AND id=$2`, uid, pid).Scan(&d.ID, &d.Name, &legacyEmail)
	if err == pgx.ErrNoRows {
		return nil, badCode(http.StatusNotFound, "not_found", "person not found")
	}
	if err != nil {
		return nil, err
	}
	d.Emails, err = s.loadPersonEmails(ctx, tx, uid, pid)
	if err != nil {
		return nil, err
	}
	if len(d.Emails) == 0 && strings.TrimSpace(legacyEmail) != "" {
		d.Emails = []string{legacyEmail}
	}
	var lastAt *time.Time
	if err := tx.QueryRow(ctx, `SELECT max(n.last_at) FROM comm_note_tags t
		JOIN comm_notes n ON n.user_id=t.user_id AND n.id=t.note_id
		WHERE t.user_id=$1 AND t.kind='person' AND t.tag_id=$2`, uid, pid).Scan(&lastAt); err != nil {
		return nil, err
	}
	d.LastAt = lastAt
	d.Topics, err = s.personTopics(ctx, tx, uid, pid)
	if err != nil {
		return nil, err
	}
	d.Review = PersonReview{Status: "none"}
	var summary, status, errText *string
	var generated *time.Time
	err = tx.QueryRow(ctx, `SELECT summary, status, error_text, generated_at FROM comm_person_reviews
		WHERE user_id=$1 AND person_id=$2`, uid, pid).Scan(&summary, &status, &errText, &generated)
	if err == nil {
		d.Review.Status = *status
		if summary != nil {
			d.Review.Summary = *summary
		}
		if errText != nil {
			d.Review.Error = *errText
		}
		d.Review.UpdatedAt = generated
	} else if err != pgx.ErrNoRows {
		return nil, err
	}
	d.Review.CanRefresh = settings.Enabled && settings.Model != nil
	if !settings.Enabled {
		d.Review.RefreshBlockedReason = "comm_disabled"
	} else if settings.Model == nil {
		d.Review.RefreshBlockedReason = "model_not_configured"
	}
	suggestions, err := s.similarPeopleTx(ctx, tx, uid, d.Name, d.Emails, pid)
	if err != nil {
		return nil, err
	}
	d.Suggestions = suggestions
	d.Counts, err = s.personCountsTx(ctx, tx, uid, pid)
	if err != nil {
		return nil, err
	}
	return &d, nil
}

func (s *CommStore) similarPeopleTx(ctx context.Context, tx pgx.Tx, uid uuid.UUID, name string, emails []string, self uuid.UUID) ([]SimilarPerson, error) {
	me := buildComparable(self, name, emails)
	rows, err := tx.Query(ctx, `SELECT p.id, COALESCE(NULLIF(p.name,''), COALESCE(p.email,''), ''),
		COALESCE((SELECT i.value FROM comm_person_identities i WHERE i.user_id=p.user_id AND i.person_id=p.id AND i.kind='email' ORDER BY i.created_at, i.value LIMIT 1), COALESCE(p.email,''))
		FROM comm_people p WHERE p.user_id=$1 ORDER BY p.name`, uid)
	if err != nil {
		return nil, err
	}
	type row struct {
		id    uuid.UUID
		name  string
		email string
	}
	var all []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.name, &r.email); err != nil {
			rows.Close()
			return nil, err
		}
		if r.id != self {
			all = append(all, r)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	type cand struct {
		id     uuid.UUID
		name   string
		email  string
		reason string
	}
	var cands []cand
	for _, r := range all {
		es, err := s.loadPersonEmails(ctx, tx, uid, r.id)
		if err != nil {
			return nil, err
		}
		if reason, ok := similarReason(me, buildComparable(r.id, r.name, es)); ok {
			cands = append(cands, cand{r.id, r.name, r.email, reason})
		}
	}
	sort.SliceStable(cands, func(i, j int) bool {
		if reasonRank(cands[i].reason) != reasonRank(cands[j].reason) {
			return reasonRank(cands[i].reason) < reasonRank(cands[j].reason)
		}
		return strings.ToLower(cands[i].name) < strings.ToLower(cands[j].name)
	})
	out := make([]SimilarPerson, 0, len(cands))
	for _, c := range cands {
		var sp SimilarPerson
		sp.Person.ID, sp.Person.Name, sp.Person.PrimaryEmail = c.id, c.name, c.email
		sp.Reason = c.reason
		counts, err := s.personCountsTx(ctx, tx, uid, c.id)
		if err != nil {
			return nil, err
		}
		sp.Counts = &counts
		out = append(out, sp)
	}
	return out, nil
}

func (s *CommStore) personCountsTx(ctx context.Context, tx pgx.Tx, uid, pid uuid.UUID) (personCounts, error) {
	var c personCounts
	if err := tx.QueryRow(ctx, `SELECT count(DISTINCT note_id) FROM comm_note_tags
		WHERE user_id=$1 AND kind='person' AND tag_id=$2`, uid, pid).Scan(&c.Notes); err != nil {
		return c, err
	}
	if err := tx.QueryRow(ctx, `SELECT count(DISTINCT tt.tag_id) FROM comm_note_tags t
		JOIN comm_note_tags tt ON tt.user_id=t.user_id AND tt.note_id=t.note_id AND tt.kind='topic'
		WHERE t.user_id=$1 AND t.kind='person' AND t.tag_id=$2`, uid, pid).Scan(&c.Topics); err != nil {
		return c, err
	}
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM commitments WHERE user_id=$1 AND person_id=$2`, uid, pid).Scan(&c.Commitments); err != nil {
		return c, err
	}
	es, err := s.loadPersonEmails(ctx, tx, uid, pid)
	if err != nil {
		return c, err
	}
	c.Emails = len(es)
	return c, nil
}

// PersonHTTP serves GET /people/{id}.
func (s *CommStore) PersonHTTP(w http.ResponseWriter, r *http.Request) error {
	uid := userID(claimsFrom(r.Context()))
	pid, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return bad(http.StatusBadRequest, "invalid id")
	}
	settings, err := s.adminSettings(r.Context())
	if err != nil {
		return err
	}
	var d *PersonDetail
	err = s.asUser(r.Context(), uid, func(tx pgx.Tx) error {
		var e error
		d, e = s.personDetailTx(r.Context(), tx, uid, pid, settings)
		return e
	})
	if err != nil {
		return err
	}
	writeJSON(w, d)
	return nil
}

// PatchPersonHTTP serves PATCH /people/{id}: only the display name is editable.
func (s *CommStore) PatchPersonHTTP(w http.ResponseWriter, r *http.Request) error {
	uid := userID(claimsFrom(r.Context()))
	pid, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return bad(http.StatusBadRequest, "invalid id")
	}
	var in struct {
		Name *string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Name == nil {
		return badCode(http.StatusUnprocessableEntity, "invalid_name", "name is required")
	}
	name := strings.Join(strings.Fields(*in.Name), " ")
	if name == "" || len([]rune(name)) > 200 {
		return badCode(http.StatusUnprocessableEntity, "invalid_name", "name must be 1 to 200 characters")
	}
	settings, err := s.adminSettings(r.Context())
	if err != nil {
		return err
	}
	var d *PersonDetail
	err = s.asUser(r.Context(), uid, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `SELECT pg_advisory_xact_lock(hashtext($1 || ':people'))`, uid.String()); err != nil {
			return err
		}
		tag, err := tx.Exec(r.Context(), `UPDATE comm_people SET name=$3 WHERE user_id=$1 AND id=$2`, uid, pid, name)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return badCode(http.StatusNotFound, "not_found", "person not found")
		}
		d, err = s.personDetailTx(r.Context(), tx, uid, pid, settings)
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(w, d)
	return nil
}

// MergePersonHTTP serves POST /people/{id}/merge: {id} survives, otherId joins it.
func (s *CommStore) MergePersonHTTP(w http.ResponseWriter, r *http.Request) error {
	uid := userID(claimsFrom(r.Context()))
	survivor, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return bad(http.StatusBadRequest, "invalid id")
	}
	var in struct {
		OtherID uuid.UUID `json:"otherId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.OtherID == uuid.Nil {
		return badCode(http.StatusUnprocessableEntity, "invalid_merge", "otherId is required")
	}
	if in.OtherID == survivor {
		return badCode(http.StatusUnprocessableEntity, "invalid_merge", "a person cannot be merged into itself")
	}
	result := map[string]any{}
	err = s.asUser(r.Context(), uid, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `SELECT pg_advisory_xact_lock(hashtext($1 || ':people'))`, uid.String()); err != nil {
			return err
		}
		var names [2]string
		var emails [2][]string
		ids := [2]uuid.UUID{survivor, in.OtherID}
		for i, id := range ids {
			err := tx.QueryRow(r.Context(), `SELECT COALESCE(name,'') FROM comm_people WHERE user_id=$1 AND id=$2`, uid, id).Scan(&names[i])
			if err == pgx.ErrNoRows {
				return badCode(http.StatusNotFound, "not_found", "person not found")
			}
			if err != nil {
				return err
			}
			emails[i], err = s.loadPersonEmails(r.Context(), tx, uid, id)
			if err != nil {
				return err
			}
		}
		if _, ok := similarReason(buildComparable(survivor, names[0], emails[0]), buildComparable(in.OtherID, names[1], emails[1])); !ok {
			return badCode(http.StatusUnprocessableEntity, "not_similar_contact", "contacts are not similar")
		}
		var notes, topics, commitments, emailCount int
		if err := tx.QueryRow(r.Context(), `SELECT count(DISTINCT note_id) FROM comm_note_tags
			WHERE user_id=$1 AND kind='person' AND tag_id=$2`, uid, in.OtherID).Scan(&notes); err != nil {
			return err
		}
		if err := tx.QueryRow(r.Context(), `SELECT count(DISTINCT tt.tag_id) FROM comm_note_tags t
			JOIN comm_note_tags tt ON tt.user_id=t.user_id AND tt.note_id=t.note_id AND tt.kind='topic'
			WHERE t.user_id=$1 AND t.kind='person' AND t.tag_id=$2`, uid, in.OtherID).Scan(&topics); err != nil {
			return err
		}
		if err := tx.QueryRow(r.Context(), `SELECT count(*) FROM commitments
			WHERE user_id=$1 AND person_id=$2`, uid, in.OtherID).Scan(&commitments); err != nil {
			return err
		}
		if err := tx.QueryRow(r.Context(), `SELECT count(*) FROM comm_person_identities
			WHERE user_id=$1 AND person_id=$2 AND kind='email'`, uid, in.OtherID).Scan(&emailCount); err != nil {
			return err
		}
		noteIDs := map[uuid.UUID]bool{}
		rows, err := tx.Query(r.Context(), `SELECT DISTINCT note_id FROM comm_note_tags
			WHERE user_id=$1 AND kind='person' AND tag_id=ANY($2)`, uid, []uuid.UUID{survivor, in.OtherID})
		if err != nil {
			return err
		}
		for rows.Next() {
			var nid uuid.UUID
			if err := rows.Scan(&nid); err != nil {
				rows.Close()
				return err
			}
			noteIDs[nid] = true
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `INSERT INTO comm_person_identities (user_id, person_id, kind, value, value_key)
			SELECT user_id, $3, kind, value, value_key FROM comm_person_identities
			WHERE user_id=$1 AND person_id=$2 ON CONFLICT DO NOTHING`, uid, in.OtherID, survivor); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `INSERT INTO comm_note_tags (user_id, note_id, kind, tag_id)
			SELECT user_id, note_id, kind, $3 FROM comm_note_tags
			WHERE user_id=$1 AND kind='person' AND tag_id=$2 ON CONFLICT DO NOTHING`, uid, in.OtherID, survivor); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `DELETE FROM comm_note_tags WHERE user_id=$1 AND kind='person' AND tag_id=$2`, uid, in.OtherID); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `UPDATE commitments SET person_id=$3, updated_at=now()
			WHERE user_id=$1 AND person_id=$2`, uid, in.OtherID, survivor); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `INSERT INTO comm_tag_removals (user_id, item_id, source, thread_key, kind, tag_id)
			SELECT user_id, item_id, source, thread_key, kind, $3 FROM comm_tag_removals
			WHERE user_id=$1 AND kind='person' AND tag_id=$2 ON CONFLICT DO NOTHING`, uid, in.OtherID, survivor); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `DELETE FROM comm_tag_removals WHERE user_id=$1 AND kind='person' AND tag_id=$2`, uid, in.OtherID); err != nil {
			return err
		}
		idsNotes := make([]uuid.UUID, 0, len(noteIDs))
		for nid := range noteIDs {
			idsNotes = append(idsNotes, nid)
		}
		if err := refreshNotes(r.Context(), tx, uid, idsNotes...); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `SELECT comm_person_review_request($1, $2)`, uid, survivor); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `DELETE FROM comm_people WHERE user_id=$1 AND id=$2`, uid, in.OtherID); err != nil {
			return err
		}
		result["primaryId"] = survivor.String()
		result["moved"] = map[string]int{"notes": notes, "topics": topics, "commitments": commitments, "emails": emailCount}
		return nil
	})
	if err != nil {
		return err
	}
	writeJSON(w, result)
	return nil
}

// upsertPerson resolves a contact by email, falls back to a name, and records
// the observed values as identities (FTR.NAB.MEM-0005 R4).
func upsertPerson(ctx context.Context, tx pgx.Tx, uid uuid.UUID, email, name string) (uuid.UUID, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	name = normalizeName(name)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1 || ':people'))`, uid.String()); err != nil {
		return uuid.Nil, err
	}
	key := foldPerson(email)
	if email != "" {
		rows, err := tx.Query(ctx, `SELECT DISTINCT person_id FROM comm_person_identities
			WHERE user_id=$1 AND kind='email' AND value_key=$2`, uid, key)
		if err != nil {
			return uuid.Nil, err
		}
		var ids []uuid.UUID
		for rows.Next() {
			var id uuid.UUID
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return uuid.Nil, err
			}
			ids = append(ids, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return uuid.Nil, err
		}
		if len(ids) > 1 && name != "" {
			nk := personKey(name)
			var narrowed []uuid.UUID
			for _, id := range ids {
				var ok bool
				_ = tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM comm_person_identities
					WHERE user_id=$1 AND person_id=$2 AND kind='name' AND value_key=$3)`, uid, id, nk).Scan(&ok)
				if ok {
					narrowed = append(narrowed, id)
				}
			}
			if len(narrowed) > 0 {
				ids = narrowed
			}
		}
		var id uuid.UUID
		if len(ids) == 1 {
			id = ids[0]
		} else if name != "" {
			// A person first met by name gets the email when the same name has no email yet.
			err := tx.QueryRow(ctx, `SELECT p.id FROM comm_people p
				WHERE p.user_id=$1 AND p.name_key=$2 AND COALESCE(p.email,'')=''
				  AND NOT EXISTS (SELECT 1 FROM comm_person_identities i WHERE i.user_id=p.user_id AND i.person_id=p.id AND i.kind='email')
				LIMIT 1`, uid, personKey(name)).Scan(&id)
			if err != nil && err != pgx.ErrNoRows {
				return uuid.Nil, err
			}
		}
		if id == uuid.Nil {
			if err := tx.QueryRow(ctx, `INSERT INTO comm_people (user_id, email, name) VALUES ($1,$2,NULLIF($3,'')) RETURNING id`,
				uid, email, name).Scan(&id); err != nil {
				return uuid.Nil, err
			}
		} else {
			_, _ = tx.Exec(ctx, `UPDATE comm_people SET email=COALESCE(NULLIF(email,''), $3), name=COALESCE(NULLIF(name,''), $4)
				WHERE user_id=$1 AND id=$2`, uid, id, email, name)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO comm_person_identities (user_id, person_id, kind, value, value_key)
			VALUES ($1,$2,'email',$3,$4) ON CONFLICT DO NOTHING`, uid, id, email, key); err != nil {
			return uuid.Nil, err
		}
		if name != "" {
			if _, err := tx.Exec(ctx, `INSERT INTO comm_person_identities (user_id, person_id, kind, value, value_key)
				VALUES ($1,$2,'name',$3,$4) ON CONFLICT DO NOTHING`, uid, id, name, personKey(name)); err != nil {
				return uuid.Nil, err
			}
		}
		return id, nil
	}
	id, err := upsertPersonNamed(ctx, tx, uid, name)
	if err != nil {
		return uuid.Nil, err
	}
	if name != "" {
		if _, err := tx.Exec(ctx, `INSERT INTO comm_person_identities (user_id, person_id, kind, value, value_key)
			VALUES ($1,$2,'name',$3,$4) ON CONFLICT DO NOTHING`, uid, id, name, personKey(name)); err != nil {
			return uuid.Nil, err
		}
	}
	return id, nil
}

func upsertPersonNamed(ctx context.Context, tx pgx.Tx, uid uuid.UUID, name string) (uuid.UUID, error) {
	name = normalizeName(name)
	if name == "" {
		return uuid.Nil, bad(http.StatusUnprocessableEntity, "the name is required")
	}
	key := personKey(name)
	rows, err := tx.Query(ctx, `SELECT DISTINCT person_id FROM comm_person_identities
		WHERE user_id=$1 AND kind='name' AND value_key=$2`, uid, key)
	if err != nil {
		return uuid.Nil, err
	}
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return uuid.Nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return uuid.Nil, err
	}
	if len(ids) == 1 {
		return ids[0], nil
	}
	if len(ids) > 1 {
		var id uuid.UUID
		err := tx.QueryRow(ctx, `SELECT id FROM comm_people WHERE user_id=$1 AND name_key=$2 AND COALESCE(email,'')='' ORDER BY id LIMIT 1`, uid, key).Scan(&id)
		if err == nil {
			return id, nil
		}
		if err != pgx.ErrNoRows {
			return uuid.Nil, err
		}
	}
	var id uuid.UUID
	err = tx.QueryRow(ctx, `SELECT id FROM comm_people WHERE user_id=$1 AND name_key=$2 AND COALESCE(email,'')='' ORDER BY id LIMIT 1`, uid, key).Scan(&id)
	if err == nil {
		return id, nil
	}
	if err != pgx.ErrNoRows {
		return uuid.Nil, err
	}
	err = tx.QueryRow(ctx, `INSERT INTO comm_people (user_id, email, name) VALUES ($1, NULL, $2) RETURNING id`, uid, name).Scan(&id)
	return id, err
}
