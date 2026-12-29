// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package cla_manager

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/linuxfoundation/easycla/cla-backend-go/emails"
	"github.com/linuxfoundation/easycla/cla-backend-go/token"
	"github.com/linuxfoundation/easycla/cla-backend-go/utils"
	v2AcsService "github.com/linuxfoundation/easycla/cla-backend-go/v2/acs-service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type sentInvite struct {
	RoleName string `json:"role_name"`
	Scope    string `json:"scope"`
	ScopeID  string `json:"scope_id"`
	Subject  string `json:"subject"`
	Body     string `json:"body"`
}

// inviteHTTP answers the token endpoint and records the ACS invites; anything else fails the test (no network)
type inviteHTTP struct {
	t       *testing.T
	mu      sync.Mutex
	invites []sentInvite
}

func (h *inviteHTTP) RoundTrip(r *http.Request) (*http.Response, error) {
	response := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Request: r}
	switch {
	case r.URL.Host == designeeAuthHost && r.URL.Path == notReadyOAuthPath:
		response.Body = io.NopCloser(strings.NewReader(`{"access_token":"unit-test-token","token_type":"Bearer","expires_in":3600}`))
		designeeTokenClose.Do(func() { close(designeeTokenServed) })
	case r.URL.Host == designeePlatformHost && r.Method == http.MethodPost && r.URL.Path == "/acs/v1/api/invites/sendinvite":
		var invite sentInvite
		if err := json.NewDecoder(r.Body).Decode(&invite); err != nil {
			h.t.Errorf("invite body: %v", err)
			return nil, err
		}
		h.mu.Lock()
		h.invites = append(h.invites, invite)
		h.mu.Unlock()
		response.StatusCode = http.StatusCreated
		response.Body = io.NopCloser(strings.NewReader(`{}`))
	default:
		h.t.Errorf("unexpected HTTP request (no network allowed): %s %s", r.Method, r.URL)
		return nil, fmt.Errorf("unexpected HTTP request: %s %s", r.Method, r.URL)
	}
	return response, nil
}

func setupInviteHTTP(t *testing.T) *inviteHTTP {
	t.Helper()
	transport := &inviteHTTP{t: t}
	oldTransport, oldClient := http.DefaultTransport, http.DefaultClient
	http.DefaultTransport = transport
	http.DefaultClient = &http.Client{Transport: transport}
	t.Cleanup(func() { http.DefaultTransport, http.DefaultClient = oldTransport, oldClient })
	designeeTokenInit.Do(func() {
		token.Init("test-client", "test-secret", "https://"+designeeAuthHost+notReadyOAuthPath, "test-audience")
	})
	select {
	case <-designeeTokenServed:
	case <-time.After(5 * time.Second):
		require.FailNow(t, "mock token initialization did not complete")
	}
	v2AcsService.InitClient("https://"+designeePlatformHost, "api-key")
	return transport
}

func TestInvitesOfAUserWithNoLFIDDoNotNameTheCorporateConsole(t *testing.T) {
	for name, send := range map[string]func(s *service) error{
		"named by a contributor": func(s *service) error {
			return s.SendDesigneeEmailToUserWithNoLFID(context.Background(), DesigneeEmailToUserWithNoLFIDModel{
				userWithNoLFIDName:  "New Manager",
				userWithNoLFIDEmail: "new.manager@acme.invalid",
				contributorModel:    emails.Contributor{Email: "dev@acme.invalid", Username: "dev", EmailLabel: utils.EmailLabel, UsernameLabel: utils.UserLabel},
				projectNames:        []string{"My Project"},
				projectSFIDs:        []string{"project-sfid"},
				foundationSFID:      "foundation-sfid",
				role:                utils.CLADesigneeRole,
				companyName:         "Acme",
				organizationID:      designeeCompanySFID,
			})
		},
		"named by a CLA manager": func(s *service) error {
			return s.SendEmailToUserWithNoLFID(context.Background(), EmailToUserWithNoLFIDModel{
				projectName:         "My Project",
				requesterUsername:   "manager",
				requesterEmail:      "manager@acme.invalid",
				userWithNoLFIDName:  "New Manager",
				userWithNoLFIDEmail: "new.manager@acme.invalid",
				organizationID:      designeeCompanySFID,
				companyName:         "Acme",
				projectID:           "project-sfid",
				role:                utils.CLADesigneeRole,
			})
		},
	} {
		t.Run(name, func(t *testing.T) {
			transport := setupInviteHTTP(t)
			require.NoError(t, send(&service{emailTemplateService: &fakeEmailTemplateService{}}))

			transport.mu.Lock()
			defer transport.mu.Unlock()
			require.Len(t, transport.invites, 2)
			primary, contact := transport.invites[0], transport.invites[1]
			assert.Equal(t, utils.CLADesigneeRole, primary.RoleName)
			assert.Equal(t, utils.ContactRole, contact.RoleName)
			assert.Equal(t, "organization", contact.Scope)
			assert.Equal(t, designeeCompanySFID, contact.ScopeID)
			assert.Equal(t, "EasyCLA: Invitation to access EasyCLA for Acme", contact.Subject)
			assert.NotEmpty(t, contact.Body)
			for _, invite := range transport.invites {
				assert.NotContains(t, invite.Subject, "Corporate Console")
			}
		})
	}
}
