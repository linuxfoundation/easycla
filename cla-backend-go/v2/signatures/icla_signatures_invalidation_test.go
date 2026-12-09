// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package signatures

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/golang/mock/gomock"
	v1Models "github.com/linuxfoundation/easycla/cla-backend-go/gen/v1/models"
	ini "github.com/linuxfoundation/easycla/cla-backend-go/init"
	mock_v1_signatures "github.com/linuxfoundation/easycla/cla-backend-go/signatures/mocks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// lfx-self-serve#6791: the v4 ICLA list carries the invalidation details of the v1 result
func TestService_GetProjectIclaSignaturesKeepsTheInvalidationDetails(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()
	awsSession, err := ini.GetAWSSession()
	require.NoError(t, err)
	ctx := context.Background()
	notApproved := false
	mockSignatureService := mock_v1_signatures.NewMockSignatureService(ctrl)
	mockSignatureService.EXPECT().GetClaGroupICLASignatures(ctx, "cla-group-1", nil, &notApproved, nil, int64(10), "", true).
		Return(&v1Models.IclaSignatures{
			ResultCount: 2,
			List: []*v1Models.IclaSignature{
				{SignatureID: "sig-1", UserID: "user-1", LfUsername: "alice", InvalidatedAt: "2026-09-01T10:11:12Z", InvalidatedBy: "project-manager",
					InvalidationReason: "left the project", InvalidationNote: "asked by the maintainers"},
				{SignatureID: "sig-2", UserID: "user-2", LfUsername: "bob"},
			},
		}, nil)
	service := NewService(awsSession, "", nil, nil, mockSignatureService, nil, nil, nil, nil)

	result, err := service.GetProjectIclaSignatures(ctx, "cla-group-1", nil, &notApproved, nil, 10, "", true)

	require.NoError(t, err)
	require.Len(t, result.List, 2)
	withDetails, err := json.Marshal(result.List[0])
	require.NoError(t, err)
	assert.JSONEq(t, `{"signature_id":"sig-1","user_id":"user-1","lf_username":"alice","signatureApproved":false,"signatureSigned":false,
		"invalidatedAt":"2026-09-01T10:11:12Z","invalidatedBy":"project-manager","invalidationReason":"left the project","invalidationNote":"asked by the maintainers"}`, string(withDetails))
	without, err := json.Marshal(result.List[1])
	require.NoError(t, err)
	assert.JSONEq(t, `{"signature_id":"sig-2","user_id":"user-2","lf_username":"bob","signatureApproved":false,"signatureSigned":false}`, string(without))
}
