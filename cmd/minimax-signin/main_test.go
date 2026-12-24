package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"minimaxcode-autosignin/internal/config"
)

func TestInitializeLoginClientIdentityWritesStaticIdentity(t *testing.T) {
	profileCalls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		profileCalls++
		if r.Method != http.MethodGet || r.URL.Path != "/matrix/api/v1/user/profile" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if ua := r.UserAgent(); !strings.Contains(ua, "Mozilla/5.0") {
			t.Errorf("unexpected User-Agent: %q", ua)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"user_id":"500661444056596487","base_resp":{"status_code":0,"status_msg":"success"}}`))
	}))
	defer srv.Close()

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "alice.yaml")
	original := `# 顶部注释
name: "Alice"
region: "cn"
auth:
  refresh_token: "rt"
  access_token: "at"
  expires_at: "2026-12-24T11:00:00Z"
`
	if err := os.WriteFile(cfgPath, []byte(original), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	if err := initializeLoginClientIdentity(context.Background(), nil, cfgPath, config.RegionCN, srv.URL, "new-at"); err != nil {
		t.Fatalf("initializeLoginClientIdentity failed: %v", err)
	}
	loaded, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if !regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(loaded.Client.UUID) {
		t.Fatalf("unexpected uuid: %q", loaded.Client.UUID)
	}
	if !regexp.MustCompile(`^[1-9][0-9]{7}$`).MatchString(loaded.Client.DeviceID) {
		t.Fatalf("unexpected device_id: %q", loaded.Client.DeviceID)
	}
	if loaded.Client.UserID != "500661444056596487" {
		t.Fatalf("unexpected user_id: %q", loaded.Client.UserID)
	}
	if loaded.Auth.RefreshToken != "rt" || loaded.Auth.AccessToken != "at" {
		t.Fatalf("auth altered: %+v", loaded.Auth)
	}
	raw, _ := os.ReadFile(cfgPath)
	if !strings.Contains(string(raw), "# 顶部注释") {
		t.Fatalf("comment was not preserved:\n%s", string(raw))
	}
	if profileCalls != 1 {
		t.Fatalf("expected 1 profile call, got %d", profileCalls)
	}

	firstUUID, firstDeviceID := loaded.Client.UUID, loaded.Client.DeviceID
	if err := initializeLoginClientIdentity(context.Background(), nil, cfgPath, config.RegionCN, srv.URL, "new-at"); err != nil {
		t.Fatalf("second initializeLoginClientIdentity failed: %v", err)
	}
	reloaded, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("reload failed: %v", err)
	}
	if reloaded.Client.UUID != firstUUID || reloaded.Client.DeviceID != firstDeviceID || reloaded.Client.UserID != "500661444056596487" {
		t.Fatalf("static client identity changed on second login: %+v", reloaded.Client)
	}
	if profileCalls != 1 {
		t.Fatalf("profile should not be fetched when static identity is complete, got %d calls", profileCalls)
	}
}

func TestInitializeLoginClientIdentityPreservesExistingIdentity(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected profile request when identity already complete")
	}))
	defer srv.Close()

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "bob.yaml")
	original := `region: "cn"
auth:
  refresh_token: "rt"
client:
  uuid: "11111111-1111-4111-8111-111111111111"
  device_id: "12345678"
  user_id: "500661444056596487"
`
	if err := os.WriteFile(cfgPath, []byte(original), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	if err := initializeLoginClientIdentity(context.Background(), nil, cfgPath, config.RegionCN, srv.URL, "new-at"); err != nil {
		t.Fatalf("initializeLoginClientIdentity failed: %v", err)
	}
	loaded, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if loaded.Client.UUID != "11111111-1111-4111-8111-111111111111" || loaded.Client.DeviceID != "12345678" || loaded.Client.UserID != "500661444056596487" {
		t.Fatalf("existing static identity was changed: %+v", loaded.Client)
	}
}
