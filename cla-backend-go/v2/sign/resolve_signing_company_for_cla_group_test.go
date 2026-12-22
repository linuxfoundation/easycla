// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package sign

import (
	"context"
	"errors"
	"testing"

	"github.com/golang/mock/gomock"
	mock_company "github.com/linuxfoundation/easycla/cla-backend-go/company/mocks"
	v1Models "github.com/linuxfoundation/easycla/cla-backend-go/gen/v1/models"
	"github.com/linuxfoundation/easycla/cla-backend-go/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResolveSigningCompanyForCLAGroup(t *testing.T) {
	const group, siblingID = "aa47b3e1-6f9c-4b6a-9f16-0f9d6a2e1c11", "3c1d2e4f-5a6b-4c7d-8e9f-0a1b2c3d4e5f"
	setupRowlessHTTP(t, "clean")
	picked := &v1Models.Company{CompanyID: rowlessCompanyID, CompanyExternalID: rowlessSFID, CompanyName: "Acme Corp"}
	sibling := &v1Models.Company{CompanyID: siblingID, CompanyExternalID: rowlessSFID, CompanyName: "Acme Corp", SigningEntityName: "Acme Holdings"}
	named := &v1Models.Company{CompanyID: rowlessCompanyID, CompanyExternalID: rowlessSFID, CompanyName: "Acme Corp", SigningEntityName: "Acme Labs"}
	notFound := &utils.CompanyNotFound{CompanySFID: rowlessSFID}
	dynamoErr := errors.New("dynamodb unavailable")

	for _, tc := range []struct {
		name              string
		signingEntityName string
		claGroup          string
		expect            func(repo *mock_company.MockIRepository)
		want              *v1Models.Company
		wantErr           error
	}{
		{
			name: "the row holding the CCLA of the group", claGroup: group,
			expect: func(repo *mock_company.MockIRepository) {
				repo.EXPECT().GetCompanyByExternalID(gomock.Any(), rowlessSFID).Return(picked, nil)
				repo.EXPECT().GetCompanyByExternalIDForCLAGroup(gomock.Any(), rowlessSFID, group).Return(sibling, nil)
			},
			want: sibling,
		},
		{
			name: "no CLA group keeps the default row",
			expect: func(repo *mock_company.MockIRepository) {
				repo.EXPECT().GetCompanyByExternalID(gomock.Any(), rowlessSFID).Return(picked, nil)
			},
			want: picked,
		},
		{
			name: "a signing entity name keeps the named row", signingEntityName: "Acme Labs", claGroup: group,
			expect: func(repo *mock_company.MockIRepository) {
				repo.EXPECT().GetCompanyBySigningEntityName(gomock.Any(), "Acme Labs").Return(named, nil)
			},
			want: named,
		},
		{
			name: "a transient company has no other row", claGroup: group,
			expect: func(repo *mock_company.MockIRepository) {
				repo.EXPECT().GetCompanyByExternalID(gomock.Any(), rowlessSFID).Return(nil, notFound)
			},
			want: &v1Models.Company{CompanyExternalID: rowlessSFID, CompanyName: "Acme Corp", SigningEntityName: "Acme Corp"},
		},
		{
			name: "a lookup error of the group row is returned", claGroup: group,
			expect: func(repo *mock_company.MockIRepository) {
				repo.EXPECT().GetCompanyByExternalID(gomock.Any(), rowlessSFID).Return(picked, nil)
				repo.EXPECT().GetCompanyByExternalIDForCLAGroup(gomock.Any(), rowlessSFID, group).Return(nil, dynamoErr)
			},
			wantErr: dynamoErr,
		},
		{
			name: "a resolve error is returned", claGroup: group,
			expect: func(repo *mock_company.MockIRepository) {
				repo.EXPECT().GetCompanyByExternalID(gomock.Any(), rowlessSFID).Return(nil, dynamoErr)
			},
			wantErr: dynamoErr,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			defer ctrl.Finish()
			repo := mock_company.NewMockIRepository(ctrl)
			tc.expect(repo)

			got, err := ResolveSigningCompanyForCLAGroup(context.Background(), repo, rowlessSFID, tc.signingEntityName, tc.claGroup)

			if tc.wantErr != nil {
				require.ErrorIs(t, err, tc.wantErr)
				assert.Nil(t, got)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}
