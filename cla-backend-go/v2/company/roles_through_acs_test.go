// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package company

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

	"github.com/golang/mock/gomock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1Company "github.com/linuxfoundation/easycla/cla-backend-go/company"
	"github.com/linuxfoundation/easycla/cla-backend-go/events"
	v1Models "github.com/linuxfoundation/easycla/cla-backend-go/gen/v1/models"
	mock_project_repo "github.com/linuxfoundation/easycla/cla-backend-go/project/mocks"
	"github.com/linuxfoundation/easycla/cla-backend-go/projects_cla_groups"
	"github.com/linuxfoundation/easycla/cla-backend-go/token"
	acsService "github.com/linuxfoundation/easycla/cla-backend-go/v2/acs-service"
	orgService "github.com/linuxfoundation/easycla/cla-backend-go/v2/organization-service"
	v2UserService "github.com/linuxfoundation/easycla/cla-backend-go/v2/user-service"
)

const (
	rolesPlatformHost   = "platform.roles.invalid"
	rolesAuthHost       = "auth.roles.invalid"
	rolesOrgSFID        = "0014100000RolesAQA"
	rolesProjectSFID    = "a0941000002wByZAAU"
	rolesClaGroupID     = "cla-group-roles"
	rolesContributorID  = "role-contributor"
	rolesUserSFID       = "0034100000JaneAAA"
	rolesOrgPath        = "/organization-service/v1/orgs/" + rolesOrgSFID
	rolesACSGrantPath   = "/acs/v1/api/roles/" + rolesContributorID + "/members/users"
	rolesACSScopesPath  = "/acs/v1/api/users/rolescopes/organization"
	rolesProjectOrgType = 11
	rolesOrgType        = 12
)

type rolesGrant struct {
	Usernames    []string `json:"usernames"`
	ObjectIDs    []string `json:"object_ids"`
	ObjectTypeID int      `json:"object_type_id"`
}

// rolesHTTP fakes the platform calls of the contributor grant and the admin listing; anything else fails the test
type rolesHTTP struct {
	t           *testing.T
	tokenReady  chan struct{}
	grantStatus int
	acsScopes   string
	adminBody   string

	mu     sync.Mutex
	calls  []string
	grants []rolesGrant
}

func (h *rolesHTTP) RoundTrip(r *http.Request) (*http.Response, error) {
	h.mu.Lock()
	h.calls = append(h.calls, r.Method+" "+r.URL.Path)
	h.mu.Unlock()
	response := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Request: r}
	body := msEmptyJSON
	switch {
	case r.URL.Host == rolesAuthHost && r.URL.Path == msOAuthPath:
		response.Body = &claGroupsTokenBody{Reader: strings.NewReader(`{"access_token":"unit-test-token","token_type":"Bearer","expires_in":3600}`), ready: h.tokenReady}
		return response, nil
	case r.URL.Host != rolesPlatformHost:
		h.t.Errorf("unexpected HTTP request (no network allowed): %s %s", r.Method, r.URL)
		return nil, fmt.Errorf("unexpected HTTP request: %s %s", r.Method, r.URL)
	case r.Method == http.MethodGet && r.URL.Path == "/user-service/v1/users":
		body = `{"Data":[{"ID":"` + rolesUserSFID + `","Username":"` + testCallerUsername + `","Name":"Jane Doe","Emails":[{"EmailAddress":"` + testCallerEmail + `","IsPrimary":true}]}],"Metadata":{"TotalSize":1}}`
	case r.Method == http.MethodGet && r.URL.Path == "/acs/v1/api/roles":
		assert.Equal(h.t, "contributor", r.URL.Query().Get("search"))
		body = `[{"role_id":"` + rolesContributorID + `","role_name":"contributor"}]`
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/api/object-types"):
		body = fmt.Sprintf(`[{"name":"project|organization","type_id":%d},{"name":"organization","type_id":%d}]`, rolesProjectOrgType, rolesOrgType)
	case r.Method == http.MethodPost && r.URL.Path == rolesACSGrantPath:
		var grant rolesGrant
		require.NoError(h.t, json.NewDecoder(r.Body).Decode(&grant))
		h.mu.Lock()
		h.grants = append(h.grants, grant)
		h.mu.Unlock()
		response.StatusCode, body = http.StatusCreated, `[{"grant_id":"contributor-grant","username":"`+testCallerUsername+`"}]`
		if h.grantStatus != 0 {
			response.StatusCode, body = h.grantStatus, `{"message":"grant refused"}`
		}
	case r.Method == http.MethodGet && r.URL.Path == rolesACSScopesPath:
		assert.Equal(h.t, rolesOrgSFID, r.URL.Query().Get("orgid"))
		body = `{"userroles":{},"metadata":{"TotalSize":0}}`
		if h.acsScopes != "" {
			body = h.acsScopes
		}
	case r.Method == http.MethodPost && r.URL.Path == rolesOrgPath+"/scopes":
		response.StatusCode = http.StatusCreated
	case r.Method == http.MethodGet && r.URL.Path == rolesOrgPath+"/servicescopes":
		body = `{"userroles":[],"Metadata":{"Offset":0,"PageSize":1000,"TotalSize":0}}`
	case r.Method == http.MethodGet && r.URL.Path == rolesOrgPath+"/adminscopes":
		body = h.adminBody
	default:
		h.t.Errorf("unexpected HTTP request (no network allowed): %s %s", r.Method, r.URL)
		return nil, fmt.Errorf("unexpected HTTP request: %s %s", r.Method, r.URL)
	}
	response.Body = io.NopCloser(strings.NewReader(body))
	return response, nil
}

func (h *rolesHTTP) acsScopeReads() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, c := range h.calls {
		if c == "GET "+rolesACSScopesPath {
			n++
		}
	}
	return n
}

func (h *rolesHTTP) organizationServiceCalls() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var calls []string
	for _, c := range h.calls {
		if strings.Contains(c, "/organization-service/") {
			calls = append(calls, c)
		}
	}
	return calls
}

func setupRolesHTTP(t *testing.T, transport *rolesHTTP) *rolesHTTP {
	t.Helper()
	transport.t, transport.tokenReady = t, make(chan struct{})
	oldTransport, oldClient := http.DefaultTransport, http.DefaultClient
	http.DefaultTransport = transport
	http.DefaultClient = &http.Client{Transport: transport}
	t.Cleanup(func() { http.DefaultTransport, http.DefaultClient = oldTransport, oldClient })
	token.Init("test-client", "test-secret", "https://"+rolesAuthHost+msOAuthPath, "test-audience")
	select {
	case <-transport.tokenReady:
	case <-time.After(5 * time.Second):
		t.Fatal("mock token initialization did not complete")
	}
	orgService.InitClient("https://"+rolesPlatformHost, nil)
	acsService.InitClient("https://"+rolesPlatformHost, "api-key")
	v2UserService.InitClient("https://"+rolesPlatformHost, "api-key")
	return transport
}

type rolesV1Company struct {
	v1Company.IService
}

func (rolesV1Company) ResolveCompany(_ context.Context, companyIDOrSFID string) (*v1Models.Company, error) {
	return &v1Models.Company{CompanyID: "company-roles", CompanyExternalID: companyIDOrSFID, CompanyName: "Roles Co"}, nil
}

type rolesEvents struct {
	events.Service
	recorded []*events.LogEventArgs
}

func (e *rolesEvents) LogEventWithContext(_ context.Context, args *events.LogEventArgs) {
	e.recorded = append(e.recorded, args)
}

// lfx-self-serve#6694: the organization-scope contributor grant goes to ACS when CLA roles go to ACS directly
func TestAssociateContributorGrantsThroughACSWhenDirect(t *testing.T) {
	for _, tc := range []struct {
		name        string
		direct      bool
		grantStatus int
		wantErr     bool
	}{
		{name: "direct", direct: true},
		{name: "direct, role already assigned", direct: true, grantStatus: http.StatusConflict},
		{name: "direct, ACS outage", direct: true, grantStatus: http.StatusServiceUnavailable, wantErr: true},
		{name: "switch off keeps the Organization Service"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withCompanyRoleFlags(t, false, tc.direct)
			transport := setupRolesHTTP(t, &rolesHTTP{grantStatus: tc.grantStatus})

			contributor, err := (&service{}).AssociateContributor(context.Background(), rolesOrgSFID, testCallerEmail)

			if tc.wantErr {
				require.Error(t, err)
				assert.Nil(t, contributor)
			} else {
				require.NoError(t, err)
				require.NotNil(t, contributor)
				assert.Equal(t, testCallerUsername, contributor.LfUsername)
				assert.Equal(t, rolesUserSFID, contributor.UserSfid)
				assert.Equal(t, rolesOrgSFID, contributor.CompanySfid)
				assert.Equal(t, "contributor", contributor.Role)
			}
			if tc.direct {
				assert.Empty(t, transport.organizationServiceCalls(), "the Organization Service must not be called")
				require.Len(t, transport.grants, 1)
				assert.Equal(t, rolesGrant{Usernames: []string{testCallerUsername}, ObjectIDs: []string{rolesOrgSFID}, ObjectTypeID: rolesOrgType}, transport.grants[0])
			} else {
				assert.Equal(t, []string{"POST " + rolesOrgPath + "/scopes"}, transport.organizationServiceCalls())
				assert.Empty(t, transport.grants)
			}
		})
	}
}

func rolesContributorService(t *testing.T) (*service, *rolesEvents) {
	t.Helper()
	ctrl := gomock.NewController(t)
	t.Cleanup(ctrl.Finish)
	projectRepo := mock_project_repo.NewMockProjectRepository(ctrl)
	projectRepo.EXPECT().GetCLAGroupByID(gomock.Any(), rolesClaGroupID, DontLoadRepoDetails).Return(&v1Models.ClaGroup{ProjectID: rolesClaGroupID, ProjectName: "Roles CLA Group"}, nil).AnyTimes()
	recorder := &rolesEvents{}
	return &service{v1CompanyService: rolesV1Company{}, projectRepo: projectRepo, eventService: recorder}, recorder
}

// lfx-self-serve#6694: the project|organization contributor grant after an employee signature goes to ACS
func TestCreateContributorGrantsThroughACSWhenDirect(t *testing.T) {
	scope := rolesProjectSFID + "|" + rolesOrgSFID
	holder := `{"userroles":{"` + testCallerUsername + `":[{"role_name":"contributor","role_id":"` + rolesContributorID + `","scopes":[{"grant_id":"held","object_type_name":"project|organization","object_id":"` + scope + `"}]}]},"metadata":{"TotalSize":1}}`
	for _, tc := range []struct {
		name      string
		direct    bool
		acsScopes string
		wantErr   error
	}{
		{name: "direct", direct: true},
		{name: "direct, the user holds the role already", direct: true, acsScopes: holder, wantErr: ErrContributorConflict},
		{name: "switch off keeps the Organization Service"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withCompanyRoleFlags(t, false, tc.direct)
			transport := setupRolesHTTP(t, &rolesHTTP{acsScopes: tc.acsScopes})
			svc, recorder := rolesContributorService(t)

			contributors, _, err := svc.AssociateContributorByGroup(context.Background(), rolesOrgSFID, testCallerEmail,
				[]*projects_cla_groups.ProjectClaGroup{{ProjectSFID: rolesProjectSFID, ClaGroupID: rolesClaGroupID}}, rolesClaGroupID)

			if tc.wantErr != nil {
				require.ErrorIs(t, err, tc.wantErr)
				assert.Empty(t, transport.grants)
				assert.Empty(t, recorder.recorded)
			} else {
				require.NoError(t, err)
				require.Len(t, contributors, 1)
				assert.Equal(t, testCallerUsername, contributors[0].LfUsername)
				assert.Equal(t, "contributor", contributors[0].Role)
				require.Len(t, recorder.recorded, 1)
				assert.Equal(t, events.AssignUserRoleScopeType, recorder.recorded[0].EventType)
				data, ok := recorder.recorded[0].EventData.(*events.AssignRoleScopeData)
				require.True(t, ok)
				assert.Equal(t, scope, data.Scope)
				assert.Equal(t, testCallerUsername, data.UserName)
			}
			if tc.direct {
				assert.Empty(t, transport.organizationServiceCalls(), "the Organization Service must not be called")
				assert.Equal(t, 1, transport.acsScopeReads())
				if tc.wantErr == nil {
					require.Len(t, transport.grants, 1)
					assert.Equal(t, rolesGrant{Usernames: []string{testCallerUsername}, ObjectIDs: []string{scope}, ObjectTypeID: rolesProjectOrgType}, transport.grants[0])
				}
			} else {
				assert.Equal(t, []string{"GET " + rolesOrgPath + "/servicescopes", "POST " + rolesOrgPath + "/scopes"}, transport.organizationServiceCalls())
				assert.Zero(t, transport.acsScopeReads())
				assert.Empty(t, transport.grants)
			}
		})
	}
}

// lfx-self-serve#6694: the admins of a company are counted from ACS when CLA roles go to ACS directly
func TestGetCompanyAdminsListsACSAdminsWhenDirect(t *testing.T) {
	acsAdmins := `{"userroles":{
		"ada":[{"role_name":"company-admin","role_id":"admin-role","scopes":[{"grant_id":"g1","object_type_name":"organization","object_id":"` + rolesOrgSFID + `"}]}],
		"bob":[{"role_name":"company-admin","role_id":"admin-role","scopes":[{"grant_id":"g2","object_type_name":"organization","object_id":"` + rolesOrgSFID + `"}]},
			{"role_name":"contact","role_id":"contact-role","scopes":[{"grant_id":"g3","object_type_name":"organization","object_id":"` + rolesOrgSFID + `"}]}],
		"cid":[{"role_name":"cla-manager","role_id":"manager-role","scopes":[{"grant_id":"g4","object_type_name":"project|organization","object_id":"` + rolesProjectSFID + `|` + rolesOrgSFID + `"}]}]},
		"metadata":{"TotalSize":3}}`
	legacyAdmins := `{"userroles":[{"Contact":{"ID":"0034100000LegacyAA","Username":"legacy","EmailAddress":"l****y@c**p.example"}}],"Metadata":{"TotalSize":1}}`
	for _, direct := range []bool{true, false} {
		t.Run(fmt.Sprintf("direct=%t", direct), func(t *testing.T) {
			withCompanyRoleFlags(t, false, direct)
			transport := setupRolesHTTP(t, &rolesHTTP{acsScopes: acsAdmins, adminBody: legacyAdmins})

			admins, err := (&service{}).GetCompanyAdmins(context.Background(), rolesOrgSFID)

			require.NoError(t, err)
			require.NotNil(t, admins)
			var usernames []string
			for _, admin := range admins.List {
				usernames = append(usernames, admin.Username)
			}
			if direct {
				assert.Equal(t, []string{"ada", "bob"}, usernames)
				assert.Empty(t, transport.organizationServiceCalls(), "the Organization Service must not be called")
				assert.Equal(t, 1, transport.acsScopeReads())
			} else {
				assert.Equal(t, []string{"legacy"}, usernames)
				assert.Equal(t, "0034100000LegacyAA", admins.List[0].ID)
				assert.Equal(t, []string{"GET " + rolesOrgPath + "/adminscopes"}, transport.organizationServiceCalls())
				assert.Zero(t, transport.acsScopeReads())
			}
		})
	}
}
