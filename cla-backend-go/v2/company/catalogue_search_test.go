// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package company

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	mock_company_repo "github.com/linuxfoundation/easycla/cla-backend-go/company/mocks"
	"github.com/linuxfoundation/easycla/cla-backend-go/config"
	v1Models "github.com/linuxfoundation/easycla/cla-backend-go/gen/v1/models"
	"github.com/linuxfoundation/easycla/cla-backend-go/utils"
	memberService "github.com/linuxfoundation/easycla/cla-backend-go/v2/member-service"
	orgService "github.com/linuxfoundation/easycla/cla-backend-go/v2/organization-service"
	"github.com/linuxfoundation/easycla/cla-backend-go/v2/organization-service/client/organizations"
)

// lookupCatalogue is a catalogue stand-in for the website lookup; forbidden fails the test on any call
type lookupCatalogue struct {
	t         *testing.T
	forbidden bool
	orgs      []*memberService.B2BOrg
	more      bool
	err       error
	calls     []string
}

func (c *lookupCatalogue) GetB2BOrg(_ context.Context, uid string) (*memberService.B2BOrg, error) {
	c.t.Errorf("the lookup must not read an Account by id, got %q", uid)
	return nil, memberService.ErrOrgNotFound
}

func (c *lookupCatalogue) SearchB2BOrgs(_ context.Context, name string, _ int) ([]*memberService.B2BOrg, bool, error) {
	if c.forbidden {
		c.t.Errorf("the catalogue must not be searched, got name %q", name)
	}
	c.calls = append(c.calls, "name:"+name)
	return c.orgs, c.more, c.err
}

func (c *lookupCatalogue) FindB2BOrgsByDomain(_ context.Context, website string, _ int) ([]*memberService.B2BOrg, bool, error) {
	if c.forbidden {
		c.t.Errorf("the catalogue must not be searched, got website %q", website)
	}
	c.calls = append(c.calls, "website:"+website)
	return c.orgs, false, c.err
}

func withCatalogueSearch(t *testing.T, searcher orgService.CatalogueSearcher) {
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
		orgService.SetCatalogueSearcher(nil)
	})
	updated := original
	updated.MemberService.CatalogueSearchEnabled = true
	updated.MemberService.ReadOrgEnabled = false
	load(updated)
	orgService.SetCatalogueSearcher(searcher)
}

// lfx-self-serve#3795: with the organization-search switch on the website lookup answers from the catalogue
func TestGetCompanyLookupReadsTheCatalogue(t *testing.T) {
	record := &memberService.B2BOrg{UID: catalogueSFID, Name: "Catalogue Name", Website: "http://acme.example", PrimaryDomain: "acme.example",
		Industry: "Software", Sector: "Technology", NumberOfEmployees: 100}

	t.Run("a website resolves to its one organization, with the signing entities of the company rows", func(t *testing.T) {
		searcher := &lookupCatalogue{t: t, orgs: []*memberService.B2BOrg{record}}
		withCatalogueSearch(t, searcher)
		transport := setupCatalogueHTTP(t, 0)
		repo := mock_company_repo.NewMockIRepository(gomock.NewController(t))
		repo.EXPECT().GetCompaniesByExternalID(gomock.Any(), catalogueSFID, true).Return([]*v1Models.Company{{SigningEntityName: "Acme Labs"}}, nil)
		repo.EXPECT().GetCompaniesByExternalID(gomock.Any(), catalogueSFID[:15], true).Return(nil, &utils.CompanyNotFound{CompanySFID: catalogueSFID[:15]})

		lookup, err := (&service{companyRepo: repo}).GetCompanyLookup(context.Background(), "", "https://www.acme.example")

		require.NoError(t, err)
		require.NotNil(t, lookup)
		assert.Equal(t, catalogueSFID, lookup.ID)
		assert.Equal(t, "Catalogue Name", lookup.Name, "the answer of the catalogue, not of the Organization Service")
		assert.Equal(t, "http://acme.example", lookup.Link)
		assert.Equal(t, "100", lookup.Employees)
		assert.Equal(t, "Software", lookup.Industry)
		assert.Equal(t, "Technology", lookup.Sector)
		assert.Empty(t, lookup.Source)
		assert.Equal(t, []string{"Acme Labs"}, lookup.SigningEntityNames)
		assert.Equal(t, []string{"website:https://www.acme.example"}, searcher.calls)
		assert.Zero(t, transport.reads(), "the Organization Service record is not read")
	})

	for _, website := range []string{"gmail.com", "https://www.gmail.com/", "Outlook.com"} {
		t.Run("a shared domain resolves to no organization: "+website, func(t *testing.T) {
			withCatalogueSearch(t, &lookupCatalogue{t: t, forbidden: true, orgs: []*memberService.B2BOrg{record}})
			setupCatalogueHTTP(t, 0)

			lookup, err := (&service{companyRepo: mock_company_repo.NewMockIRepository(gomock.NewController(t))}).GetCompanyLookup(context.Background(), "", website)

			var notFound *organizations.LookupNotFound
			assert.True(t, errors.As(err, &notFound), "got %v", err)
			assert.Nil(t, lookup)
		})
	}

	t.Run("a catalogue that does not answer is the unavailable error, without its cause", func(t *testing.T) {
		withCatalogueSearch(t, &lookupCatalogue{t: t, err: errors.New("query-service: GET /query/resources returned 502: <html>upstream</html>")})
		setupCatalogueHTTP(t, 0)

		lookup, err := (&service{companyRepo: mock_company_repo.NewMockIRepository(gomock.NewController(t))}).GetCompanyLookup(context.Background(), "", "acme.example")

		assert.ErrorIs(t, err, orgService.ErrCatalogueUnavailable)
		assert.NotContains(t, err.Error(), "upstream")
		assert.Nil(t, lookup)
	})

	t.Run("a website no organization has is not found", func(t *testing.T) {
		searcher := &lookupCatalogue{t: t}
		withCatalogueSearch(t, searcher)
		setupCatalogueHTTP(t, 0)

		lookup, err := (&service{companyRepo: mock_company_repo.NewMockIRepository(gomock.NewController(t))}).GetCompanyLookup(context.Background(), "", "unknown.example")

		var notFound *organizations.LookupNotFound
		assert.True(t, errors.As(err, &notFound), "got %v", err)
		assert.Nil(t, lookup)
		assert.Equal(t, []string{"website:unknown.example"}, searcher.calls)
	})
}
