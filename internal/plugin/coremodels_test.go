package plugin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
)

// LIT-11 (FTR.NAB.CMN-0012 R3, R4): the memory plugin passes userId of the
// job to the core model gateway for chat and embeddings; without userId the
// field is omitted.
func TestCoreModelGatewayForwardsUserID(t *testing.T) {
	var got []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		got = append(got, body)
		if r.URL.Path == "/internal/v1/plugins/memory/models/embeddings" {
			_, _ = w.Write([]byte(`{"embeddings":[[1,2]],"model":"e"}`))
			return
		}
		_, _ = w.Write([]byte(`{"text":"ok","costUsd":0}`))
	}))
	defer srv.Close()
	uid := uuid.NewString()
	if _, err := coreChat(context.Background(), srv.URL, "secret", "c", "m", false, uid, "s", "u", false); err != nil {
		t.Fatal(err)
	}
	if _, err := coreEmbeddings(context.Background(), srv.URL, "secret", "c", "e", false, uid, []string{"x"}); err != nil {
		t.Fatal(err)
	}
	if _, err := coreChat(context.Background(), srv.URL, "secret", "c", "m", false, "", "s", "u", false); err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0]["userId"] != uid || got[1]["userId"] != uid {
		t.Fatalf("userId not forwarded: %+v", got)
	}
	if _, ok := got[2]["userId"]; ok {
		t.Fatalf("empty userId was sent: %+v", got[2])
	}
}
