// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package company_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-openapi/runtime"
	"github.com/go-openapi/strfmt"
	"github.com/golang/mock/gomock"
	"github.com/linuxfoundation/easycla/cla-backend-go/company"
	mock_company "github.com/linuxfoundation/easycla/cla-backend-go/company/mocks"
	"github.com/linuxfoundation/easycla/cla-backend-go/config"
	"github.com/linuxfoundation/easycla/cla-backend-go/gen/v1/models"
	"github.com/linuxfoundation/easycla/cla-backend-go/gen/v1/restapi/operations"
	organizationOps "github.com/linuxfoundation/easycla/cla-backend-go/gen/v1/restapi/operations/organization"
	"github.com/linuxfoundation/easycla/cla-backend-go/utils"
	memberService "github.com/linuxfoundation/easycla/cla-backend-go/v2/member-service"
	organizationService "github.com/linuxfoundation/easycla/cla-backend-go/v2/organization-service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// searchCatalogue is a catalogue stand-in for the organization search; forbidden fails the test on any call
type searchCatalogue struct {
	t         *testing.T
	forbidden bool
	orgs      []*memberService.B2BOrg
	more      bool
	err       error
	account   *memberService.B2BOrg
	calls     []string
}

func (c *searchCatalogue) GetB2BOrg(_ context.Context, uid string) (*memberService.B2BOrg, error) {
	if c.forbidden {
		c.t.Errorf("the catalogue must not be read, got %q", uid)
	}
	c.calls = append(c.calls, "get:"+uid)
	if c.account == nil {
		return nil, memberService.ErrOrgNotFound
	}
	return c.account, nil
}

func (c *searchCatalogue) SearchB2BOrgs(_ context.Context, name string, _ int) ([]*memberService.B2BOrg, bool, error) {
	if c.forbidden {
		c.t.Errorf("the catalogue must not be searched, got name %q", name)
	}
	c.calls = append(c.calls, "name:"+name)
	return c.orgs, c.more, c.err
}

func (c *searchCatalogue) FindB2BOrgsByDomain(_ context.Context, website string, _ int) ([]*memberService.B2BOrg, bool, error) {
	if c.forbidden {
		c.t.Errorf("the catalogue must not be searched, got website %q", website)
	}
	c.calls = append(c.calls, "website:"+website)
	return c.orgs, false, nil
}

func setCatalogueSearch(t *testing.T, enabled bool, searcher organizationService.CatalogueSearcher) {
	t.Helper()
	original := config.GetConfig()
	configPath := filepath.Join(t.TempDir(), "config.json")
	load := func(value config.Config) {
		data, err := json.Marshal(value)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(configPath, data, 0600))
		_, err = config.LoadConfig(configPath, nil, "")
		require.NoError(t, err)
	}
	t.Cleanup(func() {
		load(original)
		organizationService.SetCatalogueSearcher(nil)
	})
	updated := original
	updated.MemberService.CatalogueSearchEnabled = enabled
	load(updated)
	organizationService.SetCatalogueSearcher(searcher)
}

func TestSearchOrganizationByNameReadsTheCatalogue(t *testing.T) {
	const prospectSFID = "0014100000Te0yrQAB"
	orgServiceRow := `{"Data":[{"ID":"0014100000Te0ysQAB","Name":"Organization Service Row","Link":"https://old.invalid"}],"Metadata":{"TotalSize":1,"Offset":0,"PageSize":1000}}`
	catalogue := []*memberService.B2BOrg{
		{UID: resolveSFID, Name: "Acme Corp", Website: "http://acme.invalid", PrimaryDomain: "acme.invalid"},
		{UID: prospectSFID, Name: "Acme Prospect", Website: "http://prospect.invalid"},
	}
	orgServiceSearches := func(transport *resolveHTTP) (calls []string) {
		for _, call := range transport.recorded() {
			if strings.Contains(call, "/organization-service/") {
				calls = append(calls, call)
			}
		}
		return calls
	}

	t.Run("on lists the catalogue rows and no Organization Service row", func(t *testing.T) {
		transport := setupResolveHTTP(t, nil, orgServiceRow)
		searcher := &searchCatalogue{t: t, orgs: catalogue}
		setCatalogueSearch(t, true, searcher)
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()
		repo := mock_company.NewMockIRepository(ctrl)
		repo.EXPECT().GetCompanyByExternalID(gomock.Any(), resolveSFID).Return(&models.Company{CompanyID: resolveCompanyID, CompanyExternalID: resolveSFID, CompanyName: "Acme Corp"}, nil)
		repo.EXPECT().IsCCLAEnabledForCompany(gomock.Any(), resolveCompanyID).Return(true, nil)
		repo.EXPECT().GetCompanyByExternalID(gomock.Any(), prospectSFID).Return(nil, &utils.CompanyNotFound{CompanySFID: prospectSFID})
		repo.EXPECT().GetCompanyByName(gomock.Any(), "Acme").Return(nil, nil)

		result, err := newResolveService(repo).SearchOrganizationByName(context.Background(), "Acme", "", false, "")

		require.NoError(t, err)
		require.Len(t, result.List, 2)
		assert.Equal(t, resolveSFID, result.List[0].OrganizationID)
		assert.Equal(t, "Acme Corp", result.List[0].OrganizationName)
		assert.Equal(t, "http://acme.invalid", result.List[0].OrganizationWebsite)
		assert.True(t, *result.List[0].CclaEnabled)
		assert.Equal(t, prospectSFID, result.List[1].OrganizationID)
		assert.False(t, *result.List[1].CclaEnabled)
		for _, row := range result.List {
			require.NotNil(t, row.HasB2bAccount)
			assert.True(t, *row.HasB2bAccount, "every catalogue row is a Salesforce B2B account: %s", row.OrganizationName)
		}
		assert.Equal(t, []string{"name:Acme"}, searcher.calls)
		assert.Empty(t, orgServiceSearches(transport))
	})

	for _, tc := range []struct {
		name, website, filter, wantCall string
	}{
		{name: "a website searches by domain", website: "https://www.acme.invalid", wantCall: "website:https://www.acme.invalid"},
		{name: "website eq searches by domain", filter: "website eq acme.invalid", wantCall: "website:acme.invalid"},
	} {
		t.Run("on: "+tc.name, func(t *testing.T) {
			transport := setupResolveHTTP(t, nil, orgServiceRow)
			searcher := &searchCatalogue{t: t, orgs: catalogue[:1]}
			setCatalogueSearch(t, true, searcher)
			ctrl := gomock.NewController(t)
			defer ctrl.Finish()
			repo := mock_company.NewMockIRepository(ctrl)
			repo.EXPECT().GetCompanyByExternalID(gomock.Any(), resolveSFID).Return(nil, &utils.CompanyNotFound{CompanySFID: resolveSFID})

			result, err := newResolveService(repo).SearchOrganizationByName(context.Background(), "", tc.website, false, tc.filter)

			require.NoError(t, err)
			require.Len(t, result.List, 1)
			assert.Equal(t, resolveSFID, result.List[0].OrganizationID)
			assert.Equal(t, []string{tc.wantCall}, searcher.calls)
			assert.Empty(t, orgServiceSearches(transport))
		})
	}

	t.Run("on with signing entity names asked for: no company lookup for the catalogue rows, which carry none", func(t *testing.T) {
		transport := setupResolveHTTP(t, nil, orgServiceRow)
		setCatalogueSearch(t, true, &searchCatalogue{t: t, orgs: catalogue})
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()
		repo := mock_company.NewMockIRepository(ctrl)
		repo.EXPECT().GetCompanyByName(gomock.Any(), "Acme").Return(nil, nil)

		result, err := newResolveService(repo).SearchOrganizationByName(context.Background(), "Acme", "", true, "")

		require.NoError(t, err)
		assert.Empty(t, result.List)
		assert.Empty(t, orgServiceSearches(transport))
	})

	t.Run("on answers a catalogue failure without its cause", func(t *testing.T) {
		transport := setupResolveHTTP(t, nil, orgServiceRow)
		setCatalogueSearch(t, true, &searchCatalogue{t: t, err: errors.New("query-service: GET /query/resources returned 502: <html>upstream</html>")})
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		_, err := newResolveService(mock_company.NewMockIRepository(ctrl)).SearchOrganizationByName(context.Background(), "Acme", "", false, "")

		assert.ErrorIs(t, err, organizationService.ErrCatalogueUnavailable)
		assert.NotContains(t, err.Error(), "upstream")
		assert.Empty(t, orgServiceSearches(transport))
	})

	t.Run("on refuses a filter the catalogue does not know", func(t *testing.T) {
		transport := setupResolveHTTP(t, nil, orgServiceRow)
		setCatalogueSearch(t, true, &searchCatalogue{t: t, forbidden: true})
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		_, err := newResolveService(mock_company.NewMockIRepository(ctrl)).SearchOrganizationByName(context.Background(), "", "", false, "industry eq IT")

		assert.ErrorIs(t, err, organizationService.ErrSearchFilter)
		assert.Empty(t, orgServiceSearches(transport))
	})

	t.Run("off keeps the Organization Service search", func(t *testing.T) {
		transport := setupResolveHTTP(t, nil, orgServiceRow)
		setCatalogueSearch(t, false, &searchCatalogue{t: t, forbidden: true, orgs: catalogue})
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()
		repo := mock_company.NewMockIRepository(ctrl)
		repo.EXPECT().GetCompanyByExternalID(gomock.Any(), "0014100000Te0ysQAB").Return(nil, &utils.CompanyNotFound{CompanySFID: "0014100000Te0ysQAB"})
		repo.EXPECT().GetCompanyByName(gomock.Any(), "Acme").Return(nil, nil)

		result, err := newResolveService(repo).SearchOrganizationByName(context.Background(), "Acme", "", false, "")

		require.NoError(t, err)
		require.Len(t, result.List, 1)
		assert.Equal(t, "Organization Service Row", result.List[0].OrganizationName)
		assert.False(t, *result.List[0].HasB2bAccount)
		assert.Equal(t, []string{"GET /organization-service/v1/orgs/search"}, orgServiceSearches(transport))
	})
}

// a company created a moment ago that the catalogue search does not list yet is read from the catalogue by its id
func TestSearchOrganizationByNameAddsANewCompanyFromTheCatalogue(t *testing.T) {
	const (
		newSFID      = "0014100000Te2QjAAJ"
		newCompanyID = "5d2c4f1a-7b3e-4c9d-8a6f-1e2d3c4b5a69"
	)
	listed := []*memberService.B2BOrg{{UID: resolveSFID, Name: "Acme New Holdings"}}
	account := &memberService.B2BOrg{UID: newSFID, Name: "Acme New", Website: "http://acmenew.invalid"}
	for _, tc := range []struct {
		name    string
		more    bool
		account *memberService.B2BOrg
		wantB2B bool
		wantWeb string
	}{
		{name: "not indexed yet", account: account, wantB2B: true, wantWeb: "http://acmenew.invalid"},
		{name: "beyond the page of the search", more: true, account: account, wantB2B: true, wantWeb: "http://acmenew.invalid"},
		{name: "an Account the catalogue does not have"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			transport := setupResolveHTTP(t, nil, `{"Data":[],"Metadata":{"TotalSize":0,"Offset":0,"PageSize":1000}}`)
			searcher := &searchCatalogue{t: t, orgs: listed, more: tc.more, account: tc.account}
			setCatalogueSearch(t, true, searcher)
			ctrl := gomock.NewController(t)
			defer ctrl.Finish()
			repo := mock_company.NewMockIRepository(ctrl)
			repo.EXPECT().GetCompanyByExternalID(gomock.Any(), resolveSFID).Return(nil, &utils.CompanyNotFound{CompanySFID: resolveSFID})
			repo.EXPECT().GetCompanyByName(gomock.Any(), "Acme New").Return(&models.Company{CompanyID: newCompanyID, CompanyExternalID: newSFID, CompanyName: "Acme New",
				Created: strfmt.DateTime(time.Now().Add(-time.Minute))}, nil)
			repo.EXPECT().IsCCLAEnabledForCompany(gomock.Any(), newCompanyID).Return(false, nil)

			result, err := newResolveService(repo).SearchOrganizationByName(context.Background(), "Acme New", "", false, "")

			require.NoError(t, err)
			require.Len(t, result.List, 2)
			added := result.List[0]
			assert.Equal(t, newSFID, added.OrganizationID)
			assert.Equal(t, "Acme New", added.OrganizationName)
			assert.Equal(t, tc.wantWeb, added.OrganizationWebsite)
			require.NotNil(t, added.HasB2bAccount)
			assert.Equal(t, tc.wantB2B, *added.HasB2bAccount)
			assert.Equal(t, []string{"name:Acme New", "get:" + newSFID}, searcher.calls)
			for _, call := range transport.recorded() {
				assert.NotContains(t, call, "/organization-service/", "the Organization Service must not be called")
			}
		})
	}
}

// a filter the catalogue search does not know is the caller's error
func TestSearchOrganizationHandlerRefusesAnUnknownFilter(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want int
	}{
		{name: "unknown filter", err: fmt.Errorf("%w: industry eq IT", organizationService.ErrSearchFilter), want: http.StatusBadRequest},
		{name: "catalogue not available", err: organizationService.ErrCatalogueUnavailable, want: http.StatusInternalServerError},
		{name: "another failure", err: errors.New("organization service: 502"), want: http.StatusInternalServerError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			defer ctrl.Finish()
			service := mock_company.NewMockIService(ctrl)
			service.EXPECT().SearchOrganizationByName(gomock.Any(), "", "", false, "industry eq IT").Return(nil, tc.err)
			api := operations.NewClaAPI(nil)
			company.Configure(api, service, nil, false, nil)
			filter := "industry eq IT"
			recorder := httptest.NewRecorder()

			api.OrganizationSearchOrganizationHandler.Handle(organizationOps.SearchOrganizationParams{
				HTTPRequest:  httptest.NewRequest(http.MethodGet, "/v3/organization/search", nil),
				DollarFilter: &filter,
			}).WriteResponse(recorder, runtime.JSONProducer())

			assert.Equal(t, tc.want, recorder.Code, recorder.Body.String())
			assert.Contains(t, recorder.Body.String(), tc.err.Error())
		})
	}
}
