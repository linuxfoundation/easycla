// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package acs_service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/linuxfoundation/easycla/cla-backend-go/token"
)

// ListOrgRoleUsernames returns the users who hold roleName on the organization or on one of its project|organization
// pairs; ACS filters by the role, so the read does not page through every grant of the organization.
func (ac *Client) ListOrgRoleUsernames(ctx context.Context, orgSFID, roleName string) ([]string, error) {
	if strings.TrimSpace(orgSFID) == "" || strings.TrimSpace(roleName) == "" {
		return nil, fmt.Errorf("organization sfid and role name are required")
	}
	tok, err := token.GetToken()
	if err != nil {
		return nil, err
	}
	holders := map[string]bool{}
	for offset := 0; ; {
		var page struct {
			Userroles map[string][]struct {
				RoleName string `json:"role_name"`
				Scopes   []struct {
					ObjectID string `json:"object_id"`
				} `json:"scopes"`
			} `json:"userroles"`
			Metadata struct {
				TotalSize int `json:"TotalSize"`
			} `json:"metadata"`
		}
		query := url.Values{"orgid": {orgSFID}, "scopetype": {"all"}, "rolenames": {roleName}, "limit": {fmt.Sprint(orgGrantsPageSize)}, "offset": {fmt.Sprint(offset)}}
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/acs/v1/api/users/rolescopes/organization?%s", ac.apiGwURL, query.Encode()), nil)
		if reqErr != nil {
			return nil, reqErr
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Accept", "application/json")
		req.Header.Set("X-LFX-CACHE", "false")
		resp, doErr := orgGrantsHTTPClient.Do(req)
		if doErr != nil {
			return nil, doErr
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		_ = resp.Body.Close()
		if readErr != nil {
			return nil, readErr
		}
		if resp.StatusCode == http.StatusNotFound {
			break
		}
		if resp.StatusCode < 200 || resp.StatusCode > 299 {
			return nil, fmt.Errorf("acs rolescopes/organization returned %d", resp.StatusCode)
		}
		if err = json.Unmarshal(body, &page); err != nil {
			return nil, fmt.Errorf("decoding acs rolescopes/organization response: %w", err)
		}
		for username, roles := range page.Userroles {
			for _, role := range roles {
				if role.RoleName != roleName {
					continue
				}
				for _, scope := range role.Scopes {
					if scope.ObjectID == orgSFID || strings.HasSuffix(scope.ObjectID, "|"+orgSFID) {
						holders[username] = true
					}
				}
			}
		}
		if len(page.Userroles) == 0 {
			break
		}
		offset += len(page.Userroles)
		if offset >= page.Metadata.TotalSize {
			break
		}
	}
	usernames := make([]string, 0, len(holders))
	for username := range holders {
		usernames = append(usernames, username)
	}
	sort.Strings(usernames)
	return usernames, nil
}
