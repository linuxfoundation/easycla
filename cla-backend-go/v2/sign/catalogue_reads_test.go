// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package sign

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/golang/mock/gomock"
	mock_company "github.com/linuxfoundation/easycla/cla-backend-go/company/mocks"
	"github.com/linuxfoundation/easycla/cla-backend-go/config"
	v1Models "github.com/linuxfoundation/easycla/cla-backend-go/gen/v1/models"
	"github.com/linuxfoundation/easycla/cla-backend-go/sss"
	"github.com/linuxfoundation/easycla/cla-backend-go/utils"
	memberService "github.com/linuxfoundation/easycla/cla-backend-go/v2/member-service"
	organizationService "github.com/linuxfoundation/easycla/cla-backend-go/v2/organization-service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const catalogueSFID = "0014100000Te0G7AAJ"

// signCatalogue is a member-service stand-in for the organization reads; forbidden fails the test on any call
type signCatalogue struct {
	t         *testing.T
	forbidden bool
	org       *memberService.B2BOrg
	err       error
	calls     int
}

func (c *signCatalogue) GetB2BOrg(_ context.Context, uid string) (*memberService.B2BOrg, error) {
	if c.forbidden {
		c.t.Errorf("member-service must not be called, got GetB2BOrg(%s)", uid)
	}
	c.calls++
	return c.org, c.err
}

func setCatalogueReads(t *testing.T, readOrg, directRoles bool, catalogue organizationService.OrganizationCatalogue) {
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
		organizationService.SetOrganizationCatalogue(nil)
	})
	updated := original
	updated.MemberService.ReadOrgEnabled = readOrg
	updated.ACSDirectCLARolesEnabled = directRoles
	load(updated)
	organizationService.SetOrganizationCatalogue(catalogue)
}

func TestScreeningReadsTheCatalogueOnce(t *testing.T) {
	for _, tc := range []struct {
		name       string
		sfid       string
		org        *memberService.B2BOrg
		err        error
		optional   bool
		wantAsked  int
		wantSSS    int
		wantDomain string
		wantErr    bool
	}{
		{name: "primary domain is screened", sfid: catalogueSFID, org: &memberService.B2BOrg{UID: catalogueSFID, Name: "Company", Website: "https://www.site.invalid/x", PrimaryDomain: "primary.invalid"}, wantAsked: 1, wantSSS: 1, wantDomain: "primary.invalid"},
		{name: "website host when there is no primary domain", sfid: catalogueSFID, org: &memberService.B2BOrg{UID: catalogueSFID, Name: "Company", Website: "https://www.site.invalid/x", DomainAliases: []string{"alias.invalid"}}, wantAsked: 1, wantSSS: 1, wantDomain: "site.invalid"},
		{name: "no domain fails closed", sfid: catalogueSFID, org: &memberService.B2BOrg{UID: catalogueSFID, Name: "Company"}, wantAsked: 1, wantErr: true},
		{name: "outside the catalogue fails closed without a second read", sfid: catalogueSFID, err: memberService.ErrOrgNotFound, wantAsked: 1, wantErr: true},
		{name: "outside the catalogue keeps the stored state when optional", sfid: catalogueSFID, err: memberService.ErrOrgNotFound, optional: true, wantAsked: 1},
		{name: "legacy id is never sent to member-service", sfid: "lfSxNTg4h3sUHj6gbt", wantErr: true},
		{name: "outage fails closed", sfid: catalogueSFID, err: errors.New("member-service: GET /b2b_orgs/{uid} returned 503: down"), wantAsked: 1, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			catalogue := &signCatalogue{t: t, org: tc.org, err: tc.err, forbidden: tc.wantAsked == 0}
			setCatalogueReads(t, true, true, catalogue)
			base := setupRowlessHTTP(t, sss.StatusClean)
			var screened string
			rowlessSwitch.set(directCLATransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host == "member.fallback.invalid" {
					t.Errorf("the screening fallback must not read member-service again: %s", r.URL.Path)
				}
				if r.URL.Host == rowlessSSSHost && r.URL.Path == rowlessSSSStatusPath {
					screened = r.URL.Query().Get("domain")
				}
				return base.RoundTrip(r)
			}))
			member, err := memberService.NewClient(memberService.Config{
				BaseURL: "https://member.fallback.invalid", Audience: "member-audience",
				OAuthTokenURL: "https://example.auth0.com", ClientID: "test-client", ClientSecret: "test-secret",
			})
			require.NoError(t, err)
			repo := mock_company.NewMockIRepository(gomock.NewController(t))
			if tc.wantSSS != 0 {
				repo.EXPECT().ClearCompanySanctionStatusIfSSS(gomock.Any(), rowlessCompanyID).Return(false, nil)
			}
			svc := newComplianceService(t, repo)
			svc.sssRequired = !tc.optional
			svc.SetMemberServiceClient(member)
			company := &v1Models.Company{CompanyID: rowlessCompanyID, CompanyExternalID: tc.sfid, CompanyName: "Saved Company"}
			blocked, err := svc.checkCompanyCompliance(context.Background(), company)
			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			assert.False(t, blocked)
			assert.Equal(t, tc.wantAsked, catalogue.calls)
			assert.Zero(t, base.orgCalls, "the Organization Service must not be read")
			assert.Equal(t, tc.wantSSS, base.sssCalls)
			assert.Equal(t, tc.wantDomain, screened)
		})
	}
}

func TestScreeningKeepsTheOrganizationServiceWhenTheSwitchIsOff(t *testing.T) {
	setCatalogueReads(t, false, false, &signCatalogue{t: t, forbidden: true})
	base := setupRowlessHTTP(t, sss.StatusClean)
	base.orgs[catalogueSFID] = `{"ID":"` + catalogueSFID + `","Name":"Company","Domains":"platform.invalid"}`
	repo := mock_company.NewMockIRepository(gomock.NewController(t))
	repo.EXPECT().ClearCompanySanctionStatusIfSSS(gomock.Any(), rowlessCompanyID).Return(false, nil)
	svc := newComplianceService(t, repo)
	svc.sssRequired = true
	blocked, err := svc.checkCompanyCompliance(context.Background(), &v1Models.Company{CompanyID: rowlessCompanyID, CompanyExternalID: catalogueSFID, CompanyName: "Saved Company"})
	require.NoError(t, err)
	assert.False(t, blocked)
	assert.Equal(t, 1, base.orgCalls)
	assert.Equal(t, 1, base.sssCalls)
}

var errCanonicalRead = errors.New("table unavailable")

func TestResolveSigningCompanyReadsTheCatalogue(t *testing.T) {
	notFoundBySFID := &utils.CompanyNotFound{CompanySFID: catalogueSFID}
	notFoundByName := &utils.CompanyNotFound{CompanyName: "Acme Labs"}
	record := &memberService.B2BOrg{UID: catalogueSFID, Name: "Acme Corp"}
	for _, tc := range []struct {
		name              string
		sfid              string
		signingEntityName string
		org               *memberService.B2BOrg
		err               error
		expect            func(repo *mock_company.MockIRepository)
		want              *v1Models.Company
		wantErr           error
	}{
		{
			name: "transient company from the catalogue", sfid: catalogueSFID, org: record,
			expect: func(repo *mock_company.MockIRepository) {
				repo.EXPECT().GetCompanyByExternalID(gomock.Any(), catalogueSFID).Return(nil, notFoundBySFID)
			},
			want: &v1Models.Company{CompanyExternalID: catalogueSFID, CompanyName: "Acme Corp", SigningEntityName: "Acme Corp"},
		},
		{
			name: "the organization name is a signing entity name", sfid: catalogueSFID, signingEntityName: "acme corp", org: record,
			expect: func(repo *mock_company.MockIRepository) {
				repo.EXPECT().GetCompanyBySigningEntityName(gomock.Any(), "acme corp").Return(nil, notFoundByName)
			},
			want: &v1Models.Company{CompanyExternalID: catalogueSFID, CompanyName: "Acme Corp", SigningEntityName: "Acme Corp"},
		},
		{
			name: "a signing entity with no company row is not the organization", sfid: catalogueSFID, signingEntityName: "Acme Labs", org: record,
			expect: func(repo *mock_company.MockIRepository) {
				repo.EXPECT().GetCompanyBySigningEntityName(gomock.Any(), "Acme Labs").Return(nil, notFoundByName)
			},
			wantErr: notFoundByName,
		},
		{
			name: "outside the catalogue is the company-not-found answer", sfid: catalogueSFID, err: memberService.ErrOrgNotFound,
			expect: func(repo *mock_company.MockIRepository) {
				repo.EXPECT().GetCompanyByExternalID(gomock.Any(), catalogueSFID).Return(nil, notFoundBySFID)
			},
			wantErr: notFoundBySFID,
		},
		{
			name: "a short id outside the catalogue still finds the row under the canonical id", sfid: catalogueSFID[:15], err: memberService.ErrOrgNotFound,
			expect: func(repo *mock_company.MockIRepository) {
				repo.EXPECT().GetCompanyByExternalID(gomock.Any(), catalogueSFID[:15]).Return(nil, &utils.CompanyNotFound{CompanySFID: catalogueSFID[:15]})
				repo.EXPECT().GetCompanyByExternalID(gomock.Any(), catalogueSFID).Return(&v1Models.Company{CompanyID: rowlessCompanyID, CompanyExternalID: catalogueSFID}, nil)
			},
			want: &v1Models.Company{CompanyID: rowlessCompanyID, CompanyExternalID: catalogueSFID},
		},
		{
			name: "a failed read of the row under the canonical id is not a missing company", sfid: catalogueSFID[:15], err: memberService.ErrOrgNotFound,
			expect: func(repo *mock_company.MockIRepository) {
				repo.EXPECT().GetCompanyByExternalID(gomock.Any(), catalogueSFID[:15]).Return(nil, &utils.CompanyNotFound{CompanySFID: catalogueSFID[:15]})
				repo.EXPECT().GetCompanyByExternalID(gomock.Any(), catalogueSFID).Return(nil, errCanonicalRead)
			},
			wantErr: errCanonicalRead,
		},
		{
			name: "a row under the canonical id wins", sfid: catalogueSFID[:15], org: record,
			expect: func(repo *mock_company.MockIRepository) {
				repo.EXPECT().GetCompanyByExternalID(gomock.Any(), catalogueSFID[:15]).Return(nil, &utils.CompanyNotFound{CompanySFID: catalogueSFID[:15]})
				repo.EXPECT().GetCompanyByExternalID(gomock.Any(), catalogueSFID).Return(&v1Models.Company{CompanyID: rowlessCompanyID, CompanyExternalID: catalogueSFID}, nil)
			},
			want: &v1Models.Company{CompanyID: rowlessCompanyID, CompanyExternalID: catalogueSFID},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setCatalogueReads(t, true, true, &signCatalogue{t: t, org: tc.org, err: tc.err})
			base := setupRowlessHTTP(t, sss.StatusClean)
			repo := mock_company.NewMockIRepository(gomock.NewController(t))
			tc.expect(repo)
			got, err := ResolveSigningCompany(context.Background(), repo, tc.sfid, tc.signingEntityName)
			if tc.wantErr != nil {
				assert.Equal(t, tc.wantErr, err)
				assert.Nil(t, got)
			} else {
				require.NoError(t, err)
				assert.Equal(t, tc.want, got)
			}
			assert.Zero(t, base.orgCalls, "the Organization Service must not be read")
		})
	}
}
