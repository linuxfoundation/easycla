// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package signatures

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/LF-Engineering/lfx-kit/auth"
	"github.com/go-openapi/runtime"
	"github.com/golang/mock/gomock"
	v1Models "github.com/linuxfoundation/easycla/cla-backend-go/gen/v1/models"
	"github.com/linuxfoundation/easycla/cla-backend-go/gen/v2/restapi/operations"
	ops "github.com/linuxfoundation/easycla/cla-backend-go/gen/v2/restapi/operations/signatures"
	"github.com/linuxfoundation/easycla/cla-backend-go/internal/testlog"
	mockProject "github.com/linuxfoundation/easycla/cla-backend-go/project/mocks"
	"github.com/linuxfoundation/easycla/cla-backend-go/projects_cla_groups"
	mockMappings "github.com/linuxfoundation/easycla/cla-backend-go/projects_cla_groups/mocks"
	mockSignatures "github.com/linuxfoundation/easycla/cla-backend-go/signatures/mocks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestICLASearchErrorKeepsResponseOutOfLogs(t *testing.T) {
	testlog.CheckSearch(t)
	ctrl := gomock.NewController(t)
	group, term := "cla-group-1", testlog.SearchTerm
	projects := mockProject.NewMockService(ctrl)
	projects.EXPECT().GetCLAGroupByID(gomock.Any(), group).Return(&v1Models.ClaGroup{ProjectID: group, ProjectICLAEnabled: true}, nil)
	mappings := mockMappings.NewMockRepository(ctrl)
	mappings.EXPECT().GetProjectsIdsForClaGroup(gomock.Any(), group).Return([]*projects_cla_groups.ProjectClaGroup{{ProjectSFID: "proj-sfid", ClaGroupID: group}}, nil)
	sigs := mockSignatures.NewMockSignatureService(ctrl)
	sigs.EXPECT().GetClaGroupICLASignatures(gomock.Any(), group, &term, nil, nil, int64(0), "", true).Return(nil, errors.New("read failed"))
	service := &Service{v1SignatureService: sigs}
	api := operations.NewEasyclaAPI(nil)
	Configure(api, projects, nil, nil, sigs, nil, nil, service, mappings)
	user := projectScopedUser(auth.Project, "proj-sfid")
	rec := httptest.NewRecorder()
	api.SignaturesListClaGroupIclaSignatureHandler.Handle(ops.ListClaGroupIclaSignatureParams{
		HTTPRequest: httptest.NewRequest(http.MethodGet, "/v4/cla-group/"+group+"/icla/signatures", nil),
		XUSERNAME:   &user.UserName, XEMAIL: &user.Email, ClaGroupID: group, SearchTerm: &term,
	}, user).WriteResponse(rec, runtime.JSONProducer())
	require.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Contains(t, rec.Body.String(), "problem loading ICLA signatures by CLA Group ID search term: "+term+" - error: read failed")

	sigs.EXPECT().GetClaGroupCorporateContributors(gomock.Any(), group, nil, nil, nil, &term).Return(corporateContributorsFixture(), nil)
	result, err := service.GetClaGroupCorporateContributors(t.Context(), ops.ListClaGroupCorporateContributorsParams{ClaGroupID: group, SearchTerm: &term})
	require.NoError(t, err)
	assert.Len(t, result.List, 2)
}
