package minimax

import (
	"crypto/md5"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	appID          = "3001"
	bizID          = "3"
	versionCode    = "22201"
	desktopVersion = "3.1.29"
	sigSalt        = "I*7Cf%WZ#S&%1RlZJ&C2"
	yySuffix       = "ooui"
)

// ClientProfile holds the stable client fingerprint parameters sent with API requests.
type ClientProfile struct {
	UUID            string
	DeviceID        string
	UserID          string
	DeviceMemory    string
	CPUCoreNum      string
	BrowserLanguage string
	BrowserPlatform string
	ScreenWidth     string
	ScreenHeight    string
}

func (p ClientProfile) normalized(region string) ClientProfile {
	p.UUID = strings.TrimSpace(p.UUID)
	if p.UUID == "" {
		p.UUID = newUUIDv4()
	}
	p.DeviceID = strings.TrimSpace(p.DeviceID)
	if p.DeviceID == "" {
		p.DeviceID = randomDeviceID()
	}
	p.UserID = strings.TrimSpace(p.UserID)
	if strings.TrimSpace(p.DeviceMemory) == "" {
		p.DeviceMemory = "16"
	}
	if strings.TrimSpace(p.CPUCoreNum) == "" {
		p.CPUCoreNum = "16"
	}
	if strings.TrimSpace(p.BrowserLanguage) == "" {
		if strings.EqualFold(region, "en") {
			p.BrowserLanguage = "en-US"
		} else {
			p.BrowserLanguage = "zh-CN"
		}
	}
	if strings.TrimSpace(p.BrowserPlatform) == "" {
		p.BrowserPlatform = "Win32"
	}
	if strings.TrimSpace(p.ScreenWidth) == "" {
		p.ScreenWidth = "1280"
	}
	if strings.TrimSpace(p.ScreenHeight) == "" {
		p.ScreenHeight = "800"
	}
	return p
}

// SignedRequest holds the signed URL path/query and required signature headers.
type SignedRequest struct {
	PathWithQuery string
	Timestamp     string
	Signature     string
	YY            string
}

// SignRequest builds desktop query parameters with a fresh ephemeral profile and
// computes x-timestamp, x-signature, and yy.
func SignRequest(method, apiPath, region, bodyStr string, now time.Time) SignedRequest {
	return SignRequestWithProfile(method, apiPath, region, bodyStr, now, ClientProfile{})
}

// SignRequestWithProfile builds desktop query parameters using the provided
// stable client profile and computes x-timestamp, x-signature, and yy.
func SignRequestWithProfile(method, apiPath, region, bodyStr string, now time.Time, profile ClientProfile) SignedRequest {
	profile = profile.normalized(region)

	ms := now.UnixMilli()
	sec := ms / 1000
	msStr := strconv.FormatInt(ms, 10)
	secStr := strconv.FormatInt(sec, 10)

	lang := "zh"
	if strings.EqualFold(region, "en") {
		lang = "en"
	}
	_, tzOffset := now.Zone()

	params := url.Values{}
	params.Set("device_platform", "web")
	params.Set("biz_id", bizID)
	params.Set("app_id", appID)
	params.Set("version_code", versionCode)
	params.Set("unix", msStr)
	params.Set("timezone_offset", strconv.Itoa(tzOffset))
	params.Set("is_desktop", "1")
	params.Set("desktop_version", desktopVersion)
	params.Set("sys_language", lang)
	params.Set("lang", lang)
	params.Set("uuid", profile.UUID)
	params.Set("device_id", profile.DeviceID)
	params.Set("os_name", "Windows")
	params.Set("browser_name", "Chrome")
	params.Set("device_memory", profile.DeviceMemory)
	params.Set("cpu_core_num", profile.CPUCoreNum)
	params.Set("browser_language", profile.BrowserLanguage)
	params.Set("browser_platform", profile.BrowserPlatform)
	if profile.UserID != "" {
		params.Set("user_id", profile.UserID)
	}
	params.Set("screen_width", profile.ScreenWidth)
	params.Set("screen_height", profile.ScreenHeight)
	params.Set("client", "desktop")

	sep := "?"
	if strings.Contains(apiPath, "?") {
		sep = "&"
	}
	pathWithQuery := apiPath + sep + params.Encode()

	bodyForYY := "{}"
	if strings.EqualFold(method, "POST") && bodyStr != "" {
		bodyForYY = bodyStr
	}

	yyInput := encodeURIComponent(pathWithQuery) + "_" + bodyForYY + md5Hex(msStr) + yySuffix
	yy := md5Hex(yyInput)

	sigInput := secStr + sigSalt + bodyStr
	sig := md5Hex(sigInput)

	return SignedRequest{
		PathWithQuery: pathWithQuery,
		Timestamp:     secStr,
		Signature:     sig,
		YY:            yy,
	}
}

func md5Hex(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

// encodeURIComponent matches JavaScript's encodeURIComponent behavior.
func encodeURIComponent(s string) string {
	var b strings.Builder
	b.Grow(len(s) * 3)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if isUnescapedURIComponent(c) {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func isUnescapedURIComponent(c byte) bool {
	if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
		return true
	}
	switch c {
	case '-', '_', '.', '!', '~', '*', '\'', '(', ')':
		return true
	default:
		return false
	}
}

func newUUIDv4() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func randomDeviceID() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	n := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
	return strconv.FormatUint(uint64(10000000+n%90000000), 10)
}
