package config

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

const (
	RegionCN = "cn"
	RegionEN = "en"
)

// AccountConfig represents a single account's configuration and token state.
type AccountConfig struct {
	Name   string       `yaml:"name,omitempty"`
	Region string       `yaml:"region,omitempty"`
	Auth   AuthConfig   `yaml:"auth"`
	Client ClientConfig `yaml:"client,omitempty"`
	Notify NotifyConfig `yaml:"notify,omitempty"`
}

// AuthConfig stores OAuth credentials for an account.
type AuthConfig struct {
	RefreshToken string `yaml:"refresh_token"`
	AccessToken  string `yaml:"access_token,omitempty"`
	ExpiresAt    string `yaml:"expires_at,omitempty"`
}

// ClientConfig stores stable client fingerprint fields used by MiniMax API requests.
type ClientConfig struct {
	UUID     string `yaml:"uuid,omitempty"`
	DeviceID string `yaml:"device_id,omitempty"`
	UserID   string `yaml:"user_id,omitempty"`
}

// NotifyConfig groups per-account notification channels.
type NotifyConfig struct {
	DingTalk *DingTalkConfig `yaml:"dingtalk,omitempty"`
}

// DingTalkConfig configures a DingTalk custom robot webhook.
type DingTalkConfig struct {
	Webhook string `yaml:"webhook,omitempty"`
	Secret  string `yaml:"secret,omitempty"`
}

// DisplayName returns the configured account name, falling back to the filename stem.
func (c *AccountConfig) DisplayName(filePath string) string {
	if name := strings.TrimSpace(c.Name); name != "" {
		return name
	}
	base := filepath.Base(filePath)
	ext := filepath.Ext(base)
	return strings.TrimSuffix(base, ext)
}

// NormalizedRegion returns "cn" or "en", defaulting to "cn" when empty.
func (c *AccountConfig) NormalizedRegion() (string, error) {
	r := strings.ToLower(strings.TrimSpace(c.Region))
	if r == "" {
		return RegionCN, nil
	}
	if r != RegionCN && r != RegionEN {
		return "", fmt.Errorf("invalid region %q: must be %q or %q", c.Region, RegionCN, RegionEN)
	}
	return r, nil
}

// HasValidAccessToken reports whether AccessToken is present and valid beyond now+skew.
func (c *AccountConfig) HasValidAccessToken(now time.Time, skew time.Duration) bool {
	if strings.TrimSpace(c.Auth.AccessToken) == "" {
		return false
	}
	expStr := strings.TrimSpace(c.Auth.ExpiresAt)
	if expStr == "" {
		return false
	}
	exp, err := time.Parse(time.RFC3339, expStr)
	if err != nil {
		return false
	}
	return exp.After(now.Add(skew))
}
