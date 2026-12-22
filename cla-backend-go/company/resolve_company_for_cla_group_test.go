// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package company_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-openapi/runtime"
	"github.com/golang/mock/gomock"
	"github.com/linuxfoundation/easycla/cla-backend-go/company"
	mock_company "github.com/linuxfoundation/easycla/cla-backend-go/company/mocks"
	"github.com/linuxfoundation/easycla/cla-backend-go/gen/v1/models"
	"github.com/linuxfoundation/easycla/cla-backend-go/gen/v1/restapi/operations"
	companyOps "github.com/linuxfoundation/easycla/cla-backend-go/gen/v1/restapi/operations/company"
	"github.com/linuxfoundation/easycla/cla-backend-go/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	siblingCompanyID = "3c1d2e4f-5a6b-4c7d-8e9f-0a1b2c3d4e5f"
	siblingCLAGroup  = "aa47b3e1-6f9c-4b6a-9f16-0f9d6a2e1c11"
)

func TestResolveCompanyForCLAGroup(t *testing.T) {
	picked := &models.Company{CompanyID: resolveCompanyID, CompanyExternalID: resolveSFID, CompanyName: "Acme Corp"}
	sibling := &models.Company{CompanyID: siblingCompanyID, CompanyExternalID: resolveSFID, CompanyName: "Acme Labs"}
	lookupErr := errors.New("dynamodb unavailable")
	notFound := func(id string) error { return &utils.CompanyNotFound{CompanyID: id} }

	org := `{"ID":"` + resolveSFID + `","Name":"Acme Corp"}`
	setupResolveHTTP(t, map[string]string{resolveSFID: org, resolveShortSFID: org}, "")

	for _, tc := range []struct {
		name     string
		id       string
		claGroup string
		expect   func(repo *mock_company.MockIRepository)
		want     *models.Company
		wantErr  error
	}{
		{
			name: "a Salesforce ID resolves to the row holding the CCLA of the group", id: resolveSFID, claGroup: siblingCLAGroup,
			expect: func(repo *mock_company.MockIRepository) {
				repo.EXPECT().GetCompany(gomock.Any(), resolveSFID).Return(nil, notFound(resolveSFID))
				repo.EXPECT().GetCompanyByExternalID(gomock.Any(), resolveSFID).Return(picked, nil)
				repo.EXPECT().GetCompanyByExternalIDForCLAGroup(gomock.Any(), resolveSFID, siblingCLAGroup).Return(sibling, nil)
			},
			want: sibling,
		},
		{
			name: "without a CLA group the default row is returned", id: resolveSFID,
			expect: func(repo *mock_company.MockIRepository) {
				repo.EXPECT().GetCompany(gomock.Any(), resolveSFID).Return(nil, notFound(resolveSFID))
				repo.EXPECT().GetCompanyByExternalID(gomock.Any(), resolveSFID).Return(picked, nil)
			},
			want: picked,
		},
		{
			name: "an internal company id is never replaced", id: resolveCompanyID, claGroup: siblingCLAGroup,
			expect: func(repo *mock_company.MockIRepository) {
				repo.EXPECT().GetCompany(gomock.Any(), resolveCompanyID).Return(picked, nil)
			},
			want: picked,
		},
		{
			name: "a virtual company is returned as is", id: resolveSFID, claGroup: siblingCLAGroup,
			expect: func(repo *mock_company.MockIRepository) {
				repo.EXPECT().GetCompany(gomock.Any(), resolveSFID).Return(nil, notFound(resolveSFID))
				repo.EXPECT().GetCompanyByExternalID(gomock.Any(), resolveSFID).Return(nil, notFound(resolveSFID))
			},
			want: company.VirtualCompany(resolveSFID, "Acme Corp"),
		},
		{
			name: "a virtual company under the canonical id of a short Salesforce ID is returned as is", id: resolveShortSFID, claGroup: siblingCLAGroup,
			expect: func(repo *mock_company.MockIRepository) {
				repo.EXPECT().GetCompany(gomock.Any(), resolveShortSFID).Return(nil, notFound(resolveShortSFID))
				repo.EXPECT().GetCompanyByExternalID(gomock.Any(), gomock.Any()).Return(nil, notFound(resolveShortSFID)).AnyTimes()
			},
			want: company.VirtualCompany(resolveSFID, "Acme Corp"),
		},
		{
			name: "a lookup error of the group row is returned", id: resolveSFID, claGroup: siblingCLAGroup,
			expect: func(repo *mock_company.MockIRepository) {
				repo.EXPECT().GetCompany(gomock.Any(), resolveSFID).Return(nil, notFound(resolveSFID))
				repo.EXPECT().GetCompanyByExternalID(gomock.Any(), resolveSFID).Return(picked, nil)
				repo.EXPECT().GetCompanyByExternalIDForCLAGroup(gomock.Any(), resolveSFID, siblingCLAGroup).Return(nil, lookupErr)
			},
			wantErr: lookupErr,
		},
		{
			name: "an unknown company stays not found", id: resolveMissingID, claGroup: siblingCLAGroup,
			expect: func(repo *mock_company.MockIRepository) {
				repo.EXPECT().GetCompany(gomock.Any(), resolveMissingID).Return(nil, notFound(resolveMissingID))
				repo.EXPECT().GetCompanyByExternalID(gomock.Any(), resolveMissingID).Return(nil, notFound(resolveMissingID))
			},
			wantErr: notFound(resolveMissingID),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			defer ctrl.Finish()
			repo := mock_company.NewMockIRepository(ctrl)
			tc.expect(repo)

			got, err := newResolveService(repo).ResolveCompanyForCLAGroup(context.Background(), tc.id, tc.claGroup)

			if tc.wantErr != nil {
				require.Error(t, err)
				assert.Equal(t, tc.wantErr, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

// GET /v3/company/external/{companySFID}?projectID= returns the row holding the CCLA of that CLA group (lfx-self-serve#7484)
func TestGetCompanyByExternalIDHandlerPassesTheCLAGroup(t *testing.T) {
	picked := &models.Company{CompanyID: resolveCompanyID, CompanyExternalID: resolveSFID, CompanyName: "Acme Corp"}
	sibling := &models.Company{CompanyID: siblingCompanyID, CompanyExternalID: resolveSFID, CompanyName: "Acme Labs", SigningEntityName: "Acme Labs"}
	group := siblingCLAGroup

	for _, tc := range []struct {
		name      string
		projectID *string
		wantGroup string
		returned  *models.Company
	}{
		{name: "with the CLA group", projectID: &group, wantGroup: siblingCLAGroup, returned: sibling},
		{name: "without the CLA group", returned: picked},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			defer ctrl.Finish()
			service := mock_company.NewMockIService(ctrl)
			service.EXPECT().ResolveCompanyForCLAGroup(gomock.Any(), resolveSFID, tc.wantGroup).Return(tc.returned, nil)

			api := operations.NewClaAPI(nil)
			company.Configure(api, service, nil, false, nil)
			require.NotNil(t, api.CompanyGetCompanyByExternalIDHandler)

			recorder := httptest.NewRecorder()
			api.CompanyGetCompanyByExternalIDHandler.Handle(companyOps.GetCompanyByExternalIDParams{
				HTTPRequest: httptest.NewRequest(http.MethodGet, "/v3/company/external/"+resolveSFID, nil),
				CompanySFID: resolveSFID,
				ProjectID:   tc.projectID,
			}).WriteResponse(recorder, runtime.JSONProducer())

			require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
			var payload map[string]interface{}
			require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &payload))
			assert.Equal(t, tc.returned.CompanyID, payload["companyID"])
			assert.Equal(t, resolveSFID, payload["companyExternalID"])
			assert.Equal(t, tc.returned.CompanyName, payload["companyName"])
		})
	}
}

// GET /v3/organization/search reports cclaEnabled when any company row of the account has a CCLA (lfx-self-serve#7484)
func TestSearchOrganizationByNameReportsTheCCLAOfASiblingRow(t *testing.T) {
	setupResolveHTTP(t, nil, `{"Data":[`+
		`{"ID":"`+resolveSFID+`","Name":"Acme Corp","Link":"https://acme.invalid"}`+
		`],"Metadata":{"TotalSize":1,"Offset":0,"PageSize":1000}}`)
	picked := &models.Company{CompanyID: resolveCompanyID, CompanyExternalID: resolveSFID, CompanyName: "Acme Corp"}
	sibling := &models.Company{CompanyID: siblingCompanyID, CompanyExternalID: resolveSFID, CompanyName: "Acme Labs"}
	lookupErr := errors.New("dynamodb unavailable")

	for _, tc := range []struct {
		name        string
		siblingCCLA bool
		rowsErr     error
		wantRows    int
		want        bool
	}{
		{name: "a sibling row with a CCLA", siblingCCLA: true, wantRows: 1, want: true},
		{name: "no row with a CCLA", wantRows: 1},
		{name: "a failed sibling lookup drops the organization", rowsErr: lookupErr},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			defer ctrl.Finish()
			repo := mock_company.NewMockIRepository(ctrl)
			repo.EXPECT().GetCompanyByExternalID(gomock.Any(), resolveSFID).Return(picked, nil)
			repo.EXPECT().IsCCLAEnabledForCompany(gomock.Any(), resolveCompanyID).Return(false, nil)
			if tc.rowsErr != nil {
				repo.EXPECT().GetCompaniesByExternalID(gomock.Any(), resolveSFID, true).Return(nil, tc.rowsErr)
			} else {
				repo.EXPECT().GetCompaniesByExternalID(gomock.Any(), resolveSFID, true).Return([]*models.Company{picked, sibling}, nil)
				repo.EXPECT().IsCCLAEnabledForCompany(gomock.Any(), siblingCompanyID).Return(tc.siblingCCLA, nil)
			}
			repo.EXPECT().GetCompanyByName(gomock.Any(), "Acme").Return(nil, nil)

			result, err := newResolveService(repo).SearchOrganizationByName(context.Background(), "Acme", "", false, "")

			require.NoError(t, err)
			require.Len(t, result.List, tc.wantRows)
			if tc.wantRows == 1 {
				assert.Equal(t, resolveSFID, result.List[0].OrganizationID)
				assert.Equal(t, tc.want, *result.List[0].CclaEnabled)
			}
		})
	}
}
