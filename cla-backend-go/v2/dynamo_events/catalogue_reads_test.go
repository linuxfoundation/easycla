// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package dynamo_events

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/linuxfoundation/easycla/cla-backend-go/config"
	"github.com/linuxfoundation/easycla/cla-backend-go/token"
	"github.com/linuxfoundation/easycla/cla-backend-go/utils"
	acsService "github.com/linuxfoundation/easycla/cla-backend-go/v2/acs-service"
	memberService "github.com/linuxfoundation/easycla/cla-backend-go/v2/member-service"
	organizationService "github.com/linuxfoundation/easycla/cla-backend-go/v2/organization-service"
	projectService "github.com/linuxfoundation/easycla/cla-backend-go/v2/project-service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type streamCatalogue struct {
	t         *testing.T
	forbidden bool
	org       *memberService.B2BOrg
	err       error
	calls     int
}

func (c *streamCatalogue) GetB2BOrg(_ context.Context, uid string) (*memberService.B2BOrg, error) {
	if c.forbidden {
		c.t.Errorf("member-service must not be called, got GetB2BOrg(%s)", uid)
	}
	c.calls++
	return c.org, c.err
}

// lfx-self-serve#6693: the organization name of the role removal is read from member-service when that switch is on;
// a company outside the catalogue only loses the name, the roles are removed all the same
func TestRoleRemovalReadsTheOrganizationName(t *testing.T) {
	const (
		platformURL = "https://stream-catalogue.invalid"
		accountID   = "0014100000Te0G7AAJ"
		projectID   = "a0941000002wByZAAU"
	)
	var mu sync.Mutex
	orgReads, removals := 0, 0
	tokenServed := make(chan struct{})
	var tokenOnce sync.Once
	transport := designeeStreamHTTP(func(r *http.Request) (*http.Response, error) {
		status, body := http.StatusOK, ""
		switch {
		case strings.HasSuffix(r.URL.Path, "/token"):
			body = `{"access_token":"catalogue-test-token","token_type":"Bearer","expires_in":3600}`
			tokenOnce.Do(func() { close(tokenServed) })
		case r.URL.Path == "/project-service/v1/projects/"+projectID:
			body = `{"ID":"` + projectID + `","Name":"Project"}`
		case r.URL.Path == "/organization-service/v1/orgs/"+accountID:
			mu.Lock()
			orgReads++
			mu.Unlock()
			body = `{"ID":"` + accountID + `","Name":"Platform Co"}`
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/api/object-types"):
			body = `[{"type_id":11,"name":"project|organization"}]`
		case r.Method == http.MethodDelete && r.URL.Path == "/acs/v1/api/object-types/11/roles":
			mu.Lock()
			removals++
			mu.Unlock()
			status = http.StatusNoContent
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
			return nil, fmt.Errorf("unexpected request: %s %s", r.Method, r.URL)
		}
		return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})
	oldTransport, oldClient := http.DefaultTransport, http.DefaultClient
	http.DefaultTransport, http.DefaultClient = transport, &http.Client{Transport: transport}
	t.Cleanup(func() { http.DefaultTransport, http.DefaultClient = oldTransport, oldClient })
	token.Init("test-client", "test-secret", platformURL+"/oauth/token", "test-audience")
	select {
	case <-tokenServed:
	case <-time.After(5 * time.Second):
		t.Fatal("mock token initialization did not complete")
	}
	acsService.InitClient(platformURL, "test-key")
	organizationService.InitClient(platformURL, nil)
	projectService.InitClient(platformURL)

	originalConfig := config.GetConfig()
	configPath := filepath.Join(t.TempDir(), "config.json")
	loadConfig := func(value config.Config) {
		data, err := json.Marshal(value)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(configPath, data, 0600))
		_, err = config.LoadConfig(configPath, nil, "")
		require.NoError(t, err)
	}
	t.Cleanup(func() {
		loadConfig(originalConfig)
		organizationService.SetOrganizationCatalogue(nil)
	})

	for _, tc := range []struct {
		name         string
		readOrg      bool
		catalogue    *streamCatalogue
		wantOrgReads int
		wantAsked    int
	}{
		{name: "switch off reads the Organization Service", catalogue: &streamCatalogue{forbidden: true}, wantOrgReads: 1},
		{name: "switch on reads member-service", readOrg: true, catalogue: &streamCatalogue{org: &memberService.B2BOrg{UID: accountID, Name: "Catalogue Co"}}, wantAsked: 1},
		{name: "switch on, outside the catalogue", readOrg: true, catalogue: &streamCatalogue{err: memberService.ErrOrgNotFound}, wantAsked: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mu.Lock()
			orgReads, removals = 0, 0
			mu.Unlock()
			tc.catalogue.t = t
			updated := originalConfig
			updated.MemberService.ReadOrgEnabled = tc.readOrg
			loadConfig(updated)
			organizationService.SetOrganizationCatalogue(tc.catalogue)
			recorder := &designeeStreamEvents{}
			svc := service{eventsRepo: recorder}

			err := svc.removeCLAPermissionsByProjectOrganizationRole(context.Background(), projectID, accountID, []string{utils.CLAManagerRole})

			require.NoError(t, err)
			mu.Lock()
			defer mu.Unlock()
			assert.Equal(t, tc.wantOrgReads, orgReads)
			assert.Equal(t, tc.wantAsked, tc.catalogue.calls)
			assert.Equal(t, 1, removals, "the roles are removed in every case")
			require.Len(t, recorder.recorded, 1)
			assert.Equal(t, accountID, recorder.recorded[0].EventCompanySFID)
		})
	}
}
