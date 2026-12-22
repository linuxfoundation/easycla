// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package userservice

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	ssmtypes "github.com/aws/aws-sdk-go-v2/service/ssm/types"
)

const (
	rolesOrg     = "0014100000Te0G7AAJ"
	rolesProject = "a09P000000DsCE5IAN"
	rolesManager = "cla-manager"
)

type rolesPlatform struct {
	t         *testing.T
	acsStatus int
	acsUsers  []string // one user per page entry, in order

	mu      sync.Mutex
	acsHits int
	orgHits int
}

func (p *rolesPlatform) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/oauth/token":
		_, _ = w.Write([]byte(`{"access_token":"unit-test-token","token_type":"Bearer","expires_in":3600}`))
	case "/acs/v1/api/users/rolescopes/organization":
		p.acsHits++
		q := r.URL.Query()
		if q.Get("orgid") != rolesOrg || q.Get("rolenames") != rolesManager || q.Get("scopetype") != "all" || r.Header.Get("X-LFX-CACHE") != "false" || r.Header.Get("Authorization") != "Bearer unit-test-token" {
			p.t.Errorf("unexpected ACS request: %s cache=%q", r.URL.RawQuery, r.Header.Get("X-LFX-CACHE"))
		}
		if p.acsStatus != 0 {
			w.WriteHeader(p.acsStatus)
			_, _ = w.Write([]byte(`{"message":"no records found"}`))
			return
		}
		offset, _ := strconv.Atoi(q.Get("offset"))
		limit := 2
		body := `{"userroles":{`
		for i := offset; i < len(p.acsUsers) && i < offset+limit; i++ {
			if i > offset {
				body += ","
			}
			body += p.acsUsers[i]
		}
		body += fmt.Sprintf(`},"metadata":{"Offset":%d,"PageSize":%d,"TotalSize":%d}}`, offset, limit, len(p.acsUsers))
		_, _ = w.Write([]byte(body))
	case "/organization-service/v1/orgs/" + rolesOrg + "/servicescopes":
		p.orgHits++
		_, _ = w.Write([]byte(`{"userroles":[{"Contact":{"Username":"jane"},"RoleScopes":[{"RoleName":"cla-manager","Scopes":[{"ObjectID":"` + rolesProject + `|` + rolesOrg + `"}]}]}]}`))
	default:
		p.t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusInternalServerError)
	}
}

func (p *rolesPlatform) hits() (acs, org int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.acsHits, p.orgHits
}

func acsUser(username, role, objectID string) string {
	return `"` + username + `":[{"role_name":"` + role + `","role_id":"r","scopes":[{"grant_id":"g","object_type_name":"project|organization","object_id":"` + objectID + `"}]}]`
}

func newRolesClient(t *testing.T, platform *rolesPlatform, read func(ctx context.Context, name string) (string, error)) *Client {
	t.Helper()
	t.Setenv("STAGE", "dev")
	platform.t = t
	server := httptest.NewServer(platform)
	t.Cleanup(server.Close)
	return &Client{
		platformGatewayURL: server.URL, auth0URL: server.URL + "/oauth/token",
		clientID: "id", clientSecret: "secret", audience: "audience",
		httpClient: server.Client(), readParameter: read,
	}
}

// lfx-self-serve#6694: the return page asks ACS for the cla-manager role when CLA roles go to ACS directly
func TestHasRoleReadsACSOnlyWhenTheSwitchIsOn(t *testing.T) {
	scope := rolesProject + "|" + rolesOrg
	for _, tc := range []struct {
		name      string
		value     string
		err       error
		wantACS   bool
		wantReads int // switch reads over two role checks
	}{
		{name: "on", value: "true", wantACS: true, wantReads: 1},
		{name: "on, any case", value: " True\n", wantACS: true, wantReads: 1},
		{name: "off", value: "false", wantReads: 1},
		{name: "not provisioned", err: &ssmtypes.ParameterNotFound{}, wantReads: 1},
		{name: "unreadable is not read again at once", err: errors.New("throttled"), wantReads: 1},
		{name: "not a boolean", value: "yes", wantReads: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reads := 0
			platform := &rolesPlatform{acsUsers: []string{acsUser("jane", rolesManager, scope), acsUser("mike", "cla-manager-designee", scope)}}
			client := newRolesClient(t, platform, func(_ context.Context, name string) (string, error) {
				reads++
				if name != "cla-acs-direct-roles-enabled-dev" {
					t.Errorf("unexpected parameter %s", name)
				}
				return tc.value, tc.err
			})
			for i := 0; i < 2; i++ {
				scopes, err := client.orgUserScopes(context.Background(), rolesOrg, rolesManager)
				if err != nil {
					t.Fatalf("orgUserScopes: %v", err)
				}
				if !hasProjectOrgScope(scopes, rolesProject, rolesOrg, "jane") {
					t.Errorf("jane holds %s on %s", rolesManager, scope)
				}
				if hasProjectOrgScope(scopes, rolesProject, rolesOrg, "mike") || hasProjectOrgScope(scopes, "another-project", rolesOrg, "jane") {
					t.Errorf("only jane's %s grant on %s may match", rolesManager, scope)
				}
			}
			if reads != tc.wantReads {
				t.Errorf("switch reads = %d, want %d", reads, tc.wantReads)
			}
			acsHits, orgHits := platform.hits()
			if tc.wantACS && (acsHits != 2 || orgHits != 0) {
				t.Errorf("switch on: ACS hits = %d, Organization Service hits = %d, want 2 and 0", acsHits, orgHits)
			}
			if !tc.wantACS && (acsHits != 0 || orgHits != 2) {
				t.Errorf("switch off: ACS hits = %d, Organization Service hits = %d, want 0 and 2", acsHits, orgHits)
			}
		})
	}
}

func TestDirectRolesSwitchIsReadAgainAfterThePause(t *testing.T) {
	reads := 0
	client := newRolesClient(t, &rolesPlatform{}, func(context.Context, string) (string, error) {
		reads++
		if reads == 1 {
			return "", errors.New("throttled")
		}
		return "true", nil
	})
	if client.directRoles(context.Background()) || client.directRoles(context.Background()) || reads != 1 {
		t.Fatalf("an unreadable switch is off and not read again at once, reads = %d", reads)
	}
	client.directRetryAfter = time.Time{}
	if !client.directRoles(context.Background()) || !client.directRoles(context.Background()) || reads != 2 {
		t.Fatalf("the switch is read again after the pause and then kept, reads = %d", reads)
	}
}

func TestHasRoleUsesTheSwitchedListing(t *testing.T) {
	on := func(context.Context, string) (string, error) { return "true", nil }
	platform := &rolesPlatform{acsUsers: []string{acsUser("jane", rolesManager, rolesProject+"|"+rolesOrg)}}
	client := newRolesClient(t, platform, on)
	// no project mapping store: the answer is false, after the listing was read
	if ok, err := client.HasRole(context.Background(), "jane", rolesManager, rolesOrg, "cla-group", nil); ok || err != nil {
		t.Errorf("HasRole = %t, %v", ok, err)
	}
	if acsHits, orgHits := platform.hits(); acsHits != 1 || orgHits != 0 {
		t.Errorf("ACS hits = %d, Organization Service hits = %d, want 1 and 0", acsHits, orgHits)
	}
}

func TestACSListingPagesAndErrors(t *testing.T) {
	on := func(context.Context, string) (string, error) { return "true", nil }
	scope := rolesProject + "|" + rolesOrg

	t.Run("every page is read", func(t *testing.T) {
		platform := &rolesPlatform{acsUsers: []string{acsUser("amy", rolesManager, "other|"+rolesOrg), acsUser("bob", rolesManager, "other|"+rolesOrg), acsUser("jane", rolesManager, scope)}}
		scopes, err := newRolesClient(t, platform, on).orgUserScopes(context.Background(), rolesOrg, rolesManager)
		if err != nil {
			t.Fatalf("orgUserScopes: %v", err)
		}
		if !hasProjectOrgScope(scopes, rolesProject, rolesOrg, "jane") {
			t.Error("the user of the second page must be found")
		}
		if acsHits, _ := platform.hits(); acsHits != 2 {
			t.Errorf("ACS hits = %d, want 2", acsHits)
		}
	})

	t.Run("no records is an empty listing", func(t *testing.T) {
		platform := &rolesPlatform{acsStatus: http.StatusNotFound}
		scopes, err := newRolesClient(t, platform, on).orgUserScopes(context.Background(), rolesOrg, rolesManager)
		if err != nil || hasProjectOrgScope(scopes, rolesProject, rolesOrg, "jane") {
			t.Errorf("scopes = %v, err = %v", scopes, err)
		}
	})

	t.Run("an outage is not a role and never falls back", func(t *testing.T) {
		platform := &rolesPlatform{acsStatus: http.StatusServiceUnavailable}
		client := newRolesClient(t, platform, on)
		if _, err := client.orgUserScopes(context.Background(), rolesOrg, rolesManager); err == nil {
			t.Error("an ACS outage must be an error")
		}
		if ok, err := client.HasRole(context.Background(), "jane", rolesManager, rolesOrg, "cla-group", nil); ok || err != nil {
			t.Errorf("HasRole = %t, %v", ok, err)
		}
		if _, orgHits := platform.hits(); orgHits != 0 {
			t.Errorf("Organization Service hits = %d, want 0", orgHits)
		}
	})
}
