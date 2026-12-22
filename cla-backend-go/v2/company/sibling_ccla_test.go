// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package company

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/LF-Engineering/lfx-kit/auth"
	"github.com/go-openapi/strfmt"
	"github.com/golang/mock/gomock"
	"github.com/linuxfoundation/easycla/cla-backend-go/company"
	mock_company "github.com/linuxfoundation/easycla/cla-backend-go/company/mocks"
	v1Models "github.com/linuxfoundation/easycla/cla-backend-go/gen/v1/models"
	v1SignatureParams "github.com/linuxfoundation/easycla/cla-backend-go/gen/v1/restapi/operations/signatures"
	mock_project_repo "github.com/linuxfoundation/easycla/cla-backend-go/project/mocks"
	"github.com/linuxfoundation/easycla/cla-backend-go/projects_cla_groups"
	mock_pcg_repo "github.com/linuxfoundation/easycla/cla-backend-go/projects_cla_groups/mocks"
	mock_signature_repo "github.com/linuxfoundation/easycla/cla-backend-go/signatures/mocks"
	"github.com/linuxfoundation/easycla/cla-backend-go/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A CLA group signed under another company row of the account is listed as signed, not as unsigned (lfx-self-serve#7484)
func TestGetCompanyProjectCLACountsTheCCLAOfASiblingRow(t *testing.T) {
	const siblingCompanyID, newestCompanyID = "3c1d2e4f-5a6b-4c7d-8e9f-0a1b2c3d4e5f", "0a1b2c3d-4e5f-4a6b-8c7d-9e8f7a6b5c4d"
	setupClaGroupsHTTP(t, map[string]string{
		"proj-ok": `{"ID":"proj-ok","Name":"Project OK","ProjectType":"Project"}`,
	})
	mapping := &projects_cla_groups.ProjectClaGroup{ClaGroupID: "cg-1", ProjectSFID: "proj-ok", FoundationSFID: "found-1"}
	created := func(year int) strfmt.DateTime {
		return strfmt.DateTime(time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC))
	}
	picked := &v1Models.Company{CompanyID: virtualCompanyID, CompanyExternalID: virtualSFID, CompanyName: "Acme", SigningEntityName: "Acme", Created: created(2019)}
	sibling := &v1Models.Company{CompanyID: siblingCompanyID, CompanyExternalID: virtualSFID, CompanyName: "Acme Labs", SigningEntityName: "Acme Labs", Created: created(2020)}
	newest := &v1Models.Company{CompanyID: newestCompanyID, CompanyExternalID: virtualSFID, CompanyName: "Acme GmbH", SigningEntityName: "Acme GmbH", Created: created(2021)}
	rowsErr := errors.New("dynamodb unavailable")

	for _, tc := range []struct {
		name       string
		holders    []string
		rowsErr    error
		wantSigned int
		wantHolder string
		wantReads  []string
	}{
		{name: "the sibling row signed the CLA group", holders: []string{siblingCompanyID}, wantSigned: 1, wantHolder: siblingCompanyID,
			wantReads: []string{virtualCompanyID, siblingCompanyID}},
		{name: "the oldest sibling wins when two rows signed the CLA group", holders: []string{newestCompanyID, siblingCompanyID}, wantSigned: 1, wantHolder: siblingCompanyID,
			wantReads: []string{virtualCompanyID, siblingCompanyID}},
		{name: "no sibling is read when the default row signed the CLA group", holders: []string{virtualCompanyID, siblingCompanyID}, wantSigned: 1, wantHolder: virtualCompanyID,
			wantReads: []string{virtualCompanyID}},
		{name: "no row signed the CLA group", wantReads: []string{virtualCompanyID, siblingCompanyID, newestCompanyID}},
		{name: "a failed lookup of the other rows is returned", rowsErr: rowsErr},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			defer ctrl.Finish()
			companyRepo := mock_company.NewMockIRepository(ctrl)
			companyRepo.EXPECT().GetCompaniesByExternalID(gomock.Any(), virtualSFID, false).Return([]*v1Models.Company{picked}, nil)
			companyRepo.EXPECT().GetCompaniesByExternalID(gomock.Any(), virtualSFID, true).Return([]*v1Models.Company{newest, sibling, picked}, tc.rowsErr)
			v1Service := mock_company.NewMockIService(ctrl)
			v1Service.EXPECT().ResolveCompany(gomock.Any(), virtualCompanyID).Return(picked, nil).AnyTimes()
			v1Service.EXPECT().ResolveCompany(gomock.Any(), siblingCompanyID).Return(sibling, nil).AnyTimes()
			v1Service.EXPECT().ResolveCompany(gomock.Any(), newestCompanyID).Return(newest, nil).AnyTimes()
			pcgRepo := mock_pcg_repo.NewMockRepository(ctrl)
			pcgRepo.EXPECT().GetClaGroupIDForProject(gomock.Any(), "proj-ok").Return(mapping, nil).AnyTimes()
			pcgRepo.EXPECT().GetProjectsIdsForClaGroup(gomock.Any(), "cg-1").Return([]*projects_cla_groups.ProjectClaGroup{mapping}, nil).AnyTimes()
			projectRepo := mock_project_repo.NewMockProjectRepository(ctrl)
			projectRepo.EXPECT().GetCLAGroupByID(gomock.Any(), "cg-1", DontLoadRepoDetails).Return(&v1Models.ClaGroup{ProjectID: "cg-1", ProjectName: "CLA Group One", ProjectCCLAEnabled: true}, nil).AnyTimes()
			var readsLock sync.Mutex
			var reads []string
			sigRepo := mock_signature_repo.NewMockSignatureRepository(ctrl)
			sigRepo.EXPECT().GetCompanySignatures(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
				func(_ context.Context, params v1SignatureParams.GetCompanySignaturesParams, _ int64, _ bool) (*v1Models.Signatures, error) {
					readsLock.Lock()
					reads = append(reads, params.CompanyID)
					readsLock.Unlock()
					for _, holder := range tc.holders {
						if params.CompanyID == holder {
							return &v1Models.Signatures{Signatures: []*v1Models.Signature{{
								SignatureID: "sig-" + holder, ProjectID: "cg-1", SignatureType: "ccla", SignatureReferenceID: holder, SignatoryName: "Alex Signatory",
							}}}, nil
						}
					}
					return &v1Models.Signatures{Signatures: []*v1Models.Signature{}}, nil
				}).AnyTimes()
			svc := newVirtualCompanyService(t, ctrl, v1Service, companyRepo, sigRepo, projectRepo, pcgRepo)

			result, err := svc.GetCompanyProjectCLA(context.Background(), &auth.User{UserName: "tester"}, virtualSFID, "proj-ok", nil)

			if tc.rowsErr != nil {
				require.ErrorIs(t, err, tc.rowsErr)
				assert.Nil(t, result)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantReads, reads)
			require.Len(t, result.List, 1)
			require.Len(t, result.List[0].SignedClaList, tc.wantSigned)
			if tc.wantSigned == 0 {
				require.Len(t, result.List[0].UnsignedProjectList, 1)
				assert.Equal(t, virtualCompanyID, result.List[0].UnsignedProjectList[0].SigningEntityID)
				return
			}
			assert.Empty(t, result.List[0].UnsignedProjectList)
			signed := result.List[0].SignedClaList[0]
			assert.Equal(t, "cg-1", signed.ClaGroupID)
			assert.Equal(t, tc.wantHolder, signed.CompanyID)
			assert.Equal(t, tc.wantHolder, signed.SigningEntityID)
			assert.Equal(t, virtualSFID, signed.CompanySfid)
			assert.Equal(t, "sig-"+tc.wantHolder, signed.SignatureID)
		})
	}
}

// A short Salesforce ID resolved to a company under its canonical id still gets an answer (lfx-self-serve#7484)
func TestGetCompanyProjectCLAResolvesAShortSalesforceID(t *testing.T) {
	const shortSFID = "0014100000Te0yq"
	setupClaGroupsHTTP(t, map[string]string{
		"proj-ok": `{"ID":"proj-ok","Name":"Project OK","ProjectType":"Project"}`,
	})
	mapping := &projects_cla_groups.ProjectClaGroup{ClaGroupID: "cg-1", ProjectSFID: "proj-ok", FoundationSFID: "found-1"}
	persisted := &v1Models.Company{CompanyID: virtualCompanyID, CompanyExternalID: virtualSFID, CompanyName: "Acme", SigningEntityName: "Acme"}

	for _, tc := range []struct {
		name         string
		resolved     *v1Models.Company
		wantRowsRead bool
		wantEntityID string
	}{
		{name: "a virtual company has no other rows to read", resolved: company.VirtualCompany(virtualSFID, "Acme"), wantEntityID: virtualSFID},
		{name: "a persisted row is read by its own Salesforce ID", resolved: persisted, wantRowsRead: true, wantEntityID: virtualCompanyID},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			defer ctrl.Finish()
			companyRepo := mock_company.NewMockIRepository(ctrl)
			companyRepo.EXPECT().GetCompaniesByExternalID(gomock.Any(), shortSFID, false).Return(nil, &utils.CompanyNotFound{CompanySFID: shortSFID})
			if tc.wantRowsRead {
				companyRepo.EXPECT().GetCompaniesByExternalID(gomock.Any(), virtualSFID, true).Return([]*v1Models.Company{persisted}, nil)
			}
			v1Service := mock_company.NewMockIService(ctrl)
			v1Service.EXPECT().ResolveCompany(gomock.Any(), shortSFID).Return(tc.resolved, nil)
			pcgRepo := mock_pcg_repo.NewMockRepository(ctrl)
			pcgRepo.EXPECT().GetClaGroupIDForProject(gomock.Any(), "proj-ok").Return(mapping, nil).AnyTimes()
			pcgRepo.EXPECT().GetProjectsIdsForClaGroup(gomock.Any(), "cg-1").Return([]*projects_cla_groups.ProjectClaGroup{mapping}, nil).AnyTimes()
			projectRepo := mock_project_repo.NewMockProjectRepository(ctrl)
			projectRepo.EXPECT().GetCLAGroupByID(gomock.Any(), "cg-1", DontLoadRepoDetails).Return(&v1Models.ClaGroup{ProjectID: "cg-1", ProjectName: "CLA Group One", ProjectCCLAEnabled: true}, nil).AnyTimes()
			sigRepo := mock_signature_repo.NewMockSignatureRepository(ctrl)
			sigRepo.EXPECT().GetCompanySignatures(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(&v1Models.Signatures{Signatures: []*v1Models.Signature{}}, nil).AnyTimes()
			svc := newVirtualCompanyService(t, ctrl, v1Service, companyRepo, sigRepo, projectRepo, pcgRepo)

			result, err := svc.GetCompanyProjectCLA(context.Background(), &auth.User{UserName: "tester"}, shortSFID, "proj-ok", nil)

			require.NoError(t, err)
			require.Len(t, result.List, 1)
			require.Len(t, result.List[0].UnsignedProjectList, 1)
			assert.Equal(t, tc.wantEntityID, result.List[0].UnsignedProjectList[0].SigningEntityID)
		})
	}
}
