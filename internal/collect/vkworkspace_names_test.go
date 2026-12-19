package collect

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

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
