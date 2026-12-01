// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package github_activity

import (
	"context"
	"fmt"
	"testing"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/golang/mock/gomock"
	"github.com/google/go-github/v93/github"
	"github.com/linuxfoundation/easycla/cla-backend-go/emails"
	"github.com/linuxfoundation/easycla/cla-backend-go/events"
	eventsMock "github.com/linuxfoundation/easycla/cla-backend-go/events/mock"
	"github.com/linuxfoundation/easycla/cla-backend-go/gen/v1/models"
	githubOrgMock "github.com/linuxfoundation/easycla/cla-backend-go/github_organizations/mock"
	"github.com/linuxfoundation/easycla/cla-backend-go/repositories/mock"
	"github.com/stretchr/testify/assert"
)

func TestEventHandlerService_ProcessRepositoryEvent_HandleRepositoryRenamedAction(t *testing.T) {
	repoID := "1f15f478-0659-43f3-bcf1-383052de7616"
	repoName := "org1/repo-name"
	newRepoName := "org1/repo-name-new"

	ctrl := gomock.NewController(t)
	defer ctrl.Finish()
	githubOrganizationRepo := githubOrgMock.NewMockRepositoryInterface(ctrl)
	githubRepo := mock.NewMockRepositoryInterface(ctrl)
	githubRepo.EXPECT().
		GitHubGetRepositoryByGithubID(gomock.Any(), "1", true).
		Return(&models.GithubRepository{
			Enabled:                    true,
			RepositoryExternalID:       1,
			RepositoryID:               repoID,
			RepositoryName:             repoName,
			RepositoryOrganizationName: "org1",
		}, nil)

	githubRepo.EXPECT().
		GitHubUpdateRepository(gomock.Any(), repoID, "", "", &models.GithubRepositoryInput{
			RepositoryName: &newRepoName,
			Note:           "repository was renamed externally",
		}).Return(nil, nil)

	eventsService := eventsMock.NewMockService(ctrl)
	eventsService.EXPECT().
		LogEventWithContext(gomock.Any(), &events.LogEventArgs{
			EventType: events.RepositoryRenamed,
			UserID:    "githubLoginValue",
			ProjectID: "",
			EventData: &events.RepositoryRenamedEventData{
				NewRepositoryName: newRepoName,
				OldRepositoryName: repoName,
			},
		}).Return()

	activityService := newService(githubRepo, githubOrganizationRepo, eventsService, nil, nil, false)
	err := activityService.ProcessRepositoryEvent(&github.RepositoryEvent{
		Action: aws.String("renamed"),
		Repo: &github.Repository{
			ID:   aws.Int64(1),
			Name: &newRepoName,
		},
		Org: nil,
		Sender: &github.User{
			Login: aws.String("githubLoginValue"),
		},
		Installation: nil,
	})

	assert.NoError(t, err)
}

func TestEventHandlerService_ProcessRepositoryEvent_HandleRepositoryTransferredAction(t *testing.T) {
	repoID := "1f15f478-0659-43f3-bcf1-383052de7616"
	repoName := "org1/repo-name"
	oldOrgName := "org1"
	newOrgName := "org2"
	newRepoUrl := "org2/repo-name"

	testCases := []struct {
		name         string
		newGithubOrg *models.GithubOrganization
	}{
		{
			name: "success new org is enabled and and has cla group",
			newGithubOrg: &models.GithubOrganization{
				OrganizationName:      newOrgName,
				AutoEnabled:           true,
				AutoEnabledClaGroupID: "c057ed9a-4235-4acf-80bd-c7b4c235eff9",
			},
		},
		{
			name: "failure new org is disabled and no cla group",
			newGithubOrg: &models.GithubOrganization{
				OrganizationName: newOrgName,
				AutoEnabled:      false,
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(tt *testing.T) {
			ctrl := gomock.NewController(t)
			defer ctrl.Finish()
			githubOrganizationRepo := githubOrgMock.NewMockRepositoryInterface(ctrl)
			githubRepo := mock.NewMockRepositoryInterface(ctrl)
			githubRepo.EXPECT().
				GitHubGetRepositoryByGithubID(gomock.Any(), "1", true).
				Return(&models.GithubRepository{
					Enabled:                    true,
					RepositoryExternalID:       1,
					RepositoryID:               repoID,
					RepositoryName:             repoName,
					RepositoryOrganizationName: oldOrgName,
				}, nil)

			// return the old one
			githubOrganizationRepo.EXPECT().
				GetGitHubOrganization(gomock.Any(), oldOrgName).
				Return(&models.GithubOrganization{
					OrganizationName: oldOrgName,
				}, nil)

			// return the new one
			githubOrganizationRepo.EXPECT().
				GetGitHubOrganization(gomock.Any(), newOrgName).
				Return(tc.newGithubOrg, nil)

			eventsService := eventsMock.NewMockService(ctrl)
			if tc.newGithubOrg.AutoEnabled {
				githubRepo.EXPECT().
					GitHubUpdateRepository(gomock.Any(), repoID, gomock.Any(), gomock.Any(), &models.GithubRepositoryInput{
						RepositoryOrganizationName: &newOrgName,
						RepositoryURL:              &newRepoUrl,
						Note:                       fmt.Sprintf("repository was transferred from org : %s to : %s", oldOrgName, newOrgName),
					}).Return(nil, nil)

				eventsService.EXPECT().
					LogEventWithContext(gomock.Any(), &events.LogEventArgs{
						EventType: events.RepositoryTransferred,
						UserID:    "githubLoginValue",
						ProjectID: "",
						EventData: &events.RepositoryTransferredEventData{
							RepositoryName:   repoName,
							OldGithubOrgName: oldOrgName,
							NewGithubOrgName: newOrgName,
						},
					}).Return()
			} else {
				githubRepo.EXPECT().
					GitHubDisableRepository(gomock.Any(), repoID).Return(nil)
				eventsService.EXPECT().
					LogEventWithContext(gomock.Any(), &events.LogEventArgs{
						EventType: events.RepositoryDisabled,
						UserID:    "githubLoginValue",
						ProjectID: "",
						EventData: &events.RepositoryDisabledEventData{
							RepositoryName: repoName,
						},
					}).Return()
			}

			activityService := newService(githubRepo, githubOrganizationRepo, eventsService, nil, nil, false)
			err := activityService.ProcessRepositoryEvent(&github.RepositoryEvent{
				Action: aws.String("transferred"),
				Repo: &github.Repository{
					ID:      aws.Int64(1),
					Name:    &repoName,
					HTMLURL: &newRepoUrl,
				},
				Org: &github.Organization{
					Login: &newOrgName,
				},
				Sender: &github.User{
					Login: aws.String("githubLoginValue"),
				},
				Installation: nil,
			})

			if tc.newGithubOrg.AutoEnabled {
				assert.NoError(tt, err)
			} else {
				assert.Error(tt, err)
			}
		})
	}
}

// lfx-self-serve-ops#1596: a signed event with missing fields is refused or ignored, it does not panic
func TestEventsWithMissingFieldsDoNotPanic(t *testing.T) {
	s := &eventHandlerService{}
	assert.Error(t, s.ProcessInstallationRepositoriesEvent(&github.InstallationRepositoriesEvent{}))
	action := "edited"
	assert.NoError(t, s.ProcessRepositoryEvent(&github.RepositoryEvent{Action: &action, Repo: &github.Repository{}}))
	for _, event := range []*github.InstallationRepositoriesEvent{
		{Action: aws.String("added"), RepositoriesAdded: []*github.Repository{nil, {}}},
		{Action: aws.String("removed"), RepositoriesRemoved: []*github.Repository{nil, {}}},
	} {
		assert.NoError(t, s.ProcessInstallationRepositoriesEvent(event), "an entry without its fields is logged and skipped")
	}
	renamed := "renamed"
	assert.ErrorContains(t, s.ProcessRepositoryEvent(&github.RepositoryEvent{Action: &renamed, Repo: &github.Repository{ID: aws.Int64(7)}}), "missing repo name",
		"a rename without the new name changes and records nothing")
}

// a transfer whose new organization cannot be read disables the repository and returns an error
func TestTransferredRepositoryWithoutItsNewOrganizationIsDisabled(t *testing.T) {
	const repositoryID, repositoryName, oldOrg, newOrg = "9a3f0c1e-58d2-4b7a-8f43-0d2a6c5e7b19", "old-org/moved-repo", "old-org", "new-org"
	for _, tc := range []struct {
		name      string
		lookupErr error
	}{{"the lookup fails", fmt.Errorf("table unavailable")}, {"the organization is not known", nil}} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			defer ctrl.Finish()
			githubOrganizationRepo := githubOrgMock.NewMockRepositoryInterface(ctrl)
			githubRepo := mock.NewMockRepositoryInterface(ctrl)
			githubRepo.EXPECT().GitHubGetRepositoryByGithubID(gomock.Any(), "7", true).Return(&models.GithubRepository{
				Enabled: true, RepositoryExternalID: 7, RepositoryID: repositoryID, RepositoryName: repositoryName, RepositoryOrganizationName: oldOrg,
			}, nil)
			githubOrganizationRepo.EXPECT().GetGitHubOrganization(gomock.Any(), oldOrg).Return(&models.GithubOrganization{OrganizationName: oldOrg}, nil)
			githubOrganizationRepo.EXPECT().GetGitHubOrganization(gomock.Any(), newOrg).Return(nil, tc.lookupErr)
			githubRepo.EXPECT().GitHubDisableRepository(gomock.Any(), repositoryID).Return(nil)
			eventsService := eventsMock.NewMockService(ctrl)
			eventsService.EXPECT().LogEventWithContext(gomock.Any(), gomock.Any()).Return()

			mail := &sentMail{}
			err := newService(githubRepo, githubOrganizationRepo, eventsService, nil, mail, true).ProcessRepositoryEvent(&github.RepositoryEvent{
				Action: aws.String("transferred"),
				Repo:   &github.Repository{ID: aws.Int64(7), Name: aws.String("moved-repo"), HTMLURL: aws.String("new-org/moved-repo")},
				Org:    &github.Organization{Login: aws.String(newOrg)},
				Sender: &github.User{Login: aws.String("octocat")},
			})

			assert.ErrorContains(t, err, "fetching the new organization name : "+newOrg+" failed")
			assert.Contains(t, mail.body, "from "+oldOrg+" Organization to "+newOrg+" Organization", "the CLA managers are told where the repository went")
		})
	}
}

// a removal event without the repository's full name records the name EasyCLA has stored
func TestRemovedRepositoryEventKeepsTheStoredName(t *testing.T) {
	const repositoryID, storedName = "5d0b7c1e-2f4a-4c3d-9e8f-1a2b3c4d5e6f", "stored-org/stored-repo"
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()
	githubRepo := mock.NewMockRepositoryInterface(ctrl)
	githubRepo.EXPECT().GitHubGetRepositoryByExternalID(gomock.Any(), "9").Return(&models.GithubRepository{Enabled: true, RepositoryID: repositoryID, RepositoryName: storedName}, nil)
	githubRepo.EXPECT().GitHubSetRemoteDeletedRepository(gomock.Any(), repositoryID, true, true).Return(nil)
	githubRepo.EXPECT().GitHubDisableRepository(gomock.Any(), repositoryID).Return(nil)
	eventsService := eventsMock.NewMockService(ctrl)
	eventsService.EXPECT().LogEventWithContext(gomock.Any(), &events.LogEventArgs{
		EventType: events.RepositoryDisabled,
		UserID:    "octocat",
		EventData: &events.RepositoryDisabledEventData{RepositoryName: storedName},
	}).Return()

	err := newService(githubRepo, nil, eventsService, nil, nil, false).ProcessRepositoryEvent(&github.RepositoryEvent{
		Action: aws.String("deleted"),
		Repo:   &github.Repository{ID: aws.Int64(9)},
		Sender: &github.User{Login: aws.String("octocat")},
	})

	assert.NoError(t, err)
}

// sentMail is an e-mail service that keeps the last notification
type sentMail struct {
	emails.Service
	body string
}

func (*sentMail) GetCLAGroupTemplateParamsFromCLAGroup(string) (emails.CLAGroupTemplateParams, error) {
	return emails.CLAGroupTemplateParams{}, nil
}

func (m *sentMail) NotifyClaManagersForClaGroupID(_ context.Context, _, _, body string) error {
	m.body = body
	return nil
}
