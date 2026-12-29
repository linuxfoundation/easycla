// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package gitlab_sign

import (
	"context"
	"encoding/json"

	"github.com/go-openapi/strfmt"
	"github.com/linuxfoundation/easycla/cla-backend-go/utils"

	// "encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"time"

	"github.com/sirupsen/logrus"

	"github.com/linuxfoundation/easycla/cla-backend-go/events"
	"github.com/linuxfoundation/easycla/cla-backend-go/gen/v1/models"
	gitlab_api "github.com/linuxfoundation/easycla/cla-backend-go/gitlab_api"
	log "github.com/linuxfoundation/easycla/cla-backend-go/logging"
	"github.com/linuxfoundation/easycla/cla-backend-go/users"
	"github.com/linuxfoundation/easycla/cla-backend-go/v2/common"
	"github.com/linuxfoundation/easycla/cla-backend-go/v2/gitlab_organizations"
	"github.com/linuxfoundation/easycla/cla-backend-go/v2/repositories"
	"github.com/linuxfoundation/easycla/cla-backend-go/v2/store"
	"github.com/xanzy/go-gitlab"
)

type service struct {
	repoService      repositories.ServiceInterface
	gitlabOrgService gitlab_organizations.ServiceInterface
	userService      users.Service
	gitlabApp        *gitlab_api.App
	storeRepo        store.Repository
}

type Service interface {
	InitiateSignRequest(ctx context.Context, req *http.Request, gitlabClient *gitlab.Client, repositoryID, mergeRequestID, originURL, contributorBaseURL string, eventService events.Service) (*string, error)
	GetOriginURL(ctx context.Context, organizationID, repositoryID, mergeRequestID string) (*string, error)
}

func NewService(gitlabRepositoryService repositories.ServiceInterface, userService users.Service, storeRepo store.Repository, gitlabApp *gitlab_api.App, gitlabOrgService gitlab_organizations.ServiceInterface) Service {
	return &service{
		repoService:      gitlabRepositoryService,
		userService:      userService,
		gitlabApp:        gitlabApp,
		storeRepo:        storeRepo,
		gitlabOrgService: gitlabOrgService,
	}
}

// ErrOrganizationNotFound is returned for an id that is not a known GitLab organization
var ErrOrganizationNotFound = errors.New("gitlab organization not found")

// originURLStatus is the HTTP status of a failed origin URL lookup
func originURLStatus(err error) int {
	if errors.Is(err, ErrOrganizationNotFound) {
		return http.StatusNotFound
	}
	return http.StatusInternalServerError
}

// GetOriginURL Gets Origin URL for the newly created MR
func (s service) GetOriginURL(ctx context.Context, organizationID, repositoryID, mergeRequestID string) (*string, error) {
	f := logrus.Fields{
		"functionName":   "v2.gitlab_sign.service.GetOriginURL",
		"organizationID": organizationID,
	}
	organization, err := s.gitlabOrgService.GetGitLabOrganization(ctx, organizationID)
	if err != nil {
		log.WithFields(f).Debugf("unable to get gitlab organiztion by ID: %s, error: %+v ", organizationID, err)
		return nil, err
	}
	if organization == nil {
		return nil, fmt.Errorf("%w: %s", ErrOrganizationNotFound, organizationID)
	}

	if organization.AuthInfo == "" {
		msg := fmt.Sprintf("organization: %s  has no auth details", organizationID)
		log.WithFields(f).Debug(msg)
		return nil, errors.New(msg)
	}

	oauthResponse, err := s.gitlabOrgService.RefreshGitLabOrganizationAuth(ctx, common.ToCommonModel(organization))
	if err != nil {
		log.WithFields(f).Debugf("unable to refresh gitlab organiztion auth by ID: %s, error: %+v ", organizationID, err)
		return nil, err
	}

	gitlabClient, err := gitlab_api.NewGitlabOauthClient(*oauthResponse, s.gitlabApp)
	if err != nil {
		log.WithFields(f).Debugf("initializaing gitlab client for gitlab org: %s failed: %v", organizationID, err)
		return nil, err
	}

	mergeRequestIDInt, err := strconv.Atoi(mergeRequestID)
	if err != nil {
		log.WithFields(f).Debugf("unable to convert organization string value : %s to Int", organizationID)
		return nil, err
	}

	log.WithFields(f).Debug("Determining return URL from the inbound request ...")
	mergeRequest, _, err := gitlabClient.MergeRequests.GetMergeRequest(repositoryID, mergeRequestIDInt, &gitlab.GetMergeRequestsOptions{})
	if err != nil || mergeRequest == nil {
		log.WithFields(f).Debugf("unable to fetch MR Web URL: mergeRequestID: %s ", mergeRequestID)
		return nil, err
	}

	originURL := mergeRequest.WebURL
	log.WithFields(f).Debugf("Return URL from the inbound request is : %s ", originURL)

	return &originURL, nil
}

// InitiateSignRequest initiates sign request and returns easy cla redirect url
func (s service) InitiateSignRequest(ctx context.Context, req *http.Request, gitlabClient *gitlab.Client, repositoryID, mergeRequestID, originURL, contributorBaseURL string, eventService events.Service) (*string, error) {
	f := logrus.Fields{
		"functionName":   "v2.gitlab_sign.service.redirectToConsole",
		"repositoryID":   repositoryID,
		"mergeRequestID": mergeRequestID,
		"originURL":      originURL,
	}

	claUser, err := s.getOrCreateUser(ctx, gitlabClient, eventService)
	if err != nil {
		msg := fmt.Sprintf("unable to get or create user : %+v ", err)
		log.WithFields(f).Warn(msg)
		return nil, err
	}

	repoIDInt, err := strconv.Atoi(repositoryID)
	if err != nil {
		msg := fmt.Sprintf("unable to convert GitlabRepoID: %s to int", repositoryID)
		log.WithFields(f).Warn(msg)
		return nil, err
	}

	log.WithFields(f).Debugf("getting gitlab repository for: %d", repoIDInt)
	gitlabRepo, err := s.repoService.GitLabGetRepositoryByExternalID(ctx, int64(repoIDInt))
	if err != nil {
		msg := fmt.Sprintf("unable to find repository by ID: %s , error: %+v ", repositoryID, err)
		log.WithFields(f).Warn(msg)
		return nil, err
	}

	type StoreValue struct {
		UserID         string `json:"user_id"`
		ProjectID      string `json:"project_id"`
		RepositoryID   string `json:"repository_id"`
		MergeRequestID string `json:"merge_request_id"`
		ReturnURL      string `json:"return_url"`
	}

	log.WithFields(f).Debugf("setting active signature metadata: claUser: %+v, repository: %+v", claUser, gitlabRepo)
	// set active signature metadata to track the user signing process
	key := fmt.Sprintf("active_signature:%s", claUser.UserID)
	storeValue := StoreValue{
		UserID:         claUser.UserID,
		ProjectID:      gitlabRepo.RepositoryClaGroupID,
		RepositoryID:   repositoryID,
		MergeRequestID: mergeRequestID,
		ReturnURL:      originURL,
	}
	json_data, err := json.Marshal(storeValue)
	if err != nil {
		log.Fatal(err)
	}
	expire := time.Now().AddDate(0, 0, 1).Unix()

	// jsonVal, _ := json.Marshal(value)

	activeSignErr := s.storeRepo.SetActiveSignatureMetaData(ctx, key, expire, string(json_data))
	if activeSignErr != nil {
		log.WithFields(f).WithError(activeSignErr).Warn("unable to save signature metadata")
		return nil, activeSignErr
	}

	params := "redirect=" + url.QueryEscape(originURL)
	consoleURL := fmt.Sprintf("https://%s/#/cla/project/%s/user/%s?%s", contributorBaseURL, gitlabRepo.RepositoryClaGroupID, claUser.UserID, params)
	_, err = http.Get(consoleURL)

	if err != nil {
		msg := fmt.Sprintf("unable to redirect to : %s , error: %+v ", consoleURL, err)
		log.WithFields(f).Warn(msg)
		return nil, err
	}

	return &consoleURL, nil
}

func (s service) refreshGitLabUserName(ctx context.Context, claUser *models.User, gitlabUser *gitlab.User) *models.User {
	if claUser == nil || gitlabUser == nil || gitlabUser.Name == "" || claUser.Username == gitlabUser.Name {
		return claUser
	}

	updatedUser, err := s.userService.UpdateUser(claUser.UserID, map[string]interface{}{
		"user_name":     gitlabUser.Name,
		"date_modified": time.Now().UTC().Format(time.RFC3339),
	})
	if err != nil {
		log.WithFields(logrus.Fields{
			"functionName":   "v2.gitlab_sign.service.refreshGitLabUserName",
			utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
			"userID":         claUser.UserID,
			"gitlabUserID":   gitlabUser.ID,
		}).WithError(err).Warn("unable to refresh stored GitLab user_name")
		return claUser
	}

	return updatedUser
}

func (s service) getOrCreateUser(ctx context.Context, gitlabClient *gitlab.Client, eventsService events.Service) (*models.User, error) {
	f := logrus.Fields{
		"functionName":   "v2.gitlab_sign.service.getOrCreateUser",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
	}

	gitlabUser, _, err := gitlabClient.Users.CurrentUser()
	if err != nil {
		log.WithFields(f).Debugf("getting gitlab current user for failed : %v ", err)
		return nil, err
	}

	log.WithFields(f).Debugf("looking up user by GitLab ID: %d", gitlabUser.ID)
	claUser, err := s.userService.GetUserByGitlabID(gitlabUser.ID)
	if err == nil && claUser != nil {
		log.WithFields(f).Debugf("found user by GitLab ID: %d", gitlabUser.ID)
		return s.refreshGitLabUserName(ctx, claUser, gitlabUser), nil
	}
	log.WithFields(f).Debugf("unable to lookup user by GitLab ID: %d, error: %+v ", gitlabUser.ID, err)

	log.WithFields(f).Debugf("looking up user by GitLab username: %s", gitlabUser.Username)
	claUser, err = s.userService.GetUserByGitLabUsername(gitlabUser.Username)
	if err == nil && claUser != nil {
		log.WithFields(f).Debugf("found user by GitLab username: %s", gitlabUser.Username)
		return s.refreshGitLabUserName(ctx, claUser, gitlabUser), nil
	}
	log.WithFields(f).Debugf("unable to lookup user by GitLab username: %s, error: %+v ", gitlabUser.Username, err)

	log.WithFields(f).Debugf("looking up user by GitLab email: %s", gitlabUser.Email)
	claUser, err = s.userService.GetUserByEmail(gitlabUser.Email)
	if err == nil && claUser != nil {
		log.WithFields(f).Debugf("found user by GitLab email: %s", gitlabUser.Email)
		return s.refreshGitLabUserName(ctx, claUser, gitlabUser), nil
	}

	log.WithFields(f).Infof("unable to locate GitLab user - creating a new user record for GitLab user : %+v ", gitlabUser)
	user := &models.User{
		GitlabID:       fmt.Sprintf("%d", gitlabUser.ID),
		GitlabUsername: gitlabUser.Username,
		LfEmail:        strfmt.Email(gitlabUser.Email),
		Emails:         []string{gitlabUser.Email},
		Username:       gitlabUser.Name,
	}
	claUser, userErr := s.userService.CreateUser(user, nil)
	if userErr != nil {
		log.WithFields(f).Debugf("unable to create claUser with details: %+v, error: %+v", user, userErr)
		return nil, userErr
	}

	// Log the event
	eventsService.LogEvent(&events.LogEventArgs{
		EventType: events.UserCreated,
		UserID:    user.UserID,
		UserModel: user,
		EventData: &events.UserCreatedEventData{},
	})

	return claUser, nil
}
