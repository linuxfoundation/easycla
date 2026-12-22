// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package cla_manager

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/linuxfoundation/easycla/cla-backend-go/config"
	v1User "github.com/linuxfoundation/easycla/cla-backend-go/user"
	memberService "github.com/linuxfoundation/easycla/cla-backend-go/v2/member-service"
	v2OrgService "github.com/linuxfoundation/easycla/cla-backend-go/v2/organization-service"
)

// managerCatalogue is a member-service stand-in for the organization reads
type managerCatalogue struct {
	org   *memberService.B2BOrg
	err   error
	calls []string
}

func (c *managerCatalogue) GetB2BOrg(_ context.Context, uid string) (*memberService.B2BOrg, error) {
	c.calls = append(c.calls, uid)
	return c.org, c.err
}

func withOrgCatalogue(t *testing.T, catalogue v2OrgService.OrganizationCatalogue) {
	t.Helper()
	previousConfig := config.GetConfig()
	configPath := filepath.Join(t.TempDir(), "config.json")
	load := func(value config.Config) {
		data, err := json.Marshal(value)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(configPath, data, 0600))
		_, err = config.LoadConfig(configPath, nil, "")
		require.NoError(t, err)
	}
	t.Cleanup(func() {
		load(previousConfig)
		v2OrgService.SetOrganizationCatalogue(nil)
	})
	updated := previousConfig
	updated.MemberService.ReadOrgEnabled = true
	updated.ACSDirectCLARolesEnabled = true
	load(updated)
	v2OrgService.SetOrganizationCatalogue(catalogue)
}

// lfx-self-serve#6693: the company a contributor asks the admins about is read from member-service when that switch is on
func TestInviteCompanyAdminReadsTheCatalogue(t *testing.T) {
	const orgRead = "GET " + notReadyOrgPath
	t.Run("the catalogue names the company", func(t *testing.T) {
		catalogue := &managerCatalogue{org: &memberService.B2BOrg{UID: notReadyCompanySFID, Name: "Catalogue Co"}}
		withOrgCatalogue(t, catalogue)
		transport := orgAdminTransport(true)
		setupNotReadyHTTP(t, transport)
		sender := installEmailSender(t)
		svc := newNotReadyService(t)
		svc.easyCLAUserService = orgAdminEasyCLAUsers{}
		svc.emailTemplateService = &fakeEmailTemplateService{}

		designees, err := svc.InviteCompanyAdmin(context.Background(), true, notReadyCompany.CompanyID, notReadyClaGroupID,
			"admin@example.invalid", "Admin", &v1User.User{UserID: notReadyRequester}, "")

		require.NoError(t, err)
		require.Len(t, designees, 1)
		require.Len(t, sender.sent, 1, "the organization was found, so its admins were asked")
		assert.Equal(t, []string{notReadyCompanySFID}, catalogue.calls)
		assert.Zero(t, transport.count(orgRead), "the Organization Service must not be read")
	})
	t.Run("a company outside the catalogue still asks the admins ACS lists", func(t *testing.T) {
		catalogue := &managerCatalogue{err: memberService.ErrOrgNotFound}
		withOrgCatalogue(t, catalogue)
		transport := orgAdminTransport(true)
		setupNotReadyHTTP(t, transport)
		sender := installEmailSender(t)
		svc := newNotReadyService(t)
		svc.easyCLAUserService = orgAdminEasyCLAUsers{}
		svc.emailTemplateService = &fakeEmailTemplateService{}

		designees, err := svc.InviteCompanyAdmin(context.Background(), true, notReadyCompany.CompanyID, notReadyClaGroupID,
			"admin@example.invalid", "Admin", &v1User.User{UserID: notReadyRequester}, "")

		require.NoError(t, err)
		require.Len(t, designees, 1)
		require.Len(t, sender.sent, 1, "ACS lists an admin, so the admin is asked under the saved company name")
		assert.Equal(t, []string{orgAdminEmail}, sender.sent[0].recipients)
		assert.Len(t, catalogue.calls, 1)
		assert.Zero(t, transport.count(orgRead))
	})
	t.Run("a company outside the catalogue asks the Organization Service admins when roles do not go to ACS", func(t *testing.T) {
		catalogue := &managerCatalogue{err: memberService.ErrOrgNotFound}
		withOrgCatalogue(t, catalogue)
		withDirectCLARoles(t, false)
		transport := orgAdminTransport(false)
		setupNotReadyHTTP(t, transport)
		sender := installEmailSender(t)
		svc := newNotReadyService(t)
		svc.easyCLAUserService = orgAdminEasyCLAUsers{}
		svc.emailTemplateService = &fakeEmailTemplateService{}

		designees, err := svc.InviteCompanyAdmin(context.Background(), true, notReadyCompany.CompanyID, notReadyClaGroupID,
			"admin@example.invalid", "Admin", &v1User.User{UserID: notReadyRequester}, "")

		require.NoError(t, err)
		require.Len(t, designees, 1)
		require.Len(t, sender.sent, 1)
		assert.Len(t, catalogue.calls, 1)
		assert.Zero(t, transport.count(orgRead))
		assert.Equal(t, 1, transport.count("GET "+notReadyOrgPath+"/adminscopes"))
	})
	t.Run("a company outside the catalogue with no admin in ACS has nobody to ask", func(t *testing.T) {
		catalogue := &managerCatalogue{err: memberService.ErrOrgNotFound}
		withOrgCatalogue(t, catalogue)
		transport := orgAdminTransport(true)
		transport.acsScopes = noACSGrants
		setupNotReadyHTTP(t, transport)

		designees, err := newNotReadyService(t).InviteCompanyAdmin(context.Background(), true, notReadyCompany.CompanyID, notReadyClaGroupID,
			"admin@example.invalid", "Admin", &v1User.User{UserID: notReadyRequester}, "")

		require.ErrorIs(t, err, ErrNoOrgAdmins)
		assert.Nil(t, designees)
		assert.Len(t, catalogue.calls, 1)
		assert.Zero(t, transport.count(orgRead))
	})
}
