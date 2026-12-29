// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package dynamo_events

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang/mock/gomock"
	mockCompany "github.com/linuxfoundation/easycla/cla-backend-go/company/mocks"
	v1Models "github.com/linuxfoundation/easycla/cla-backend-go/gen/v1/models"
	sigParams "github.com/linuxfoundation/easycla/cla-backend-go/gen/v1/restapi/operations/signatures"
	v2Models "github.com/linuxfoundation/easycla/cla-backend-go/gen/v2/models"
	mockProject "github.com/linuxfoundation/easycla/cla-backend-go/project/mocks"
	"github.com/linuxfoundation/easycla/cla-backend-go/projects_cla_groups"
	mockProjectsCLAGroups "github.com/linuxfoundation/easycla/cla-backend-go/projects_cla_groups/mocks"
	v1Signatures "github.com/linuxfoundation/easycla/cla-backend-go/signatures"
	mockSignatures "github.com/linuxfoundation/easycla/cla-backend-go/signatures/mocks"
	"github.com/linuxfoundation/easycla/cla-backend-go/token"
	"github.com/linuxfoundation/easycla/cla-backend-go/utils"
	acsService "github.com/linuxfoundation/easycla/cla-backend-go/v2/acs-service"
	v2Company "github.com/linuxfoundation/easycla/cla-backend-go/v2/company"
	organizationService "github.com/linuxfoundation/easycla/cla-backend-go/v2/organization-service"
	userService "github.com/linuxfoundation/easycla/cla-backend-go/v2/user-service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	scopeAccount    = "0014100000ScopeAAA"
	scopeFoundation = "foundation-sfid"
	scopeManager    = "alice"
)

// scopeCCLA is one signed CCLA of a company row with its stored manager list
type scopeCCLA struct {
	id, companyID, claGroupID string
	managers                  []string
	// state of the row at the consistent read, which may differ from the listing
	unsigned, unapproved, gone bool
}

// scopeRepos builds the lookups keepsCLAManagerScope reads: the company rows of the Account, their signed CCLAs
// and the CLA Groups of the foundation
func scopeRepos(t *testing.T, companyIDs []string, foundationCLAGroups []string, cclas []scopeCCLA) (service, *mockProjectsCLAGroups.MockRepository) {
	t.Helper()
	ctrl := gomock.NewController(t)
	companies := mockCompany.NewMockIRepository(ctrl)
	rows := make([]*v1Models.Company, 0, len(companyIDs))
	for _, id := range companyIDs {
		rows = append(rows, &v1Models.Company{CompanyID: id, CompanyName: "Company " + id, CompanyExternalID: scopeAccount})
	}
	companies.EXPECT().GetCompaniesByExternalID(gomock.Any(), scopeAccount, true).Return(rows, nil).AnyTimes()

	sigs := mockSignatures.NewMockSignatureRepository(ctrl)
	sigs.EXPECT().GetCompanySignatures(gomock.Any(), gomock.Any(), gomock.Any(), false).
		DoAndReturn(func(_ context.Context, params sigParams.GetCompanySignaturesParams, _ int64, _ bool) (*v1Models.Signatures, error) {
			if assert.NotNil(t, params.SignatureType) {
				assert.Equal(t, utils.SignatureTypeCCLA, *params.SignatureType)
			}
			assert.NotNil(t, params.CompanyName)
			listed := &v1Models.Signatures{}
			for _, ccla := range cclas {
				if ccla.companyID == params.CompanyID {
					listed.Signatures = append(listed.Signatures, &v1Models.Signature{SignatureID: ccla.id, ProjectID: ccla.claGroupID})
				}
			}
			return listed, nil
		}).AnyTimes()
	sigs.EXPECT().GetItemSignatureConsistent(gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, signatureID string) (*v1Signatures.ItemSignature, error) {
			for _, ccla := range cclas {
				if ccla.id == signatureID {
					if ccla.gone {
						return nil, nil
					}
					return &v1Signatures.ItemSignature{SignatureID: ccla.id, SignatureSigned: !ccla.unsigned, SignatureApproved: !ccla.unapproved, SignatureACL: ccla.managers}, nil
				}
			}
			return nil, fmt.Errorf("unexpected signature: %s", signatureID)
		}).AnyTimes()

	mappings := mockProjectsCLAGroups.NewMockRepository(ctrl)
	foundation := make([]*projects_cla_groups.ProjectClaGroup, 0, len(foundationCLAGroups))
	for _, claGroupID := range foundationCLAGroups {
		foundation = append(foundation, &projects_cla_groups.ProjectClaGroup{ClaGroupID: claGroupID, FoundationSFID: scopeFoundation, ProjectSFID: "project-of-" + claGroupID})
	}
	mappings.EXPECT().GetProjectsIdsForFoundation(gomock.Any(), scopeFoundation).Return(foundation, nil).AnyTimes()
	return service{companyRepo: companies, signatureRepo: sigs, projectsClaGroupRepo: mappings}, mappings
}

func TestKeepsCLAManagerScope(t *testing.T) {
	removedFrom := Signature{SignatureID: "ccla-b", SignatureProjectID: "group-b", SignatureReferenceID: "company-1"}
	foundationGroups := []string{"group-a", "group-b"}
	for name, tc := range map[string]struct {
		companies          []string
		cclas              []scopeCCLA
		signedAtFoundation bool
		want               bool
	}{
		"foundation level: listed on a CCLA of another CLA Group of the foundation": {
			companies:          []string{"company-1"},
			cclas:              []scopeCCLA{{id: "ccla-a", companyID: "company-1", claGroupID: "group-a", managers: []string{"bob", scopeManager}}, {id: "ccla-b", companyID: "company-1", claGroupID: "group-b", managers: []string{"bob"}}},
			signedAtFoundation: true,
			want:               true,
		},
		"foundation level: listed on a CCLA of another company row of the Account": {
			companies:          []string{"company-1", "company-2"},
			cclas:              []scopeCCLA{{id: "ccla-b", companyID: "company-1", claGroupID: "group-b", managers: nil}, {id: "ccla-c", companyID: "company-2", claGroupID: "group-a", managers: []string{scopeManager}}},
			signedAtFoundation: true,
			want:               true,
		},
		"foundation level: the other CCLA belongs to another foundation": {
			companies:          []string{"company-1"},
			cclas:              []scopeCCLA{{id: "ccla-x", companyID: "company-1", claGroupID: "group-elsewhere", managers: []string{scopeManager}}, {id: "ccla-b", companyID: "company-1", claGroupID: "group-b", managers: nil}},
			signedAtFoundation: true,
		},
		"foundation level: listed nowhere else": {
			companies:          []string{"company-1"},
			cclas:              []scopeCCLA{{id: "ccla-a", companyID: "company-1", claGroupID: "group-a", managers: []string{"bob"}}, {id: "ccla-b", companyID: "company-1", claGroupID: "group-b", managers: []string{"bob"}}},
			signedAtFoundation: true,
		},
		"the CCLA the manager was removed from does not count": {
			companies:          []string{"company-1"},
			cclas:              []scopeCCLA{{id: "ccla-b", companyID: "company-1", claGroupID: "group-b", managers: []string{scopeManager}}},
			signedAtFoundation: true,
		},
		"a listed CCLA that is no longer signed and approved does not count": {
			companies: []string{"company-1"},
			cclas: []scopeCCLA{
				{id: "ccla-a", companyID: "company-1", claGroupID: "group-a", managers: []string{scopeManager}, unsigned: true},
				{id: "ccla-c", companyID: "company-1", claGroupID: "group-a", managers: []string{scopeManager}, unapproved: true},
				{id: "ccla-d", companyID: "company-1", claGroupID: "group-a", managers: []string{scopeManager}, gone: true},
			},
			signedAtFoundation: true,
		},
		"only the exact username counts": {
			companies:          []string{"company-1"},
			cclas:              []scopeCCLA{{id: "ccla-a", companyID: "company-1", claGroupID: "group-a", managers: []string{"Alice", "alice2", "alic"}}},
			signedAtFoundation: true,
		},
		"project level: listed on another CCLA of the same CLA Group": {
			companies: []string{"company-1", "company-2"},
			cclas:     []scopeCCLA{{id: "ccla-b", companyID: "company-1", claGroupID: "group-b", managers: nil}, {id: "ccla-d", companyID: "company-2", claGroupID: "group-b", managers: []string{scopeManager}}},
			want:      true,
		},
		"project level: a CCLA of another CLA Group has its own scope": {
			companies: []string{"company-1"},
			cclas:     []scopeCCLA{{id: "ccla-a", companyID: "company-1", claGroupID: "group-a", managers: []string{scopeManager}}, {id: "ccla-b", companyID: "company-1", claGroupID: "group-b", managers: nil}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			svc, _ := scopeRepos(t, tc.companies, foundationGroups, tc.cclas)
			keep, err := svc.keepsCLAManagerScope(context.Background(), scopeAccount, removedFrom, scopeFoundation, tc.signedAtFoundation, scopeManager)
			require.NoError(t, err)
			assert.Equal(t, tc.want, keep)
		})
	}
}

func TestKeepsCLAManagerScopeReportsLookupFailures(t *testing.T) {
	removedFrom := Signature{SignatureID: "ccla-b", SignatureProjectID: "group-b", SignatureReferenceID: "company-1"}
	boom := errors.New("lookup failed")
	row := []*v1Models.Company{{CompanyID: "company-1", CompanyName: "Company", CompanyExternalID: scopeAccount}}
	listed := &v1Models.Signatures{Signatures: []*v1Models.Signature{{SignatureID: "ccla-a", ProjectID: "group-b"}}}
	for name, fail := range map[string]string{"CLA Groups of the foundation": "mappings", "company rows": "companies", "CCLAs of a company row": "cclas", "manager list": "acl"} {
		t.Run(name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			mappings := mockProjectsCLAGroups.NewMockRepository(ctrl)
			companies := mockCompany.NewMockIRepository(ctrl)
			sigs := mockSignatures.NewMockSignatureRepository(ctrl)
			failing := func(step string) error {
				if step == fail {
					return boom
				}
				return nil
			}
			mappings.EXPECT().GetProjectsIdsForFoundation(gomock.Any(), scopeFoundation).Return(nil, failing("mappings")).AnyTimes()
			companies.EXPECT().GetCompaniesByExternalID(gomock.Any(), scopeAccount, true).Return(row, failing("companies")).AnyTimes()
			sigs.EXPECT().GetCompanySignatures(gomock.Any(), gomock.Any(), gomock.Any(), false).Return(listed, failing("cclas")).AnyTimes()
			sigs.EXPECT().GetItemSignatureConsistent(gomock.Any(), "ccla-a").
				Return(&v1Signatures.ItemSignature{SignatureID: "ccla-a", SignatureSigned: true, SignatureApproved: true, SignatureACL: []string{scopeManager}}, failing("acl")).AnyTimes()
			svc := service{companyRepo: companies, signatureRepo: sigs, projectsClaGroupRepo: mappings}

			keep, err := svc.keepsCLAManagerScope(context.Background(), scopeAccount, removedFrom, scopeFoundation, true, scopeManager)
			assert.ErrorIs(t, err, boom)
			assert.False(t, keep)
		})
	}
}

type scopeCompanyService struct {
	v2Company.Service
}

func (scopeCompanyService) GetCompanyByID(_ context.Context, companyID string) (*v2Models.Company, error) {
	return &v2Models.Company{CompanyID: companyID, CompanyName: "Company", CompanyExternalID: scopeAccount}, nil
}

// easycla#5366: removing a manager from one CCLA keeps the scope while another CCLA with that scope still lists them
func TestRemovingACLAManagerKeepsAScopeAnotherCCLAShares(t *testing.T) {
	const platformURL = "https://stream-scope.invalid"
	var mu sync.Mutex
	var grantListings int
	tokenServed := make(chan struct{})
	var tokenOnce sync.Once
	transport := designeeStreamHTTP(func(r *http.Request) (*http.Response, error) {
		status, body := http.StatusOK, ""
		switch {
		case strings.HasSuffix(r.URL.Path, "/token"):
			body = `{"access_token":"scope-test-token","token_type":"Bearer","expires_in":3600}`
			tokenOnce.Do(func() { close(tokenServed) })
		case strings.HasPrefix(r.URL.Path, "/user-service/"):
			body = `{"Data":[{"ID":"contact","Username":"` + scopeManager + `","Emails":[{"EmailAddress":"alice@example.invalid","IsPrimary":true}]}]}`
		case r.URL.Path == "/organization-service/v1/orgs/"+scopeAccount:
			body = `{"ID":"` + scopeAccount + `","Name":"Company"}`
		case strings.HasSuffix(r.URL.Path, "/api/roles"):
			body = `[{"role_id":"11111111-2222-4333-8444-555555555555","role_name":"` + utils.CLAManagerRole + `"}]`
		case r.Method == http.MethodGet && r.URL.Path == "/acs/v1/api/users/rolescopes/organization":
			mu.Lock()
			grantListings++
			mu.Unlock()
			status, body = http.StatusServiceUnavailable, `{"message":"revoke path reached"}`
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
			return nil, fmt.Errorf("unexpected request: %s %s", r.Method, r.URL)
		}
		return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})
	oldTransport, oldClient := http.DefaultTransport, http.DefaultClient
	http.DefaultTransport, http.DefaultClient = transport, &http.Client{Transport: transport}
	t.Cleanup(func() { http.DefaultTransport, http.DefaultClient = oldTransport, oldClient })
	token.Init("test-client", "test-secret", platformURL+"/oauth/token", "test-audience")
	select {
	case <-tokenServed:
	case <-time.After(5 * time.Second):
		t.Fatal("mock token initialization did not complete")
	}
	acsService.InitClient(platformURL, "test-key")
	organizationService.InitClient(platformURL, nil)
	userService.InitClient(platformURL, "test-key")

	removedFrom := Signature{SignatureID: "ccla-b", SignatureType: utils.ClaTypeCCLA, SignatureProjectID: "group-b", SignatureReferenceID: "company-1"}
	for name, tc := range map[string]struct {
		signedAtFoundation bool
		others             []scopeCCLA
		lookupFails        bool
		wantRevoke         bool
	}{
		"foundation level, still on a CCLA of another CLA Group": {signedAtFoundation: true, others: []scopeCCLA{{id: "ccla-a", companyID: "company-1", claGroupID: "group-a", managers: []string{scopeManager}}}},
		"foundation level, on no other CCLA":                     {signedAtFoundation: true, others: []scopeCCLA{{id: "ccla-a", companyID: "company-1", claGroupID: "group-a", managers: []string{"bob"}}}, wantRevoke: true},
		"project level, still on another CCLA of the CLA Group":  {others: []scopeCCLA{{id: "ccla-d", companyID: "company-1", claGroupID: "group-b", managers: []string{scopeManager}}}},
		"the other CCLAs cannot be checked: revoked as before":   {signedAtFoundation: true, others: []scopeCCLA{{id: "ccla-a", companyID: "company-1", claGroupID: "group-a", managers: []string{scopeManager}}}, lookupFails: true, wantRevoke: true},
		"project level, on no other CCLA":                        {others: []scopeCCLA{{id: "ccla-a", companyID: "company-1", claGroupID: "group-a", managers: []string{scopeManager}}}, wantRevoke: true},
	} {
		t.Run(name, func(t *testing.T) {
			mu.Lock()
			grantListings = 0
			mu.Unlock()
			svc, mappings := scopeRepos(t, []string{"company-1"}, []string{"group-a", "group-b"}, append([]scopeCCLA{{id: "ccla-b", companyID: "company-1", claGroupID: "group-b", managers: nil}}, tc.others...))
			svc.companyService = scopeCompanyService{}
			ctrl := gomock.NewController(t)
			if tc.lookupFails {
				companies := mockCompany.NewMockIRepository(ctrl)
				companies.EXPECT().GetCompaniesByExternalID(gomock.Any(), scopeAccount, true).Return(nil, errors.New("lookup failed")).AnyTimes()
				svc.companyRepo = companies
			}
			projects := mockProject.NewMockService(ctrl)
			projects.EXPECT().SignedAtFoundationLevel(gomock.Any(), scopeFoundation).Return(tc.signedAtFoundation, nil)
			svc.projectService = projects
			mappings.EXPECT().GetProjectsIdsForClaGroup(gomock.Any(), "group-b").
				Return([]*projects_cla_groups.ProjectClaGroup{{ClaGroupID: "group-b", FoundationSFID: scopeFoundation, ProjectSFID: "project-b"}}, nil)

			err := svc.updateCLAManagerPermissions(removedFrom, []string{scopeManager}, DeleteCLAManager)

			mu.Lock()
			defer mu.Unlock()
			if tc.wantRevoke {
				assert.Error(t, err, "the stubbed grant listing fails, so the revoke was attempted")
				assert.Equal(t, 1, grantListings)
				return
			}
			assert.NoError(t, err)
			assert.Zero(t, grantListings, "nothing is revoked")
		})
	}
}
