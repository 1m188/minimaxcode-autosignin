package minimax

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClientSendsDesktopHeadersAndStableProfile(t *testing.T) {
	var gotHeaders http.Header
	var gotQuery urlValues
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		gotHeaders = r.Header.Clone()
		gotQuery = urlValues{
			desktop_version: r.URL.Query().Get("desktop_version"),
			uuid:            r.URL.Query().Get("uuid"),
			device_id:       r.URL.Query().Get("device_id"),
			user_id:         r.URL.Query().Get("user_id"),
			client:          r.URL.Query().Get("client"),
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(validStatusResponse())
	}))
	defer srv.Close()

	client := NewClient(srv.URL, "cn", srv.Client())
	client.SetProfile(ClientProfile{
		UUID:     "3945d2e5-7b39-4d2b-a760-6d6d25dc5b8a",
		DeviceID: "72818971",
		UserID:   "500661444056596487",
	})

	for i := 0; i < 2; i++ {
		if _, err := client.GetSigninStatus(context.Background(), "test-token"); err != nil {
			t.Fatalf("GetSigninStatus call %d failed: %v", i+1, err)
		}
	}
	if calls != 2 {
		t.Fatalf("expected 2 calls, got %d", calls)
	}

	if got := gotHeaders.Get("User-Agent"); got != desktopUserAgent {
		t.Fatalf("unexpected User-Agent: got %q, want %q", got, desktopUserAgent)
	}
	if !strings.Contains(gotHeaders.Get("User-Agent"), "Mozilla/5.0") || !strings.Contains(gotHeaders.Get("User-Agent"), "MiniMax/"+desktopVersion) {
		t.Fatalf("User-Agent must look like the official desktop client: %q", gotHeaders.Get("User-Agent"))
	}
	if got := gotHeaders.Get("Accept"); got != acceptHeader {
		t.Fatalf("unexpected Accept: %q", got)
	}
	if got := gotHeaders.Get("Origin"); got != srv.URL {
		t.Fatalf("unexpected Origin: %q, want %q", got, srv.URL)
	}
	if got := gotHeaders.Get("Referer"); got != srv.URL+"/" {
		t.Fatalf("unexpected Referer: %q, want %q", got, srv.URL+"/")
	}
	if gotQuery.desktop_version != desktopVersion {
		t.Fatalf("unexpected desktop_version: %q, want %q", gotQuery.desktop_version, desktopVersion)
	}
	if gotQuery.uuid != "3945d2e5-7b39-4d2b-a760-6d6d25dc5b8a" {
		t.Fatalf("uuid was not stable: %q", gotQuery.uuid)
	}
	if gotQuery.device_id != "72818971" {
		t.Fatalf("device_id was not stable: %q", gotQuery.device_id)
	}
	if gotQuery.user_id != "500661444056596487" {
		t.Fatalf("unexpected user_id: %q", gotQuery.user_id)
	}
	if gotQuery.client != "desktop" {
		t.Fatalf("unexpected client: %q", gotQuery.client)
	}
}

type urlValues struct {
	desktop_version string
	uuid            string
	device_id       string
	user_id         string
	client          string
}

func TestClientDefaultProfileStaysStableWithinInstance(t *testing.T) {
	var uuids, deviceIDs []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		uuids = append(uuids, r.URL.Query().Get("uuid"))
		deviceIDs = append(deviceIDs, r.URL.Query().Get("device_id"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(validStatusResponse())
	}))
	defer srv.Close()

	client := NewClient(srv.URL, "cn", srv.Client())
	for i := 0; i < 2; i++ {
		if _, err := client.GetSigninStatus(context.Background(), "test-token"); err != nil {
			t.Fatalf("GetSigninStatus failed: %v", err)
		}
	}
	if len(uuids) != 2 || uuids[0] == "" || uuids[0] != uuids[1] {
		t.Fatalf("uuid should be generated once per client: %v", uuids)
	}
	if len(deviceIDs) != 2 || deviceIDs[0] == "" || deviceIDs[0] != deviceIDs[1] {
		t.Fatalf("device_id should be generated once per client: %v", deviceIDs)
	}
}

func TestGetUserID(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != userProfilePath {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"user_id":   "500661444056596487",
			"base_resp": map[string]any{"status_code": 0, "status_msg": "success"},
		})
	}))
	defer srv.Close()

	client := NewClient(srv.URL, "cn", srv.Client())
	uid, err := client.GetUserID(context.Background(), "test-token")
	if err != nil {
		t.Fatalf("GetUserID failed: %v", err)
	}
	if uid != "500661444056596487" {
		t.Fatalf("unexpected user id: %q", uid)
	}
}
