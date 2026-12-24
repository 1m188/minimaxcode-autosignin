package runner

import (
	"testing"

	"minimaxcode-autosignin/internal/config"
)

func TestValidateClientIdentity(t *testing.T) {
	if err := validateClientIdentity(&config.AccountConfig{}); err == nil {
		t.Fatal("expected error when client identity is missing")
	}
	if err := validateClientIdentity(&config.AccountConfig{Client: config.ClientConfig{UUID: "u"}}); err == nil {
		t.Fatal("expected error when client.device_id is missing")
	}
	cfg := &config.AccountConfig{Client: config.ClientConfig{UUID: "u", DeviceID: "12345678"}}
	if err := validateClientIdentity(cfg); err != nil {
		t.Fatalf("unexpected error for valid static identity: %v", err)
	}
}
