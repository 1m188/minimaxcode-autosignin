package minimax

import (
	"strings"
	"testing"
	"time"
)

func TestEncodeURIComponentMatchesJS(t *testing.T) {
	got := encodeURIComponent("/minimax-cloud/api/v1/signin/status?a=1&b=hello world!")
	want := "%2Fminimax-cloud%2Fapi%2Fv1%2Fsignin%2Fstatus%3Fa%3D1%26b%3Dhello%20world!"
	if got != want {
		t.Fatalf("encodeURIComponent mismatch:\ngot:  %s\nwant: %s", got, want)
	}
}

func TestSignRequestHeaders(t *testing.T) {
	fixed := time.UnixMilli(1765156800123).UTC()
	signed := SignRequest("POST", signinClaimPath, "cn", "{}", fixed)

	if signed.Timestamp != "1765156800" {
		t.Fatalf("unexpected timestamp: %s", signed.Timestamp)
	}
	wantSig := md5Hex("1765156800" + sigSalt + "{}")
	if signed.Signature != wantSig {
		t.Fatalf("signature mismatch: got %s, want %s", signed.Signature, wantSig)
	}
	wantYY := md5Hex(encodeURIComponent(signed.PathWithQuery) + "_{}" + md5Hex("1765156800123") + yySuffix)
	if signed.YY != wantYY {
		t.Fatalf("yy mismatch: got %s, want %s", signed.YY, wantYY)
	}
	if !strings.Contains(signed.PathWithQuery, "client=desktop") || !strings.Contains(signed.PathWithQuery, "app_id=3001") {
		t.Fatalf("missing expected query params in %s", signed.PathWithQuery)
	}
	if !strings.Contains(signed.PathWithQuery, "desktop_version="+desktopVersion) {
		t.Fatalf("missing desktop_version %s in %s", desktopVersion, signed.PathWithQuery)
	}
}

func TestSignRequestWithProfileUsesStableIdentity(t *testing.T) {
	fixed := time.UnixMilli(1765156800123).UTC()
	profile := ClientProfile{
		UUID:     "3945d2e5-7b39-4d2b-a760-6d6d25dc5b8a",
		DeviceID: "72818971",
		UserID:   "500661444056596487",
	}
	signed := SignRequestWithProfile("POST", signinClaimPath, "cn", "{}", fixed, profile)

	checks := map[string]string{
		"uuid":             profile.UUID,
		"device_id":        profile.DeviceID,
		"user_id":          profile.UserID,
		"desktop_version":  desktopVersion,
		"version_code":     versionCode,
		"device_memory":    "16",
		"cpu_core_num":     "16",
		"browser_language": "zh-CN",
		"browser_platform": "Win32",
		"screen_width":     "1280",
		"screen_height":    "800",
	}
	for key, want := range checks {
		if !strings.Contains(signed.PathWithQuery, key+"="+want) {
			t.Errorf("expected %s=%s in query: %s", key, want, signed.PathWithQuery)
		}
	}
	if desktopVersion != "3.1.29" {
		t.Fatalf("desktopVersion should stay in sync with the official desktop client: %s", desktopVersion)
	}
	if !strings.Contains(desktopUserAgent, "MiniMax/"+desktopVersion) {
		t.Fatalf("User-Agent version does not match desktopVersion: %q", desktopUserAgent)
	}
}

func TestSigninPanelHelpers(t *testing.T) {
	panel := &SigninPanel{
		Days: []SigninDay{
			{DayNo: 1, Points: 400, Status: DayStatusClaimed},
			{DayNo: 2, Points: 400, Status: DayStatusClaimable, IsToday: true},
			{DayNo: 3, Points: 400, Status: DayStatusUpcoming},
		},
	}
	if !panel.CanClaim() {
		t.Fatal("expected CanClaim=true")
	}
	if panel.TodayClaimed() {
		t.Fatal("expected TodayClaimed=false")
	}
	if got := panel.StreakDays(); got != 1 {
		t.Fatalf("expected StreakDays=1 before claiming today, got %d", got)
	}

	panel.Days[1].Status = DayStatusClaimed
	if panel.CanClaim() {
		t.Fatal("expected CanClaim=false after claim")
	}
	if !panel.TodayClaimed() {
		t.Fatal("expected TodayClaimed=true after claim")
	}
	if got := panel.StreakDays(); got != 2 {
		t.Fatalf("expected StreakDays=2 after claiming today, got %d", got)
	}
}
