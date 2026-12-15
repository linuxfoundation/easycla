// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package company_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/golang/mock/gomock"
	mock_company "github.com/linuxfoundation/easycla/cla-backend-go/company/mocks"
	"github.com/linuxfoundation/easycla/cla-backend-go/config"
	"github.com/linuxfoundation/easycla/cla-backend-go/gen/v1/models"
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
	calls     []string
}

func (c *searchCatalogue) SearchB2BOrgs(_ context.Context, name string, _ int) ([]*memberService.B2BOrg, bool, error) {
	if c.forbidden {
		c.t.Errorf("the catalogue must not be searched, got name %q", name)
	}
	c.calls = append(c.calls, "name:"+name)
	return c.orgs, false, nil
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
