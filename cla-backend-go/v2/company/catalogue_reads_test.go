// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package company

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang/mock/gomock"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	mock_company_repo "github.com/linuxfoundation/easycla/cla-backend-go/company/mocks"
	"github.com/linuxfoundation/easycla/cla-backend-go/config"
	v1Models "github.com/linuxfoundation/easycla/cla-backend-go/gen/v1/models"
	"github.com/linuxfoundation/easycla/cla-backend-go/token"
	"github.com/linuxfoundation/easycla/cla-backend-go/utils"
	memberService "github.com/linuxfoundation/easycla/cla-backend-go/v2/member-service"
	orgService "github.com/linuxfoundation/easycla/cla-backend-go/v2/organization-service"
)

const (
	catalogueHost     = "platform.catalogue.invalid"
	catalogueAuthHost = "auth.catalogue.invalid"
	catalogueSFID     = "0014100000Te0G7AAJ"
	catalogueOrgPath  = "/organization-service/v1/orgs/" + catalogueSFID
)

// catalogueHTTP answers the lookup and the organization read of the Organization Service; anything else fails the test
type catalogueHTTP struct {
	t          *testing.T
	tokenReady chan struct{}
	orgStatus  int

	mu       sync.Mutex
	orgReads int
}

func (h *catalogueHTTP) RoundTrip(r *http.Request) (*http.Response, error) {
	response := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Request: r}
	var body string
	switch {
	case r.URL.Host == catalogueAuthHost && r.URL.Path == msOAuthPath:
		response.Body = &claGroupsTokenBody{Reader: strings.NewReader(`{"access_token":"unit-test-token","token_type":"Bearer","expires_in":3600}`), ready: h.tokenReady}
		return response, nil
	case r.URL.Host == catalogueHost && r.Method == http.MethodGet && r.URL.Path == msLookupPath:
		body = `{"ID":"` + catalogueSFID + `","Name":"Acme Corp","Link":"https://acme.example","Employees":"100","Industry":"Software","Sector":"Technology","Source":"clearbit"}`
	case r.URL.Host == catalogueHost && r.Method == http.MethodGet && r.URL.Path == catalogueOrgPath:
		h.mu.Lock()
		h.orgReads++
		h.mu.Unlock()
		body = `{"ID":"` + catalogueSFID + `","Name":"Acme Corp","SigningEntityName":["Platform Entity"]}`
		if h.orgStatus != 0 {
			response.StatusCode, body = h.orgStatus, `{"Message":"not found"}`
		}
	default:
		h.t.Errorf("unexpected HTTP request (no network allowed): %s %s", r.Method, r.URL)
		return nil, fmt.Errorf("unexpected HTTP request: %s %s", r.Method, r.URL)
	}
	response.Body = io.NopCloser(strings.NewReader(body))
	return response, nil
}

func (h *catalogueHTTP) reads() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.orgReads
}

func setupCatalogueHTTP(t *testing.T, orgStatus int) *catalogueHTTP {
	t.Helper()
	transport := &catalogueHTTP{t: t, tokenReady: make(chan struct{}), orgStatus: orgStatus}
	oldTransport, oldClient := http.DefaultTransport, http.DefaultClient
	http.DefaultTransport = transport
	http.DefaultClient = &http.Client{Transport: transport}
	t.Cleanup(func() { http.DefaultTransport, http.DefaultClient = oldTransport, oldClient })
	token.Init("test-client", "test-secret", "https://"+catalogueAuthHost+msOAuthPath, "test-audience")
	select {
	case <-transport.tokenReady:
	case <-time.After(5 * time.Second):
		t.Fatal("mock token initialization did not complete")
	}
	orgService.InitClient("https://"+catalogueHost, nil)
	return transport
}

// companyCatalogue is a member-service stand-in for the organization reads; forbidden fails the test on any call
type companyCatalogue struct {
	t         *testing.T
	forbidden bool
	org       *memberService.B2BOrg
	err       error
	calls     int
}

func (c *companyCatalogue) GetB2BOrg(_ context.Context, uid string) (*memberService.B2BOrg, error) {
	if c.forbidden {
		c.t.Errorf("member-service must not be called, got GetB2BOrg(%s)", uid)
	}
	c.calls++
	return c.org, c.err
}

func withCatalogueReads(t *testing.T, readOrg, directRoles bool, catalogue orgService.OrganizationCatalogue) {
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
		orgService.SetOrganizationCatalogue(nil)
	})
	updated := original
	updated.MemberService.ReadOrgEnabled = readOrg
	updated.ACSDirectCLARolesEnabled = directRoles
	load(updated)
	orgService.SetOrganizationCatalogue(catalogue)
}

// lfx-self-serve#6693: the lookup takes the signing entity names from the Organization Service record, or, when
// organizations are read from member-service, from the EasyCLA companies recorded for the account
func TestGetCompanyLookupSigningEntityNames(t *testing.T) {
	record := &memberService.B2BOrg{UID: catalogueSFID, Name: "Acme Corp"}
	for _, tc := range []struct {
		name      string
		readOrg   bool
		org       *memberService.B2BOrg
		err       error
		rows      []*v1Models.Company
		rowsErr   error
		rows15    []*v1Models.Company
		rows15Err error
		wantRows  bool
		wantReads int
		want      []string
	}{
		{name: "switch off reads the Organization Service", wantReads: 1, want: []string{"Platform Entity"}},
		{
			name: "switch on lists the company rows", readOrg: true, org: record, wantRows: true,
			rows:   []*v1Models.Company{{SigningEntityName: "Acme Corp"}, {SigningEntityName: " Acme Labs "}, {SigningEntityName: "Acme Corp"}, {SigningEntityName: ""}, nil},
			rows15: []*v1Models.Company{{SigningEntityName: "Acme Legacy"}, {SigningEntityName: "Acme Corp"}},
			want:   []string{"Acme Corp", "Acme Labs", "Acme Legacy"},
		},
		{
			name: "switch on with no company row", readOrg: true, org: record, wantRows: true,
			rowsErr: &utils.CompanyNotFound{CompanySFID: catalogueSFID}, rows15Err: &utils.CompanyNotFound{CompanySFID: catalogueSFID[:15]},
		},
		{
			name: "switch on outside the catalogue keeps the names of the company rows", readOrg: true, err: memberService.ErrOrgNotFound, wantRows: true,
			rows: []*v1Models.Company{{SigningEntityName: "Acme Corp"}}, rows15Err: &utils.CompanyNotFound{CompanySFID: catalogueSFID[:15]},
			want: []string{"Acme Corp"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			catalogue := &companyCatalogue{t: t, org: tc.org, err: tc.err, forbidden: !tc.readOrg}
			withCatalogueReads(t, tc.readOrg, true, catalogue)
			transport := setupCatalogueHTTP(t, 0)
			repo := mock_company_repo.NewMockIRepository(gomock.NewController(t))
			if tc.wantRows {
				repo.EXPECT().GetCompaniesByExternalID(gomock.Any(), catalogueSFID, false).Return(tc.rows, tc.rowsErr)
				repo.EXPECT().GetCompaniesByExternalID(gomock.Any(), catalogueSFID[:15], false).Return(tc.rows15, tc.rows15Err)
			}
			lookup, err := (&service{companyRepo: repo}).GetCompanyLookup(context.Background(), "Acme Corp", "acme.example")
			require.NoError(t, err)
			require.NotNil(t, lookup)
			assert.Equal(t, tc.want, lookup.SigningEntityNames)
			assert.Equal(t, catalogueSFID, lookup.ID)
			assert.Equal(t, "Acme Corp", lookup.Name)
			assert.Equal(t, "https://acme.example", lookup.Link)
			assert.Equal(t, "100", lookup.Employees)
			assert.Equal(t, "Software", lookup.Industry)
			assert.Equal(t, "Technology", lookup.Sector)
			assert.Equal(t, "clearbit", lookup.Source)
			assert.Equal(t, tc.wantReads, transport.reads())
			if tc.readOrg {
				assert.Equal(t, 1, catalogue.calls)
			}
		})
	}
}

// the readiness probe before the Organization Service grant follows the same switch
func TestCreatorGrantProbeReadsTheCatalogue(t *testing.T) {
	for _, tc := range []struct {
		name      string
		readOrg   bool
		err       error
		orgStatus int
		wantReads int
		wantAsked int
	}{
		{name: "switch off asks the Organization Service", orgStatus: http.StatusNotFound, wantReads: 1},
		{name: "switch on asks member-service", readOrg: true, err: memberService.ErrOrgNotFound, wantAsked: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			catalogue := &companyCatalogue{t: t, err: tc.err, forbidden: !tc.readOrg}
			withCatalogueReads(t, tc.readOrg, false, catalogue)
			transport := setupCatalogueHTTP(t, tc.orgStatus)
			(&service{}).grantCreatorIfOrgKnown(context.Background(), logrus.Fields{}, catalogueSFID, "jane@example.invalid", "u-jane", "jane")
			assert.Equal(t, tc.wantReads, transport.reads())
			assert.Equal(t, tc.wantAsked, catalogue.calls)
		})
	}
}
