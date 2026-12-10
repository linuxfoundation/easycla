// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package cla_manager

import (
	"context"
	"fmt"
	"testing"

	"github.com/LF-Engineering/lfx-kit/auth"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/linuxfoundation/easycla/cla-backend-go/events"
	v1Models "github.com/linuxfoundation/easycla/cla-backend-go/gen/v1/models"
	v1User "github.com/linuxfoundation/easycla/cla-backend-go/user"
	easyCLAUser "github.com/linuxfoundation/easycla/cla-backend-go/users"
)

const (
	orgAdminUsername = "ada-admin"
	orgAdminSFID     = "0034100000AdaAdmin"
	orgAdminName     = "Ada Admin"
	orgAdminEmail    = "ada.admin@corp.example"
	orgAdminMasked   = "a*******n@c**p.example"
	orgAdminByIDPath = "/user-service/v1/v1/users/" + orgAdminSFID
)

type orgAdminEasyCLAUsers struct {
	easyCLAUser.Service
}

func (orgAdminEasyCLAUsers) GetUser(userID string) (*v1Models.User, error) {
	return &v1Models.User{UserID: userID, LfUsername: "contributor", Username: "Contributor"}, nil
}

func orgAdminTransport(direct bool) *notReadyHTTP {
	user := `{"ID":"` + orgAdminSFID + `","Username":"` + orgAdminUsername + `","Name":"` + orgAdminName + `","Emails":[{"EmailAddress":"` + orgAdminEmail + `","IsPrimary":true}]}`
	if direct {
		return &notReadyHTTP{
			orgStatus: 200,
			users:     `{"Data":[` + user + `],"Metadata":{"TotalSize":1}}`,
			acsScopes: `{"userroles":{
				"` + orgAdminUsername + `":[{"role_name":"company-admin","role_id":"admin-role","scopes":[{"grant_id":"g1","object_type_name":"organization","object_id":"` + notReadyCompanySFID + `"}]}],
				"mia-manager":[{"role_name":"cla-manager","role_id":"manager-role","scopes":[{"grant_id":"g2","object_type_name":"project|organization","object_id":"` + notReadyProjectSFID + `|` + notReadyCompanySFID + `"}]}]},
				"metadata":{"TotalSize":2}}`,
		}
	}
	return &notReadyHTTP{
		orgStatus: 200, adminStatus: 200, userByID: user,
		adminBody: `{"userroles":[{"Contact":{"ID":"` + orgAdminSFID + `","Username":"` + orgAdminUsername + `","Name":"` + orgAdminName + `","EmailAddress":"` + orgAdminMasked + `"}}],"Metadata":{"TotalSize":1}}`,
	}
}

func assertOrgAdminReads(t *testing.T, transport *notReadyHTTP, direct bool) {
	t.Helper()
	if direct {
		assert.Zero(t, transport.count("GET "+notReadyOrgPath+"/adminscopes"), "the admins are read from ACS, not from the Organization Service")
		assert.Equal(t, 1, transport.count("GET "+notReadyACSGrantsPath))
		assert.Equal(t, 1, transport.count("GET "+notReadyUsersPath), "one user lookup by username per admin")
		assert.Zero(t, transport.count("GET "+orgAdminByIDPath))
		return
	}
	assert.Equal(t, 1, transport.count("GET "+notReadyOrgPath+"/adminscopes"))
	assert.Zero(t, transport.count("GET "+notReadyACSGrantsPath))
	assert.Zero(t, transport.count("GET "+notReadyUsersPath))
	assert.Equal(t, 1, transport.count("GET "+orgAdminByIDPath))
}

// lfx-self-serve#6694: the company admins a contributor notifies come from ACS when CLA roles go to ACS directly
func TestInviteCompanyAdminNotifiesTheAdminsOfTheCompany(t *testing.T) {
	for _, direct := range []bool{true, false} {
		t.Run(fmt.Sprintf("direct=%t", direct), func(t *testing.T) {
			withDirectCLARoles(t, direct)
			transport := orgAdminTransport(direct)
			setupNotReadyHTTP(t, transport)
			sender := installEmailSender(t)
			svc := newNotReadyService(t)
			svc.easyCLAUserService = orgAdminEasyCLAUsers{}
			svc.emailTemplateService = &fakeEmailTemplateService{}

			designees, err := svc.InviteCompanyAdmin(context.Background(), true, notReadyCompany.CompanyID, notReadyClaGroupID,
				"admin@example.invalid", "Admin", &v1User.User{UserID: notReadyRequester}, "")

			require.NoError(t, err)
			require.Len(t, designees, 1)
			assert.Equal(t, orgAdminName, designees[0].Name)
			if direct {
				assert.Empty(t, designees[0].Email.String(), "ACS has no e-mail to show, and the full address never leaves")
			} else {
				assert.Equal(t, orgAdminMasked, designees[0].Email.String())
			}
			require.Len(t, sender.sent, 1)
			assert.Equal(t, []string{orgAdminEmail}, sender.sent[0].recipients)
			assert.Contains(t, sender.sent[0].body, orgAdminName)
			assertOrgAdminReads(t, transport, direct)
		})
	}
}

func TestCreateCLAManagerRequestContactsTheAdminsOfTheCompany(t *testing.T) {
	for _, direct := range []bool{true, false} {
		t.Run(fmt.Sprintf("direct=%t", direct), func(t *testing.T) {
			withDirectCLARoles(t, direct)
			transport := orgAdminTransport(direct)
			setupNotReadyHTTP(t, transport)
			sender := installEmailSender(t)
			svc := newNotReadyService(t)
			svc.emailTemplateService = &fakeEmailTemplateService{}
			recorder := &directDesigneeEvents{}
			svc.eventService = recorder

			designee, err := svc.CreateCLAManagerRequest(context.Background(), true, notReadyCompany.CompanyID, notReadyProjectSFID,
				"", "", &auth.User{UserName: notReadyRequester, Email: "requester@example.invalid"})

			require.NoError(t, err)
			assert.Nil(t, designee)
			require.Len(t, sender.sent, 1)
			assert.Equal(t, []string{orgAdminEmail}, sender.sent[0].recipients)
			require.Len(t, recorder.recorded, 1)
			assert.Equal(t, events.ContributorNotifyCompanyAdminType, recorder.recorded[0].EventType)
			data, ok := recorder.recorded[0].EventData.(*events.ContributorNotifyCompanyAdminData)
			require.True(t, ok)
			assert.Equal(t, orgAdminName, data.AdminName)
			assert.Equal(t, orgAdminEmail, data.AdminEmail)
			assertOrgAdminReads(t, transport, direct)
		})
	}
}

func TestOrgAdminLookupFailureStopsTheNotification(t *testing.T) {
	withDirectCLARoles(t, true)
	transport := orgAdminTransport(true)
	transport.users = `{"Data":[]}`
	setupNotReadyHTTP(t, transport)
	sender := installEmailSender(t)
	svc := newNotReadyService(t)
	svc.easyCLAUserService = orgAdminEasyCLAUsers{}
	svc.emailTemplateService = &fakeEmailTemplateService{}

	designees, err := svc.InviteCompanyAdmin(context.Background(), true, notReadyCompany.CompanyID, notReadyClaGroupID,
		"admin@example.invalid", "Admin", &v1User.User{UserID: notReadyRequester}, "")

	require.Error(t, err)
	assert.Nil(t, designees)
	assert.Empty(t, sender.sent)
	assert.Zero(t, transport.count("GET "+notReadyOrgPath+"/adminscopes"))
}

// an Account the Organization Service does not know yet: the admins ACS lists are still asked, under the saved company name
func TestInviteCompanyAdminAsksTheACSAdminsOfAnUnknownAccount(t *testing.T) {
	withDirectCLARoles(t, true)
	transport := orgAdminTransport(true)
	transport.orgStatus = 404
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
	assert.Equal(t, []string{orgAdminEmail}, sender.sent[0].recipients)
	assert.Zero(t, transport.count("GET "+notReadyOrgPath+"/adminscopes"))
}
