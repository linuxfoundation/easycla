// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package gitlab_organizations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"time"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/linuxfoundation/easycla/cla-backend-go/company"
	"github.com/linuxfoundation/easycla/cla-backend-go/signatures"
	"github.com/linuxfoundation/easycla/cla-backend-go/users"
	"github.com/linuxfoundation/easycla/cla-backend-go/v2/repositories"

	"github.com/linuxfoundation/easycla/cla-backend-go/v2/common"

	"github.com/go-openapi/strfmt"
	"github.com/linuxfoundation/easycla/cla-backend-go/config"
	gitlabApi "github.com/linuxfoundation/easycla/cla-backend-go/gitlab_api"

	"github.com/linuxfoundation/easycla/cla-backend-go/gen/v1/models"
	projectService "github.com/linuxfoundation/easycla/cla-backend-go/v2/project-service"

	"github.com/linuxfoundation/easycla/cla-backend-go/events"
	v2Models "github.com/linuxfoundation/easycla/cla-backend-go/gen/v2/models"
	log "github.com/linuxfoundation/easycla/cla-backend-go/logging"
	"github.com/linuxfoundation/easycla/cla-backend-go/projects_cla_groups"
	"github.com/linuxfoundation/easycla/cla-backend-go/utils"
	v2ProjectService "github.com/linuxfoundation/easycla/cla-backend-go/v2/project-service"
	"github.com/linuxfoundation/easycla/cla-backend-go/v2/store"
	"github.com/sirupsen/logrus"
	goGitLab "github.com/xanzy/go-gitlab"
)

// ServiceInterface contains functions of GitlabOrganizations service
type ServiceInterface interface {
	AddGitLabOrganization(ctx context.Context, input *common.GitLabAddOrganization) (*v2Models.GitlabProjectOrganizations, error)
	GetGitLabOrganization(ctx context.Context, gitLabOrganizationID string) (*v2Models.GitlabOrganization, error)
	GetGitLabOrganizationByID(ctx context.Context, gitLabOrganizationID string) (*common.GitLabOrganization, error)
	GetGitLabOrganizationByName(ctx context.Context, gitLabOrganizationName string) (*v2Models.GitlabOrganization, error)
	GetGitLabOrganizationByFullPath(ctx context.Context, gitLabOrganizationFullPath string) (*v2Models.GitlabOrganization, error)
	GetGitLabOrganizationByURL(ctx context.Context, url string) (*v2Models.GitlabOrganization, error)
	GetGitLabOrganizationByGroupID(ctx context.Context, gitLabGroupID int64) (*v2Models.GitlabOrganization, error)
	GetGitLabOrganizations(ctx context.Context) (*v2Models.GitlabProjectOrganizations, error)
	GetGitLabOrganizationsEnabled(ctx context.Context) (*v2Models.GitlabProjectOrganizations, error)
	GetGitLabOrganizationsEnabledWithAutoEnabled(ctx context.Context) (*v2Models.GitlabProjectOrganizations, error)
	GetGitLabOrganizationsByProjectSFID(ctx context.Context, projectSFID string) (*v2Models.GitlabProjectOrganizations, error)
	GetGitLabOrganizationByState(ctx context.Context, gitLabOrganizationID, authState string) (*v2Models.GitlabOrganization, error)
	GetGitLabGroupMembers(ctx context.Context, groupID string) (*v2Models.GitlabGroupMembersList, error)
	GetAllGitLabGroupMembers(ctx context.Context, groupID string) (*v2Models.GitlabGroupMembersList, error)
	UpdateGitLabOrganization(ctx context.Context, input *common.GitLabAddOrganization) error
	UpdateGitLabOrganizationAuth(ctx context.Context, gitLabOrganizationID string, oauthResp *gitlabApi.OauthSuccessResponse, authExpiryTime int64) error
	DeleteGitLabOrganizationByFullPath(ctx context.Context, projectSFID string, gitlabOrgFullPath string) error
	InitiateSignRequest(ctx context.Context, req *http.Request, gitlabClient *goGitLab.Client, repositoryID, mergeRequestID, originURL, contributorBaseURL string, eventService events.Service) (*string, error)
	RefreshGitLabOrganizationAuth(ctx context.Context, gitLabOrg *common.GitLabOrganization) (*string, error)
}

// Service data modelffGetGitLabOrganizationByID
type Service struct {
	repo               RepositoryInterface
	v2GitRepoService   repositories.ServiceInterface
	claGroupRepository projects_cla_groups.Repository
	gitLabApp          *gitlabApi.App
	storeRepo          store.Repository
	userService        users.Service
	signatureRepo      signatures.SignatureRepository
	companyRepository  company.IRepository
}

// NewService creates a new gitlab organization service
func NewService(repo RepositoryInterface, v2GitRepoService repositories.ServiceInterface, claGroupRepository projects_cla_groups.Repository, storeRepo store.Repository, userService users.Service, signaturesRepo signatures.SignatureRepository, companyRepository company.IRepository) ServiceInterface {
	return &Service{
		repo:               repo,
		v2GitRepoService:   v2GitRepoService,
		claGroupRepository: claGroupRepository,
		gitLabApp:          gitlabApi.Init(config.GetConfig().Gitlab.AppClientID, config.GetConfig().Gitlab.AppClientSecret, config.GetConfig().Gitlab.AppPrivateKey),
		userService:        userService,
		storeRepo:          storeRepo,
		signatureRepo:      signaturesRepo,
		companyRepository:  companyRepository,
	}
}

// AddGitLabOrganization adds the specified GitLab organization
func (s *Service) AddGitLabOrganization(ctx context.Context, input *common.GitLabAddOrganization) (*v2Models.GitlabProjectOrganizations, error) {
	f := logrus.Fields{
		"functionName":            "v2.gitlab_organizations.service.AddGitLabOrganization",
		utils.XREQUESTID:          ctx.Value(utils.XREQUESTID),
		"projectSFID":             input.ProjectSFID,
		"parentProjectSFID":       input.ParentProjectSFID,
		"autoEnabled":             input.AutoEnabled,
		"branchProtectionEnabled": input.BranchProtectionEnabled,
		"groupID":                 input.ExternalGroupID,
		"groupFullPath":           input.OrganizationFullPath,
	}

	var existingModel *v2Models.GitlabOrganization
	var getErr error
	if input.OrganizationFullPath != "" {
		existingModel, getErr = s.GetGitLabOrganizationByFullPath(ctx, input.OrganizationFullPath)
		if getErr != nil {
			log.WithFields(f).WithError(getErr).Warnf("problem querying GitLab group/organization using full path: %s", input.OrganizationFullPath)
			return nil, getErr
		}
	}
	if input.ExternalGroupID > 0 {
		existingModel, getErr = s.GetGitLabOrganizationByGroupID(ctx, input.ExternalGroupID)
		if getErr != nil {
			log.WithFields(f).WithError(getErr).Warnf("problem querying GitLab group/organization using group ID: %d", input.ExternalGroupID)
			return nil, getErr
		}
	}

	// If we have an existing record/entry
	if existingModel != nil {
		// Check to make sure another project doesn't own this GitLab Group - only care about conflicts if it is enabled
		if existingModel.ProjectSfid != input.ProjectSFID && existingModel.Enabled {
			psc := projectService.GetClient()
			requestedProjectModel, projectLookupErr := psc.GetProject(input.ProjectSFID)
			if projectLookupErr != nil || requestedProjectModel == nil {
				return nil, projectLookupErr
			}
			existingProjectModel, projectLookupErr := psc.GetProject(existingModel.ProjectSfid)
			if projectLookupErr != nil || existingProjectModel == nil {
				log.WithFields(f).WithError(projectLookupErr).Warnf("unable to lookup project with SFID: %s", existingModel.ProjectSfid)
				return nil, projectLookupErr
			}
			msg := fmt.Sprintf("unable to add or update the GitLab Group/Organization - already taken by another project: %s (%s) - unable to add to this project: %s (%s)",
				existingProjectModel.Name, existingModel.ProjectSfid,
				requestedProjectModel.Name, input.ProjectSFID)
			log.WithFields(f).Warn(msg)

			// Return the error model
			return nil, &utils.ProjectConflict{
				Message: "unable to add or update the GitLab Group/Organization - already taken by another project",
				ProjectA: utils.ProjectSummary{
					Name: requestedProjectModel.Name,
					ID:   input.ProjectSFID,
				},
				ProjectB: utils.ProjectSummary{
					Name: existingProjectModel.Name,
					ID:   existingModel.ProjectSfid,
				},
			}
		}

		updateErr := s.UpdateGitLabOrganization(ctx, input)
		if updateErr != nil {
			log.WithFields(f).WithError(updateErr).Warnf("problem updating GitLab group/organization, error: %+v", updateErr)
			return nil, getErr
		}
		return s.GetGitLabOrganizationsByProjectSFID(ctx, input.ProjectSFID)
	}

	log.WithFields(f).Debug("adding GitLab organization...")
	resp, err := s.repo.AddGitLabOrganization(ctx, input, true)
	if err != nil {
		log.WithFields(f).WithError(err).Warn("problem adding gitlab organization for project")
		return nil, err
	}
	log.WithFields(f).Debugf("created GitLab organization with ID: %s", resp.OrganizationID)

	return s.GetGitLabOrganizationsByProjectSFID(ctx, input.ProjectSFID)
}

// GetGitLabOrganization returns the GitLab organization based on the specified GitLab Organization ID
func (s *Service) GetGitLabOrganization(ctx context.Context, gitlabOrganizationID string) (*v2Models.GitlabOrganization, error) {
	dbModel, err := s.GetGitLabOrganizationByID(ctx, gitlabOrganizationID)
	if err != nil {
		return nil, err
	}

	if dbModel == nil {
		return nil, nil
	}

	return common.ToModel(dbModel), err
}

// GetGitLabOrganizationByID returns the record associated with the GitLab Organization ID
func (s *Service) GetGitLabOrganizationByID(ctx context.Context, gitLabOrganizationID string) (*common.GitLabOrganization, error) {
	f := logrus.Fields{
		"functionName":         "v2.gitlab_organizations.service.GetGitLabOrganizationByID",
		utils.XREQUESTID:       ctx.Value(utils.XREQUESTID),
		"gitLabOrganizationID": gitLabOrganizationID,
	}

	log.WithFields(f).Debugf("fetching gitlab organization for gitlab org id: %s", gitLabOrganizationID)
	dbModel, err := s.repo.GetGitLabOrganization(ctx, gitLabOrganizationID)
	if err != nil {
		return nil, err
	}

	return dbModel, nil
}

// GetGitLabOrganizationByName returns the gitlab organization based on the Group/Org name
func (s *Service) GetGitLabOrganizationByName(ctx context.Context, gitLabOrganizationName string) (*v2Models.GitlabOrganization, error) {
	f := logrus.Fields{
		"functionName":         "v2.gitlab_organizations.service.GetGitLabOrganizationByName",
		utils.XREQUESTID:       ctx.Value(utils.XREQUESTID),
		"gitlabOrganizationID": gitLabOrganizationName,
	}

	log.WithFields(f).Debugf("fetching gitlab organization for gitlab org id: %s", gitLabOrganizationName)
	dbModel, err := s.repo.GetGitLabOrganizationByName(ctx, gitLabOrganizationName)
	if err != nil {
		return nil, err
	}

	return common.ToModel(dbModel), nil
}

// GetGitLabOrganizationByFullPath returns the GitLab group/organization using the specified full path
func (s *Service) GetGitLabOrganizationByFullPath(ctx context.Context, gitLabOrganizationFullPath string) (*v2Models.GitlabOrganization, error) {
	f := logrus.Fields{
		"functionName":               "v2.gitlab_organizations.service.GetGitLabOrganizationByFullPath",
		utils.XREQUESTID:             ctx.Value(utils.XREQUESTID),
		"gitLabOrganizationFullPath": gitLabOrganizationFullPath,
	}

	log.WithFields(f).Debugf("fetching gitlab group/organization using full path: %s", gitLabOrganizationFullPath)
	dbModel, err := s.repo.GetGitLabOrganizationByFullPath(ctx, gitLabOrganizationFullPath)
	if err != nil {
		return nil, err
	}

	if dbModel == nil {
		return nil, nil
	}
	return common.ToModel(dbModel), nil
}

// GetGitLabOrganizationByURL returns the GitLab group/organization using the specified full path
func (s *Service) GetGitLabOrganizationByURL(ctx context.Context, URL string) (*v2Models.GitlabOrganization, error) {
	f := logrus.Fields{
		"functionName":               "v2.gitlab_organizations.service.GetGitLabOrganizationByURL",
		utils.XREQUESTID:             ctx.Value(utils.XREQUESTID),
		"gitLabOrganizationFullPath": URL,
	}

	log.WithFields(f).Debugf("fetching gitlab group/organization using url: %s", URL)
	dbModel, err := s.repo.GetGitLabOrganizationByURL(ctx, URL)
	if err != nil {
		return nil, err
	}

	if dbModel == nil {
		return nil, nil
	}
	return common.ToModel(dbModel), nil
}

// GetGitLabOrganizationByGroupID returns the GitLab group/organization using the specified group ID
func (s *Service) GetGitLabOrganizationByGroupID(ctx context.Context, gitLabGroupID int64) (*v2Models.GitlabOrganization, error) {
	f := logrus.Fields{
		"functionName":   "v2.gitlab_organizations.service.GetGitLabOrganizationByGroupID",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"gitLabGroupID":  gitLabGroupID,
	}

	log.WithFields(f).Debugf("fetching gitlab group/organization using group ID: %d", gitLabGroupID)
	dbModel, err := s.repo.GetGitLabOrganizationByExternalID(ctx, gitLabGroupID)
	if err != nil {
		return nil, err
	}

	if dbModel == nil {
		return nil, nil
	}

	return common.ToModel(dbModel), nil
}

// GetGitLabOrganizations returns the complete list of GitLab groups/organizations
func (s *Service) GetGitLabOrganizations(ctx context.Context) (*v2Models.GitlabProjectOrganizations, error) {
	gitLabOrganizations, err := s.repo.GetGitLabOrganizations(ctx)
	if err != nil {
		return nil, err
	}

	// Our response model
	out := &v2Models.GitlabProjectOrganizations{
		List: s.toGitLabProjectOrganizationList(ctx, gitLabOrganizations),
	}

	return out, nil
}

// GetGitLabOrganizationsEnabled returns the list of GitLab groups/organizations that are enabled
func (s *Service) GetGitLabOrganizationsEnabled(ctx context.Context) (*v2Models.GitlabProjectOrganizations, error) {
	gitLabOrganizations, err := s.repo.GetGitLabOrganizationsEnabled(ctx)
	if err != nil {
		return nil, err
	}

	// Our response model
	out := &v2Models.GitlabProjectOrganizations{
		List: s.toGitLabProjectOrganizationList(ctx, gitLabOrganizations),
	}

	return out, nil
}

// GetGitLabOrganizationsEnabledWithAutoEnabled returns the list of GitLab groups/organizations that are enabled with the auto enabled flag set to true
func (s *Service) GetGitLabOrganizationsEnabledWithAutoEnabled(ctx context.Context) (*v2Models.GitlabProjectOrganizations, error) {
	gitLabOrganizations, err := s.repo.GetGitLabOrganizationsEnabledWithAutoEnabled(ctx)
	if err != nil {
		return nil, err
	}

	// Our response model
	out := &v2Models.GitlabProjectOrganizations{
		List: s.toGitLabProjectOrganizationList(ctx, gitLabOrganizations),
	}

	return out, nil
}

// GetAllGitLabGroupMembers gets every direct group member across all pages (the approval list removal
// re-check needs the complete list); GetGitLabGroupMembers keeps its single-page behaviour.
func (s *Service) GetAllGitLabGroupMembers(ctx context.Context, groupID string) (*v2Models.GitlabGroupMembersList, error) {
	f := logrus.Fields{
		"functionName":   "v2.gitlab_organizations.service.GetAllGitLabGroupMembers",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"groupID":        groupID,
	}
	groupMemberList := make([]*v2Models.GitlabGroupMember, 0)
	gitlabOrg, err := s.GetGitLabOrganization(ctx, groupID)
	if err != nil {
		log.WithFields(f).WithError(err).Warn("unable to fetch gitlab details")
		return nil, err
	}
	if gitlabOrg != nil {
		oauthResponse, authErr := s.RefreshGitLabOrganizationAuth(ctx, common.ToCommonModel(gitlabOrg))
		if authErr != nil {
			log.WithFields(f).WithError(authErr).Warn("unable to refresh gitlab auth")
			return nil, authErr
		}
		glClient, clientErr := gitlabApi.NewGitlabOauthClient(*oauthResponse, s.gitLabApp)
		if clientErr != nil {
			log.WithFields(f).WithError(clientErr).Warn("problem getting gitLabClient")
			return nil, clientErr
		}
		members, listErr := gitlabApi.ListAllDirectGroupMembers(ctx, glClient, int(gitlabOrg.OrganizationExternalID))
		if listErr != nil {
			log.WithFields(f).WithError(listErr).Warn("unable to get the complete group members list")
			return nil, listErr
		}
		for _, member := range members {
			groupMemberList = append(groupMemberList, &v2Models.GitlabGroupMember{
				Name:     member.Name,
				ID:       strconv.Itoa(member.ID),
				Username: member.Username,
			})
		}
	}
	return &v2Models.GitlabGroupMembersList{List: groupMemberList}, nil
}

// GetGitLabGroupMembers gets group members
func (s *Service) GetGitLabGroupMembers(ctx context.Context, groupID string) (*v2Models.GitlabGroupMembersList, error) {
	f := logrus.Fields{
		"functionName":   "v2.gitlab_organizations.service.GetGitLabGroupMembers",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"groupID":        groupID,
	}
	groupMemberList := make([]*v2Models.GitlabGroupMember, 0)
	gitlabOrg, err := s.GetGitLabOrganization(ctx, groupID)
	if err != nil {
		log.WithFields(f).WithError(err).Warn("unable to fetch gitlab details")
		return nil, err
	}

	if gitlabOrg != nil {
		oauthResponse, err := s.RefreshGitLabOrganizationAuth(ctx, common.ToCommonModel(gitlabOrg))
		if err != nil {
			log.WithFields(f).WithError(err).Warn("unable to refresh gitlab auth")
			return nil, err
		}
		glClient, clientErr := gitlabApi.NewGitlabOauthClient(*oauthResponse, s.gitLabApp)
		if clientErr != nil {
			log.WithFields(f).WithError(clientErr).Warn("problem getting gitLabClient")
			return nil, clientErr
		}

		members, err := gitlabApi.ListGroupMembers(ctx, glClient, int(gitlabOrg.OrganizationExternalID))
		if err != nil {
			log.WithFields(f).WithError(err).Warn("unable to get group members list")
			return nil, err
		}

		if len(members) > 0 {
			for _, member := range members {
				groupMemberList = append(groupMemberList, &v2Models.GitlabGroupMember{
					Name:     member.Name,
					ID:       strconv.Itoa(member.ID),
					Username: member.Username,
				})
			}
		}

	}

	log.WithFields(f).Debugf("Members: %+v ", groupMemberList)

	return &v2Models.GitlabGroupMembersList{
		List: groupMemberList,
	}, nil
}

// GetGitLabOrganizationsByProjectSFID returns a collection of GitLab organizations based on the specified project SFID value
func (s *Service) GetGitLabOrganizationsByProjectSFID(ctx context.Context, projectSFID string) (*v2Models.GitlabProjectOrganizations, error) {
	f := logrus.Fields{
		"functionName":   "v2.gitlab_organizations.service.GetGitLabOrganizationsByProjectSFID",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"projectSFID":    projectSFID,
	}

	psc := v2ProjectService.GetClient()
	log.WithFields(f).Debug("loading project details from the project service...")
	projectServiceRecord, err := psc.GetProject(projectSFID)
	if err != nil {
		log.WithFields(f).WithError(err).Warn("problem loading project details from the project service")
		return nil, err
	}

	var parentProjectSFID string
	if utils.IsProjectHasRootParent(projectServiceRecord) {
		parentProjectSFID = projectSFID
	} else {
		parentProjectSFID = utils.StringValue(projectServiceRecord.Parent)
	}
	f["parentProjectSFID"] = parentProjectSFID
	log.WithFields(f).Debug("located parentProjectID...")

	// Load the GitLab Organization and Repository details - result will be missing CLA Group info and ProjectSFID details
	pcg, pcgErr := s.claGroupRepository.GetClaGroupIDForProject(ctx, projectSFID)
	if err != nil {
		if pcgErr == projects_cla_groups.ErrProjectNotAssociatedWithClaGroup {
			log.WithFields(f).Warnf("unable to locate project CLA Group mapping for project SFID: %s, error: %+v", projectSFID, pcgErr)
		} else {
			log.WithFields(f).WithError(pcgErr).Warnf("unable to load project CLA group for project SFID: %s", projectSFID)
			return nil, pcgErr
		}
	}

	orgList := &v2Models.GitlabOrganizations{
		List: make([]*v2Models.GitlabOrganization, 0),
	}

	if pcg != nil && pcg.FoundationSFID != "" {
		log.WithFields(f).Debugf("loading Gitlab organizations for foundationSFID: %s", pcg.FoundationSFID)
		orgList, err = s.repo.GetGitLabOrganizationsByFoundationSFID(ctx, pcg.FoundationSFID)
		if err != nil {
			log.WithFields(f).WithError(err).Warn("problem loading gitlab organizations from the project service")
			return nil, err
		}
		log.WithFields(f).Debugf("loaded %d Gitlab organizations for foundationSFID: %s", len(orgList.List), pcg.FoundationSFID)
	} else {
		log.WithFields(f).Debugf("loading Gitlab organizations for projectSFID: %s", projectSFID)
		orgList, err = s.repo.GetGitLabOrganizationsByProjectSFID(ctx, projectSFID)
		if err != nil {
			log.WithFields(f).WithError(err).Warn("problem loading gitlab organizations from the project service")
			return nil, err
		}
		log.WithFields(f).Debugf("loaded %d Gitlab organizations for projectSFID: %s", len(orgList.List), projectSFID)
	}

	log.WithFields(f).Debugf("GitLab Organizations: %d loaded", len(orgList.List))

	// Our response model
	out := &v2Models.GitlabProjectOrganizations{
		List: s.toGitLabProjectOrganizationList(ctx, orgList),
	}

	return out, nil
}

// RefreshGitLabOrganizationAuth refreshes the GitLab organization auth token in case of expired token
func (s *Service) RefreshGitLabOrganizationAuth(ctx context.Context, gitLabOrg *common.GitLabOrganization) (*string, error) {
	f := logrus.Fields{
		"functionName":   "v2.gitlab_organizations.service.RefreshGitLabOrganizationAuth",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
	}
	var gitLabAuthResponse string
	var err error

	// decrypt oauthResponse
	decryptedOauthResponse, err := gitlabApi.DecryptAuthInfo(gitLabOrg.AuthInfo, s.gitLabApp)
	if err != nil {
		log.WithFields(f).WithError(err).Warn("problem decrypting oauthResponse")
		return nil, err
	}

	log.WithFields(f).Debugf("AuthExpirationTime: %d", gitLabOrg.AuthExpirationTime)
	expireTime := time.Unix(int64(gitLabOrg.AuthExpirationTime), 0)
	log.WithFields(f).Debugf("expiring time: %+v, current time: %v", utils.TimeToString(expireTime), utils.TimeToString(time.Now()))

	timeBuffer := 30 * time.Second

	// If the current time (minus a small buffer/window) is AFTER the expiration time, refresh the token
	if gitLabOrg.AuthExpirationTime == 0 || time.Now().Add(timeBuffer).After(expireTime) {
		log.WithFields(f).Debugf("refreshing gitlab auth token - now + buffer: %v - expiration: %v", time.Now().Add(timeBuffer), expireTime)
		refreshOauthResponse, err := gitlabApi.RefreshOauthToken(decryptedOauthResponse.RefreshToken)
		if err != nil {
			log.WithFields(f).WithError(err).Warn("problem refreshing token")
			return nil, err
		}
		log.WithFields(f).Debugf("refreshed oauth token - expiration in: %d seconds", refreshOauthResponse.ExpiresIn)

		// convert the expiration as number of seconds to a unix timestamp
		authExpiryTime := time.Now().Add(time.Duration(refreshOauthResponse.ExpiresIn) * time.Second).Unix()

		// encrypt oauthResponse
		gitLabAuthResponse, err = gitlabApi.EncryptAuthInfo(refreshOauthResponse, s.gitLabApp)
		if err != nil {
			log.WithFields(f).WithError(err).Warn("problem encrypting oauthResponse")
			return nil, err
		}

		log.WithFields(f).Debugf("encrypted oauthResponse: %d bytes", len(gitLabAuthResponse))

		err = s.repo.UpdateGitLabOrganizationAuth(ctx, gitLabOrg.OrganizationID, gitLabOrg.ExternalGroupID, authExpiryTime, gitLabAuthResponse, gitLabOrg.OrganizationName, gitLabOrg.OrganizationFullPath, gitLabOrg.OrganizationURL)
		if err != nil {
			log.WithFields(f).WithError(err).Warn("problem updating gitlab organization auth")
			return nil, err
		}
	} else {
		log.WithFields(f).Debug("using existing gitlab auth token")
		gitLabAuthResponse = gitLabOrg.AuthInfo
	}

	return &gitLabAuthResponse, nil
}

func (s *Service) toGitLabProjectOrganizationList(ctx context.Context, dbModels *v2Models.GitlabOrganizations) []*v2Models.GitlabProjectOrganization {
	f := logrus.Fields{
		"functionName":   "v2.gitlab_organizations.service.toGitLabProjectOrganizationList",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
	}

	var response []*v2Models.GitlabProjectOrganization
	log.WithFields(f).Debugf("converting %d GitLab organizations to response model", len(dbModels.List))

	orgMap := make(map[string]*v2Models.GitlabProjectOrganization)
	for _, org := range dbModels.List {
		autoEnabledCLAGroupName := ""
		if org.AutoEnabledClaGroupID != "" {
			log.WithFields(f).Debugf("loading CLA Group by ID: %s to obtain the name for GitLab auth enabled CLA Group response", org.AutoEnabledClaGroupID)
			claGroupMode, claGroupLookupErr := s.claGroupRepository.GetCLAGroup(ctx, org.AutoEnabledClaGroupID)
			if claGroupLookupErr != nil {
				log.WithFields(f).WithError(claGroupLookupErr).Warnf("Unable to lookup CLA Group by ID: %s", org.AutoEnabledClaGroupID)
			}
			if claGroupMode != nil {
				autoEnabledCLAGroupName = claGroupMode.ProjectName
			}
		}

		log.WithFields(f).Debugf("loading GitLab organization by organization ID: %s", org.OrganizationID)
		orgDetailed, orgErr := s.repo.GetGitLabOrganization(ctx, org.OrganizationID)
		if orgErr != nil || orgDetailed == nil {
			log.WithFields(f).Errorf("fetching gitlab org failed : %s : %v", org.OrganizationID, orgErr)
			continue
		}

		log.WithFields(f).Debugf("filtering repositories based on group path: %s", org.OrganizationFullPath)
		repoList, repoErr := s.v2GitRepoService.GitLabGetRepositoriesByNamePrefix(ctx, fmt.Sprintf("%s/", org.OrganizationFullPath))
		if repoErr != nil {
			if _, ok := repoErr.(*utils.GitLabRepositoryNotFound); ok {
				log.WithFields(f).Debugf("no GitLab repositories onboarded for group/organization : %s", org.OrganizationFullPath)
				repoErr = nil // ignore error
			} else {
				log.WithFields(f).WithError(repoErr).Debugf("unexpected error while fetching GitLab group repositories for group/organization path: %s, error type: %T, error: %v", org.OrganizationFullPath, repoErr, repoErr)
			}
		}

		rorg := &v2Models.GitlabProjectOrganization{
			AutoEnabled:             org.AutoEnabled,
			AutoEnableClaGroupID:    org.AutoEnabledClaGroupID,
			AutoEnabledClaGroupName: strings.TrimSpace(autoEnabledCLAGroupName),
			ProjectSfid:             org.ProjectSfid,
			ParentProjectSfid:       org.OrganizationSfid,
			OrganizationName:        org.OrganizationName,
			OrganizationURL:         org.OrganizationURL,
			OrganizationFullPath:    org.OrganizationFullPath,
			OrganizationExternalID:  org.OrganizationExternalID,
			InstallationURL:         buildInstallationURL(org.OrganizationID, orgDetailed.AuthState),
			BranchProtectionEnabled: org.BranchProtectionEnabled,
			ConnectionStatus:        "",                                    // updated below
			Repositories:            []*v2Models.GitlabProjectRepository{}, // updated below
		}

		if orgDetailed.AuthInfo == "" {
			rorg.ConnectionStatus = utils.NoConnection
		} else {
			if repoErr != nil {
				log.WithFields(f).Warnf("initializing gitlab client for gitlab org: %s failed : %v", org.OrganizationID, repoErr)
				rorg.ConnectionStatus = utils.ConnectionFailure
				rorg.ConnectionStatusMessage = repoErr.Error()
			} else {
				// We've been authenticated by the user - great, see if we can determine the list of repos...
				oauthResponse, err := s.RefreshGitLabOrganizationAuth(ctx, orgDetailed)
				if err != nil {
					log.WithFields(f).Warnf("refreshing gitlab auth for gitlab org: %s failed : %v", org.OrganizationID, err)
					rorg.ConnectionStatus = utils.ConnectionFailure
					rorg.ConnectionStatusMessage = err.Error()
					oauthResponse = &orgDetailed.AuthInfo
				} else {
					rorg.ConnectionStatus = utils.Connected
					rorg.ConnectionStatusMessage = "Connected"
				}

				glClient, clientErr := gitlabApi.NewGitlabOauthClient(*oauthResponse, s.gitLabApp)
				if clientErr != nil {
					log.WithFields(f).Warnf("using gitlab client for gitlab group id: %d, internal group/org ID: %s failed: %v", org.OrganizationExternalID, org.OrganizationID, clientErr)
					rorg.ConnectionStatus = utils.ConnectionFailure
					rorg.ConnectionStatusMessage = clientErr.Error()
				} else {
					rorg.Repositories = s.updateRepositoryStatus(glClient, toGitLabProjectResponse(repoList))

					user, _, userErr := glClient.Users.CurrentUser()
					if userErr != nil {
						log.WithFields(f).Warnf("using gitlab client for gitlab org: %s failed : %v", org.OrganizationID, userErr)
						rorg.ConnectionStatus = utils.ConnectionFailure
						rorg.ConnectionStatusMessage = userErr.Error()
					} else {
						log.WithFields(f).Debugf("connected to user : %s for gitlab org : %s", user.Name, org.OrganizationID)
						rorg.ConnectionStatus = utils.Connected
					}
				}
			}
		}

		orgMap[org.OrganizationName] = rorg
		response = append(response, rorg)
	}

	// Sort everything nicely
	sort.Slice(response, func(i, j int) bool {
		return strings.ToLower(response[i].OrganizationName) < strings.ToLower(response[j].OrganizationName)
	})
	for _, projectOrganization := range response {
		sort.Slice(projectOrganization.Repositories, func(i, j int) bool {
			return strings.ToLower(projectOrganization.Repositories[i].RepositoryName) < strings.ToLower(projectOrganization.Repositories[j].RepositoryName)
		})
	}

	return response
}

// GetGitLabOrganizationByState returns the GitLab organization by the auth state
func (s *Service) GetGitLabOrganizationByState(ctx context.Context, gitLabOrganizationID, authState string) (*v2Models.GitlabOrganization, error) {
	f := logrus.Fields{
		"functionName":         "v2.gitlab_organizations.service.GetGitLabOrganization",
		utils.XREQUESTID:       ctx.Value(utils.XREQUESTID),
		"gitLabOrganizationID": gitLabOrganizationID,
		"authState":            authState,
	}

	log.WithFields(f).Debugf("fetching gitlab organization for gitlab org id : %s", gitLabOrganizationID)
	dbModel, err := s.repo.GetGitLabOrganization(ctx, gitLabOrganizationID)
	if err != nil {
		return nil, err
	}
	// the repository returns (nil, nil) for an unknown organization
	if dbModel == nil {
		return nil, fmt.Errorf("gitlab organization not found: %s", gitLabOrganizationID)
	}

	if dbModel.AuthState != authState {
		return nil, fmt.Errorf("auth state doesn't match")
	}

	return common.ToModel(dbModel), nil
}

// UpdateGitLabOrganizationAuth updates the GitLab organization authentication information
func (s *Service) UpdateGitLabOrganizationAuth(ctx context.Context, gitLabOrganizationID string, oauthResp *gitlabApi.OauthSuccessResponse, authExpiryTime int64) error {
	f := logrus.Fields{
		"functionName":         "v2.gitlab_organizations.service.UpdateGitLabOrganizationAuth",
		utils.XREQUESTID:       ctx.Value(utils.XREQUESTID),
		"gitLabOrganizationID": gitLabOrganizationID,
	}

	log.WithFields(f).Debugf("updating gitlab org auth")
	authInfoEncrypted, err := gitlabApi.EncryptAuthInfo(oauthResp, s.gitLabApp)
	if err != nil {
		return fmt.Errorf("encrypt failed : %v", err)
	}

	gitLabOrgModel, err := s.GetGitLabOrganizationByID(ctx, gitLabOrganizationID)
	if err != nil {
		return fmt.Errorf("gitlab organization lookup error: %+v", err)
	}

	// Get a reference to the GitLab client
	gitLabClient, err := gitlabApi.NewGitlabOauthClientFromAccessToken(oauthResp.AccessToken)
	if err != nil {
		return fmt.Errorf("initializing gitlab client : %v", err)
	}

	// Query the groups list
	groupsWithMaintainerPerms, groupListErr := gitlabApi.GetGroupsListAll(ctx, gitLabClient, goGitLab.MaintainerPermissions)
	if groupListErr != nil {
		return groupListErr
	}

	for _, g := range groupsWithMaintainerPerms {
		// If we have an external group ID or a full path...
		if (gitLabOrgModel.ExternalGroupID > 0 && g.ID == gitLabOrgModel.ExternalGroupID) ||
			(gitLabOrgModel.OrganizationFullPath != "" && g.FullPath == gitLabOrgModel.OrganizationFullPath) {

			updateGitLabOrgErr := s.repo.UpdateGitLabOrganizationAuth(ctx, gitLabOrganizationID, g.ID, authExpiryTime, authInfoEncrypted, g.Name, g.FullPath, g.WebURL)
			if updateGitLabOrgErr != nil {
				return updateGitLabOrgErr
			}

			log.WithFields(f).Debugf("fetching updated GitLab group/organization record which should now have all the details")
			updatedOrgDBModel, getErr := s.repo.GetGitLabOrganization(ctx, gitLabOrganizationID)
			if getErr != nil {
				return getErr
			}
			if updatedOrgDBModel == nil {
				return fmt.Errorf("gitlab organization not found: %s", gitLabOrganizationID)
			}

			log.WithFields(f).Debugf("adding GitLab repositories for this group/organization")
			_, err = s.v2GitRepoService.GitLabAddRepositoriesByApp(ctx, updatedOrgDBModel)
			if err != nil {
				return err
			}

			return nil
		}
	}

	msg := ""
	if gitLabOrgModel.ExternalGroupID > 0 {
		msg = fmt.Sprintf("external ID: %d", gitLabOrgModel.ExternalGroupID)
	} else if gitLabOrgModel.OrganizationFullPath != "" {
		msg = fmt.Sprintf("full path: '%s'", gitLabOrgModel.OrganizationFullPath)
	}

	return fmt.Errorf("unable to locate the provided GitLab group by %s using the provided permissions - discovered %d groups where user has maintainer or above permissions",
		msg, len(groupsWithMaintainerPerms))
}

// UpdateGitLabOrganization updates the GitLab organization
func (s *Service) UpdateGitLabOrganization(ctx context.Context, input *common.GitLabAddOrganization) error {
	// check if valid cla group id is passed
	if input.AutoEnabledClaGroupID != "" {
		if _, err := s.claGroupRepository.GetCLAGroupNameByID(ctx, input.AutoEnabledClaGroupID); err != nil {
			return err
		}
	}

	return s.repo.UpdateGitLabOrganization(ctx, input, true)
}

// DeleteGitLabOrganizationByFullPath deletes the specified GitLab organization by full path
func (s *Service) DeleteGitLabOrganizationByFullPath(ctx context.Context, projectSFID string, gitLabOrgFullPath string) error {
	f := logrus.Fields{
		"functionName":      "v2.gitlab_organizations.service.DeleteGitLabOrganizationByFullPath",
		utils.XREQUESTID:    ctx.Value(utils.XREQUESTID),
		"projectSFID":       projectSFID,
		"gitLabOrgFullPath": gitLabOrgFullPath,
	}

	// Check for enabled repos...
	repoList, getRepListErr := s.v2GitRepoService.GitLabGetRepositoriesByProjectSFID(ctx, projectSFID)
	if getRepListErr != nil {
		// If nothing to delete...
		if _, ok := getRepListErr.(*utils.GitLabRepositoryNotFound); ok {
			log.WithFields(f).Debugf("no repositories found under GitLab group/organization: %s", gitLabOrgFullPath)
		} else {
			return getRepListErr
		}
	}

	// Check to see if we still have enabled repos belonging to this GitLab organization/group
	var enabledRepoList []string
	if repoList != nil && len(repoList.List) > 0 {
		for _, repo := range repoList.List {
			if strings.HasPrefix(repo.RepositoryName, gitLabOrgFullPath) && repo.Enabled {
				enabledRepoList = append(enabledRepoList, repo.RepositoryName)
			}
		}
	}

	if len(enabledRepoList) > 0 {
		return fmt.Errorf("the following repositories are still enabled under the GitLab Group/Organization: %s - %s", gitLabOrgFullPath, strings.Join(enabledRepoList, ","))
	}

	// First delete the GitLab project/repos
	log.WithFields(f).Debugf("deleting GitLab repos under group: %s", gitLabOrgFullPath)
	repoDeleteErr := s.v2GitRepoService.GitLabDeleteRepositories(ctx, gitLabOrgFullPath)
	if repoDeleteErr != nil {
		log.WithFields(f).WithError(repoDeleteErr).Warnf("problem deleting GitLab repos under group: %s", gitLabOrgFullPath)
		return repoDeleteErr
	}

	return s.repo.DeleteGitLabOrganizationByFullPath(ctx, projectSFID, gitLabOrgFullPath)
}

// InitiateSignRequest initiates sign request and returns easy cla redirect url
func (s *Service) InitiateSignRequest(ctx context.Context, req *http.Request, gitlabClient *goGitLab.Client, repositoryID, mergeRequestID, originURL, contributorBaseURL string, eventService events.Service) (*string, error) {
	f := logrus.Fields{
		"functionName":   "v2.gitlab_organizations.service.InitiateSignRequest",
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
	gitlabRepo, err := s.v2GitRepoService.GitLabGetRepositoryByExternalID(ctx, int64(repoIDInt))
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

	log.WithFields(f).Debugf("active signature metadata: %+v", storeValue)

	json_data, err := json.Marshal(storeValue)
	if err != nil {
		msg := fmt.Sprintf("unable to marshall storeValue object: %+v", storeValue)
		log.WithFields(f).Warn(msg)
		return nil, err
	}
	expire := time.Now().AddDate(0, 0, 1).Unix()
	log.WithFields(f).Debugf("setting expiry for active signature data to : %d", expire)
	log.WithFields(f).Debugf("json data: %s", string(json_data))

	activeSigErr := s.storeRepo.SetActiveSignatureMetaData(ctx, key, expire, string(json_data))
	if activeSigErr != nil {
		log.WithFields(f).WithError(err).Warn("unable to save signature metadata")
		return nil, activeSigErr
	}

	params := "redirect=" + url.QueryEscape(originURL)
	consoleURL := fmt.Sprintf("https://%s/#/cla/project/%s/user/%s?%s", contributorBaseURL, gitlabRepo.RepositoryClaGroupID, claUser.UserID, params)
	consoleReq, err := http.NewRequestWithContext(ctx, http.MethodGet, consoleURL, nil)
	if err != nil {
		log.WithFields(f).WithError(err).Warnf("unable to build the console request for : %s", consoleURL)
		return nil, err
	}
	consoleResp, err := http.DefaultClient.Do(consoleReq)
	if err != nil {
		msg := fmt.Sprintf("unable to redirect to : %s , error: %+v ", consoleURL, err)
		log.WithFields(f).Warn(msg)
		return nil, err
	}
	if closeErr := consoleResp.Body.Close(); closeErr != nil {
		log.WithFields(f).WithError(closeErr).Debug("unable to close the console response body")
	}
	var signatureID string
	icla, signErr := s.signatureRepo.GetIndividualSignature(ctx, gitlabRepo.RepositoryClaGroupID, claUser.UserID, aws.Bool(false), aws.Bool(true))
	if signErr != nil {
		log.WithFields(f).WithError(signErr).Warnf("problem checking for ICLA signature for user: %s", claUser.UserID)
	}
	if icla != nil && icla.SignatureID != "" {
		log.WithFields(f).Infof("loaded individual signature id: %s for claGroupID: %s and UserID: %s", icla.SignatureID, gitlabRepo.RepositoryClaGroupID, claUser.UserID)
		signatureID = icla.SignatureID
	} else {
		log.WithFields(f).Debugf("ICLA signature check failed for user: %+v on project: %s - ICLA not signed", claUser, gitlabRepo.RepositoryClaGroupID)
		if claUser.CompanyID == "" {
			log.WithFields(f).Debugf("user does not have association with any company, can't confirm employee acknoledgement")
			return &consoleURL, nil
		}

		companyID := claUser.CompanyID
		companyModel, companyErr := s.companyRepository.GetCompany(ctx, companyID)
		if companyErr != nil {
			msg := fmt.Sprintf("can't load company record: %s for user: %s (%s), error: %v", companyID, claUser.Username, claUser.UserID, companyErr)
			log.WithFields(f).Errorf("%s", msg)
			return &consoleURL, nil
		}

		// Sanctions gate: do not activate a corporate signature for a sanctioned company.
		if companyModel != nil && companyModel.IsSanctioned {
			log.WithFields(f).Warnf("company %s is sanctioned (origin=%q); not activating signature for GitLab user %s", companyID, companyModel.SanctionOrigin, claUser.UserID)
			return &consoleURL, nil
		}

		corporateSignature, sigErr := s.signatureRepo.GetCorporateSignature(ctx, gitlabRepo.RepositoryClaGroupID, companyID, aws.Bool(false), aws.Bool(true))
		if sigErr != nil {
			msg := fmt.Sprintf("can't load company signature record for company: %s for user : %s (%s), error : %v", companyID, claUser.Username, claUser.UserID, sigErr)
			log.WithFields(f).Errorf("%s", msg)
			return &consoleURL, nil
		}

		if corporateSignature == nil {
			msg := fmt.Sprintf("no corporate signature (CCLA) record found for company : %s ", companyID)
			log.WithFields(f).Errorf("%s", msg)
			return &consoleURL, nil
		}
		log.WithFields(f).Debugf("loaded corporate signature id: %s for claGroupID: %s and companyID: %s", corporateSignature.SignatureID, gitlabRepo.RepositoryClaGroupID, companyID)
		signatureID = corporateSignature.SignatureID
	}
	err = s.signatureRepo.ActivateSignature(ctx, signatureID)
	if err != nil {
		msg := fmt.Sprintf("found error on Activate Signature error : %s", err.Error())
		log.WithFields(f).Errorf("%s", msg)
	}
	return &consoleURL, nil
}

func (s *Service) refreshGitLabUserName(ctx context.Context, claUser *models.User, gitlabUser *goGitLab.User) *models.User {
	if claUser == nil || gitlabUser == nil || gitlabUser.Name == "" || claUser.Username == gitlabUser.Name {
		return claUser
	}

	updatedUser, err := s.userService.UpdateUser(claUser.UserID, map[string]interface{}{
		"user_name":     gitlabUser.Name,
		"date_modified": time.Now().UTC().Format(time.RFC3339),
	})
	if err != nil {
		log.WithFields(logrus.Fields{
			"functionName":   "v2.gitlab_organizations.service.refreshGitLabUserName",
			utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
			"userID":         claUser.UserID,
			"gitlabUserID":   gitlabUser.ID,
		}).WithError(err).Warn("unable to refresh stored GitLab user_name")
		return claUser
	}

	return updatedUser
}

func (s *Service) getOrCreateUser(ctx context.Context, gitlabClient *goGitLab.Client, eventsService events.Service) (*models.User, error) {

	f := logrus.Fields{
		"functionName": "v2.gitlab_sign.service.getOrCreateUser",
	}

	gitlabUser, _, err := gitlabClient.Users.CurrentUser()
	if err != nil {
		log.WithFields(f).Debugf("getting gitlab current user for failed : %v ", err)
		return nil, err
	}

	claUser, err := s.userService.GetUserByGitlabID(gitlabUser.ID)
	if err != nil {
		log.WithFields(f).Debugf("unable to get CLA user by github ID: %d , error: %+v ", gitlabUser.ID, err)
		log.WithFields(f).Infof("creating user record for gitlab user : %+v ", gitlabUser)
		user := &models.User{
			GitlabID:       fmt.Sprintf("%d", gitlabUser.ID),
			GitlabUsername: gitlabUser.Username,
			Emails:         []string{gitlabUser.Email},
			Username:       gitlabUser.Name,
		}

		var userErr error
		claUser, userErr = s.userService.CreateUser(user, nil)
		if userErr != nil {
			log.WithFields(f).WithError(userErr).Warnf("unable to create user with details : %+v", user)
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
	return s.refreshGitLabUserName(ctx, claUser, gitlabUser), nil
}

func buildInstallationURL(gitlabOrgID string, authStateNonce string) *strfmt.URI {
	base := "https://gitlab.com/oauth/authorize"
	c := config.GetConfig()
	state := fmt.Sprintf("%s:%s", gitlabOrgID, authStateNonce)

	params := url.Values{}
	params.Add("client_id", c.Gitlab.AppClientID)
	params.Add("redirect_uri", c.Gitlab.RedirectURI)
	//params.Add("redirect_uri", "http://localhost:8080/v4/gitlab/oauth/callback")
	params.Add("response_type", "code")
	params.Add("state", state)
	params.Add("scope", "api read_user read_api read_repository write_repository email")

	installationURL := strfmt.URI(base + "?" + params.Encode())
	return &installationURL
}

func toGitLabProjectResponse(gitLabListRepos *v2Models.GitlabRepositoriesList) []*v2Models.GitlabProjectRepository {
	f := logrus.Fields{
		"functionName": "v2.gitlab_organizations.service.toGitLabProjectResponse",
	}

	if gitLabListRepos == nil {
		return []*v2Models.GitlabProjectRepository{}
	}

	var repoList []*v2Models.GitlabProjectRepository
	for _, repo := range gitLabListRepos.List {
		parentProjectSFID, err := projectService.GetClient().GetParentProject(repo.RepositoryProjectSfid)
		if err != nil {
			log.WithFields(f).Warnf("unable to lookup project parent SFID using SFID: %s", repo.RepositoryProjectSfid)
		}

		repoList = append(repoList, &v2Models.GitlabProjectRepository{
			ClaGroupID: repo.RepositoryClaGroupID,
			//ConnectionStatus:   "", // set via another function
			Enabled:            repo.Enabled,
			ParentProjectID:    parentProjectSFID,
			ProjectID:          repo.RepositoryProjectSfid,
			RepositoryGitlabID: repo.RepositoryExternalID,
			RepositoryID:       repo.RepositoryID,
			RepositoryName:     repo.RepositoryName,
			RepositoryFullPath: repo.RepositoryFullPath,
			RepositoryURL:      repo.RepositoryURL,
		})
	}

	return repoList
}

// updateRepositoryStatus is a helper function to set/add the repository connection status
func (s *Service) updateRepositoryStatus(glClient *goGitLab.Client, gitLabProjectRepos []*v2Models.GitlabProjectRepository) []*v2Models.GitlabProjectRepository {
	f := logrus.Fields{
		"functionName": "v2.gitlab_organizations.service.updateRepositoryStatus",
	}

	if gitLabProjectRepos == nil {
		return []*v2Models.GitlabProjectRepository{}
	}

	type responseChannelModel struct {
		RepositoryExternalID int64
		ConnectionStatus     string
		Error                error
	}
	// A channel for the responses from the go routines
	responseChannel := make(chan responseChannelModel)

	opts := &goGitLab.GetProjectOptions{}
	for _, repo := range gitLabProjectRepos {
		// Create a go routine to this concurrently
		go func(glClient *goGitLab.Client, repo *v2Models.GitlabProjectRepository) {
			projectModel, resp, lookupErr := glClient.Projects.GetProject(int(repo.RepositoryGitlabID), opts) // OK to convert int64 to int as it is the ID and probably should be typed as a int anyway
			if lookupErr != nil {
				log.WithFields(f).WithError(lookupErr).Warnf("problem loading GitLab project by external ID: %d, error: %v", repo.RepositoryGitlabID, lookupErr)
				repo.ConnectionStatus = utils.ConnectionFailure
				responseChannel <- responseChannelModel{
					RepositoryExternalID: repo.RepositoryGitlabID,
					ConnectionStatus:     utils.ConnectionFailure,
					Error:                lookupErr,
				}
				return
			}
			if resp.StatusCode < 200 || resp.StatusCode > 299 {
				responseBody, readErr := io.ReadAll(resp.Body)
				if readErr != nil {
					log.WithFields(f).WithError(lookupErr).Warnf("problem loading GitLab project by external ID: %d, error: %v", repo.RepositoryGitlabID, readErr)
					responseChannel <- responseChannelModel{
						RepositoryExternalID: repo.RepositoryGitlabID,
						ConnectionStatus:     utils.ConnectionFailure,
						Error:                readErr,
					}
					return
				}
				msg := fmt.Sprintf("problem loading GitLab project by external ID: %d, response code: %d, body: %s", repo.RepositoryGitlabID, resp.StatusCode, responseBody)
				log.WithFields(f).Warnf("%s", msg)
				responseChannel <- responseChannelModel{
					RepositoryExternalID: repo.RepositoryGitlabID,
					ConnectionStatus:     utils.ConnectionFailure,
					Error:                errors.New(msg),
				}
				return
			}

			log.WithFields(f).Debugf("connected to project/repo: %s", projectModel.PathWithNamespace)
			responseChannel <- responseChannelModel{
				RepositoryExternalID: repo.RepositoryGitlabID,
				ConnectionStatus:     utils.Connected,
				Error:                nil,
			}
		}(glClient, repo)
	}

	for i := 0; i < len(gitLabProjectRepos); i++ {
		resp := <-responseChannel
		// Find the matching repo for this response
		for _, repo := range gitLabProjectRepos {
			if repo.RepositoryGitlabID == resp.RepositoryExternalID {
				repo.ConnectionStatus = resp.ConnectionStatus
			}
		}
		if resp.Error != nil {
			log.WithFields(f).Warnf("problem connecting to GitLab repoistory, error: %+v", resp.Error)
		}
	}

	return gitLabProjectRepos
}
