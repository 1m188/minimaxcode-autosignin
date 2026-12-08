package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSaveAuthPreservesCommentsAndOtherFields(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "alice.yaml")

	original := `# 顶部注释：我的主账号
name: "Alice"
region: "cn"

# 凭据区块注释
auth:
  # refresh token 注释
  refresh_token: "old_rt"
  access_token: "old_at"
  expires_at: "2026-01-01T00:00:00Z"

# 钉钉通知配置
notify:
  dingtalk:
    webhook: "https://oapi.dingtalk.com/robot/send?access_token=demo"
    secret: "SECdemo"
`
	if err := os.WriteFile(cfgPath, []byte(original), 0o600); err != nil {
		t.Fatalf("write original: %v", err)
	}

	err := SaveAuth(cfgPath, AuthConfig{
		RefreshToken: "new_rt_123",
		AccessToken:  "new_at_456",
		ExpiresAt:    "2026-12-08T20:00:00Z",
	}, RegionCN)
	if err != nil {
		t.Fatalf("SaveAuth failed: %v", err)
	}

	updatedBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read updated: %v", err)
	}
	updatedText := string(updatedBytes)

	for _, comment := range []string{"# 顶部注释：我的主账号", "# 凭据区块注释", "# refresh token 注释", "# 钉钉通知配置"} {
		if !strings.Contains(updatedText, comment) {
			t.Errorf("expected comment %q to be preserved, got:\n%s", comment, updatedText)
		}
	}

	loaded, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load updated failed: %v", err)
	}
	if loaded.Name != "Alice" || loaded.Region != "cn" {
		t.Fatalf("unexpected metadata: %+v", loaded)
	}
	if loaded.Auth.RefreshToken != "new_rt_123" || loaded.Auth.AccessToken != "new_at_456" || loaded.Auth.ExpiresAt != "2026-12-08T20:00:00Z" {
		t.Fatalf("unexpected auth: %+v", loaded.Auth)
	}
	if loaded.Notify.DingTalk == nil || loaded.Notify.DingTalk.Secret != "SECdemo" {
		t.Fatalf("notify section was altered: %+v", loaded.Notify.DingTalk)
	}
}

func TestDiscoverSkipsExamplesHiddenAndTmp(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{
		"account.example.yaml",
		"demo.example.yml",
		".hidden.yaml",
		"temp.yaml.tmp",
		"b.yml",
		"a.yaml",
		"notes.txt",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("region: cn\n"), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	files, err := Discover(dir)
	if err != nil {
		t.Fatalf("Discover failed: %v", err)
	}
	if len(files) != 2 {
		t.Fatalf("expected 2 files, got %d: %v", len(files), files)
	}
	if filepath.Base(files[0]) != "a.yaml" || filepath.Base(files[1]) != "b.yml" {
		t.Fatalf("unexpected order/files: %v", files)
	}
}
