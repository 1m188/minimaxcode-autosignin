package config

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestEnsureClientIdentityPersistsAndPreservesComments(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "alice.yaml")

	original := `# 顶部注释
name: "Alice"
region: "cn"

# 凭据区块注释
auth:
  refresh_token: "rt"
  access_token: "at"
  expires_at: "2026-01-01T00:00:00Z"

notify:
  dingtalk:
    webhook: "https://example.invalid/webhook"
    secret: "SECdemo"
`
	if err := os.WriteFile(cfgPath, []byte(original), 0o600); err != nil {
		t.Fatalf("write original: %v", err)
	}

	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if err := EnsureClientIdentity(cfgPath, cfg); err != nil {
		t.Fatalf("EnsureClientIdentity failed: %v", err)
	}

	uuidRe := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	if !uuidRe.MatchString(cfg.Client.UUID) {
		t.Fatalf("unexpected uuid %q", cfg.Client.UUID)
	}
	if !regexp.MustCompile(`^[1-9][0-9]{7}$`).MatchString(cfg.Client.DeviceID) {
		t.Fatalf("unexpected device_id %q", cfg.Client.DeviceID)
	}

	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read updated: %v", err)
	}
	text := string(raw)
	for _, want := range []string{"# 顶部注释", "# 凭据区块注释", "refresh_token", "SECdemo", "client:", "uuid:", "device_id:"} {
		if !strings.Contains(text, want) {
			t.Errorf("expected %q in updated config:\n%s", want, text)
		}
	}

	firstUUID, firstDeviceID := cfg.Client.UUID, cfg.Client.DeviceID
	reloaded, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("reload failed: %v", err)
	}
	if err := EnsureClientIdentity(cfgPath, reloaded); err != nil {
		t.Fatalf("second EnsureClientIdentity failed: %v", err)
	}
	if reloaded.Client.UUID != firstUUID || reloaded.Client.DeviceID != firstDeviceID {
		t.Fatalf("client identity changed: before=(%s,%s) after=(%s,%s)",
			firstUUID, firstDeviceID, reloaded.Client.UUID, reloaded.Client.DeviceID)
	}
}

func TestSaveAuthPreservesClientSection(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "carol.yaml")
	original := `# top
region: "cn"
auth:
  # auth comment
  refresh_token: "old_rt"
client:
  uuid: "11111111-1111-4111-8111-111111111111"
  device_id: "12345678"
  user_id: "500661444056596487"
`
	if err := os.WriteFile(cfgPath, []byte(original), 0o600); err != nil {
		t.Fatalf("write original: %v", err)
	}
	err := SaveAuth(cfgPath, AuthConfig{
		RefreshToken: "new_rt",
		AccessToken:  "new_at",
		ExpiresAt:    "2026-12-24T11:00:00Z",
	}, RegionCN)
	if err != nil {
		t.Fatalf("SaveAuth failed: %v", err)
	}
	loaded, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if loaded.Client.UUID != "11111111-1111-4111-8111-111111111111" || loaded.Client.DeviceID != "12345678" || loaded.Client.UserID != "500661444056596487" {
		t.Fatalf("client section altered by SaveAuth: %+v", loaded.Client)
	}
	if loaded.Auth.RefreshToken != "new_rt" {
		t.Fatalf("auth not updated: %+v", loaded.Auth)
	}
	raw, _ := os.ReadFile(cfgPath)
	for _, want := range []string{"# top", "# auth comment"} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("comment %q was not preserved:\n%s", want, string(raw))
		}
	}
}

func TestSaveClientIdentityPreservesUserIDAndAuth(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "bob.yaml")
	original := `# top
region: "cn"
auth:
  refresh_token: "rt"
client:
  # device identity
  uuid: "11111111-1111-4111-8111-111111111111"
  device_id: "12345678"
`
	if err := os.WriteFile(cfgPath, []byte(original), 0o600); err != nil {
		t.Fatalf("write original: %v", err)
	}
	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	cfg.Client.UserID = "500661444056596487"
	if err := SaveClientIdentity(cfgPath, cfg.Client, RegionCN); err != nil {
		t.Fatalf("SaveClientIdentity failed: %v", err)
	}
	loaded, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if loaded.Client.UserID != "500661444056596487" || loaded.Client.UUID != cfg.Client.UUID || loaded.Client.DeviceID != "12345678" {
		t.Fatalf("unexpected client fields: %+v", loaded.Client)
	}
	if loaded.Auth.RefreshToken != "rt" {
		t.Fatalf("auth altered: %+v", loaded.Auth)
	}
	raw, _ := os.ReadFile(cfgPath)
	for _, want := range []string{"# top", "# device identity"} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("comment %q was not preserved:\n%s", want, string(raw))
		}
	}
}
