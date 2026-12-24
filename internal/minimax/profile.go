package minimax

import (
	"context"
	"fmt"
	"net/http"
	"strings"
)

const userProfilePath = "/matrix/api/v1/user/profile"

type userProfilePayload struct {
	UserID string `json:"user_id"`
}

// GetUserID fetches the account's real numeric user ID from the profile endpoint.
func (c *Client) GetUserID(ctx context.Context, accessToken string) (string, error) {
	var resp userProfilePayload
	if err := c.DoTopLevelJSON(ctx, http.MethodGet, userProfilePath, accessToken, nil, &resp); err != nil {
		return "", err
	}
	uid := strings.TrimSpace(resp.UserID)
	if uid == "" {
		return "", fmt.Errorf("user_id not found in profile response")
	}
	return uid, nil
}
