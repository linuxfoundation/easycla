// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package member_service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// cataloguePageMax is the largest page the platform query service returns
const cataloguePageMax = 1000

// domainSearchPages is the most search pages one domain lookup reads per search term
const domainSearchPages = 5

// SearchB2BOrgs searches the Salesforce B2B catalogue by name through the platform query service; more reports
// matches beyond limit.
func (c *Client) SearchB2BOrgs(ctx context.Context, name string, limit int) (orgs []*B2BOrg, more bool, err error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, false, nil
	}
	return c.queryB2BOrgs(ctx, url.Values{"name": {name}, "sort": {"best_match"}}, limit)
}

// FindB2BOrgsByDomain returns the catalogue organizations whose primary domain is the website's host, in any case and
// with or without a leading www.; more reports matches beyond limit or beyond the pages read.
func (c *Client) FindB2BOrgsByDomain(ctx context.Context, website string, limit int) (orgs []*B2BOrg, more bool, err error) {
	domain := WebsiteDomain(website)
	if domain == "" {
		return nil, false, nil
	}
	if limit <= 0 || limit > cataloguePageMax {
		limit = cataloguePageMax
	}
	seen := map[string]bool{}
	for _, term := range []string{domain, "www." + domain} {
		pageToken := ""
		for page := 1; ; page++ {
			query := url.Values{"name": {term}}
			if pageToken != "" {
				query.Set("page_token", pageToken)
			}
			found, next, findErr := c.queryB2BOrgsPage(ctx, query, cataloguePageMax)
			if findErr != nil {
				return nil, false, findErr
			}
			for _, org := range found {
				if WebsiteDomain(org.PrimaryDomain) == domain && !seen[org.UID] {
					seen[org.UID] = true
					orgs = append(orgs, org)
				}
			}
			if pageToken = next; pageToken == "" {
				break
			}
			if page == domainSearchPages {
				more = true
				break
			}
		}
	}
	if len(orgs) > limit {
		orgs, more = orgs[:limit], true
	}
	return orgs, more, nil
}

// WebsiteDomain is the lower-case host of a website without scheme, port, path and a leading www.
func WebsiteDomain(website string) string {
	website = strings.ToLower(strings.TrimSpace(website))
	if website == "" {
		return ""
	}
	if !strings.Contains(website, "://") {
		website = "http://" + website
	}
	u, err := url.Parse(website)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(u.Hostname(), "www.")
}

func (c *Client) queryB2BOrgs(ctx context.Context, query url.Values, limit int) ([]*B2BOrg, bool, error) {
	orgs, pageToken, err := c.queryB2BOrgsPage(ctx, query, limit)
	return orgs, pageToken != "", err
}

func (c *Client) queryB2BOrgsPage(ctx context.Context, query url.Values, limit int) ([]*B2BOrg, string, error) {
	if limit <= 0 || limit > cataloguePageMax {
		limit = cataloguePageMax
	}
	query.Set("type", "b2b_org")
	query.Set("page_size", strconv.Itoa(limit))
	query.Set("v", "1")
	tok, err := c.getToken(ctx)
	if err != nil {
		return nil, "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.cfg.BaseURL+"/query/resources?"+query.Encode(), nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Accept", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	_ = resp.Body.Close()
	if readErr != nil {
		return nil, "", readErr
	}
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized:
		c.forgetToken(tok)
		return nil, "", &AuthError{Status: resp.StatusCode, Message: responseMessage(body, resp.Status)}
	case http.StatusForbidden:
		return nil, "", &AuthError{Status: resp.StatusCode, Message: responseMessage(body, resp.Status)}
	default:
		return nil, "", fmt.Errorf("query-service: GET /query/resources returned %d: %s", resp.StatusCode, responseMessage(body, resp.Status))
	}
	var page struct {
		Resources []struct {
			ID   string  `json:"id"`
			Data *B2BOrg `json:"data"`
		} `json:"resources"`
		PageToken string `json:"page_token"`
	}
	if err = json.Unmarshal(body, &page); err != nil {
		return nil, "", fmt.Errorf("query-service: decoding the b2b org search response: %w", err)
	}
	orgs := make([]*B2BOrg, 0, len(page.Resources))
	for _, resource := range page.Resources {
		if resource.Data == nil {
			continue
		}
		uid := resource.Data.UID
		if uid == "" {
			uid = strings.TrimPrefix(resource.ID, "b2b_org:")
		}
		sfid, ok := sfid18(uid)
		if !ok {
			continue
		}
		resource.Data.UID = sfid
		orgs = append(orgs, resource.Data)
	}
	return orgs, page.PageToken, nil
}
