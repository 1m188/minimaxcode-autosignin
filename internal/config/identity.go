package config

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

// EnsureClientIdentity fills missing stable client fingerprint fields and
// persists them atomically back to the account YAML file. Existing fields,
// comments, and formatting are preserved.
func EnsureClientIdentity(path string, cfg *AccountConfig) error {
	if cfg == nil {
		return errors.New("nil account config")
	}
	region, err := cfg.NormalizedRegion()
	if err != nil {
		return err
	}

	changed := false
	if strings.TrimSpace(cfg.Client.UUID) == "" {
		cfg.Client.UUID = newUUIDv4()
		changed = true
	}
	if strings.TrimSpace(cfg.Client.DeviceID) == "" {
		cfg.Client.DeviceID = newDeviceID()
		changed = true
	}
	if !changed {
		return nil
	}
	return SaveClientIdentity(path, cfg.Client, region)
}

// SaveClientIdentity atomically updates only the client section of a YAML
// config file, preserving existing comments, formatting, and all other fields.
func SaveClientIdentity(path string, client ClientConfig, defaultRegion string) error {
	if defaultRegion == "" {
		defaultRegion = RegionCN
	}

	var doc yaml.Node
	existing, err := os.ReadFile(path)
	switch {
	case err == nil && len(bytes.TrimSpace(existing)) > 0:
		if err := yaml.Unmarshal(existing, &doc); err != nil {
			return fmt.Errorf("parse existing YAML %q before update: %w", path, err)
		}
	case err == nil || errors.Is(err, os.ErrNotExist):
		initial := AccountConfig{
			Region: defaultRegion,
			Client: client,
		}
		raw, mErr := marshalYAML(&initial)
		if mErr != nil {
			return mErr
		}
		return atomicWriteFile(path, raw)
	default:
		return fmt.Errorf("read config %q before update: %w", path, err)
	}

	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return fmt.Errorf("config %q: root YAML node must be a mapping", path)
	}

	root := doc.Content[0]
	clientNode := ensureMappingValue(root, "client")
	setStringField(clientNode, "uuid", client.UUID)
	setStringField(clientNode, "device_id", client.DeviceID)
	if strings.TrimSpace(client.UserID) != "" {
		setStringField(clientNode, "user_id", strings.TrimSpace(client.UserID))
	}

	out, err := marshalYAML(&doc)
	if err != nil {
		return err
	}
	return atomicWriteFile(path, out)
}

func newUUIDv4() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func newDeviceID() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	n := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
	return fmt.Sprintf("%d", 10000000+int(n%90000000))
}
