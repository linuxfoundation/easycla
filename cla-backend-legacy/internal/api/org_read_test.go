// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	ssmtypes "github.com/aws/aws-sdk-go-v2/service/ssm/types"

	"github.com/linuxfoundation/easycla/cla-backend-legacy/internal/legacy/salesforce"
	"github.com/linuxfoundation/easycla/cla-backend-legacy/internal/legacy/userservice"
)

const orgReadSFID = "0014100000Te0G7AAJ"

// orgReadPlatform answers the Organization Service and member-service reads of one Account and counts them
type orgReadPlatform struct {
	t            *testing.T
	memberStatus int
	memberBody   string

	mu          sync.Mutex
	orgHits     int
	memberHits  int
	memberPaths []string
}

func (p *orgReadPlatform) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.URL.Path == "/oauth/token":
		_, _ = w.Write([]byte(`{"access_token":"unit-test-token","token_type":"Bearer","expires_in":3600}`))
	case strings.HasPrefix(r.URL.Path, "/organization-service/v1/orgs/"):
		p.orgHits++
		_, _ = w.Write([]byte(`{"ID":"` + strings.TrimPrefix(r.URL.Path, "/organization-service/v1/orgs/") + `","Name":"Platform Co","Domains":"platform.example","Link":"https://platform.example"}`))
	case strings.HasPrefix(r.URL.Path, "/b2b_orgs/"):
		p.memberHits++
		p.memberPaths = append(p.memberPaths, r.URL.Path)
		if r.Method != http.MethodGet || r.URL.Query().Get("v") != "1" || r.Header.Get("Authorization") != "Bearer unit-test-token" {
			p.t.Errorf("unexpected member-service request: %s %s", r.Method, r.URL)
		}
		if p.memberStatus != 0 {
			w.WriteHeader(p.memberStatus)
		}
		body := p.memberBody
		if body == "" {
			body = `{"uid":"` + orgReadSFID + `","name":"Catalogue Co","website":"https://www.catalogue.example","primary_domain":"catalogue.example"}`
		}
		_, _ = w.Write([]byte(body))
	default:
		p.t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusInternalServerError)
	}
}

func (p *orgReadPlatform) hits() (org, member int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.orgHits, p.memberHits
}

func orgReadFixture(t *testing.T, platform *orgReadPlatform, memberConfigured bool) (*orgLensAccounts, *salesforce.Service) {
	t.Helper()
	platform.t = t
	server := httptest.NewServer(platform)
	t.Cleanup(server.Close)
	t.Setenv("PLATFORM_GATEWAY_URL", server.URL)
	t.Setenv("PLATFORM_AUTH0_URL", server.URL+"/oauth/token")
	t.Setenv("PLATFORM_AUTH0_CLIENT_ID", "id")
	t.Setenv("PLATFORM_AUTH0_CLIENT_SECRET", "secret")
	t.Setenv("PLATFORM_AUTH0_AUDIENCE", "https://platform.example/")
	accounts := &orgLensAccounts{absent: true}
	if memberConfigured {
		accounts = &orgLensAccounts{base: server.URL, tokens: userservice.NewForAudience(server.Client(), "https://member.example/")}
	}
	return accounts, salesforce.NewFromEnv(server.Client())
}

func orgReadSwitchValue(value string, err error) *orgReadSwitch {
	return &orgReadSwitch{readSSM: func(context.Context, string) (string, error) { return value, err }}
}

func TestScreeningOrganizationFollowsTheSwitch(t *testing.T) {
	for _, tc := range []struct {
		name             string
		reads            *orgReadSwitch
		memberConfigured bool
		wantName         string
		wantDomains      string
		wantOrg          int
		wantMember       int
	}{
		{name: "not provisioned reads the Organization Service", reads: orgReadSwitchValue("", &ssmtypes.ParameterNotFound{}), memberConfigured: true, wantName: "Platform Co", wantDomains: "platform.example", wantOrg: 1},
		{name: "false reads the Organization Service", reads: orgReadSwitchValue("false", nil), memberConfigured: true, wantName: "Platform Co", wantDomains: "platform.example", wantOrg: 1},
		{name: "unreadable reads the Organization Service", reads: orgReadSwitchValue("", errors.New("access denied")), memberConfigured: true, wantName: "Platform Co", wantDomains: "platform.example", wantOrg: 1},
		{name: "malformed reads the Organization Service", reads: orgReadSwitchValue("1", nil), memberConfigured: true, wantName: "Platform Co", wantDomains: "platform.example", wantOrg: 1},
		{name: "true reads member-service", reads: orgReadSwitchValue(" TRUE ", nil), memberConfigured: true, wantName: "Catalogue Co", wantDomains: "catalogue.example", wantMember: 1},
		{name: "true without member-service settings keeps the Organization Service", reads: orgReadSwitchValue("true", nil), wantName: "Platform Co", wantDomains: "platform.example", wantOrg: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			platform := &orgReadPlatform{}
			accounts, service := orgReadFixture(t, platform, tc.memberConfigured)
			org, err := screeningOrganization(context.Background(), tc.reads, accounts, service, orgReadSFID)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if org.Name != tc.wantName || org.Domains != tc.wantDomains || org.ID != orgReadSFID {
				t.Errorf("organization = %+v", org)
			}
			if orgHits, memberHits := platform.hits(); orgHits != tc.wantOrg || memberHits != tc.wantMember {
				t.Errorf("reads: Organization Service %d (want %d), member-service %d (want %d)", orgHits, tc.wantOrg, memberHits, tc.wantMember)
			}
		})
	}
}

func TestScreeningOrganizationExpandsA15CharacterAccountID(t *testing.T) {
	platform := &orgReadPlatform{}
	accounts, service := orgReadFixture(t, platform, true)
	org, err := screeningOrganization(context.Background(), orgReadSwitchValue("true", nil), accounts, service, orgReadSFID[:15])
	if err != nil || org == nil || org.ID != orgReadSFID || org.Name != "Catalogue Co" {
		t.Fatalf("organization = %+v, error = %v", org, err)
	}
	platform.mu.Lock()
	defer platform.mu.Unlock()
	if platform.orgHits != 0 || len(platform.memberPaths) != 1 || platform.memberPaths[0] != "/b2b_orgs/"+orgReadSFID {
		t.Errorf("reads: Organization Service %d, member-service %v", platform.orgHits, platform.memberPaths)
	}
}

func TestScreeningOrganizationFromMemberServiceFailsClosed(t *testing.T) {
	for _, tc := range []struct {
		name       string
		sfid       string
		status     int
		body       string
		wantMember int
		wantInErr  string
	}{
		{name: "outside the catalogue", sfid: orgReadSFID, status: http.StatusNotFound, body: `{"message":"not found"}`, wantMember: 1, wantInErr: "answered 404"},
		{name: "not a live Account", sfid: orgReadSFID, status: http.StatusForbidden, body: `{"message":"forbidden"}`, wantMember: 1, wantInErr: "answered 403"},
		{name: "outage", sfid: orgReadSFID, status: http.StatusServiceUnavailable, body: `{"message":"down"}`, wantMember: 1, wantInErr: "answered 503"},
		{name: "another organization", sfid: orgReadSFID, body: `{"uid":"0014100000Te02DAAR","name":"Other"}`, wantMember: 1, wantInErr: "different organization"},
		{name: "legacy id is never sent", sfid: "lfSxNTg4h3sUHj6gbt", wantInErr: "not a Salesforce Account id"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			platform := &orgReadPlatform{memberStatus: tc.status, memberBody: tc.body}
			accounts, service := orgReadFixture(t, platform, true)
			org, err := screeningOrganization(context.Background(), orgReadSwitchValue("true", nil), accounts, service, tc.sfid)
			if err == nil || org != nil || !strings.Contains(err.Error(), tc.wantInErr) {
				t.Fatalf("organization = %+v, error = %v, want an error with %q", org, err, tc.wantInErr)
			}
			if orgHits, memberHits := platform.hits(); orgHits != 0 || memberHits != tc.wantMember {
				t.Errorf("reads: Organization Service %d (want 0), member-service %d (want %d)", orgHits, memberHits, tc.wantMember)
			}
		})
	}
}

func TestOrgReadSwitchIsReadOncePerProcess(t *testing.T) {
	reads := 0
	sw := &orgReadSwitch{readSSM: func(context.Context, string) (string, error) {
		reads++
		if reads == 1 {
			return "", errors.New("throttled")
		}
		return "true", nil
	}}
	if sw.enabled(context.Background()) || sw.enabled(context.Background()) {
		t.Fatal("an unreadable switch is off")
	}
	if reads != 1 {
		t.Fatalf("reads = %d, want 1: an unreadable switch is not read again at once", reads)
	}
	sw.retryAfter = time.Time{}
	if !sw.enabled(context.Background()) || !sw.enabled(context.Background()) {
		t.Fatal("the switch is on once it is readable")
	}
	if reads != 2 {
		t.Errorf("reads = %d, want 2: the unreadable answer is read again after the pause, the readable one is kept", reads)
	}
}
