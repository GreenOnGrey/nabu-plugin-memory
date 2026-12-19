package collect

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

// FTR.NAB.MEM-0004: VK Teams resolves explicit display names through
// messenger-get-chat-info (group members) and messenger-search-entities
// (a person by email).
func TestVKTeamsResolvesExplicitNames(t *testing.T) {
	now := time.Unix(1790000000, 0).UTC()
	group := "g@chat.agent"
	private := "p.sukhoterin@example.ru"
	call := func(_ context.Context, tool string, args any) (json.RawMessage, error) {
		a, _ := args.(map[string]any)
		switch tool {
		case vkCurrentUser:
			return json.RawMessage(`{"email":"me@example.ru","name":"Me"}`), nil
		case vkListChats:
			return json.RawMessage(`{"chats":[{"chat_sn":"` + group + `","name":"Team","type":"group","last_message_at":"` + now.Add(-time.Minute).Format(time.RFC3339) + `","notifications_enabled":true},{"chat_sn":"` + private + `","name":"Direct","type":"private","last_message_at":"` + now.Add(-time.Minute).Format(time.RFC3339) + `","notifications_enabled":true}]}`), nil
		case vkListMsgs:
			chat := a["chat_sn"].(string)
			return json.RawMessage(`{"messages":[{"teams_id":"1","sender_id":"` + chat + `","mentions":["me@example.ru"],"time_sent":"` + now.Add(-time.Minute).Format(time.RFC3339) + `","text":"hi"}]}`), nil
		case vkChatInfo:
			return json.RawMessage(`{"members":[{"sn":"g@chat.agent","friendly":"Групповой Автор"}]}`), nil
		case vkSearchEntities:
			return json.RawMessage(`{"found":true,"people":[{"sn":"p.sukhoterin@example.ru","name":"Павел Сухотерин","kind":"person"}]}`), nil
		}
		t.Fatalf("unexpected tool %s", tool)
		return nil, nil
	}
	a := &VKWorkSpace{Overlap: time.Hour, ChatLimit: 100}
	cs, err := a.Changes(context.Background(), call, vkTeamsSource, "", now.Add(-time.Hour), now, Exclusions{})
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]string{}
	for _, th := range cs.Threads {
		for email, name := range th.Names {
			names[th.Key+":"+email] = name
		}
	}
	if names[group+":g@chat.agent"] != "Групповой Автор" {
		t.Fatalf("group names: %+v", cs.Threads)
	}
	if names[private+":p.sukhoterin@example.ru"] != "Павел Сухотерин" {
		t.Fatalf("private names: %+v", cs.Threads)
	}
}

// FTR.NAB.MEM-0004: VK WorkMail gives the display name of correspondents; it
// must reach the collector explicitly instead of being guessed from an email.
func TestVKMailKeepsExplicitNames(t *testing.T) {
	now := time.Unix(1790000000+60, 0).UTC()
	call := func(_ context.Context, tool string, _ any) (json.RawMessage, error) {
		switch tool {
		case vkMailFolders:
			return json.RawMessage(`{"folders":[{"id":"0","name":"Inbox","parent":"-1","type":"inbox"}]}`), nil
		case vkMailSearch:
			return json.RawMessage(`{"count":1,"messages":[{"id":"m1","thread_id":"t1","date":1790000000,
				"correspondents":{"from":[{"email":"p.sukhoterin@example.ru","name":"Павел Сухотерин"}],"to":[{"email":"me@example.ru","name":"Me"}]},
				"flags":{"newsletter":false}}]}`), nil
		}
		t.Fatalf("unexpected tool %s", tool)
		return nil, nil
	}
	a := &VKWorkSpace{MailOverlap: 24 * time.Hour}
	cs, err := a.Changes(context.Background(), call, vkMailSource, "", now.Add(-time.Hour), now, Exclusions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(cs.Threads) != 1 || cs.Threads[0].Names["p.sukhoterin@example.ru"] != "Павел Сухотерин" {
		t.Fatalf("thread names: %+v", cs.Threads)
	}
}
