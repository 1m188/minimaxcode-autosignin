package oauth

import (
	"fmt"
	"strings"
)

const (
	ClientID        = "mcode-public"
	Scope           = "agent.default"
	Audience        = "agent-backend"
	DeviceGrantType = "urn:ietf:params:oauth:grant-type:device_code"
)

// Endpoints holds the OAuth and API origins for a region.
type Endpoints struct {
	Region                      string
	AccountOrigin               string
	AgentOrigin                 string
	DeviceAuthorizationEndpoint string
	TokenEndpoint               string
	RevocationEndpoint          string
}

// ResolveEndpoints returns the production endpoints for "cn" or "en".
func ResolveEndpoints(region string) (Endpoints, error) {
	switch strings.ToLower(strings.TrimSpace(region)) {
	case "", "cn":
		const account = "https://account.minimax.cn"
		return Endpoints{
			Region:                      "cn",
			AccountOrigin:               account,
			AgentOrigin:                 "https://agent.minimax.cn",
			DeviceAuthorizationEndpoint: account + "/oauth2/device/code",
			TokenEndpoint:               account + "/oauth2/token",
			RevocationEndpoint:          account + "/oauth2/revoke",
		}, nil
	case "en":
		const account = "https://account.minimax.io"
		return Endpoints{
			Region:                      "en",
			AccountOrigin:               account,
			AgentOrigin:                 "https://agent.minimax.io",
			DeviceAuthorizationEndpoint: account + "/oauth2/device/code",
			TokenEndpoint:               account + "/oauth2/token",
			RevocationEndpoint:          account + "/oauth2/revoke",
		}, nil
	default:
		return Endpoints{}, fmt.Errorf("unsupported region %q", region)
	}
}
