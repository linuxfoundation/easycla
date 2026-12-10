// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package api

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
	"sync"
	"time"

	ssmtypes "github.com/aws/aws-sdk-go-v2/service/ssm/types"

	"github.com/linuxfoundation/easycla/cla-backend-legacy/internal/config"
	"github.com/linuxfoundation/easycla/cla-backend-legacy/internal/legacy/salesforce"
	"github.com/linuxfoundation/easycla/cla-backend-legacy/internal/logging"
	"github.com/linuxfoundation/easycla/cla-backend-legacy/internal/store"
)

// orgReadSwitch is the cla-member-service-read-org-enabled-<stage> switch; an unreadable one is read again after a pause.
type orgReadSwitch struct {
	mu         sync.Mutex
	known      bool
	on         bool
	retryAfter time.Time
	readSSM    func(ctx context.Context, name string) (string, error)
}

var orgReads = &orgReadSwitch{}

func (s *orgReadSwitch) enabled(ctx context.Context) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.known {
		return s.on
	}
	if time.Now().Before(s.retryAfter) {
		return false
	}
	read := s.readSSM
	if read == nil {
		read = config.GetSSMParameter
	}
	name := "cla-member-service-read-org-enabled-" + store.StageFromEnv()
	value, err := read(ctx, name)
	var notFound *ssmtypes.ParameterNotFound
	if errors.As(err, &notFound) {
		s.known = true
		return false
	}
	if err != nil {
		if ctx.Err() == nil {
			s.retryAfter = time.Now().Add(sssConfigRetryInterval)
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
	s.on, s.known = enabled, true
	return enabled
}

// accountID18 appends the checksum suffix to a 15-character Salesforce id
func accountID18(id string) string {
	if len(id) != 15 {
		return id
	}
	suffix := make([]byte, 3)
	for g := range suffix {
		bits := 0
		for j := 0; j < 5; j++ {
			c := id[g*5+j]
			switch {
			case c >= 'A' && c <= 'Z':
				bits |= 1 << j
			case (c < 'a' || c > 'z') && (c < '0' || c > '9'):
				return id
			}
		}
		suffix[g] = accountIDSuffixChars[bits]
	}
	return id + string(suffix)
}

// organization reads the Account of the sanctions screen from member-service.
func (a *orgLensAccounts) organization(ctx context.Context, companySFID string) (*salesforce.Organization, error) {
	id := canonicalAccountID(accountID18(strings.TrimSpace(companySFID)))
	if len(id) != 18 || !strings.HasPrefix(id, "001") {
		return nil, fmt.Errorf("%s is not a Salesforce Account id", companySFID)
	}
	base, tokens, httpClient, err := a.client(ctx)
	if err != nil {
		return nil, err
	}
	token, err := tokens.AccessToken(ctx)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/b2b_orgs/"+url.PathEscape(id)+"?v=1", http.NoBody)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	_ = resp.Body.Close()
	if readErr != nil {
		return nil, readErr
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("member-service answered %d for organization %s", resp.StatusCode, id)
	}
	var record struct {
		UID           string `json:"uid"`
		Name          string `json:"name"`
		Website       string `json:"website"`
		PrimaryDomain string `json:"primary_domain"`
	}
	if err = json.Unmarshal(body, &record); err != nil {
		return nil, fmt.Errorf("decode member-service organization: %w", err)
	}
	if canonicalAccountID(strings.TrimSpace(record.UID)) != id {
		return nil, fmt.Errorf("member-service returned a different organization for %s", id)
	}
	return &salesforce.Organization{ID: id, Name: record.Name, Domains: record.PrimaryDomain, Link: record.Website}, nil
}

// screeningOrganization is the organization of the sanctions screen: the Organization Service record, or the
// member-service one when that switch is on and member-service is configured.
func screeningOrganization(ctx context.Context, reads *orgReadSwitch, accounts *orgLensAccounts, platform *salesforce.Service, companySFID string) (*salesforce.Organization, error) {
	if reads.enabled(ctx) {
		org, err := accounts.organization(ctx, companySFID)
		if !errors.Is(err, errOrgLensNoMemberService) {
			return org, err
		}
	}
	return platform.GetOrganization(ctx, companySFID)
}
