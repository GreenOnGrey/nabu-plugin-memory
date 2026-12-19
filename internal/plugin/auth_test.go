package plugin

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestManifest(t *testing.T) {
	m := (Config{Version: "v1.2.3"}).Manifest()
	if m["id"] != "memory" || m["version"] != "v1.2.3" {
		t.Fatalf("manifest identity: %+v", m)
	}
	ui, _ := m["ui"].(map[string]any)
	if ui["entry"] != "/plugins/memory/ui/remoteEntry.js" {
		t.Fatalf("ui entry: %+v", ui)
	}
	kinds := m["jobKinds"].([]map[string]any)
	if len(kinds) != 4 || kinds[0]["kind"] != "memory.collect" {
		t.Fatalf("job kinds: %+v", kinds)
	}
	agents := m["serviceAgents"].([]string)
	if len(agents) != 1 || agents[0] != "memory-collector" {
		t.Fatalf("service agents: %+v", agents)
	}
}

func TestVerifyToken(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	kid := "k1"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]any{{
			"kty": "OKP", "crv": "Ed25519", "kid": kid, "x": base64.RawURLEncoding.EncodeToString(pub),
		}}})
	}))
	defer srv.Close()
	sign := func(signer ed25519.PrivateKey, claims CoreClaims) string {
		h, _ := json.Marshal(map[string]any{"alg": "EdDSA", "kid": kid})
		p, _ := json.Marshal(claims)
		hs := base64.RawURLEncoding.EncodeToString(h)
		ps := base64.RawURLEncoding.EncodeToString(p)
		sig := ed25519.Sign(signer, []byte(hs+"."+ps))
		return hs + "." + ps + "." + base64.RawURLEncoding.EncodeToString(sig)
	}
	cfg := Config{JWKSURL: srv.URL}
	uid := uuid.New()
	valid := CoreClaims{Sub: "user:" + uid.String(), Aud: "nabu:plugin:memory", Uid: uid.String(), Exp: time.Now().Add(time.Hour).Unix()}

	tok := sign(priv, valid)
	got, err := verifyToken(context.Background(), cfg, tok)
	if err != nil || got.Uid != uid.String() {
		t.Fatalf("valid token: %+v %v", got, err)
	}
	if _, err := verifyToken(context.Background(), cfg, sign(priv, CoreClaims{Aud: "nabu:plugin:other", Uid: uid.String(), Exp: valid.Exp})); err == nil || !strings.Contains(err.Error(), "audience") {
		t.Fatalf("audience mismatch accepted: %v", err)
	}
	if _, err := verifyToken(context.Background(), cfg, sign(priv, CoreClaims{Aud: valid.Aud, Uid: uid.String(), Exp: time.Now().Add(-time.Minute).Unix()})); err == nil {
		t.Fatal("expired token accepted")
	}
	otherPub, otherPriv, _ := ed25519.GenerateKey(nil)
	_ = otherPub
	if _, err := verifyToken(context.Background(), cfg, sign(otherPriv, valid)); err == nil {
		t.Fatal("bad signature accepted")
	}
}
