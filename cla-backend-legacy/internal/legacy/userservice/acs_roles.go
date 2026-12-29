// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package userservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	ssmtypes "github.com/aws/aws-sdk-go-v2/service/ssm/types"

	"github.com/linuxfoundation/easycla/cla-backend-legacy/internal/config"
	"github.com/linuxfoundation/easycla/cla-backend-legacy/internal/logging"
	"github.com/linuxfoundation/easycla/cla-backend-legacy/internal/store"
)

const (
	acsRoleScopesPageSize    = 100
	directRolesRetryInterval = 30 * time.Second
)

// directRoles reports the cla-acs-direct-roles-enabled-<stage> switch; an unreadable switch is read again after a pause.
func (c *Client) directRoles(ctx context.Context) bool {
	c.directMu.Lock()
	defer c.directMu.Unlock()
	if c.directKnown {
		return c.direct
	}
	if time.Now().Before(c.directRetryAfter) {
		return false
	}
	read := c.readParameter
	if read == nil {
		read = config.GetSSMParameter
	}
	name := "cla-acs-direct-roles-enabled-" + store.StageFromEnv()
	value, err := read(ctx, name)
	var notFound *ssmtypes.ParameterNotFound
	if errors.As(err, &notFound) {
		c.directKnown = true
		return false
	}
	if err != nil {
		if ctx.Err() == nil {
			c.directRetryAfter = time.Now().Add(directRolesRetryInterval)
		}
		logging.Warnf("%s unreadable - keeping the Organization Service path: %v", name, err)
		return false
	}
	value = strings.ToLower(strings.TrimSpace(value))
	enabled, parseErr := strconv.ParseBool(value)
	if parseErr != nil || strconv.FormatBool(enabled) != value {
		logging.Warnf("%s must be true or false - keeping the Organization Service path", name)
		enabled = false
	}
	c.direct, c.directKnown = enabled, true
	return enabled
}

func (c *Client) orgUserScopes(ctx context.Context, organizationID, role string) (map[string]any, error) {
	if c.directRoles(ctx) {
		return c.listACSOrgUserScopes(ctx, organizationID, role)
	}
	return c.listOrgUserScopes(ctx, organizationID, role)
}

// listACSOrgUserScopes reads the role's grants on the organization from ACS, uncached, in the shape hasProjectOrgScope reads.
func (c *Client) listACSOrgUserScopes(ctx context.Context, organizationID, role string) (map[string]any, error) {
	base := strings.TrimRight(strings.TrimSpace(c.platformGatewayURL), "/")
	if base == "" {
		return nil, errors.New("PLATFORM_GATEWAY_URL is empty")
	}
	tok, err := c.getAccessToken(ctx)
	if err != nil {
		return nil, err
	}
	userRoles := []any{}
	for offset := 0; ; {
		query := url.Values{
			"orgid": {organizationID}, "scopetype": {"all"}, "rolenames": {role},
			"limit": {strconv.Itoa(acsRoleScopesPageSize)}, "offset": {strconv.Itoa(offset)},
		}
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, base+"/acs/v1/api/users/rolescopes/organization?"+query.Encode(), http.NoBody)
		if reqErr != nil {
			return nil, reqErr
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Accept", "application/json")
		req.Header.Set("X-LFX-CACHE", "false")
		resp, doErr := c.httpClient.Do(req)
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
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, fmt.Errorf("acs rolescopes/organization status %d", resp.StatusCode)
		}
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
		if err = json.Unmarshal(body, &page); err != nil {
			return nil, err
		}
		for username, roles := range page.Userroles {
			scopes := []any{}
			for _, granted := range roles {
				if granted.RoleName != role {
					continue
				}
				for _, scope := range granted.Scopes {
					scopes = append(scopes, map[string]any{"ObjectID": scope.ObjectID})
				}
			}
			if len(scopes) > 0 {
				userRoles = append(userRoles, map[string]any{
					"Contact":    map[string]any{"Username": username},
					"RoleScopes": []any{map[string]any{"Scopes": scopes}},
				})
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
	return map[string]any{"userroles": userRoles}, nil
}
