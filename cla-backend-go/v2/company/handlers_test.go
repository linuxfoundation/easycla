// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package company

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/LF-Engineering/lfx-kit/auth"
	"github.com/go-openapi/runtime"
	"github.com/linuxfoundation/easycla/cla-backend-go/gen/v2/models"
	"github.com/linuxfoundation/easycla/cla-backend-go/gen/v2/restapi/operations"
	v2CompanyOps "github.com/linuxfoundation/easycla/cla-backend-go/gen/v2/restapi/operations/company"
	memberService "github.com/linuxfoundation/easycla/cla-backend-go/v2/member-service"
	orgService "github.com/linuxfoundation/easycla/cla-backend-go/v2/organization-service"
	"github.com/linuxfoundation/easycla/cla-backend-go/v2/organization-service/client/organizations"
	orgModels "github.com/linuxfoundation/easycla/cla-backend-go/v2/organization-service/models"
	v2ProjectServiceClient "github.com/linuxfoundation/easycla/cla-backend-go/v2/project-service/client/project"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testCompanySFID      = "0014100000Te0000AAE"
	testOtherCompanySFID = "0014100000Te0000AAB"
)

type fakeCompanyService struct {
	Service
	result *models.CompanyClaGroups
	err    error
	calls  int

	company         *models.Company
	claManagersErr  error
	claManagerCalls int
}

func (f *fakeCompanyService) GetCompanyByID(_ context.Context, _ string) (*models.Company, error) {
	return f.company, nil
}

func (f *fakeCompanyService) GetCompanyProjectCLAManagers(_ context.Context, _ *models.Company, _ string) (*models.CompanyClaManagers, error) {
	f.claManagerCalls++
	if f.claManagersErr != nil {
		return nil, f.claManagersErr
	}
	return &models.CompanyClaManagers{List: make([]*models.CompanyClaManager, 0)}, nil
}

func (f *fakeCompanyService) GetCompanyClaGroups(_ context.Context, companySFID string, _, _ *int64) (*models.CompanyClaGroups, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	if f.result != nil {
		return f.result, nil
	}
	return &models.CompanyClaGroups{CompanySFID: companySFID, List: make([]models.CompanyClaGroup, 0)}, nil
}

func respond(t *testing.T, api *operations.EasyclaAPI, companySFID string, authUser *auth.User) (int, string) {
	t.Helper()
	require.NotNil(t, api.CompanyGetCompanyClaGroupsHandler)
	responder := api.CompanyGetCompanyClaGroupsHandler.Handle(v2CompanyOps.GetCompanyClaGroupsParams{
		HTTPRequest: httptest.NewRequest(http.MethodGet, "/v4/company/external/"+companySFID+"/cla-groups", nil),
		CompanySFID: companySFID,
	}, authUser)
	recorder := httptest.NewRecorder()
	responder.WriteResponse(recorder, runtime.JSONProducer())
	return recorder.Code, recorder.Body.String()
}

func TestGetCompanyClaGroupsHandler(t *testing.T) {
	companySFID := testCompanySFID

	testCases := []struct {
		name           string
		authUser       *auth.User
		serviceErr     error
		expectedStatus int
		expectedCalls  int
	}{
		{
			name:           "organization scope",
			authUser:       &auth.User{UserName: "org-user", ACL: auth.ACL{Allowed: true, Scopes: []auth.Scope{{Type: auth.Organization, ID: companySFID}}}},
			expectedStatus: http.StatusOK,
			expectedCalls:  1,
		},
		{
			name:           "project organization scope matching organization",
			authUser:       &auth.User{UserName: "cla-manager", ACL: auth.ACL{Allowed: true, Scopes: []auth.Scope{{Type: auth.ProjectOrganization, ID: "project-sfid|" + companySFID}}}},
			expectedStatus: http.StatusOK,
			expectedCalls:  1,
		},
		{
			name:           "admin",
			authUser:       &auth.User{UserName: "admin-user", ACL: auth.ACL{Admin: true, Allowed: true}},
			expectedStatus: http.StatusOK,
			expectedCalls:  1,
		},
		{
			name:           "no matching scope",
			authUser:       &auth.User{UserName: "other-user", ACL: auth.ACL{Allowed: true, Scopes: []auth.Scope{{Type: auth.Organization, ID: "0014100000Te0000AAB"}, {Type: auth.ProjectOrganization, ID: "project-sfid|0014100000Te0000AAB"}}}},
			expectedStatus: http.StatusForbidden,
			expectedCalls:  0,
		},
		{
			name:           "no scopes",
			authUser:       &auth.User{UserName: "scopeless-user", ACL: auth.ACL{Allowed: true}},
			expectedStatus: http.StatusForbidden,
			expectedCalls:  0,
		},
		{
			name:           "service failure",
			authUser:       &auth.User{UserName: "org-user", ACL: auth.ACL{Allowed: true, Scopes: []auth.Scope{{Type: auth.Organization, ID: companySFID}}}},
			serviceErr:     errors.New("dynamodb failure"),
			expectedStatus: http.StatusBadRequest,
			expectedCalls:  1,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			api := operations.NewEasyclaAPI(nil)
			service := &fakeCompanyService{err: tc.serviceErr}
			Configure(api, service, nil, "")

			status, body := respond(t, api, companySFID, tc.authUser)

			assert.Equal(t, tc.expectedStatus, status)
			assert.Equal(t, tc.expectedCalls, service.calls)
			if tc.expectedStatus == http.StatusOK {
				var payload models.CompanyClaGroups
				require.Nil(t, json.Unmarshal([]byte(body), &payload))
				assert.Equal(t, companySFID, payload.CompanySFID)
				assert.NotNil(t, payload.List)
			}
		})
	}
}

func respondProjectClaManagers(t *testing.T, api *operations.EasyclaAPI, companyID, projectSFID string, authUser *auth.User) int {
	t.Helper()
	require.NotNil(t, api.CompanyGetCompanyProjectClaManagersHandler)
	responder := api.CompanyGetCompanyProjectClaManagersHandler.Handle(v2CompanyOps.GetCompanyProjectClaManagersParams{
		HTTPRequest: httptest.NewRequest(http.MethodGet, "/v4/company/"+companyID+"/project/"+projectSFID+"/cla-managers", nil),
		CompanyID:   companyID,
		ProjectSFID: projectSFID,
	}, authUser)
	recorder := httptest.NewRecorder()
	responder.WriteResponse(recorder, runtime.JSONProducer())
	return recorder.Code
}

func TestGetCompanyProjectClaManagersHandler(t *testing.T) {
	companyID := "company-uuid-1"
	companySFID := testCompanySFID
	projectSFID := "project-sfid-1"
	orgUser := &auth.User{UserName: "org-user", ACL: auth.ACL{Allowed: true, Scopes: []auth.Scope{{Type: auth.Organization, ID: companySFID}}}}

	testCases := []struct {
		name           string
		authUser       *auth.User
		serviceErr     error
		expectedStatus int
		expectedCalls  int
	}{
		{
			name:           "success",
			authUser:       orgUser,
			expectedStatus: http.StatusOK,
			expectedCalls:  1,
		},
		{
			name:           "project missing from the project service",
			authUser:       orgUser,
			serviceErr:     v2ProjectServiceClient.NewGetProjectNotFound(),
			expectedStatus: http.StatusNotFound,
			expectedCalls:  1,
		},
		{
			name:           "wrapped project not found",
			authUser:       orgUser,
			serviceErr:     fmt.Errorf("loading CLA groups: %w", v2ProjectServiceClient.NewGetProjectNotFound()),
			expectedStatus: http.StatusNotFound,
			expectedCalls:  1,
		},
		{
			name:           "any other service failure",
			authUser:       orgUser,
			serviceErr:     errors.New("dynamodb failure"),
			expectedStatus: http.StatusBadRequest,
			expectedCalls:  1,
		},
		{
			name:           "permission check runs before the project lookup",
			authUser:       &auth.User{UserName: "other-user", ACL: auth.ACL{Allowed: true, Scopes: []auth.Scope{{Type: auth.Organization, ID: testOtherCompanySFID}}}},
			serviceErr:     v2ProjectServiceClient.NewGetProjectNotFound(),
			expectedStatus: http.StatusForbidden,
			expectedCalls:  0,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			api := operations.NewEasyclaAPI(nil)
			service := &fakeCompanyService{
				company:        &models.Company{CompanyID: companyID, CompanyExternalID: companySFID},
				claManagersErr: tc.serviceErr,
			}
			Configure(api, service, nil, "")

			status := respondProjectClaManagers(t, api, companyID, projectSFID, tc.authUser)

			assert.Equal(t, tc.expectedStatus, status)
			assert.Equal(t, tc.expectedCalls, service.claManagerCalls)
		})
	}
}

type requestAdminService struct {
	Service
	calls int
}

func (s *requestAdminService) RequestCompanyAdmin(_ context.Context, _, _, _, _, _, _, _, _ string) error {
	s.calls++
	return nil
}

// the request-company-admin body is optional in the generated binding, so an omitted body must yield a 400, not a
// nil dereference of the required email (lfx-self-serve-ops#754)
func TestRequestCompanyAdminHandlerWithoutABody(t *testing.T) {
	api := operations.NewEasyclaAPI(nil)
	service := &requestAdminService{}
	Configure(api, service, nil, "")
	require.NotNil(t, api.CompanyRequestCompanyAdminHandler)

	responder := api.CompanyRequestCompanyAdminHandler.Handle(v2CompanyOps.RequestCompanyAdminParams{
		HTTPRequest: httptest.NewRequest(http.MethodPost, "/v4/user/user-1/request-company-admin", nil),
		UserID:      "user-1",
	})
	recorder := httptest.NewRecorder()
	responder.WriteResponse(recorder, runtime.JSONProducer())

	assert.Equal(t, http.StatusBadRequest, recorder.Code)
	assert.Contains(t, recorder.Body.String(), "claManagerEmail is required")
	assert.Equal(t, 0, service.calls, "the service is not called without the required email")
}

type byNameService struct {
	Service
	created *orgModels.Organization
	rows    map[string]*models.Company
	failFor string
}

func (s *byNameService) GetCompanyByName(_ context.Context, name string) (*models.Company, error) {
	if s.failFor != "" && name == s.failFor {
		return nil, errors.New("dynamodb unavailable")
	}
	if row := s.rows[name]; row != nil {
		return row, nil
	}
	if s.created == nil {
		return nil, nil
	}
	return &models.Company{CompanyName: s.created.Name, CompanyExternalID: s.created.ID}, nil
}

func (s *byNameService) CreateCompanyFromSFModel(_ context.Context, org *orgModels.Organization, _ *auth.User) (*models.CompanyOutput, error) {
	s.created = org
	return &models.CompanyOutput{CompanyName: org.Name}, nil
}

// lfx-self-serve#6695: with the organization-search switch on the by-name fallback searches the catalogue and only
// the organization of exactly that name becomes a company
func TestGetCompanyByNameFallbackSearchesTheCatalogue(t *testing.T) {
	orgs := []*memberService.B2BOrg{
		{UID: testOtherCompanySFID, Name: "Acme Corp Labs", Website: "https://labs.acme.example"},
		{UID: catalogueSFID, Name: "Acme Corp", Website: "https://acme.example"},
		{UID: testCompanySFID, Name: "'Acme Corp'", Website: "https://quoted.acme.example"},
		{UID: "0014100000Te0001AAA", Name: "Twin Corp", Website: "https://one.twin.example"},
		{UID: "0014100000Te0002AAA", Name: "Twin Corp", Website: "https://two.twin.example"},
	}
	var rows map[string]*models.Company
	var failFor string
	var catalogueErr error
	byName := func(t *testing.T, name string, more bool) (*httptest.ResponseRecorder, *byNameService, *lookupCatalogue) {
		searcher := &lookupCatalogue{t: t, orgs: orgs, more: more, err: catalogueErr}
		withCatalogueSearch(t, searcher)
		setupCatalogueHTTP(t, 0)
		api := operations.NewEasyclaAPI(nil)
		service := &byNameService{rows: rows, failFor: failFor}
		Configure(api, service, nil, "")
		require.NotNil(t, api.CompanyGetCompanyByNameHandler)
		responder := api.CompanyGetCompanyByNameHandler.Handle(v2CompanyOps.GetCompanyByNameParams{
			HTTPRequest: httptest.NewRequest(http.MethodGet, "/v4/company/name/x", nil),
			CompanyName: name,
		}, &auth.User{UserName: "tester"})
		recorder := httptest.NewRecorder()
		responder.WriteResponse(recorder, runtime.JSONProducer())
		return recorder, service, searcher
	}

	t.Run("the organization of exactly that name becomes the company", func(t *testing.T) {
		recorder, service, searcher := byName(t, "acme corp", false)

		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		assert.Equal(t, []string{"name:acme corp"}, searcher.calls)
		require.NotNil(t, service.created)
		assert.Equal(t, catalogueSFID, service.created.ID, "the company row comes from the Salesforce Account of that name")
		assert.Contains(t, recorder.Body.String(), catalogueSFID)
	})

	t.Run("the organization's own spelling already has a company record: that record, nothing created", func(t *testing.T) {
		rows = map[string]*models.Company{"Acme Corp": {CompanyID: "existing-row", CompanyName: "Acme Corp", CompanyExternalID: catalogueSFID}}
		defer func() { rows = nil }()
		recorder, service, searcher := byName(t, "acme corp", false)

		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		assert.Equal(t, []string{"name:acme corp"}, searcher.calls)
		assert.Nil(t, service.created)
		assert.Contains(t, recorder.Body.String(), "existing-row")
	})

	t.Run("a failed lookup of the organization's own spelling: 500, nothing created", func(t *testing.T) {
		failFor = "Acme Corp"
		defer func() { failFor = "" }()
		recorder, service, _ := byName(t, "acme corp", false)

		assert.Equal(t, http.StatusInternalServerError, recorder.Code, recorder.Body.String())
		assert.NotContains(t, recorder.Body.String(), "dynamodb unavailable")
		assert.Nil(t, service.created)
	})

	t.Run("a catalogue that does not answer: 500 without the cause, nothing created", func(t *testing.T) {
		catalogueErr = errors.New("query-service: GET /query/resources returned 502: <html>upstream</html>")
		defer func() { catalogueErr = nil }()
		recorder, service, _ := byName(t, "Acme Corp", false)

		assert.Equal(t, http.StatusInternalServerError, recorder.Code, recorder.Body.String())
		assert.Contains(t, recorder.Body.String(), orgService.ErrCatalogueUnavailable.Error())
		assert.NotContains(t, recorder.Body.String(), "upstream")
		assert.Nil(t, service.created)
	})

	t.Run("apostrophes around a name belong to the name", func(t *testing.T) {
		recorder, service, _ := byName(t, " 'Acme Corp' ", false)

		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		require.NotNil(t, service.created)
		assert.Equal(t, testCompanySFID, service.created.ID)
	})

	t.Run("a name that organizations only contain is not found and creates nothing", func(t *testing.T) {
		recorder, service, searcher := byName(t, "Acme", false)

		assert.Equal(t, http.StatusNotFound, recorder.Code, recorder.Body.String())
		assert.NotContains(t, recorder.Body.String(), "ambiguous")
		assert.Equal(t, []string{"name:Acme"}, searcher.calls)
		assert.Nil(t, service.created)
	})

	t.Run("two organizations of the same name: 404 that says ambiguous and names both, nothing created", func(t *testing.T) {
		recorder, service, _ := byName(t, "Twin Corp", false)

		assert.Equal(t, http.StatusNotFound, recorder.Code, recorder.Body.String())
		assert.Contains(t, recorder.Body.String(), "organization name 'Twin Corp' is ambiguous - 2 organizations of exactly this name: 0014100000Te0001AAA, 0014100000Te0002AAA - no company created")
		assert.Nil(t, service.created)
	})

	t.Run("more matches than one page: 404 that says the search is incomplete, nothing created", func(t *testing.T) {
		recorder, service, _ := byName(t, "Acme Corp", true)

		assert.Equal(t, http.StatusNotFound, recorder.Code, recorder.Body.String())
		assert.Contains(t, recorder.Body.String(), "the search for organization name 'Acme Corp' is incomplete - more organizations match than one search page holds, of exactly this name on that page: "+catalogueSFID+" - no company created")
		assert.NotContains(t, recorder.Body.String(), "ambiguous")
		assert.Nil(t, service.created)
	})

	t.Run("more matches than one page and none of exactly that name on it: incomplete, not ambiguous", func(t *testing.T) {
		recorder, service, _ := byName(t, "Acme", true)

		assert.Equal(t, http.StatusNotFound, recorder.Code, recorder.Body.String())
		assert.Contains(t, recorder.Body.String(), "is incomplete - more organizations match than one search page holds, of exactly this name on that page: none - no company created")
		assert.NotContains(t, recorder.Body.String(), "ambiguous")
		assert.Nil(t, service.created)
	})
}

type lookupService struct {
	Service
	err error
}

func (s *lookupService) GetCompanyLookup(_ context.Context, _, _ string) (*models.Lookup, error) {
	return nil, s.err
}

func TestCompanyLookupHandlerStatusOfAFailedLookup(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want int
	}{
		{name: "no unique match", err: organizations.NewLookupNotFound(), want: http.StatusNotFound},
		{name: "catalogue not available", err: orgService.ErrCatalogueUnavailable, want: http.StatusInternalServerError},
		{name: "another failure", err: errors.New("organization service: bad request"), want: http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := operations.NewEasyclaAPI(nil)
			Configure(api, &lookupService{err: tc.err}, nil, "")
			require.NotNil(t, api.CompanySearchCompanyLookupHandler)
			website := "acme.example"
			recorder := httptest.NewRecorder()

			api.CompanySearchCompanyLookupHandler.Handle(v2CompanyOps.SearchCompanyLookupParams{
				HTTPRequest: httptest.NewRequest(http.MethodGet, "/v4/company/lookup", nil),
				WebsiteName: &website,
			}).WriteResponse(recorder, runtime.JSONProducer())

			assert.Equal(t, tc.want, recorder.Code, recorder.Body.String())
		})
	}
}
