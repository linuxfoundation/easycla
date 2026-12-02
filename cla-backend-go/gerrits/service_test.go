// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package gerrits

import (
	"context"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/linuxfoundation/easycla/cla-backend-go/gen/v1/models"
	gerritsMock "github.com/linuxfoundation/easycla/cla-backend-go/gerrits/mocks"
	"github.com/stretchr/testify/assert"
)

func TestService_AddGerrit(t *testing.T) {
	// AddGerrit test case

	gerritName := "ONAP"
	gerritURL := "https://gerrit.onap.org"

	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockRepo := gerritsMock.NewMockRepository(ctrl)
	mockRepo.EXPECT().AddGerrit(gomock.Any(), gomock.Any()).Return(&models.Gerrit{
		GerritID:   "e82c469a-55ea-492d-9722-fd30b31da2aa",
		GerritName: "ONAP",
		GerritURL:  "https://gerrit.onap.org",
		ProjectID:  "projectID",
	}, nil)

	//Gerrit repo by name does not exist
	mockRepo.EXPECT().ExistsByName(context.TODO(), "ONAP").Return(nil, nil)

	service := NewService(mockRepo)
	gerrit, err := service.AddGerrit(context.TODO(), "projectID", "projectSFID", &models.AddGerritInput{
		GerritName: &gerritName,
		GerritURL:  &gerritURL,
	}, &models.ClaGroup{
		ProjectID: "projectID",
	})

	assert.NotNil(t, gerrit)
	assert.NoError(t, err)

}

// lfx-self-serve-ops#1585: a Gerrit instance is stored only with an https URL on a host name
func TestService_AddGerritRefusesOtherURLs(t *testing.T) {
	for _, accepted := range []string{"https://gerrit.onap.org", "https://gerrit.o-ran-sc.org/r/", "https://Gerrit.Example.org:8443/infra?x=1", "https://gerrit.example.xn--p1ai"} {
		assert.Truef(t, validGerritURL(accepted), "%s", accepted)
	}
	gerritName := "Gerrit"
	for _, refused := range []string{"http://gerrit.onap.org", "javascript://gerrit.onap.org/%0aalert(1)", "https://127.0.0.1", "https://[::1]/", "https://2130706433",
		"https://localhost", "https://user:secret@gerrit.onap.org", "https://gerrit.onap.org/#fragment", "ftp://gerrit.onap.org", "https:///r"} {
		t.Run(refused, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			defer ctrl.Finish()
			// the repository is asked for the name only: nothing is stored
			mockRepo := gerritsMock.NewMockRepository(ctrl)
			mockRepo.EXPECT().ExistsByName(gomock.Any(), gerritName).Return(nil, nil)
			gerritURL := refused
			gerrit, err := NewService(mockRepo).AddGerrit(context.TODO(), "projectID", "projectSFID", &models.AddGerritInput{GerritName: &gerritName, GerritURL: &gerritURL}, &models.ClaGroup{ProjectID: "projectID"})
			assert.Nil(t, gerrit)
			assert.EqualError(t, err, "gerrit_url must be an https URL with a host name")
		})
	}
}
