// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package organization_service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/linuxfoundation/easycla/cla-backend-go/config"
	memberService "github.com/linuxfoundation/easycla/cla-backend-go/v2/member-service"
	"github.com/linuxfoundation/easycla/cla-backend-go/v2/organization-service/client/organizations"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	readOrgSFID  = "0014100000Te0G7AAJ"
	readOrgSFID2 = "0014100000Te02DAAR"
)

// strictCatalogue is a member-service stand-in; forbidden fails the test on any call
type strictCatalogue struct {
	t         *testing.T
	forbidden bool
	org       *memberService.B2BOrg
	err       error
	calls     []string
}

func (c *strictCatalogue) GetB2BOrg(_ context.Context, uid string) (*memberService.B2BOrg, error) {
	if c.forbidden {
		c.t.Errorf("member-service must not be called, got GetB2BOrg(%s)", uid)
	}
	c.calls = append(c.calls, uid)
	return c.org, c.err
}

func setOrgReadMode(t *testing.T, readOrg, directRoles bool, catalogue OrganizationCatalogue) {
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
		SetOrganizationCatalogue(nil)
	})
	updated := original
	updated.MemberService.ReadOrgEnabled = readOrg
	updated.ACSDirectCLARolesEnabled = directRoles
	load(updated)
	SetOrganizationCatalogue(catalogue)
}

// orgServiceReads answers GET /orgs/{id} of the Organization Service and counts the reads; forbidden fails the test on one
func orgServiceReads(t *testing.T, forbidden bool, body string) *int {
	t.Helper()
	base := newOrgTestClient(t, false)
	reads := 0
	orgSwitch.set(claRoleTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == orgTestPlatformHost && r.Method == http.MethodGet && len(r.URL.Path) > len("/organization-service/v1/orgs/") &&
			r.URL.Path[:len("/organization-service/v1/orgs/")] == "/organization-service/v1/orgs/" {
			if forbidden {
				t.Errorf("the Organization Service must not be read, got %s", r.URL.Path)
			}
			reads++
			return claRoleResponse(r, http.StatusOK, body)
		}
		return base.RoundTrip(r)
	}))
	return &reads
}

func TestReadOrganizationFollowsTheSwitch(t *testing.T) {
	record := &memberService.B2BOrg{UID: readOrgSFID, Name: "Catalogue Name"}
	t.Run("off reads the Organization Service only", func(t *testing.T) {
		setOrgReadMode(t, false, true, &strictCatalogue{t: t, forbidden: true, org: record})
		reads := orgServiceReads(t, false, `{"ID":"`+readOrgSFID+`","Name":"Platform Name"}`)
		org, err := GetClient().ReadOrganization(context.Background(), readOrgSFID)
		require.NoError(t, err)
		assert.Equal(t, "Platform Name", org.Name)
		assert.Equal(t, 1, *reads)
	})
	t.Run("on reads member-service only", func(t *testing.T) {
		catalogue := &strictCatalogue{t: t, org: record}
		setOrgReadMode(t, true, false, catalogue)
		reads := orgServiceReads(t, true, `{}`)
		org, err := GetClient().ReadOrganization(context.Background(), readOrgSFID[:15])
		require.NoError(t, err)
		assert.Equal(t, "Catalogue Name", org.Name)
		assert.Equal(t, readOrgSFID, org.ID, "the canonical 18-character id")
		assert.Equal(t, []string{readOrgSFID}, catalogue.calls)
		assert.Zero(t, *reads)
	})
	t.Run("on without a catalogue keeps the Organization Service", func(t *testing.T) {
		setOrgReadMode(t, true, true, nil)
		assert.False(t, CatalogueReadsEnabled())
		reads := orgServiceReads(t, false, `{"ID":"`+readOrgSFID+`","Name":"Platform Name"}`)
		org, err := GetClient().ReadOrganization(context.Background(), readOrgSFID)
		require.NoError(t, err)
		assert.Equal(t, "Platform Name", org.Name)
		assert.Equal(t, 1, *reads)
	})
}

func TestReadOrganizationMapsTheCatalogueRecord(t *testing.T) {
	setOrgReadMode(t, true, true, &strictCatalogue{t: t, org: &memberService.B2BOrg{
		UID: readOrgSFID, Name: "Acme Inc", Website: "https://www.acme.example", PrimaryDomain: "acme.example",
		DomainAliases: []string{"acme.org", "acme.io"}, Industry: "Software", Sector: "Technology", NumberOfEmployees: 1200,
	}})
	orgServiceReads(t, true, `{}`)
	org, err := GetClient().ReadOrganization(context.Background(), readOrgSFID)
	require.NoError(t, err)
	assert.Equal(t, readOrgSFID, org.ID)
	assert.Equal(t, "Acme Inc", org.Name)
	assert.Equal(t, "https://www.acme.example", org.Link)
	assert.Equal(t, "acme.example", org.Domains, "the screening domain stays the primary domain alone")
	assert.Equal(t, "acme.org,acme.io", org.DomainAlias)
	assert.Equal(t, "Software", org.Industry)
	assert.Equal(t, "Technology", org.Sector)
	assert.Equal(t, "1200", org.Employees)
	assert.Equal(t, int64(1200), org.TotalEmployees)
	assert.Equal(t, readOrgSFID, org.SalesforceB2BAccountID)
	assert.Empty(t, org.Source)
	assert.Empty(t, org.SigningEntityName)

	setOrgReadMode(t, true, true, &strictCatalogue{t: t, org: &memberService.B2BOrg{UID: readOrgSFID, Name: "Acme Inc"}})
	org, err = GetClient().ReadOrganization(context.Background(), readOrgSFID)
	require.NoError(t, err)
	assert.Empty(t, org.Employees, "an unknown head count is not reported as 0")
	assert.Empty(t, org.Domains)
	assert.Empty(t, org.Link)
}

func TestReadOrganizationNotFoundMapping(t *testing.T) {
	for _, tc := range []struct {
		name      string
		id        string
		org       *memberService.B2BOrg
		err       error
		asked     bool
		notFound  bool
		wantInErr string
	}{
		{name: "unknown to member-service", id: readOrgSFID, err: memberService.ErrOrgNotFound, asked: true, notFound: true},
		{name: "id refused by member-service", id: readOrgSFID, err: fmt.Errorf("%w: bad id", memberService.ErrInvalidSFID), asked: true, notFound: true},
		{name: "not a live Account", id: readOrgSFID, err: &memberService.AuthError{Status: http.StatusForbidden, Message: "forbidden"}, asked: true, notFound: true},
		{name: "legacy lf id", id: "lfSxNTg4h3sUHj6gbt", notFound: true},
		{name: "empty id", id: "", notFound: true},
		{name: "not an Account id", id: "a09P000000DsCE5IAN", notFound: true},
		{name: "token refused is an outage", id: readOrgSFID, err: &memberService.AuthError{Status: http.StatusForbidden, Message: "denied", Token: true}, asked: true, wantInErr: "authorization failed"},
		{name: "unauthorized is an outage", id: readOrgSFID, err: &memberService.AuthError{Status: http.StatusUnauthorized, Message: "expired"}, asked: true, wantInErr: "authorization failed"},
		{name: "server error is an outage", id: readOrgSFID, err: errors.New("member-service: GET /b2b_orgs/{uid} returned 500: boom"), asked: true, wantInErr: "returned 500"},
		{name: "no record", id: readOrgSFID, asked: true, wantInErr: "no organization"},
		{name: "another organization", id: readOrgSFID, org: &memberService.B2BOrg{UID: readOrgSFID2, Name: "Other"}, asked: true, wantInErr: "different organization"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			catalogue := &strictCatalogue{t: t, org: tc.org, err: tc.err, forbidden: !tc.asked}
			setOrgReadMode(t, true, true, catalogue)
			orgServiceReads(t, true, `{}`)
			org, err := GetClient().ReadOrganization(context.Background(), tc.id)
			require.Error(t, err)
			assert.Nil(t, org)
			_, typed := err.(*organizations.GetOrgNotFound)
			assert.Equal(t, tc.notFound, typed, "error: %v", err)
			if tc.wantInErr != "" {
				assert.Contains(t, err.Error(), tc.wantInErr)
			}
			if tc.asked {
				assert.Len(t, catalogue.calls, 1)
			}
		})
	}
}

func TestGetOrganizationForCLAWithCatalogueReads(t *testing.T) {
	for _, tc := range []struct {
		name        string
		directRoles bool
		sfid        string
		companyName string
		org         *memberService.B2BOrg
		err         error
		wantName    string
		wantErr     bool
	}{
		{name: "catalogue name wins", sfid: readOrgSFID, companyName: "Saved Entity", org: &memberService.B2BOrg{UID: readOrgSFID, Name: "Catalogue Name"}, wantName: "Catalogue Name"},
		{name: "Account outside the catalogue uses the saved name", sfid: readOrgSFID, companyName: "Saved Entity", err: memberService.ErrOrgNotFound, wantName: "Saved Entity"},
		{name: "legacy id uses the saved name", directRoles: true, sfid: "lfSxNTg4h3sUHj6gbt", companyName: "Saved Entity", wantName: "Saved Entity"},
		{name: "outage is not a miss", directRoles: true, sfid: readOrgSFID, companyName: "Saved Entity", err: errors.New("member-service: GET /b2b_orgs/{uid} returned 503: down"), wantErr: true},
		{name: "missing saved name cannot invent metadata", sfid: readOrgSFID, err: memberService.ErrOrgNotFound, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setOrgReadMode(t, true, tc.directRoles, &strictCatalogue{t: t, org: tc.org, err: tc.err})
			orgServiceReads(t, true, `{}`)
			org, err := GetClient().GetOrganizationForCLA(context.Background(), tc.sfid, tc.companyName)
			if tc.wantErr {
				require.Error(t, err)
				assert.Nil(t, org)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, org)
			assert.Equal(t, tc.wantName, org.Name)
			if tc.org == nil {
				assert.Equal(t, tc.sfid, org.ID)
				assert.Empty(t, org.Domains)
				assert.Empty(t, org.Link, "display fallback must not manufacture a screening domain")
			}
		})
	}
}
