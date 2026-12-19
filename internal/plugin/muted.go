package plugin

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

// MutedGroup is a group of VK Teams with the notifications off.
type MutedGroup struct {
	ChatSN string `json:"chatSn"`
	Name   string `json:"name"`
}

// MutedGroupsHTTP lists the muted groups of a VK Teams source of the user
// (FTR.NAB.ADM-0001 R8, FTR.NAB.MEM-0004 R2). The source is read through the
// core source tool proxy with the access of the user.
func (s *CommStore) MutedGroupsHTTP(w http.ResponseWriter, r *http.Request) error {
	uid := userID(claimsFrom(r.Context()))
	itemID, err := uuid.Parse(chi.URLParam(r, "itemId"))
	if err != nil {
		return bad(http.StatusBadRequest, "itemId is a UUID")
	}
	if !s.Consented(r.Context(), uid) {
		return badCode(http.StatusForbidden, "consent_required", "accept the consent before using communications")
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	out := []MutedGroup{}
	cursor := ""
	for page := 0; page < 10 && len(out) < 50; page++ {
		args := map[string]any{"include_types": []string{"group"}, "limit": 100}
		if q != "" {
			args["name_query"] = q
		}
		if cursor != "" {
			args["cursor"] = cursor
		}
		text, err := s.callSourceTool(r.Context(), uid, itemID, "messenger-list-chats", args)
		if err != nil {
			msg := err.Error()
			if strings.Contains(msg, "no access") {
				return badCode(http.StatusConflict, "source_access", "no access to the source: connect it again in Connections")
			}
			return badCode(http.StatusServiceUnavailable, "source_unavailable", "the source did not answer: "+msg)
		}
		var res struct {
			Chats []struct {
				ChatSN        string `json:"chat_sn"`
				Name          string `json:"name"`
				Notifications *bool  `json:"notifications_enabled"`
			} `json:"chats"`
			NextCursor *string `json:"next_cursor"`
		}
		if json.Unmarshal(text, &res) != nil {
			return badCode(http.StatusServiceUnavailable, "source_unavailable", "the source gave an unexpected answer")
		}
		for _, c := range res.Chats {
			if c.Notifications != nil && !*c.Notifications && len(out) < 50 {
				out = append(out, MutedGroup{ChatSN: c.ChatSN, Name: c.Name})
			}
		}
		if res.NextCursor == nil || *res.NextCursor == "" {
			break
		}
		cursor = *res.NextCursor
	}
	writeJSON(w, map[string]any{"items": out})
	return nil
}
