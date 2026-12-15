// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package organization_service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/linuxfoundation/easycla/cla-backend-go/config"
	memberService "github.com/linuxfoundation/easycla/cla-backend-go/v2/member-service"
	"github.com/linuxfoundation/easycla/cla-backend-go/v2/organization-service/client/organizations"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// strictSearcher is a catalogue stand-in; forbidden fails the test on any call
type strictSearcher struct {
	t         *testing.T
	forbidden bool
	orgs      []*memberService.B2BOrg
	more      bool
	err       error
	account   *memberService.B2BOrg
	calls     []string
}

func (s *strictSearcher) GetB2BOrg(_ context.Context, uid string) (*memberService.B2BOrg, error) {
	if s.forbidden {
		s.t.Errorf("the catalogue must not be read, got %q", uid)
	}
	s.calls = append(s.calls, "get:"+uid)
	return s.account, s.err
}

func (s *strictSearcher) SearchB2BOrgs(_ context.Context, name string, _ int) ([]*memberService.B2BOrg, bool, error) {
	if s.forbidden {
		s.t.Errorf("the catalogue must not be searched, got name %q", name)
	}
	s.calls = append(s.calls, "name:"+name)
	return s.orgs, s.more, s.err
}

func (s *strictSearcher) FindB2BOrgsByDomain(_ context.Context, website string, _ int) ([]*memberService.B2BOrg, bool, error) {
	if s.forbidden {
		s.t.Errorf("the catalogue must not be searched, got website %q", website)
	}
	s.calls = append(s.calls, "website:"+website)
	return s.orgs, s.more, s.err
}

func setCatalogueSearch(t *testing.T, enabled bool, searcher CatalogueSearcher) {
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
		SetCatalogueSearcher(nil)
	})
	updated := original
	updated.MemberService.CatalogueSearchEnabled = enabled
	load(updated)
	SetCatalogueSearcher(searcher)
}

func orgServiceSearchCalls(transport *orgTestTransport) []string {
	transport.mu.Lock()
	defer transport.mu.Unlock()
	var calls []string
	for _, call := range transport.calls {
		if strings.HasSuffix(call, "/orgs/search") || strings.HasSuffix(call, "/lookup") {
			calls = append(calls, call)
		}
	}
	return calls
}

var (
	catalogueInfosys = &memberService.B2BOrg{UID: readOrgSFID, Name: "Infosys Limited", Website: "http://infosys.com", PrimaryDomain: "infosys.com",
		DomainAliases: []string{"infy.com", "infosys.org"}, Industry: "IT", Sector: "Technology", NumberOfEmployees: 300000}
	catalogueInfosysBPM = &memberService.B2BOrg{UID: readOrgSFID2, Name: "Infosys BPM"}
)

func TestCatalogueSearchNeedsTheSwitchAndACatalogue(t *testing.T) {
	setCatalogueSearch(t, false, &strictSearcher{t: t, forbidden: true})
	assert.False(t, CatalogueSearchEnabled())
	setCatalogueSearch(t, true, nil)
	assert.False(t, CatalogueSearchEnabled())
	setCatalogueSearch(t, true, &strictSearcher{t: t})
	assert.True(t, CatalogueSearchEnabled())
}

func TestSearchOrganizationsFollowsTheSwitch(t *testing.T) {
	t.Run("off searches the Organization Service only", func(t *testing.T) {
		setCatalogueSearch(t, false, &strictSearcher{t: t, forbidden: true, orgs: []*memberService.B2BOrg{catalogueInfosys}})
		transport := newOrgTestClient(t, false)
		orgs, _, err := GetClient().SearchOrganizations(context.Background(), "linux", "", "", 10)
		require.NoError(t, err)
		require.Len(t, orgs, 1)
		assert.Equal(t, "The Linux Foundation", orgs[0].Name)
		assert.Equal(t, []string{"GET /organization-service/v1/orgs/search"}, orgServiceSearchCalls(transport))
	})
	t.Run("on searches the catalogue only", func(t *testing.T) {
		searcher := &strictSearcher{t: t, orgs: []*memberService.B2BOrg{catalogueInfosys, nil, catalogueInfosysBPM}, more: true}
		setCatalogueSearch(t, true, searcher)
		transport := newOrgTestClient(t, false)
		orgs, more, err := GetClient().SearchOrganizations(context.Background(), "infosys", "", "", 10)
		require.NoError(t, err)
		assert.True(t, more)
		require.Len(t, orgs, 2)
		assert.Equal(t, readOrgSFID, orgs[0].ID)
		assert.Equal(t, readOrgSFID, orgs[0].SalesforceB2BAccountID, "every catalogue row is a Salesforce B2B account")
		assert.Equal(t, "Infosys Limited", orgs[0].Name)
		assert.Equal(t, "http://infosys.com", orgs[0].Link)
		assert.Equal(t, "infosys.com", orgs[0].Domains)
		assert.Equal(t, "infy.com,infosys.org", orgs[0].DomainAlias)
		assert.Equal(t, "300000", orgs[0].Employees)
		assert.Equal(t, readOrgSFID2, orgs[1].SalesforceB2BAccountID)
		assert.Equal(t, []string{"name:infosys"}, searcher.calls)
		assert.Empty(t, orgServiceSearchCalls(transport))
	})
}

func TestSearchOrganizationsInTheCatalogue(t *testing.T) {
	both := []*memberService.B2BOrg{catalogueInfosys, catalogueInfosysBPM}
	for _, tc := range []struct {
		name, orgName, website, filter string
		wantCalls                      []string
		wantIDs                        []string
	}{
		{name: "a name keeps the organizations named so", orgName: " BPM ", wantCalls: []string{"name: BPM "}, wantIDs: []string{readOrgSFID2}},
		{name: "a website finds by domain", website: "https://www.infosys.com", wantCalls: []string{"website:https://www.infosys.com"}, wantIDs: []string{readOrgSFID, readOrgSFID2}},
		{name: "a website wins over a name", orgName: "infosys", website: "infosys.com", wantCalls: []string{"website:infosys.com"}, wantIDs: []string{readOrgSFID, readOrgSFID2}},
		{name: "name eq keeps the exact name", filter: "name eq infosys limited", wantCalls: []string{"name:infosys limited"}, wantIDs: []string{readOrgSFID}},
		{name: "name eq takes a quoted value", filter: " Name eq 'Infosys BPM' ", wantCalls: []string{"name:Infosys BPM"}, wantIDs: []string{readOrgSFID2}},
		{name: "website eq finds by domain", filter: "website eq infosys.com", wantCalls: []string{"website:infosys.com"}, wantIDs: []string{readOrgSFID, readOrgSFID2}},
		{name: "name eq keeps an apostrophe of the name", filter: "name eq Infosys'", wantCalls: []string{"name:Infosys'"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			searcher := &strictSearcher{t: t, orgs: both}
			setCatalogueSearch(t, true, searcher)
			orgs, _, err := GetClient().SearchOrganizations(context.Background(), tc.orgName, tc.website, tc.filter, 10)
			require.NoError(t, err)
			var ids []string
			for _, org := range orgs {
				ids = append(ids, org.ID)
			}
			assert.Equal(t, tc.wantIDs, ids)
			assert.Equal(t, tc.wantCalls, searcher.calls)
		})
	}
	for _, filter := range []string{"name ne Infosys", "industry eq IT", "name eq ", "name"} {
		t.Run("refuses "+filter, func(t *testing.T) {
			setCatalogueSearch(t, true, &strictSearcher{t: t, forbidden: true})
			_, _, err := GetClient().SearchOrganizations(context.Background(), "infosys", "", filter, 10)
			assert.ErrorIs(t, err, ErrSearchFilter)
		})
	}
	t.Run("a catalogue failure is returned", func(t *testing.T) {
		failure := errors.New("query-service: GET /query/resources returned 502")
		setCatalogueSearch(t, true, &strictSearcher{t: t, err: failure})
		_, _, err := GetClient().SearchOrganizations(context.Background(), "infosys", "", "", 10)
		assert.ErrorIs(t, err, failure)
	})
}

func TestLookupOrganizationFollowsTheSwitch(t *testing.T) {
	website, name, none := "https://infosys.com", "infosys limited", ""
	t.Run("off looks up in the Organization Service only", func(t *testing.T) {
		setCatalogueSearch(t, false, &strictSearcher{t: t, forbidden: true})
		transport := newOrgTestClient(t, true)
		found, err := GetClient().LookupOrganization(context.Background(), nil, &website)
		require.NoError(t, err)
		assert.Equal(t, "Existing Org", found.Payload.Name)
		assert.Equal(t, []string{"GET /organization-service/v1/lookup"}, orgServiceSearchCalls(transport))
	})
	t.Run("on resolves a website to the one organization of that domain", func(t *testing.T) {
		searcher := &strictSearcher{t: t, orgs: []*memberService.B2BOrg{catalogueInfosys}}
		setCatalogueSearch(t, true, searcher)
		transport := newOrgTestClient(t, true)
		found, err := GetClient().LookupOrganization(context.Background(), &name, &website)
		require.NoError(t, err)
		assert.Equal(t, readOrgSFID, found.Payload.ID)
		assert.Equal(t, "Infosys Limited", found.Payload.Name)
		assert.Equal(t, "http://infosys.com", found.Payload.Link)
		assert.Equal(t, "IT", found.Payload.Industry)
		assert.Equal(t, "Technology", found.Payload.Sector)
		assert.Equal(t, "300000", found.Payload.Employees)
		assert.Equal(t, []string{"website:https://infosys.com"}, searcher.calls)
		assert.Empty(t, orgServiceSearchCalls(transport))
	})
	t.Run("on resolves a name to the one organization of exactly that name", func(t *testing.T) {
		searcher := &strictSearcher{t: t, orgs: []*memberService.B2BOrg{catalogueInfosysBPM, catalogueInfosys}}
		setCatalogueSearch(t, true, searcher)
		found, err := GetClient().LookupOrganization(context.Background(), &name, &none)
		require.NoError(t, err)
		assert.Equal(t, readOrgSFID, found.Payload.ID)
		assert.Equal(t, []string{"name:infosys limited"}, searcher.calls)
	})
	t.Run("on answers not found for a name with more matches than one page", func(t *testing.T) {
		setCatalogueSearch(t, true, &strictSearcher{t: t, orgs: []*memberService.B2BOrg{catalogueInfosys}, more: true})
		found, err := GetClient().LookupOrganization(context.Background(), &name, &none)
		var notFound *organizations.LookupNotFound
		assert.True(t, errors.As(err, &notFound), "got %v", err)
		assert.Nil(t, found)
	})
	for label, orgs := range map[string][]*memberService.B2BOrg{
		"no match":        nil,
		"several matches": {catalogueInfosys, catalogueInfosysBPM},
	} {
		t.Run("on answers not found for "+label, func(t *testing.T) {
			setCatalogueSearch(t, true, &strictSearcher{t: t, orgs: orgs})
			found, err := GetClient().LookupOrganization(context.Background(), nil, &website)
			var notFound *organizations.LookupNotFound
			assert.True(t, errors.As(err, &notFound), "got %v", err)
			assert.Nil(t, found)
		})
	}
	t.Run("on returns a catalogue failure", func(t *testing.T) {
		failure := errors.New("query-service: GET /query/resources returned 502")
		setCatalogueSearch(t, true, &strictSearcher{t: t, err: failure})
		found, err := GetClient().LookupOrganization(context.Background(), nil, &website)
		assert.ErrorIs(t, err, failure)
		assert.Nil(t, found)
	})
}

func TestCatalogueAccount(t *testing.T) {
	t.Run("an Account of the catalogue", func(t *testing.T) {
		searcher := &strictSearcher{t: t, account: &memberService.B2BOrg{UID: readOrgSFID[:15], Name: "Infosys Limited", Website: "http://infosys.com"}}
		setCatalogueSearch(t, true, searcher)
		org, err := GetClient().CatalogueAccount(context.Background(), readOrgSFID[:15])
		require.NoError(t, err)
		require.NotNil(t, org)
		assert.Equal(t, readOrgSFID, org.ID)
		assert.Equal(t, readOrgSFID, org.SalesforceB2BAccountID)
		assert.Equal(t, "Infosys Limited", org.Name)
		assert.Equal(t, "http://infosys.com", org.Link)
		assert.Equal(t, []string{"get:" + readOrgSFID}, searcher.calls)
	})
	for label, failure := range map[string]error{
		"an unknown Account":         memberService.ErrOrgNotFound,
		"an Account it may not read": &memberService.AuthError{Status: http.StatusForbidden},
	} {
		t.Run("nothing for "+label, func(t *testing.T) {
			setCatalogueSearch(t, true, &strictSearcher{t: t, err: failure})
			org, err := GetClient().CatalogueAccount(context.Background(), readOrgSFID)
			require.NoError(t, err)
			assert.Nil(t, org)
		})
	}
	t.Run("nothing for an id that is no Account id, without a read", func(t *testing.T) {
		setCatalogueSearch(t, true, &strictSearcher{t: t, forbidden: true})
		org, err := GetClient().CatalogueAccount(context.Background(), "lfbd1c2b3a4d5e6f7a8")
		require.NoError(t, err)
		assert.Nil(t, org)
	})
	t.Run("a failure of the catalogue is returned", func(t *testing.T) {
		failure := errors.New("member-service: GET /b2b_orgs/{uid} returned 502")
		setCatalogueSearch(t, true, &strictSearcher{t: t, err: failure})
		org, err := GetClient().CatalogueAccount(context.Background(), readOrgSFID)
		assert.ErrorIs(t, err, failure)
		assert.Nil(t, org)
	})
	t.Run("another Account than the one asked for is an error", func(t *testing.T) {
		setCatalogueSearch(t, true, &strictSearcher{t: t, account: &memberService.B2BOrg{UID: readOrgSFID2, Name: "Google LLC"}})
		org, err := GetClient().CatalogueAccount(context.Background(), readOrgSFID)
		require.Error(t, err)
		assert.Nil(t, org)
	})
}
