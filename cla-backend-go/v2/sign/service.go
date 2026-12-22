// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package sign

import (
	"context"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-openapi/strfmt"
	"github.com/gofrs/uuid"
	"github.com/linuxfoundation/easycla/cla-backend-go/emails"
	"github.com/linuxfoundation/easycla/cla-backend-go/events"
	"github.com/linuxfoundation/easycla/cla-backend-go/gerrits"
	"github.com/linuxfoundation/easycla/cla-backend-go/github"
	"github.com/linuxfoundation/easycla/cla-backend-go/github_organizations"
	"github.com/linuxfoundation/easycla/cla-backend-go/project/common"
	"github.com/linuxfoundation/easycla/cla-backend-go/projects_cla_groups"
	"github.com/linuxfoundation/easycla/cla-backend-go/repositories"
	"github.com/linuxfoundation/easycla/cla-backend-go/signatures"
	"github.com/linuxfoundation/easycla/cla-backend-go/sss"
	"github.com/linuxfoundation/easycla/cla-backend-go/users"
	"github.com/linuxfoundation/easycla/cla-backend-go/v2/cla_groups"
	gitlab_activity "github.com/linuxfoundation/easycla/cla-backend-go/v2/gitlab-activity"
	"github.com/linuxfoundation/easycla/cla-backend-go/v2/gitlab_organizations"
	"github.com/linuxfoundation/easycla/cla-backend-go/v2/store"

	"github.com/sirupsen/logrus"

	acsService "github.com/linuxfoundation/easycla/cla-backend-go/v2/acs-service"
	"github.com/linuxfoundation/easycla/cla-backend-go/v2/organization-service/client/organizations"

	sigs "github.com/linuxfoundation/easycla/cla-backend-go/gen/v1/restapi/operations/signatures"
	organizationService "github.com/linuxfoundation/easycla/cla-backend-go/v2/organization-service"
	orgModels "github.com/linuxfoundation/easycla/cla-backend-go/v2/organization-service/models"

	memberService "github.com/linuxfoundation/easycla/cla-backend-go/v2/member-service"
	projectService "github.com/linuxfoundation/easycla/cla-backend-go/v2/project-service"
	userService "github.com/linuxfoundation/easycla/cla-backend-go/v2/user-service"

	log "github.com/linuxfoundation/easycla/cla-backend-go/logging"

	"github.com/linuxfoundation/easycla/cla-backend-go/company"
	v1Models "github.com/linuxfoundation/easycla/cla-backend-go/gen/v1/models"
	"github.com/linuxfoundation/easycla/cla-backend-go/gen/v2/models"
	gitlab_api "github.com/linuxfoundation/easycla/cla-backend-go/gitlab_api"
	"github.com/linuxfoundation/easycla/cla-backend-go/utils"
)

// constants
const (
	DontLoadRepoDetails    = false
	DocSignFalse           = "false"
	DocusignCompleted      = "Completed"
	complianceCacheTTL     = 5 * time.Minute
	maxComplianceCacheSize = 1000
	sanctionOriginSSS      = "sss"
)

// errors
var (
	ErrCCLANotEnabled        = errors.New("corporate license agreement is not enabled with this project")
	ErrTemplateNotConfigured = errors.New("cla template not configured for this project")
	ErrCLAGroupRequired      = errors.New("cla_group_id is required")
	ErrCLAGroupMismatch      = errors.New("cla_group_id does not match the project's signing CLA group")
	ErrNotInOrg              error
	ErrIclaInvalidated       = errors.New("an individual CLA for this CLA Group was invalidated by an administrator - signing a new individual CLA for this CLA Group is not permitted")
)

// ProjectRepo contains project repo methods
type ProjectRepo interface {
	GetCLAGroupByID(ctx context.Context, claGroupID string, loadRepoDetails bool) (*v1Models.ClaGroup, error)
}

// Service interface defines the sign service methods
type Service interface {
	SetMemberServiceClient(client *memberService.Client)
	VoidEnvelope(ctx context.Context, envelopeID, message string) error
	PrepareSignRequest(ctx context.Context, signRequest *DocuSignEnvelopeRequest) (*DocusignEnvelopeResponse, error)
	GetSignURL(email, recipientID, userName, clientUserId, envelopeID, returnURL string) (string, error)
	createEnvelope(ctx context.Context, payload *DocuSignEnvelopeRequest) (string, error)
	addDocumentToEnvelope(ctx context.Context, envelopeID, documentName string, document []byte) error
	GetSignedDocument(ctx context.Context, envelopeID, documentID string) ([]byte, error)
	GetEnvelopeDocuments(ctx context.Context, envelopeID string) ([]DocuSignDocument, error)

	ClearCaches(ctx context.Context) (*models.ClearCacheOutput, error)
	RequestCorporateSignature(ctx context.Context, lfUsername string, authorizationHeader string, input *models.CorporateSignatureInput) (*models.CorporateSignatureOutput, error)
	RequestCorporateSignatureForCLAGroup(ctx context.Context, lfUsername string, authorizationHeader string, input *models.CorporateSignatureInput, expectedCLAGroupID string) (*models.CorporateSignatureOutput, error)
	RequestIndividualSignature(ctx context.Context, input *models.IndividualSignatureInput, preferredEmail string) (*models.IndividualSignatureOutput, error)
	RequestIndividualSignatureGerrit(ctx context.Context, input *models.IndividualSignatureInput) (*models.IndividualSignatureOutput, error)
	SignedIndividualCallbackGithub(ctx context.Context, payload []byte, installationID, changeRequestID, repositoryID string) error
	SignedIndividualCallbackGitlab(ctx context.Context, payload []byte, userID, organizationID, repositoryID, mergeRequestID string) error
	SignedIndividualCallbackGerrit(ctx context.Context, payload []byte, userID string) error
	SignedIndividualCallbackSelfServe(ctx context.Context, payload []byte, userID string) error
	SignedCorporateCallback(ctx context.Context, payload []byte, companyID, projectID string) error
	GetUserActiveSignature(ctx context.Context, userID string) (*models.UserActiveSignature, error)
}

// service
type service struct {
	ClaV4ApiURL           string
	ClaV1ApiURL           string
	companyRepo           company.IRepository
	projectRepo           ProjectRepo
	projectClaGroupsRepo  projects_cla_groups.Repository
	companyService        company.IService
	claGroupService       cla_groups.Service
	docsignPrivateKey     string
	userService           users.Service
	signatureService      signatures.SignatureService
	storeRepository       store.Repository
	repositoryService     repositories.Service
	githubOrgService      github_organizations.Service
	gitlabOrgService      gitlab_organizations.ServiceInterface
	claLandingPage        string
	claLogoURL            string
	emailTemplateService  emails.EmailTemplateService
	eventsService         events.Service
	gitlabActivityService gitlab_activity.Service
	gitlabApp             *gitlab_api.App
	gerritService         gerrits.Service
	sssClient             *sss.Client
	memberClient          *memberService.Client
	sssRequired           bool
	sssEnabled            bool
	complianceCache       map[string]complianceCacheEntry
	complianceCacheMu     *sync.Mutex
}

type complianceCacheEntry struct {
	sanctioned bool
	expiresAt  time.Time
}

// NewService returns an instance of v2 project service
func NewService(apiURL, v1API string, compRepo company.IRepository, projectRepo ProjectRepo, pcgRepo projects_cla_groups.Repository, compService company.IService, claGroupService cla_groups.Service, docsignPrivateKey string, userService users.Service, signatureService signatures.SignatureService, storeRepository store.Repository,
	repositoryService repositories.Service, githubOrgService github_organizations.Service, gitlabOrgService gitlab_organizations.ServiceInterface, claLandingPage string, claLogoURL string, emailTemplateService emails.EmailTemplateService, eventsService events.Service, gitlabActivityService gitlab_activity.Service, gitlabApp *gitlab_api.App,
	gerritService gerrits.Service, sssClient *sss.Client, sssRequired bool, sssEnabled bool) Service {
	return &service{
		ClaV4ApiURL:           apiURL,
		ClaV1ApiURL:           v1API,
		companyRepo:           compRepo,
		projectRepo:           projectRepo,
		projectClaGroupsRepo:  pcgRepo,
		companyService:        compService,
		claGroupService:       claGroupService,
		docsignPrivateKey:     docsignPrivateKey,
		userService:           userService,
		signatureService:      signatureService,
		storeRepository:       storeRepository,
		githubOrgService:      githubOrgService,
		gitlabOrgService:      gitlabOrgService,
		repositoryService:     repositoryService,
		claLandingPage:        claLandingPage,
		claLogoURL:            claLogoURL,
		emailTemplateService:  emailTemplateService,
		gitlabActivityService: gitlabActivityService,
		gitlabApp:             gitlabApp,
		gerritService:         gerritService,
		eventsService:         eventsService,
		sssClient:             sssClient,
		sssRequired:           sssRequired,
		sssEnabled:            sssEnabled,
		complianceCache:       make(map[string]complianceCacheEntry),
		complianceCacheMu:     &sync.Mutex{},
	}
}

type requestCorporateSignatureInput struct {
	ProjectID         string `json:"project_id,omitempty"`
	CompanyID         string `json:"company_id,omitempty"`
	SendAsEmail       bool   `json:"send_as_email,omitempty"`
	SigningEntityName string `json:"signing_entity_name,omitempty"`
	AuthorityName     string `json:"authority_name,omitempty"`
	AuthorityEmail    string `json:"authority_email,omitempty"`
	ReturnURL         string `json:"return_url,omitempty"`
}

func validateCorporateSignatureInput(input *models.CorporateSignatureInput) error {
	if input.SendAsEmail {
		log.Debug("input.AuthorityName validation")
		if strings.TrimSpace(input.AuthorityName) == "" {
			log.Warn("error in input.AuthorityName ")
			return errors.New("require authority_name")
		}
		if input.AuthorityEmail == "" {
			return errors.New("require authority_email")
		}
	} else {
		if input.ReturnURL.String() == "" {
			return errors.New("require return_url")
		}
	}
	if input.ProjectSfid == nil || *input.ProjectSfid == "" {
		return errors.New("require project_sfid")
	}
	if input.CompanySfid == nil || *input.CompanySfid == "" {
		return errors.New("require company_sfid")
	}
	return nil
}

func (s *service) ClearCaches(ctx context.Context) (*models.ClearCacheOutput, error) {
	f := logrus.Fields{
		"functionName":   "sign.ClearCaches",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
	}
	log.WithFields(f).Debug("clearing caches...")
	github.ClearCaches()
	return &models.ClearCacheOutput{
		Status: "OK",
	}, nil
}

func (s *service) RequestCorporateSignature(ctx context.Context, lfUsername string, authorizationHeader string, input *models.CorporateSignatureInput) (*models.CorporateSignatureOutput, error) {
	return s.requestCorporateSignatureWithExpectedCLAGroup(ctx, lfUsername, authorizationHeader, input, "")
}

// RequestCorporateSignatureForCLAGroup binds a Self Serve request to the selected group while
// retaining the console's project-resolution rules. The legacy entrypoint has no such expectation.
func (s *service) RequestCorporateSignatureForCLAGroup(ctx context.Context, lfUsername string, authorizationHeader string, input *models.CorporateSignatureInput, expectedCLAGroupID string) (*models.CorporateSignatureOutput, error) {
	expectedCLAGroupID = strings.TrimSpace(expectedCLAGroupID)
	if expectedCLAGroupID == "" {
		log.WithFields(logrus.Fields{
			"functionName":   "sign.RequestCorporateSignatureForCLAGroup",
			utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		}).Warn(ErrCLAGroupRequired.Error())
		return nil, ErrCLAGroupRequired
	}
	return s.requestCorporateSignatureWithExpectedCLAGroup(ctx, lfUsername, authorizationHeader, input, expectedCLAGroupID)
}

func (s *service) requestCorporateSignatureWithExpectedCLAGroup(ctx context.Context, lfUsername string, authorizationHeader string, input *models.CorporateSignatureInput, expectedCLAGroupID string) (*models.CorporateSignatureOutput, error) { // nolint
	f := logrus.Fields{
		"functionName":       "sign.RequestCorporateSignature",
		utils.XREQUESTID:     ctx.Value(utils.XREQUESTID),
		"lfUsername":         lfUsername,
		"projectSFID":        input.ProjectSfid,
		"companySFID":        input.CompanySfid,
		"signingEntityName":  input.SigningEntityName,
		"sendAsEmail":        input.SendAsEmail,
		"returnURL":          input.ReturnURL,
		"expectedCLAGroupID": expectedCLAGroupID,
	}

	/**
		1. Ensure Company Exists
		2. Ensure this is a valid project
	**/

	usc := userService.GetClient()

	log.WithFields(f).Debug("validating input parameters...")
	err := validateCorporateSignatureInput(input)
	if err != nil {
		log.WithFields(f).WithError(err).Warn("unable to validat corporate signature input")
		return nil, err
	}

	// 1. Resolve the company: the persisted row, or a transient (not yet persisted) model backed by the
	// platform organization when this is the organization's first CCLA - the row is created later, inside
	// requestCorporateSignature, only after every validation passed (#2751)
	comp, err := ResolveSigningCompanyForCLAGroup(ctx, s.companyRepo, utils.StringValue(input.CompanySfid), input.SigningEntityName, expectedCLAGroupID)
	if err != nil {
		log.WithFields(f).WithError(err).Warn("unable to resolve the signing company")
		return nil, err
	}

	// 1.5 Check if company is sanctioned
	if comp == nil {
		if input.CompanySfid != nil {
			return nil, fmt.Errorf("company not found for SFID %s", *input.CompanySfid)
		}
		return nil, fmt.Errorf("company not found")
	}

	wasSanctioned := comp.IsSanctioned
	sanctioned, sanctionErr := s.checkCompanyCompliance(ctx, comp)
	if sanctionErr != nil {
		log.WithFields(f).WithError(sanctionErr).Error("failed to check company compliance")
		return nil, sanctionErr
	}
	if sanctioned {
		if !wasSanctioned {
			s.logCompanySanctionedEvent(ctx, comp, nil, lfUsername)
		}
		sanctionedErr := &utils.SanctionedCompanyError{
			CompanyID:   comp.CompanyID,
			CompanySFID: comp.CompanyExternalID,
			CompanyName: comp.CompanyName,
			Guidance:    utils.CompanySanctionedSigningGuidance,
		}
		if sanctionedErr.CompanySFID == "" {
			sanctionedErr.CompanySFID = utils.StringValue(input.CompanySfid)
		}
		if sanctionedErr.CompanyName == "" {
			sanctionedErr.CompanyName = sanctionedErr.CompanySFID
		}
		log.WithFields(f).WithError(sanctionedErr).Error("company requires further review for trade compliance")
		return nil, sanctionedErr
	}

	// 2. Ensure this is a valid project
	psc := projectService.GetClient()
	log.WithFields(f).Debug("looking up project by SFID...")
	project, err := psc.GetProject(utils.StringValue(input.ProjectSfid))
	if err != nil {
		log.WithFields(f).WithError(err).Warn("unable to fetch project SFID")
		return nil, err
	}

	var claGroupID string
	if !utils.IsProjectHaveParent(project) || utils.IsProjectHasRootParent(project) || utils.GetProjectParentSFID(project) == "" {
		// this is root project
		cgmlist, perr := s.projectClaGroupsRepo.GetProjectsIdsForFoundation(ctx, utils.StringValue(input.ProjectSfid))
		if perr != nil {
			log.WithFields(f).WithError(perr).Warn("unable to lookup other projects associated with this project SFID")
			return nil, perr
		}
		if len(cgmlist) == 0 {
			// no cla group is link with root_project
			return nil, projects_cla_groups.ErrProjectNotAssociatedWithClaGroup
		}
		claGroups := utils.NewStringSet()
		for _, cg := range cgmlist {
			// ensure that cla group for project is a foundation level cla group
			if cg.ProjectSFID != utils.StringValue(input.ProjectSfid) {
				continue
			}
			claGroup, claGroupErr := s.claGroupService.GetCLAGroup(ctx, cg.ClaGroupID)
			if claGroupErr != nil {
				log.WithFields(f).WithError(claGroupErr).Warn("unable to lookup cla group")
				return nil, claGroupErr
			}

			if claGroup != nil {
				claGroups.Add(cg.ClaGroupID)
			}
		}

		if claGroups.Length() > 1 {
			// multiple cla group are linked with root_project
			// so we can not determine which cla-group to use
			return nil, errors.New("invalid project_sfid. multiple cla-groups are associated with this project_sfid")
		}
		if claGroups.Length() == 0 {
			if expectedCLAGroupID != "" {
				log.WithFields(f).Warn(ErrCLAGroupMismatch.Error())
				return nil, ErrCLAGroupMismatch
			}
			return nil, projects_cla_groups.ErrProjectNotAssociatedWithClaGroup
		}
		claGroupID = (claGroups.List())[0]

	} else {
		cgm, perr := s.projectClaGroupsRepo.GetClaGroupIDForProject(ctx, utils.StringValue(input.ProjectSfid))
		if perr != nil {
			log.WithFields(f).WithError(perr).Warn("unable to lookup CLA Group ID for this project SFID")
			return nil, perr
		}
		if expectedCLAGroupID != "" && cgm == nil {
			log.WithFields(f).Warn(projects_cla_groups.ErrProjectNotAssociatedWithClaGroup.Error())
			return nil, projects_cla_groups.ErrProjectNotAssociatedWithClaGroup
		}
		claGroupID = cgm.ClaGroupID
	}

	f["claGroupID"] = claGroupID
	// Validate this resolution, not only the wrapper's earlier lookup: a mapping can change
	// between the two reads. Everything below must use the group checked here.
	if expectedCLAGroupID != "" && claGroupID != expectedCLAGroupID {
		log.WithFields(f).Warn(ErrCLAGroupMismatch.Error())
		return nil, ErrCLAGroupMismatch
	}
	log.WithFields(f).Debug("loading CLA Group by ID...")
	proj, err := s.projectRepo.GetCLAGroupByID(ctx, claGroupID, DontLoadRepoDetails)
	if err != nil {
		log.WithFields(f).WithError(err).Warn("unable to lookup CLA Group by CLA Group ID")
		return nil, err
	}
	if expectedCLAGroupID != "" {
		if proj == nil {
			log.WithFields(f).Warn(projects_cla_groups.ErrCLAGroupDoesNotExist.Error())
			return nil, projects_cla_groups.ErrCLAGroupDoesNotExist
		}
		if proj.ProjectID != expectedCLAGroupID {
			log.WithFields(f).WithField("resolvedCLAGroupID", proj.ProjectID).Warn(ErrCLAGroupMismatch.Error())
			return nil, ErrCLAGroupMismatch
		}
	}
	if !proj.ProjectCCLAEnabled {
		log.WithFields(f).Warn("unable to request corporate signature - CCLA is not enabled for this CLA Group")
		return nil, ErrCCLANotEnabled
	}
	if len(proj.ProjectCorporateDocuments) == 0 {
		log.WithFields(f).Warn("unable to request corporate signature - missing corporate documents in the CLA Group configuration")
		return nil, ErrTemplateNotConfigured
	}

	var currentUserEmail string
	log.WithFields(f).Debugf("Loading user by username: %s...", lfUsername)
	userModel, userErr := usc.GetUserByUsername(lfUsername)
	if userErr != nil {
		return nil, userErr
	}

	if userModel != nil {
		for _, email := range userModel.Emails {
			if email != nil && *email.IsPrimary {
				currentUserEmail = *email.EmailAddress
			}
		}
	}

	// Email flow
	var authoritySignatoryGranted, directSignatoryGranted bool
	var directGrant *acsService.OrgGrant
	if acsService.DirectCLARolesEnabled() {
		signatoryEmail := currentUserEmail
		if input.SendAsEmail {
			signatoryEmail = input.AuthorityEmail.String()
		}
		directGrant, err = prepareDirectUserForSigningFn(ctx, signatoryEmail, utils.StringValue(input.CompanySfid), utils.StringValue(input.ProjectSfid))
		if err != nil {
			log.WithFields(f).WithError(err).Warn("unable to assign the signatory's ACS grant")
			return nil, err
		}
	} else if input.SendAsEmail {
		log.WithFields(f).Debug("Sending request as an email to the authority...")
		// this would be used only in case of cla-signatory
		authoritySignatoryGranted, err = prepareUserForSigningFn(ctx, input.AuthorityEmail.String(), utils.StringValue(input.CompanySfid), utils.StringValue(input.ProjectSfid), input.SigningEntityName)
		if err != nil {
			// Ignore conflict - role has already been assigned
			if _, ok := err.(*organizations.CreateOrgUsrRoleScopesConflict); !ok {
				return nil, err
			}
		}
	} else {
		// Direct to DocuSign flow...

		directSignatoryGranted, err = prepareUserForSigningFn(ctx, currentUserEmail, utils.StringValue(input.CompanySfid), utils.StringValue(input.ProjectSfid), input.SigningEntityName)
		if err != nil {
			// Ignore conflict - role has already been assigned
			if _, ok := err.(*organizations.CreateOrgUsrRoleScopesConflict); !ok {
				return nil, err
			}

			log.WithFields(f).Debug("User already has role assigned")
		}
	}

	signature, err := s.requestCorporateSignature(ctx, s.ClaV4ApiURL, &requestCorporateSignatureInput{
		ProjectID:         proj.ProjectID,
		CompanyID:         comp.CompanyID,
		SigningEntityName: input.SigningEntityName,
		SendAsEmail:       input.SendAsEmail,
		AuthorityName:     input.AuthorityName,
		AuthorityEmail:    input.AuthorityEmail.String(),
		ReturnURL:         input.ReturnURL.String(),
	}, comp, proj, lfUsername, currentUserEmail)

	if err != nil {
		rollbackDirectSignatoryGrant(ctx, f, directGrant)
		rollbackSignatoryGrants(ctx, f, input.AuthorityEmail.String(), currentUserEmail, utils.StringValue(input.CompanySfid), utils.StringValue(input.ProjectSfid), authoritySignatoryGranted, directSignatoryGranted)
		log.WithFields(f).WithError(err).Warnf("unable to request corporate signature")
		return nil, err
	}

	// Update the company ACL
	log.WithFields(f).Debugf("Adding user with LFID: %s to company access list...", lfUsername)
	companyACLError := s.companyService.AddUserToCompanyAccessList(ctx, comp.CompanyID, lfUsername)
	if companyACLError != nil {
		log.WithFields(f).WithError(companyACLError).Warnf("Unable to add user with LFID: %s to company ACL, companyID: %s", lfUsername, *input.CompanySfid)
	}

	log.WithFields(f).Debugf("Returning Signature: %s", signature.SignatureID)

	return &models.CorporateSignatureOutput{
		SignURL:     signature.SignatureSignURL,
		SignatureID: signature.SignatureID,
		CompanyID:   comp.CompanyID,
	}, nil
}

// SigningCompanyReader is the company lookup surface ResolveSigningCompany needs
type SigningCompanyReader interface {
	GetCompanyByExternalID(ctx context.Context, companySFID string) (*v1Models.Company, error)
	GetCompanyBySigningEntityName(ctx context.Context, signingEntityName string) (*v1Models.Company, error)
}

// ResolveSigningCompany returns the company a corporate signature request refers to: the persisted row
// (by SFID, or by signing entity name) when one exists, otherwise a transient model with an empty
// CompanyID built from the platform organization. Nothing is persisted here. A requested signing entity
// name must be the organization name or one of its signing entity names. The transient model carries
// the organization ID the platform returns (as the former create path persisted it), and a parent row
// stored under that ID wins over a transient model.
func ResolveSigningCompany(ctx context.Context, companyRepo SigningCompanyReader, companySFID, signingEntityName string) (*v1Models.Company, error) {
	f := logrus.Fields{
		"functionName":      "sign.ResolveSigningCompany",
		utils.XREQUESTID:    ctx.Value(utils.XREQUESTID),
		"companySFID":       companySFID,
		"signingEntityName": signingEntityName,
	}
	var comp *v1Models.Company
	var err error
	if signingEntityName == "" {
		comp, err = companyRepo.GetCompanyByExternalID(ctx, companySFID)
	} else {
		comp, err = companyRepo.GetCompanyBySigningEntityName(ctx, signingEntityName)
	}
	if err == nil {
		return comp, nil
	}
	if _, notFound := err.(*utils.CompanyNotFound); !notFound || companySFID == "" {
		return nil, err
	}

	orgClient := organizationService.GetClient()
	if orgClient == nil {
		return nil, err
	}
	org, orgErr := orgClient.ReadOrganization(ctx, companySFID)
	if orgErr != nil {
		if _, ok := orgErr.(*organizations.GetOrgNotFound); ok {
			if sfid := organizationService.CatalogueAccountID(companySFID); sfid != "" && signingEntityName == "" {
				stored, storedErr := companyRepo.GetCompanyByExternalID(ctx, sfid)
				if storedErr == nil {
					return stored, nil
				}
				if _, missing := storedErr.(*utils.CompanyNotFound); !missing {
					return nil, storedErr
				}
			}
			log.WithFields(f).Debug("no company row and no organization for the SFID")
			return nil, err
		}
		log.WithFields(f).WithError(orgErr).Warn("problem loading the organization")
		return nil, orgErr
	}
	orgID := strings.TrimSpace(org.ID)
	if orgID == "" {
		orgID = companySFID
	}
	if signingEntityName == "" && orgID != companySFID {
		stored, storedErr := companyRepo.GetCompanyByExternalID(ctx, orgID)
		if storedErr == nil {
			return stored, nil
		}
		if _, notFound := storedErr.(*utils.CompanyNotFound); !notFound {
			return nil, storedErr
		}
	}
	entityName := strings.TrimSpace(org.Name)
	if signingEntityName != "" {
		entityName = ""
		for _, candidate := range append([]string{org.Name}, org.SigningEntityName...) {
			if strings.EqualFold(strings.TrimSpace(candidate), strings.TrimSpace(signingEntityName)) {
				entityName = strings.TrimSpace(candidate)
				break
			}
		}
		if entityName == "" {
			log.WithFields(f).Debug("the signing entity name does not belong to the organization")
			return nil, err
		}
	}
	log.WithFields(f).Debugf("no company row yet - using a transient company for organization %s", org.Name)
	return &v1Models.Company{
		CompanyExternalID: orgID,
		CompanyName:       strings.TrimSpace(org.Name),
		SigningEntityName: entityName,
	}, nil
}

// SigningCompanyCLAGroupReader is the company lookup surface ResolveSigningCompanyForCLAGroup needs
type SigningCompanyCLAGroupReader interface {
	SigningCompanyReader
	GetCompanyByExternalIDForCLAGroup(ctx context.Context, companySFID, claGroupID string) (*v1Models.Company, error)
}

// ResolveSigningCompanyForCLAGroup is ResolveSigningCompany, except that without a signing entity name a
// persisted company is the row of its Salesforce ID holding an active CCLA for the CLA group, when there is one
func ResolveSigningCompanyForCLAGroup(ctx context.Context, companyRepo SigningCompanyCLAGroupReader, companySFID, signingEntityName, claGroupID string) (*v1Models.Company, error) {
	comp, err := ResolveSigningCompany(ctx, companyRepo, companySFID, signingEntityName)
	if err != nil || comp == nil || signingEntityName != "" || claGroupID == "" || comp.CompanyID == "" || comp.CompanyExternalID == "" {
		return comp, err
	}
	return companyRepo.GetCompanyByExternalIDForCLAGroup(ctx, comp.CompanyExternalID, claGroupID)
}

func (s *service) getCorporateSignatureCallbackUrl(companyId, projectId string) string {
	// s.ClaV4ApiURL = "https://cf2e-154-227-128-74.ngrok-free.app" //testing
	return fmt.Sprintf("%s/v4/signed/corporate/%s/%s", s.ClaV4ApiURL, companyId, projectId)
}

func (s *service) SignedIndividualCallbackGithub(ctx context.Context, payload []byte, installationID, changeRequestID, repositoryID string) error {
	f := logrus.Fields{
		"functionName":    "sign.SignedIndividualCallbackGithub",
		utils.XREQUESTID:  ctx.Value(utils.XREQUESTID),
		"installationID":  installationID,
		"changeRequestID": changeRequestID,
		"repositoryID":    repositoryID,
	}

	log.WithFields(f).Debug("processing signed individual callback...")

	// the callback is reachable without a token - reject an envelope missing recipient or document statuses before indexing
	parsed, err := parseEnvelope(payload)
	if err != nil {
		log.WithFields(f).WithError(err).Warn("unable to unmarshal xml payload")
		return err
	}
	info := *parsed

	envelopeID := info.EnvelopeStatus.EnvelopeID
	signatureID := info.EnvelopeStatus.RecipientStatuses[0].ClientUserId
	status := info.EnvelopeStatus.RecipientStatuses[0].Status
	signedDate := info.EnvelopeStatus.RecipientStatuses[0].Signed
	documentID := info.EnvelopeStatus.DocumentStatuses[0].ID

	log.WithFields(f).Debugf("envelopeID: %s, signatureID: %s, status: %s, signedDate: %s", envelopeID, signatureID, status, signedDate)

	_, currentTime := utils.CurrentTime()

	signature, err := s.signatureService.GetSignature(ctx, signatureID)
	if err != nil {
		log.WithFields(f).WithError(err).Warn("unable to lookup signature by ID")
		return err
	}

	if signature == nil {
		log.WithFields(f).WithError(err).Warn("unable to lookup signature by ID - signature not found")
		return errors.New("unable to lookup signature by ID - signature not found")
	}
	if ignored, guardErr := s.completionIgnored(ctx, f, signature.SignatureID, envelopeID); guardErr != nil || ignored {
		return guardErr
	}

	if status == DocusignCompleted {
		signer, confirmErr := s.confirmedIndividualCompletion(ctx, f, signature, envelopeID, payload, currentTime)
		if confirmErr != nil || signer == nil {
			return confirmErr
		}
		fullName := signer.fullName()
		log.WithFields(f).Debugf("envelope signed - status: %s", status)

		log.WithFields(f).Debugf("updated signature record: %s", signatureID)

		var claUser *v1Models.User
		if fetchedUser, userErr := s.userService.GetUser(signature.SignatureReferenceID); userErr != nil {
			log.WithFields(f).WithError(userErr).Warnf("unable to lookup user by ID before pull request refresh: %s", signature.SignatureReferenceID)
		} else if fetchedUser != nil {
			claUser = fetchedUser
			if cacheErr := github.UpdateCacheAfterSignature(ctx, claUser, signature.ProjectID); cacheErr != nil {
				log.WithFields(f).WithError(cacheErr).Warnf("unable to prime GitHub authorization cache for user: %s", signature.SignatureReferenceID)
			}
		}

		// Update the repository provider with this change - this will update the comment (if necessary)
		// and the status - do this early in the flow as the user will be immediately redirected back
		if err = s.refreshChangeRequest(ctx, f, installationID, repositoryID, changeRequestID, signature.ProjectID); err != nil {
			return err
		}

		if claUser == nil {
			var userErr error
			claUser, userErr = s.userService.GetUser(signature.SignatureReferenceID)
			if userErr != nil {
				log.WithFields(f).WithError(userErr).Warnf("unable to lookup user by ID: %s", signature.SignatureReferenceID)
				return userErr
			}
			if claUser == nil {
				err = fmt.Errorf("user not found: %s", signature.SignatureReferenceID)
				log.WithFields(f).WithError(err).Warn("unable to lookup user by ID - user not found")
				return err
			}
		}

		if claUser.Username == "" {
			if fullName != "" {
				log.WithFields(f).Debugf("setting username for user: %s", signature.SignatureReferenceID)
				updates := map[string]interface{}{
					"user_name": fullName,
				}
				log.WithFields(f).Debugf("updating the username of user: %s", signature.SignatureReferenceID)
				_, err = s.userService.UpdateUser(signature.SignatureReferenceID, updates)
				if err != nil {
					log.WithFields(f).WithError(err).Warnf("unable to update the username of user: %s", signature.SignatureReferenceID)
					return err
				}
			}
		}

		// Remove the active signature
		log.WithFields(f).Debugf("removing active signature metadata for user: %s", signature.SignatureReferenceID)
		key := fmt.Sprintf("active_signature:%s", signature.SignatureReferenceID)
		err = s.storeRepository.DeleteActiveSignatureMetaData(ctx, key)
		if err != nil {
			log.WithFields(f).WithError(err).Warnf("unable to remove active signature metadata for user: %s", signature.SignatureReferenceID)
			return err
		}

		//Get signed document
		log.WithFields(f).Debugf("getting signed document for envelope ID: %s", envelopeID)
		signedDocument, err := s.GetSignedDocument(ctx, envelopeID, documentID)
		if err != nil {
			log.WithFields(f).WithError(err).Warnf("unable to get signed document for envelope ID: %s", envelopeID)
			return err
		}

		// send email to user
		log.WithFields(f).Debugf("sending email to user... ")
		claGroup, err := s.claGroupService.GetCLAGroup(ctx, signature.ProjectID)
		if err != nil {
			log.WithFields(f).WithError(err).Warnf("unable to lookup CLA Group by ID: %s", signature.ProjectID)
			return err
		}

		subject := fmt.Sprintf("EasyCLA: Individual CLA Signed for %s", claGroup.ProjectName)
		pdfLink := fmt.Sprintf("%s/v3/signatures/%s/%s/icla/pdf", s.ClaV1ApiURL, signature.ProjectID, signature.SignatureReferenceID)
		emailParams := emails.DocumentSignedTemplateParams{
			CommonEmailParams: emails.CommonEmailParams{
				RecipientName: fullName,
			},
			PdfLink: pdfLink,
			ICLA:    true,
		}
		email := utils.GetBestEmail(claUser)
		if email == "" {
			log.WithFields(f).Warnf("unable to find email for user: %s", claUser.UserID)
			return errors.New("unable to find email for user")
		}

		recipients := []string{utils.GetBestEmail(claUser)}

		body, err := emails.RenderDocumentSignedTemplate(s.emailTemplateService, claGroup.Version, signature.ProjectID, claGroup.ProjectExternalID, emailParams)
		if err != nil {
			log.WithFields(f).WithError(err).Warnf("unable to render document signed template for project version: %s, project ID: %s", claGroup.Version, claGroup.ProjectID)
			return err
		}

		// send email to user
		log.WithFields(f).Debugf("sending email to user... ")
		err = utils.SendEmail(subject, body, recipients)

		if err != nil {
			log.WithFields(f).WithError(err).Warnf("unable to send email to user: %s", claUser.UserID)
			return err
		}

		log.WithFields(f).Debugf("email sent to user: %s", claUser.UserID)

		if claUser.UserID == "" {
			return fmt.Errorf("user id is empty for user: %s", signature.SignatureReferenceID)
		}

		// store document on S3
		log.WithFields(f).Debugf("storing signed document on S3...")
		err = utils.UploadToS3(signedDocument, signature.ProjectID, utils.ClaTypeICLA, claUser.UserID, signature.SignatureID)
		if err != nil {
			log.WithFields(f).WithError(err).Warnf("unable to store signed document on S3")
			return err
		}

		log.WithFields(f).Debugf("cla_group : %+v", claGroup)

		pcg, err := s.projectClaGroupsRepo.GetCLAGroup(ctx, signature.ProjectID)
		if err != nil {
			log.WithFields(f).WithError(err).Warnf("unable to lookup project cla group by project ID: %s", signature.ProjectID)
			return err
		}

		log.WithFields(f).Debugf("project cla group: %+v", pcg)
		projectName := claGroup.ProjectName
		if projectName == "" {
			projectName = pcg.ProjectName
			log.WithFields(f).Debugf("project name not found in cla_group, using project cla group name: %s", projectName)
		}
		log.WithFields(f).Debugf("project name: %s", projectName)

		// Log the event
		eventData := events.IndividualSignatureSignedEventData{
			ProjectName: projectName,
			ProjectID:   signature.ProjectID,
		}
		log.WithFields(f).Debugf("logging event: %+v", eventData)
		eventArgs := &events.LogEventArgs{
			EventType:  events.IndividualSignatureSigned,
			ProjectID:  signature.ProjectID,
			UserID:     claUser.UserID,
			LfUsername: fullName,
			EventData:  &eventData,
			CLAGroupID: signature.ProjectID,
		}
		log.WithFields(f).Debugf("logging event: %s", eventArgs.EventType)
		s.eventsService.LogEvent(eventArgs)
		err = github.UpdateCacheAfterSignature(ctx, claUser, signature.ProjectID)
		if err != nil {
			log.WithFields(f).WithError(err).Warnf("unable to update cache for user: %s, project ID: %s", claUser.UserID, signature.ProjectID)
		}

	} else {
		log.WithFields(f).Debugf("envelope not signed - status: %s", status)
	}

	return nil

}

// signatureRow reads the raw signature row (API projections deliberately never carry the envelope) (lfx-self-serve-ops#347)
func (s *service) signatureRow(ctx context.Context, f logrus.Fields, signatureID string) (*signatures.ItemSignature, error) {
	item, itemErr := s.signatureService.GetItemSignature(ctx, signatureID)
	if itemErr != nil {
		log.WithFields(f).WithError(itemErr).Warn("unable to lookup signature row by ID")
		return nil, itemErr
	}
	if item == nil {
		log.WithFields(f).Warn("unable to lookup signature row by ID - signature not found")
		return nil, errors.New("unable to lookup signature by ID - signature not found")
	}
	return item, nil
}

// completionIgnored reports whether the callback must be ignored because its envelope is not the stored one
func (s *service) completionIgnored(ctx context.Context, f logrus.Fields, signatureID, envelopeID string) (bool, error) {
	item, err := s.signatureRow(ctx, f, signatureID)
	if err != nil {
		return false, err
	}
	if item.SignatureReferenceType == utils.SignatureReferenceTypeCompany || item.SignatureType == utils.SignatureTypeCCLA {
		log.WithFields(f).Warnf("signature %s is a corporate signature - ignoring the callback of an individual route", signatureID)
		return true, nil
	}
	if reason := ignoredCompletion(signatureID, item.SignatureEnvelopeID, envelopeID); reason != "" {
		log.WithFields(f).Warn(reason)
		return true, nil
	}
	return false, nil
}

// corporateCompletionIgnored additionally requires the signature to belong to the CLA group and company named by the
// corporate callback route (lfx-self-serve-ops#347)
func (s *service) corporateCompletionIgnored(ctx context.Context, f logrus.Fields, signatureID, projectID, companyID, envelopeID string) (bool, error) {
	item, err := s.signatureRow(ctx, f, signatureID)
	if err != nil {
		return false, err
	}
	if !rowOnRoute(item, projectID, companyID) {
		log.WithFields(f).Warnf("signature %s does not belong to CLA group %s / company %s - ignoring the callback", signatureID, projectID, companyID)
		return true, nil
	}
	if reason := ignoredCompletion(signatureID, item.SignatureEnvelopeID, envelopeID); reason != "" {
		log.WithFields(f).Warn(reason)
		return true, nil
	}
	return false, nil
}

// rowOnRoute reports whether the signature row belongs to the CLA group and company of the corporate callback route
func rowOnRoute(item *signatures.ItemSignature, projectID, companyID string) bool {
	if item.SignatureProjectID != projectID {
		return false
	}
	switch item.SignatureReferenceType {
	case utils.SignatureReferenceTypeCompany:
		return item.SignatureReferenceID == companyID
	case utils.SignatureReferenceTypeUser:
		return item.SignatureUserCompanyID == companyID
	}
	return false
}

// ignoredCompletion names why a completion callback must not be applied: the envelope is not the one this
// signature was sent with (lfx-self-serve-ops#347); a repeated completion is re-processed so retries finish
func ignoredCompletion(signatureID, storedEnvelopeID, envelopeID string) string {
	if envelopeID == "" || storedEnvelopeID == "" || envelopeID != storedEnvelopeID {
		return fmt.Sprintf("envelope mismatch for signature %s - ignoring the callback", signatureID)
	}
	return ""
}

const (
	confirmationAttempts   = 3
	envelopeSignersTimeout = 8 * time.Second
)

// envelopeSigners and confirmationPause are the completion check's seams onto DocuSign (tests)
var (
	envelopeSigners   = (*service).getEnvelopeSigners
	confirmationPause = time.Second
)

// confirmedSigner returns the envelope's signer when DocuSign itself reports it completed and nil when it does not:
// the callback routes take no token, so a payload alone proves nothing (lfx-self-serve-ops#1663)
func (s *service) confirmedSigner(ctx context.Context, f logrus.Fields, signatureID, envelopeID string) (*envelopeSigner, error) {
	signers, err := envelopeSigners(s, ctx, envelopeID)
	for attempt := 2; err != nil && retryableLookup(err) && attempt <= confirmationAttempts; attempt++ {
		log.WithFields(f).WithError(err).Warnf("unable to ask DocuSign about envelope %s - trying again (%d of %d)", envelopeID, attempt, confirmationAttempts)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(confirmationPause):
		}
		signers, err = envelopeSigners(s, ctx, envelopeID)
	}
	if err != nil {
		log.WithFields(f).WithError(err).Warnf("unable to ask DocuSign about envelope %s", envelopeID)
		return nil, err
	}
	signer := completedSigner(signers, signatureID)
	if signer == nil {
		log.WithFields(f).Warnf("DocuSign does not report envelope %s as completed for signature %s - ignoring the callback", envelopeID, signatureID)
	}
	return signer, nil
}

// retryableLookup reports whether a failed signers lookup can succeed on another try: a 4xx answer other than 429 cannot
func retryableLookup(err error) bool {
	var status envelopeSignersStatus
	return !errors.As(err, &status) || status == http.StatusTooManyRequests || status >= http.StatusInternalServerError
}

// completedSigner picks the completed signer sent for this signature; an e-mailed signatory carries no client user id
func completedSigner(signers []envelopeSigner, signatureID string) *envelopeSigner {
	for i := range signers {
		if id := signers[i].ClientUserID; id != "" && id != signatureID {
			continue
		}
		if strings.EqualFold(signers[i].Status, DocusignCompleted) {
			return &signers[i]
		}
	}
	return nil
}

// confirmedIndividualCompletion confirms the completion with DocuSign and records it; a nil signer means the callback is ignored
func (s *service) confirmedIndividualCompletion(ctx context.Context, f logrus.Fields, signature *v1Models.Signature, envelopeID string, payload []byte, currentTime string) (*envelopeSigner, error) {
	signer, err := s.confirmedSigner(ctx, f, signature.SignatureID, envelopeID)
	if err != nil || signer == nil {
		return nil, err
	}
	row, err := s.signatureRow(ctx, f, signature.SignatureID)
	if err != nil {
		return nil, err
	}
	if reason := ignoredCompletion(row.SignatureID, row.SignatureEnvelopeID, envelopeID); reason != "" {
		log.WithFields(f).Warn(reason)
		return nil, nil
	}
	if err = s.recordIndividualCompletion(ctx, row, envelopeID, payload, signer, currentTime); err != nil {
		log.WithFields(f).WithError(err).Warnf("unable to update signature record with envelope ID: %s", envelopeID)
		return nil, err
	}
	return signer, nil
}

// recordIndividualCompletion marks the row signed with the values DocuSign confirmed. A signed row is rewritten only for
// the completion of another envelope than the one it records; the steps after it still run so that a redelivered
// callback can finish a failed one
func (s *service) recordIndividualCompletion(ctx context.Context, row *signatures.ItemSignature, envelopeID string, payload []byte, signer *envelopeSigner, currentTime string) error {
	if recorded := recordedEnvelope(row.UserDocusignRawXML); row.SignatureSigned && (recorded == "" || recorded == envelopeID) {
		return nil
	}
	return s.signatureService.UpdateSignature(ctx, row.SignatureID, map[string]interface{}{
		"signature_signed":          true,
		"signature_embargo_acked":   true,
		"date_modified":             currentTime,
		"signed_on":                 currentTime,
		"user_docusign_raw_xml":     string(payload),
		"user_docusign_name":        signer.fullName(),
		"user_docusign_date_signed": signer.SignedDateTime,
	})
}

// recordedEnvelope returns the envelope id of the stored completion callback, empty when there is none
func recordedEnvelope(rawXML string) string {
	var info DocuSignEnvelopeInformation
	if err := xml.Unmarshal([]byte(rawXML), &info); err != nil {
		return ""
	}
	return info.EnvelopeStatus.EnvelopeID
}

// refreshChangeRequest posts the PR status/comment; a repository that is not bound to the CLA group only logs
func (s *service) refreshChangeRequest(ctx context.Context, f logrus.Fields, installationID, repositoryID, changeRequestID, projectID string) error {
	installtionIDInt, err := strconv.Atoi(installationID)
	if err != nil {
		log.WithFields(f).WithError(err).Warnf("unable to convert installation ID to int: %s", installationID)
		return err
	}
	repositoryIDInt, err := strconv.Atoi(repositoryID)
	if err != nil {
		log.WithFields(f).WithError(err).Warnf("unable to convert repository ID to int: %s", repositoryID)
		return err
	}
	changeRequestIDInt, err := strconv.Atoi(changeRequestID)
	if err != nil {
		log.WithFields(f).WithError(err).Warnf("unable to convert change request ID to int: %s", changeRequestID)
		return err
	}
	log.WithFields(f).Debugf("updating change request for installation ID: %d, repository ID: %d, change request ID: %d", installtionIDInt, repositoryIDInt, changeRequestIDInt)
	err = s.updateChangeRequest(ctx, int64(installtionIDInt), int64(repositoryIDInt), int64(changeRequestIDInt), projectID)
	if err == nil {
		return nil
	}
	if !errors.Is(err, errRepositoryNotBound) {
		log.WithFields(f).WithError(err).Warnf("unable to update change request: %s", changeRequestID)
		return err
	}
	log.WithFields(f).WithError(err).Warnf("no status posted on change request %s - the repository is not bound to this CLA group", changeRequestID)
	return nil
}

func (s *service) SignedIndividualCallbackGitlab(ctx context.Context, payload []byte, userID, organizationID, repositoryID, mergeRequestID string) error {
	f := logrus.Fields{
		"functionName":   "sign.SignedIndividualCallbackGitlab",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"userID":         userID,
		"organizationID": organizationID,
		"mergeRequestID": mergeRequestID,
		"repositoryID":   repositoryID,
	}

	log.WithFields(f).Debug("processing signed individual callback...")
	parsed, err := parseEnvelope(payload)
	if err != nil {
		log.WithFields(f).WithError(err).Warn("unable to unmarshal xml payload")
		return err
	}
	info := *parsed

	envelopeID := info.EnvelopeStatus.EnvelopeID
	signatureID := info.EnvelopeStatus.RecipientStatuses[0].ClientUserId
	status := info.EnvelopeStatus.RecipientStatuses[0].Status
	signedDate := info.EnvelopeStatus.RecipientStatuses[0].Signed
	documentID := info.EnvelopeStatus.DocumentStatuses[0].ID

	log.WithFields(f).Debugf("envelopeID: %s, signatureID: %s, status: %s, signedDate: %s", envelopeID, signatureID, status, signedDate)

	_, currentTime := utils.CurrentTime()

	signature, err := s.signatureService.GetSignature(ctx, signatureID)
	if err != nil {
		log.WithFields(f).WithError(err).Warn("unable to lookup signature by ID")
		return err
	}

	if signature == nil {
		log.WithFields(f).WithError(err).Warn("unable to lookup signature by ID - signature not found")
		return errors.New("unable to lookup signature by ID - signature not found")
	}

	if ignored, guardErr := s.completionIgnored(ctx, f, signature.SignatureID, envelopeID); guardErr != nil || ignored {
		return guardErr
	}

	if status == DocusignCompleted {
		signer, confirmErr := s.confirmedIndividualCompletion(ctx, f, signature, envelopeID, payload, currentTime)
		if confirmErr != nil || signer == nil {
			return confirmErr
		}
		fullName := signer.fullName()
		log.WithFields(f).Debugf("envelope signed - status: %s", status)

		log.WithFields(f).Debugf("updated signature record: %s", signatureID)

		gitlabOrg, err := s.gitlabOrgService.GetGitLabOrganizationByID(ctx, organizationID)
		if err != nil {
			log.WithFields(f).WithError(err).Warnf("unable to lookup gitlab organization by ID: %s", organizationID)
			return err
		}
		if gitlabOrg == nil {
			return fmt.Errorf("gitlab organization not found: %s", organizationID)
		}

		repositoryIDInt, err := strconv.Atoi(repositoryID)
		if err != nil {
			log.WithFields(f).WithError(err).Warnf("unable to convert repository ID to int: %s", repositoryID)
			return err
		}

		mergeRequestIDInt, err := strconv.Atoi(mergeRequestID)
		if err != nil {
			log.WithFields(f).WithError(err).Warnf("unable to convert merge request ID to int: %s", mergeRequestID)
			return err
		}

		encryptedOauthResponse, err := s.gitlabOrgService.RefreshGitLabOrganizationAuth(ctx, gitlabOrg)
		if err != nil {
			log.WithFields(f).WithError(err).Warnf("unable to refresh gitlab organization auth for organization ID: %s", organizationID)
			return err
		}

		gitlabClient, err := gitlab_api.NewGitlabOauthClient(*encryptedOauthResponse, s.gitlabApp)
		if err != nil {
			log.WithFields(f).WithError(err).Warnf("unable to create gitlab client for organization ID: %s", organizationID)
			return err
		}

		log.WithFields(f).Debugf("fetching repository info for repository ID: %d", repositoryIDInt)
		gitlabProject, err := gitlab_api.GetProjectByID(ctx, gitlabClient, repositoryIDInt)
		if err != nil {
			log.WithFields(f).WithError(err).Warnf("unable to lookup gitlab project by ID: %s", repositoryID)
			return err
		}

		log.WithFields(f).Debugf("fetching merge request info for merge request ID: %d", mergeRequestIDInt)
		gitlabMr, err := gitlab_api.FetchMrInfo(gitlabClient, repositoryIDInt, mergeRequestIDInt)
		if err != nil {
			log.WithFields(f).WithError(err).Warnf("unable to fetch merge request info for merge request ID: %s", mergeRequestID)
			return err
		}

		tokenPlaceHolder := "token"
		input := gitlab_activity.ProcessMergeActivityInput{
			ProjectName:      gitlabProject.Name,
			ProjectID:        gitlabProject.ID,
			ProjectPath:      gitlabProject.PathWithNamespace,
			ProjectNamespace: gitlabProject.Namespace.Name,
			MergeID:          mergeRequestIDInt,
			RepositoryPath:   gitlabProject.PathWithNamespace,
			LastCommitSha:    gitlabMr.SHA,
		}

		log.WithFields(f).Debugf("processing merge activity for input: %+v", input)

		err = s.gitlabActivityService.ProcessMergeActivity(ctx, tokenPlaceHolder, &input)

		if err != nil {
			log.WithFields(f).WithError(err).Warnf("unable to update change request: %s", mergeRequestID)
			return err
		}

		claUser, userErr := s.userService.GetUser(signature.SignatureReferenceID)
		if userErr != nil {
			log.WithFields(f).WithError(userErr).Warnf("unable to lookup user by ID: %s", signature.SignatureReferenceID)
			return userErr
		}

		if claUser.Username == "" {
			if fullName != "" {
				log.WithFields(f).Debugf("setting username for user: %s", signature.SignatureReferenceID)
				updates := map[string]interface{}{
					"user_name": fullName,
				}
				log.WithFields(f).Debugf("updating the username of user: %s", signature.SignatureReferenceID)
				_, err = s.userService.UpdateUser(signature.SignatureReferenceID, updates)
				if err != nil {
					log.WithFields(f).WithError(err).Warnf("unable to update the username of user: %s", signature.SignatureReferenceID)
					return err
				}
			}
		}

		// Remove the active signature
		log.WithFields(f).Debugf("removing active signature metadata for user: %s", signature.SignatureReferenceID)
		key := fmt.Sprintf("active_signature:%s", signature.SignatureReferenceID)
		err = s.storeRepository.DeleteActiveSignatureMetaData(ctx, key)
		if err != nil {
			log.WithFields(f).WithError(err).Warnf("unable to remove active signature metadata for user: %s", signature.SignatureReferenceID)
			return err
		}

		//Get signed document
		log.WithFields(f).Debugf("getting signed document for envelope ID: %s", envelopeID)
		signedDocument, err := s.GetSignedDocument(ctx, envelopeID, documentID)
		if err != nil {
			log.WithFields(f).WithError(err).Warnf("unable to get signed document for envelope ID: %s", envelopeID)
			return err
		}

		// send email to user
		log.WithFields(f).Debugf("sending email to user... ")
		log.WithFields(f).Debugf("getting claGroupID: %s", signature.ProjectID)
		claGroup, err := s.claGroupService.GetCLAGroup(ctx, signature.ProjectID)
		if err != nil {
			log.WithFields(f).WithError(err).Warnf("unable to lookup CLA Group by ID: %s", signature.ProjectID)
			return err
		}

		subject := fmt.Sprintf("EasyCLA: Individual CLA Signed for %s", claGroup.ProjectName)
		pdfLink := fmt.Sprintf("%s/v3/signatures/%s/%s/icla/pdf", s.ClaV1ApiURL, signature.ProjectID, signature.SignatureReferenceID)
		emailParams := emails.DocumentSignedTemplateParams{
			CommonEmailParams: emails.CommonEmailParams{
				RecipientName: fullName,
			},
			PdfLink: pdfLink,
			ICLA:    true,
		}
		email := utils.GetBestEmail(claUser)
		if email == "" {
			log.WithFields(f).Warnf("unable to find email for user: %s", claUser.UserID)
			return errors.New("unable to find email for user")
		}

		recipients := []string{utils.GetBestEmail(claUser)}

		body, err := emails.RenderDocumentSignedTemplate(s.emailTemplateService, claGroup.Version, signature.ProjectID, claGroup.ProjectExternalID, emailParams)
		if err != nil {
			log.WithFields(f).WithError(err).Warnf("unable to render document signed template for project version: %s, project ID: %s", claGroup.Version, claGroup.ProjectID)
			return err
		}

		// send email to user
		log.WithFields(f).Debugf("sending email to user... ")
		err = utils.SendEmail(subject, body, recipients)

		if err != nil {
			log.WithFields(f).WithError(err).Warnf("unable to send email to user: %s", claUser.UserID)
			return err
		}

		log.WithFields(f).Debugf("email sent to user: %s", claUser.UserID)

		if claUser.UserID == "" {
			return fmt.Errorf("user id is empty for user: %s", signature.SignatureReferenceID)
		}

		// store document on S3
		log.WithFields(f).Debugf("storing signed document on S3...")
		err = utils.UploadToS3(signedDocument, signature.ProjectID, utils.ClaTypeICLA, claUser.UserID, signature.SignatureID)
		if err != nil {
			log.WithFields(f).WithError(err).Warnf("unable to store signed document on S3")
			return err
		}

		// Log the event
		log.WithFields(f).Debugf("logging event...")
		s.eventsService.LogEvent(&events.LogEventArgs{
			EventType: events.IndividualSignatureSigned,
			ProjectID: signature.ProjectID,
			UserID:    claUser.UserID,
			EventData: &events.IndividualSignatureSignedEventData{
				ProjectName: claGroup.ProjectName,
				Username:    fullName,
				ProjectID:   signature.ProjectID,
			},
			CLAGroupID: signature.ProjectID,
		})
	} else {
		log.WithFields(f).Debugf("envelope not signed - status: %s", status)
	}

	return nil
}

func (s *service) SignedIndividualCallbackGerrit(ctx context.Context, payload []byte, userID string) error {
	_, err := s.signedIndividualCallbackGerrit(ctx, payload, userID)
	return err
}

// completeIndividualGerrit is the Self Serve wrapper's seam onto signedIndividualCallbackGerrit (tests)
var completeIndividualGerrit = (*service).signedIndividualCallbackGerrit

// signedIndividualCallbackGerrit returns the signature only when a Completed envelope was processed; nil when the
// envelope was ignored or is not completed
func (s *service) signedIndividualCallbackGerrit(ctx context.Context, payload []byte, userID string) (*v1Models.Signature, error) {
	f := logrus.Fields{
		"functionName":   "sign.SignedIndividualCallbackGerrit",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"userID":         userID,
	}

	log.WithFields(f).Debug("processing signed individual callback...")
	parsed, err := parseEnvelope(payload)
	if err != nil {
		log.WithFields(f).WithError(err).Warn("unable to unmarshal xml payload")
		return nil, err
	}
	info := *parsed

	envelopeID := info.EnvelopeStatus.EnvelopeID
	signatureID := info.EnvelopeStatus.RecipientStatuses[0].ClientUserId
	status := info.EnvelopeStatus.RecipientStatuses[0].Status
	signedDate := info.EnvelopeStatus.RecipientStatuses[0].Signed
	documentID := info.EnvelopeStatus.DocumentStatuses[0].ID

	log.WithFields(f).Debugf("envelopeID: %s, signatureID: %s, status: %s, signedDate: %s", envelopeID, signatureID, status, signedDate)

	_, currentTime := utils.CurrentTime()

	signature, err := s.signatureService.GetSignature(ctx, signatureID)
	if err != nil {
		log.WithFields(f).WithError(err).Warn("unable to lookup signature by ID")
		return nil, err
	}

	if signature == nil {
		log.WithFields(f).WithError(err).Warn("unable to lookup signature by ID - signature not found")
		return nil, errors.New("unable to lookup signature by ID - signature not found")
	}

	if ignored, guardErr := s.completionIgnored(ctx, f, signature.SignatureID, envelopeID); guardErr != nil || ignored {
		return nil, guardErr
	}

	if status == DocusignCompleted {
		signer, confirmErr := s.confirmedIndividualCompletion(ctx, f, signature, envelopeID, payload, currentTime)
		if confirmErr != nil || signer == nil {
			return nil, confirmErr
		}
		fullName := signer.fullName()
		log.WithFields(f).Debugf("envelope signed - status: %s", status)

		log.WithFields(f).Debugf("updated signature record: %s", signatureID)

		claUser, userErr := s.userService.GetUser(signature.SignatureReferenceID)
		if userErr != nil {
			log.WithFields(f).WithError(userErr).Warnf("unable to lookup user by ID: %s", signature.SignatureReferenceID)
			return nil, userErr
		}

		if claUser.Username == "" {
			if fullName != "" {
				log.WithFields(f).Debugf("setting username for user: %s", signature.SignatureReferenceID)
				updates := map[string]interface{}{
					"user_name": fullName,
				}
				log.WithFields(f).Debugf("updating the username of user: %s", signature.SignatureReferenceID)
				_, err = s.userService.UpdateUser(signature.SignatureReferenceID, updates)
				if err != nil {
					log.WithFields(f).WithError(err).Warnf("unable to update the username of user: %s", signature.SignatureReferenceID)
					return nil, err
				}
			}
		}

		//Get signed document
		log.WithFields(f).Debugf("getting signed document for envelope ID: %s", envelopeID)
		signedDocument, err := s.GetSignedDocument(ctx, envelopeID, documentID)
		if err != nil {
			log.WithFields(f).WithError(err).Warnf("unable to get signed document for envelope ID: %s", envelopeID)
			return nil, err
		}

		log.WithFields(f).Debugf("getting claGroupID: %s", signature.ProjectID)

		claGroup, err := s.claGroupService.GetCLAGroup(ctx, signature.ProjectID)
		if err != nil {
			log.WithFields(f).WithError(err).Warnf("unable to lookup CLA Group by ID: %s", signature.ProjectID)
			return nil, err
		}

		log.WithFields(f).Debugf("claGroup: %+s found", claGroup.ProjectID)

		subject := fmt.Sprintf("EasyCLA: Individual CLA Signed for %s", claGroup.ProjectName)
		pdfLink := fmt.Sprintf("%s/v3/signatures/%s/%s/icla/pdf", s.ClaV1ApiURL, signature.ProjectID, signature.SignatureReferenceID)
		emailParams := emails.DocumentSignedTemplateParams{
			CommonEmailParams: emails.CommonEmailParams{
				RecipientName: fullName,
			},
			PdfLink: pdfLink,
			ICLA:    true,
		}

		email := utils.GetBestEmail(claUser)
		if email == "" {
			log.WithFields(f).Warnf("unable to find email for user: %s", claUser.UserID)
			return nil, errors.New("unable to find email for user")
		}

		recipients := []string{utils.GetBestEmail(claUser)}

		body, err := emails.RenderDocumentSignedTemplate(s.emailTemplateService, claGroup.Version, signature.ProjectID, claGroup.ProjectExternalID, emailParams)
		if err != nil {
			log.WithFields(f).WithError(err).Warnf("unable to render document signed template for project version: %s, project ID: %s", claGroup.Version, claGroup.ProjectID)
			return nil, err
		}

		// send email to user
		log.WithFields(f).Debugf("sending email to user... ")
		err = utils.SendEmail(subject, body, recipients)

		if err != nil {
			log.WithFields(f).WithError(err).Warnf("unable to send email to user: %s", claUser.UserID)
			return nil, err
		}

		log.WithFields(f).Debugf("email sent to user: %s", claUser.UserID)

		if claUser.UserID == "" {
			return nil, fmt.Errorf("user id is empty for user: %s", signature.SignatureReferenceID)
		}

		// store document on S3
		log.WithFields(f).Debugf("storing signed document on S3...")
		err = utils.UploadToS3(signedDocument, signature.ProjectID, utils.ClaTypeICLA, claUser.UserID, signature.SignatureID)
		if err != nil {
			log.WithFields(f).WithError(err).Warnf("unable to store signed document on S3")
			return nil, err
		}

		// event data
		eventData := &events.IndividualSignatureSignedEventData{
			Username:    fullName,
			ProjectID:   signature.ProjectID,
			ProjectName: claGroup.ProjectName,
		}

		// Log the event
		log.WithFields(f).Debugf("logging event...")
		s.eventsService.LogEvent(&events.LogEventArgs{
			EventType:  events.IndividualSignatureSigned,
			ProjectID:  signature.ProjectID,
			UserID:     claUser.UserID,
			EventData:  eventData,
			CLAGroupID: signature.ProjectID,
		})

		// Add User to Gerrit Group
		//		if claUser.LfUsername != "" {
		//			log.WithFields(f).Debugf("adding user to gerrit group: %s", claUser.LfUsername)
		//			err = s.gerritService.AddUserToGroup(ctx, nil, signature.ProjectID, claUser.LfUsername, utils.ClaTypeICLA)
		//			if err != nil {
		//				log.WithFields(f).WithError(err).Warnf("unable to add user to gerrit group")
		//				return err
		//			}
		//		} else {
		//			log.WithFields(f).Warnf("user LF username is empty")
		//		}

		return signature, nil
	}

	log.WithFields(f).Debugf("envelope not signed - status: %s", status)
	return nil, nil
}

// SignedIndividualCallbackSelfServe handles the DocuSign callback of an individual signature
// started proactively from LFX Self Serve - it carries no pull/merge request context, which is
// exactly the Gerrit callback's shape
func (s *service) SignedIndividualCallbackSelfServe(ctx context.Context, payload []byte, userID string) error {
	f := logrus.Fields{
		"functionName":   "sign.SignedIndividualCallbackSelfServe",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"userID":         userID,
	}

	// This callback is reachable without a token, and the shared processing indexes the envelope's
	// recipient and document statuses - reject a payload missing either before delegating
	if _, err := parseEnvelope(payload); err != nil {
		log.WithFields(f).WithError(err).Warn("unable to process the docusign payload")
		return err
	}

	signature, err := completeIndividualGerrit(s, ctx, payload, userID)
	if err != nil {
		return err
	}

	// The Gerrit callback leaves the session in place because the Gerrit flow never writes one -
	// a Self Serve session does, so remove it here, but only for a completion that was actually
	// processed and only for the signer's own session (the route user ID is unauthenticated input)
	if signature == nil {
		return nil
	}
	if signature.SignatureReferenceID != userID {
		log.WithFields(f).Warnf("completed signature %s belongs to user %s, not the route user %s - leaving the session in place", signature.SignatureID, signature.SignatureReferenceID, userID)
		return nil
	}

	log.WithFields(f).Debugf("removing active signature metadata for user: %s", signature.SignatureReferenceID)
	if err := s.storeRepository.DeleteActiveSignatureMetaData(ctx, fmt.Sprintf("active_signature:%s", signature.SignatureReferenceID)); err != nil {
		log.WithFields(f).WithError(err).Warnf("unable to remove active signature metadata for user: %s", signature.SignatureReferenceID)
		return err
	}
	return nil
}

// SignedCorporateCallback handles the DocuSign completion callback for a corporate (CCLA) envelope.
//
//nolint:gocyclo // complexity is acceptable for now (31 vs. 30 after the nil corporate-signature guard)
func (s *service) SignedCorporateCallback(ctx context.Context, payload []byte, companyID, projectID string) error {
	f := logrus.Fields{
		"functionName":   "sign.SignedCorporateCallback",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"companyID":      companyID,
		"projectID":      projectID,
	}

	log.WithFields(f).Debug("processing signed corporate callback...")
	parsed, err := parseEnvelope(payload)
	if err != nil {
		log.WithFields(f).WithError(err).Warn("unable to unmarshal xml payload")
		return err
	}
	info := *parsed

	envelopeID := info.EnvelopeStatus.EnvelopeID

	log.WithFields(f).Debugf("envelopeID: %s", envelopeID)

	// Get the CLA Group
	log.WithFields(f).Debugf("loading CLA Group by ID: %s", projectID)
	claGroup, err := s.claGroupService.GetCLAGroup(ctx, projectID)

	if err != nil {
		log.WithFields(f).WithError(err).Warnf("unable to lookup CLA Group by ID: %s", projectID)
		return err
	}

	if claGroup == nil {
		log.WithFields(f).WithError(err).Warnf("unable to lookup CLA Group by ID: %s - not found", projectID)
		return errors.New("unable to lookup CLA Group by ID - not found")
	}

	// Get the company
	log.WithFields(f).Debugf("loading company by ID: %s", companyID)
	companyModel, err := s.companyRepo.GetCompany(ctx, companyID)
	if err != nil {
		log.WithFields(f).WithError(err).Warnf("unable to lookup company by ID: %s", companyID)
		return err
	}

	// Assumme only one signature per company/project
	var signatureID string
	var signature *v1Models.Signature
	clientUserID := info.EnvelopeStatus.RecipientStatuses[0].ClientUserId
	if clientUserID == "" {
		approved := true
		var sigErr error
		signature, sigErr = s.signatureService.GetCorporateSignature(ctx, projectID, companyID, &approved, nil)
		// signatures, sigErr := s.signatureService.GetCorporateSignatures(ctx, companyID, projectID, &approved, nil)
		if sigErr != nil {
			log.WithFields(f).WithError(sigErr).Warnf("unable to lookup corporate signatures by company ID: %s, project ID: %s", companyID, projectID)
			return sigErr
		}
		// if len(signatures) == 0 {
		// 	log.WithFields(f).WithError(err).Warnf("unable to lookup corporate signatures by company ID: %s, project ID: %s - not found", companyID, projectID)
		// 	return errors.New("unable to lookup corporate signatures by company ID - not found")
		// }
		// signature = getLatestSignature(signatures)
		if signature == nil {
			log.WithFields(f).Warnf("unable to lookup corporate signature by company ID: %s, project ID: %s - not found", companyID, projectID)
			return errors.New("unable to lookup corporate signature by company ID and project ID - not found")
		}
		log.WithFields(f).Debugf("signature: %s", signature.SignatureID)
		signatureID = signature.SignatureID
	} else {
		signatureID = clientUserID
		signature, err = s.signatureService.GetSignature(ctx, signatureID)
		if err != nil {
			log.WithFields(f).WithError(err).Warnf("unable to lookup signature by ID: %s", signatureID)
			return err
		}
		if signature == nil {
			log.WithFields(f).WithError(err).Warnf("unable to lookup signature by ID: %s - not found", signatureID)
			return errors.New("unable to lookup signature by ID - not found")
		}
	}

	log.WithFields(f).Debugf("signatureID: %s", signatureID)
	if ignored, guardErr := s.corporateCompletionIgnored(ctx, f, signature.SignatureID, projectID, companyID, envelopeID); guardErr != nil || ignored {
		return guardErr
	}
	signer, confirmErr := s.confirmedSigner(ctx, f, signature.SignatureID, envelopeID)
	if confirmErr != nil || signer == nil {
		return confirmErr
	}
	if ignored, guardErr := s.corporateCompletionIgnored(ctx, f, signature.SignatureID, projectID, companyID, envelopeID); guardErr != nil || ignored {
		return guardErr
	}
	var user *v1Models.User
	if signature.SignatureReferenceType == utils.SignatureReferenceTypeUser {
		log.WithFields(f).Debugf("looking up user by ID: %s", signature.SignatureReferenceID)
		user, err = s.userService.GetUser(signature.SignatureReferenceID)
		if err != nil {
			log.WithFields(f).WithError(err).Warnf("unable to lookup user by ID: %s", signature.SignatureReferenceID)
			return err
		}
		if user == nil {
			log.WithFields(f).WithError(err).Warnf("unable to lookup user by ID: %s - not found", signature.SignatureReferenceID)
			return errors.New("unable to lookup user by ID - not found")
		}
	} else if signature.SignatureReferenceType == utils.SignatureReferenceTypeCompany {
		claManagerList := signature.SignatureACL
		if len(claManagerList) > 0 {
			log.WithFields(f).Debugf("looking up user by LF Username: %s", claManagerList[0].LfUsername)
			user, err = s.userService.GetUserByLFUserName(claManagerList[0].LfUsername)
			if err != nil {
				log.WithFields(f).WithError(err).Warnf("unable to lookup user by LF Username: %s", claManagerList[0].LfUsername)
				return err
			}
			if user == nil {
				log.WithFields(f).WithError(err).Warnf("unable to lookup user by LFUsername: %s - not found", claManagerList[0].LfUsername)
				return errors.New("unable to lookup user by ID - not found")
			}

			log.WithFields(f).Debugf("found cla manager: %s", user.UserID)
		}
	}

	// Update the signature status if changed
	status := info.EnvelopeStatus.Status
	if status == DocusignCompleted && !signature.SignatureSigned {
		// Sanctions gate: re-screen the company before finalizing the CCLA. A company can
		// become blocked (manual/admin or SSS) between the DocuSign request and this
		// completion callback; do not finalize a corporate CLA for a sanctioned company.
		wasSanctioned := companyModel.IsSanctioned
		if sanctioned, complianceErr := s.checkCompanyCompliance(ctx, companyModel); complianceErr != nil {
			log.WithFields(f).WithError(complianceErr).Warnf("company compliance check failed in corporate callback for company %s; not finalizing CCLA", companyID)
			return complianceErr
		} else if sanctioned {
			if !wasSanctioned {
				s.logCompanySanctionedEvent(ctx, companyModel, user, "")
			}
			sanctionedErr := &utils.SanctionedCompanyError{
				CompanyID:   companyModel.CompanyID,
				CompanySFID: companyModel.CompanyExternalID,
				CompanyName: companyModel.CompanyName,
				Guidance:    utils.CompanySanctionedSigningGuidance,
			}
			if sanctionedErr.CompanyID == "" {
				sanctionedErr.CompanyID = companyID
			}
			if sanctionedErr.CompanyName == "" {
				sanctionedErr.CompanyName = companyID
			}
			log.WithFields(f).WithError(sanctionedErr).Warnf("company %s requires further review for trade compliance; refusing to finalize corporate CLA in callback", companyID)
			return sanctionedErr
		}

		_, currentTime := utils.CurrentTime()
		updates := map[string]interface{}{
			"signature_signed":        true,
			"signature_embargo_acked": true,
			"date_modified":           currentTime,
			"signed_on":               currentTime,
		}

		userSignedDate := signer.SignedDateTime
		if userSignedDate != "" {
			updates["user_docusign_date_signed"] = userSignedDate
		}

		updates["user_docusign_raw_xml"] = string(payload)

		// Update the signature record
		log.WithFields(f).Debugf("updating signature record: %s", signatureID)
		err = s.signatureService.UpdateSignature(ctx, signatureID, updates)
		if err != nil {
			log.WithFields(f).WithError(err).Warnf("unable to update signature record: %s", signatureID)
			return err
		}

		log.WithFields(f).Debugf("updated signature record: %s", signatureID)
	}

	// store document on S3
	log.WithFields(f).Debugf("storing signed document on S3...")
	signedDocument, err := s.GetSignedDocument(ctx, envelopeID, info.EnvelopeStatus.DocumentStatuses[0].ID)

	if err != nil {
		log.WithFields(f).WithError(err).Warnf("unable to get signed document for envelope ID: %s", envelopeID)
		return err
	}

	err = utils.UploadToS3(signedDocument, projectID, utils.ClaTypeCCLA, companyID, signatureID)
	if err != nil {
		log.WithFields(f).WithError(err).Warnf("unable to store signed document on S3")
		return err
	}

	log.WithFields(f).Debugf("signed document stored on S3")

	// Log the event
	log.WithFields(f).Debugf("logging event...")
	s.eventsService.LogEvent(&events.LogEventArgs{
		EventType:   events.CorporateSignatureSigned,
		ProjectName: claGroup.ProjectName,
		EventData: &events.CorporateSignatureSignedEventData{
			ProjectName:   claGroup.ProjectName,
			CompanyName:   companyModel.CompanyName,
			SignatoryName: getUserName(user),
		},
		CLAGroupID:  projectID,
		UserID:      user.UserID,
		CompanyID:   companyID,
		CompanySFID: companyModel.CompanyExternalID,
	})
	err = github.UpdateCacheAfterSignature(ctx, user, signature.ProjectID)
	if err != nil {
		log.WithFields(f).WithError(err).Warnf("unable to update cache for company: %v, user: %s, project ID: %s", companyID, user.UserID, signature.ProjectID)
	}

	// Check if project is a gerrit instance
	//	var gerrits []*v1Models.Gerrit
	//	gerritList, err := s.gerritService.GetClaGroupGerrits(ctx, projectID)
	//	if err != nil {
	//		log.WithFields(f).WithError(err).Warnf("unable to get gerrit instances for project: %s", projectID)
	//		gerrits = []*v1Models.Gerrit{}
	//	} else {
	//		log.WithFields(f).Debugf("gerrit instances found for project: %s", projectID)
	//		gerrits = gerritList.List
	//	}
	//
	//	// Add User to Gerrit Group
	//	if len(gerrits) > 0 {
	//		if user.LfUsername != "" {
	//			log.WithFields(f).Debugf("adding user to gerrit group: %s", user.LfUsername)
	//			err = s.gerritService.AddUserToGroup(ctx, nil, projectID, user.LfUsername, utils.ClaTypeCCLA)
	//			if err != nil {
	//				log.WithFields(f).WithError(err).Warnf("unable to add user to gerrit group")
	//				return err
	//			}
	//		} else {
	//			log.WithFields(f).Warnf("user LF username is empty")
	//		}
	//	}

	return nil

}

func (s *service) RequestIndividualSignature(ctx context.Context, input *models.IndividualSignatureInput, preferredEmail string) (*models.IndividualSignatureOutput, error) {
	f := logrus.Fields{
		"functionName":   "sign.RequestIndividualSignature",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"projectID":      *input.ProjectID,
		"returnURL":      input.ReturnURL,
		"returnURLType":  input.ReturnURLType,
		"userID":         *input.UserID,
	}

	/**
	1. Ensure this is a valid user
	2. Ensure this is a valid project
	3. Check for active signature object with this project. If the user has signed the most recent version they should not be able to sign again.
	4. Generate signature callback url
	5. Get signature return URL
	6. Get latest document
	7. if the CCLA/ICLA template is missing we wont have a document and return an error
	8. Create new signature object
	9. Set signature ACL
	10. Populate sign url
	11. Save signature
	**/

	// 1. Ensure this is a valid user
	log.WithFields(f).Debugf("looking up user by ID: %s", *input.UserID)
	user, err := s.userService.GetUser(*input.UserID)
	if err != nil || user == nil {
		log.WithFields(f).WithError(err).Warnf("unable to lookup user by ID: %s", *input.UserID)
		return nil, err
	}

	// 2. Ensure this is a valid project
	log.WithFields(f).Debugf("looking up project by ID: %s", *input.ProjectID)
	claGroup, err := s.claGroupService.GetCLAGroup(ctx, *input.ProjectID)
	if err != nil || claGroup == nil {
		log.WithFields(f).WithError(err).Warnf("unable to lookup project by ID: %s", *input.ProjectID)
		return nil, err
	}

	// 3. Check for active signature object with this project. If the user has signed the most recent version they should not be able to sign again.
	log.WithFields(f).Debugf("checking for active signature object with this project...")

	sigParams := sigs.GetUserSignaturesParams{
		UserID:   *input.UserID,
		UserName: &user.Username,
	}
	userSignatures, err := s.signatureService.GetUserSignatures(ctx, sigParams, input.ProjectID)
	if err != nil {
		log.WithFields(f).WithError(err).Warnf("unable to lookup user signatures by user ID: %s", *input.UserID)
		return nil, err
	}
	log.WithFields(f).Debugf("found %d signatures for user: %s", len(userSignatures.Signatures), *input.UserID)
	blocked, blockErr := s.userHasInvalidatedIcla(ctx, sigParams, input.ProjectID)
	if blockErr != nil {
		log.WithFields(f).WithError(blockErr).Warnf("unable to check for an invalidated ICLA for user: %s", *input.UserID)
		return nil, blockErr
	}
	if blocked {
		log.WithFields(f).Warnf("user %s has an invalidated ICLA for project %s - blocking a new individual signature", *input.UserID, *input.ProjectID)
		return nil, ErrIclaInvalidated
	}
	latestSignature := getLatestSignature(userSignatures.Signatures)

	// loading latest document
	log.WithFields(f).Debugf("loading latest individual document for project: %s", *input.ProjectID)
	latestDocument, err := common.GetCurrentDocument(ctx, claGroup.ProjectIndividualDocuments)

	log.WithFields(f).Debugf("latest document discovered: %+v", latestDocument)

	if err != nil {
		log.WithFields(f).WithError(err).Warnf("unable to lookup latest individual document for project: %s", *input.ProjectID)
		return nil, err
	}

	if common.AreClaGroupDocumentsEqual(latestDocument, v1Models.ClaGroupDocument{}) {
		log.WithFields(f).WithError(err).Warnf("unable to lookup latest individual document for project: %s", *input.ProjectID)
		return nil, errors.New("unable to lookup latest individual document for project")
	}

	// creating individual default values
	log.WithFields(f).Debugf("creating individual default values...")
	defaultValues := s.createDefaultIndividualValues(user, preferredEmail, false)
	log.WithFields(f).Debugf("default values: %d", len(defaultValues))

	// 4. Generate signature callback url
	log.WithFields(f).Debugf("generating signature callback url...")
	activeSignatureMetadata, err := s.storeRepository.GetActiveSignatureMetaData(ctx, *input.UserID)
	if err != nil {
		log.WithFields(f).WithError(err).Warnf("unable to get active signature meta data for user: %s", *input.UserID)
		return nil, err
	}

	log.WithFields(f).Debugf("active signature metadata: %+v", activeSignatureMetadata)

	log.WithFields(f).Debugf("generating signature callback url...")
	var callBackURL string

	if strings.ToLower(input.ReturnURLType) == utils.GitHubType {
		callBackURL, err = s.getIndividualSignatureCallbackURL(ctx, *input.UserID, activeSignatureMetadata)
		if err != nil {
			log.WithFields(f).WithError(err).Warnf("unable to get signature callback url for user: %s", *input.UserID)
			return nil, err
		}

	} else if strings.ToLower(input.ReturnURLType) == utils.GitLabLower {
		callBackURL, err = s.getIndividualSignatureCallbackURLGitlab(ctx, *input.UserID, activeSignatureMetadata)
		if err != nil {
			log.WithFields(f).WithError(err).Warnf("unable to get signature callback url for user: %s", *input.UserID)
			return nil, err
		}
	}

	log.WithFields(f).Debugf("signature callback url: %s", callBackURL)

	var acl string
	if strings.ToLower(input.ReturnURLType) == utils.GitHubType {
		acl = fmt.Sprintf("%s:%s", strings.ToLower(input.ReturnURLType), user.GithubID)
	} else if strings.ToLower(input.ReturnURLType) == "gitlab" {
		acl = fmt.Sprintf("%s:%s", strings.ToLower(input.ReturnURLType), user.GitlabID)
	}

	if utils.IsSelfServeActiveSignature(activeSignatureMetadata) {
		if !selfServeSessionMatchesProject(activeSignatureMetadata, *input.ProjectID) {
			log.WithFields(f).Warnf("self serve signing session does not belong to cla group: %s", *input.ProjectID)
			return nil, errors.New("the active signing session belongs to a different cla group")
		}
		acl = selfServeSignatureACL(activeSignatureMetadata, user)
	}

	log.WithFields(f).Debugf("acl: %s", acl)

	majorVersion, err := strconv.Atoi(latestDocument.DocumentMajorVersion)

	if err != nil {
		log.WithFields(f).WithError(err).Warnf("unable to convert document major version to int: %s", latestDocument.DocumentMajorVersion)
		return nil, err
	}

	minorVersion, err := strconv.Atoi(latestDocument.DocumentMinorVersion)

	if err != nil {
		log.WithFields(f).WithError(err).Warnf("unable to convert document minor version to int: %s", latestDocument.DocumentMinorVersion)
		return nil, err
	}

	if latestSignature != nil {
		log.WithFields(f).Debugf("comparing latest signature document version: %s to latest document version: %s", latestSignature.SignatureDocumentMajorVersion, latestDocument.DocumentMajorVersion)
		if latestDocument.DocumentMajorVersion == latestSignature.SignatureDocumentMajorVersion {

			log.WithFields(f).Warnf("user: already has a signature with this project: %s", *input.ProjectID)

			// Regenerate and set the signing URL - This will update the signature record
			log.WithFields(f).Debugf("regenerating signing URL for user: %s", *input.UserID)
			return s.regenerateSignURL(ctx, f, latestSignature, user, string(input.ReturnURL), input.ReturnURLType, callBackURL, []string{acl}, majorVersion, minorVersion, defaultValues, preferredEmail, *input.ProjectID)
		} else {
			log.WithFields(f).Debugf("user does NOT have a signature with this project : %s", *input.ProjectID)
		}

	}

	// 5. Get signature return URL
	log.WithFields(f).Debugf("getting signature return url...")
	var returnURL string
	if input.ReturnURL.String() == "" {
		log.WithFields(f).Warnf("signature return url is empty")
		returnURL, err = s.getActiveSignatureReturnURL(ctx, *input.UserID, activeSignatureMetadata)
		if err != nil {
			log.WithFields(f).WithError(err).Warnf("unable to get active signature return url for user: %s", *input.UserID)
			return nil, err
		}
		if returnURL == "" {
			log.WithFields(f).Warnf("signature return url is empty")
			return &models.IndividualSignatureOutput{
				UserID:    *input.UserID,
				ProjectID: *input.ProjectID,
			}, nil
		}
	}

	// 6. Get latest document
	log.WithFields(f).Debugf("getting latest document...")
	document, err := common.GetCurrentDocument(ctx, claGroup.ProjectIndividualDocuments)
	if err != nil {
		log.WithFields(f).WithError(err).Warnf("unable to get latest document for project: %s", *input.ProjectID)
		return nil, err
	}

	// 7. if the CCLA/ICLA template is missing we wont have a document and return an error
	if common.AreClaGroupDocumentsEqual(document, v1Models.ClaGroupDocument{}) {
		log.WithFields(f).WithError(err).Warnf("unable to get latest document for project: %s", *input.ProjectID)
		return nil, errors.New("unable to get latest document for project")
	}

	// 8. Create new signature object
	log.WithFields(f).Debugf("creating new signature object...")
	signatureID := uuid.Must(uuid.NewV4()).String()
	_, currentTime := utils.CurrentTime()

	itemSignature := signatures.ItemSignature{
		SignatureID:                   signatureID,
		DateCreated:                   currentTime,
		DateModified:                  currentTime,
		SignatureSigned:               false,
		SignatureApproved:             true,
		SignatureEmbargoAcked:         true,
		SignatureDocumentMajorVersion: majorVersion,
		SignatureDocumentMinorVersion: minorVersion,
		SignatureReferenceID:          *input.UserID,
		SignatureReferenceName:        getUserName(user),
		SignatureType:                 utils.SignatureTypeCLA,
		SignatureReturnURLType:        input.ReturnURLType,
		SignatureProjectID:            *input.ProjectID,
		SignatureReturnURL:            input.ReturnURL.String(),
		SignatureCallbackURL:          callBackURL,
		SignatureReferenceType:        "user",
		SignatureACL:                  []string{acl},
		SignatureReferenceNameLower:   strings.ToLower(getUserName(user)),
	}
	stampUserIdentity(&itemSignature, user)

	// 10. Populate sign url
	log.WithFields(f).Debugf("populating sign url...")
	err = s.populateSignURL(ctx, &itemSignature, callBackURL, "", "", false, "", "", defaultValues, preferredEmail)
	if err != nil {
		log.WithFields(f).WithError(err).Warnf("unable to populate sign url for user: %s", *input.UserID)
		return nil, err
	}

	log.WithFields(f).Debugf("Updated signature: %s", itemSignature.SignatureID)

	return &models.IndividualSignatureOutput{
		UserID:      itemSignature.SignatureReferenceID,
		ProjectID:   itemSignature.SignatureProjectID,
		SignatureID: itemSignature.SignatureID,
		SignURL:     itemSignature.SignatureSignURL,
	}, nil
}

// selfServeSessionMatchesProject keeps a session prepared for one CLA group from driving a signing
// request for another - the request endpoint carries no token of its own
func selfServeSessionMatchesProject(metadata map[string]interface{}, projectID string) bool {
	sessionProjectID, ok := metadata["project_id"].(string)
	if !ok || strings.TrimSpace(sessionProjectID) == "" {
		return true
	}
	return sessionProjectID == projectID
}

func parseEnvelope(payload []byte) (*DocuSignEnvelopeInformation, error) {
	var info DocuSignEnvelopeInformation
	if err := xml.Unmarshal(payload, &info); err != nil {
		return nil, err
	}
	if len(info.EnvelopeStatus.RecipientStatuses) == 0 || len(info.EnvelopeStatus.DocumentStatuses) == 0 {
		return nil, errors.New("docusign envelope carries no recipient or document statuses")
	}
	return &info, nil
}

// selfServeSignatureACL prefers the identity the session was prepared under and falls back to the
// user record - a Self Serve session carries no pull or merge request, so the return URL type the
// console sends does not identify the signer
func selfServeSignatureACL(metadata map[string]interface{}, user *v1Models.User) string {
	if acl, ok := metadata["acl"].(string); ok && strings.TrimSpace(acl) != "" {
		return strings.TrimSpace(acl)
	}
	switch {
	case user.GithubID != "":
		return fmt.Sprintf("github:%s", user.GithubID)
	case user.GitlabID != "":
		return fmt.Sprintf("gitlab:%s", user.GitlabID)
	default:
		return user.LfUsername
	}
}

// stampUserIdentity copies the user record's platform identities onto a signature row, filling
// only attributes the row does not already carry - MyCLAs and the PDF flows read the identity
// from the signature itself, so relying on the async dynamo-events back-fill alone leaves rows
// without a "signed as" identity whenever that lambda misses the insert
func stampUserIdentity(item *signatures.ItemSignature, user *v1Models.User) {
	if item == nil || user == nil {
		return
	}
	if item.UserGithubUsername == "" && user.GithubUsername != "" {
		item.UserGithubUsername = user.GithubUsername
	}
	if item.UserGithubID == "" && user.GithubID != "" {
		item.UserGithubID = user.GithubID
	}
	if item.UserGitlabUsername == "" && user.GitlabUsername != "" {
		item.UserGitlabUsername = user.GitlabUsername
	}
	if item.UserGitlabID == "" && user.GitlabID != "" {
		item.UserGitlabID = user.GitlabID
	}
	if item.UserLFUsername == "" && user.LfUsername != "" {
		item.UserLFUsername = user.LfUsername
	}
	if item.UserName == "" {
		if name := getUserName(user); name != "" {
			item.UserName = name
		}
	}
	if item.UserEmail == "" {
		if email := utils.GetBestEmail(user); email != "" {
			item.UserEmail = email
		}
	}
}

// regeneratedItemSignature rebuilds the signature row backing a regenerated sign URL. The save
// that follows rewrites the whole record, so it prefers the stored row - keeping every attribute
// the API model does not carry (identity, DocuSign audit trail, invalidation details), whose loss
// historically produced ICLAs without a "signed as" identity. A transient read error is
// propagated (failing the request beats silently corrupting the stored row); only when the row
// genuinely does not exist does it fall back to the attributes exposed by the API model
func (s *service) regeneratedItemSignature(ctx context.Context, latestSignature *v1Models.Signature, returnURL, returnURLType, callbackURL string, acl []string, majorVersion, minorVersion int) (signatures.ItemSignature, error) {
	f := logrus.Fields{
		"functionName":   "sign.regeneratedItemSignature",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"signatureID":    latestSignature.SignatureID,
	}
	_, currentTime := utils.CurrentTime()
	itemSignature := signatures.ItemSignature{
		SignatureID:                   latestSignature.SignatureID,
		DateCreated:                   latestSignature.SignatureCreated,
		DateModified:                  currentTime,
		SignatureReferenceType:        latestSignature.SignatureReferenceType,
		SignatureEnvelopeID:           latestSignature.SignatureEnvelopeID,
		SignatureType:                 latestSignature.SignatureType,
		SignatureReferenceID:          latestSignature.SignatureReferenceID,
		SignatureProjectID:            latestSignature.ProjectID,
		SignatureApproved:             latestSignature.SignatureApproved,
		SignatureSigned:               latestSignature.SignatureSigned,
		SignatureEmbargoAcked:         true,
		SignatureReferenceName:        latestSignature.SignatureReferenceName,
		SignatureReferenceNameLower:   latestSignature.SignatureReferenceNameLower,
		SignedOn:                      latestSignature.SignedOn,
		SignatureReturnURL:            returnURL,
		SignatureReturnURLType:        returnURLType,
		SignatureCallbackURL:          callbackURL,
		SignatureACL:                  acl,
		SignatureDocumentMajorVersion: majorVersion,
		SignatureDocumentMinorVersion: minorVersion,
	}
	if rawSignature, rawErr := s.signatureService.GetItemSignature(ctx, latestSignature.SignatureID); rawErr != nil {
		log.WithFields(f).WithError(rawErr).Warnf("unable to load the stored signature record: %s - aborting regeneration to avoid a lossy rewrite", latestSignature.SignatureID)
		return signatures.ItemSignature{}, rawErr
	} else if rawSignature == nil {
		log.WithFields(f).Warnf("stored signature record not found: %s - regenerating from the API model (lossy rewrite)", latestSignature.SignatureID)
	} else {
		rawSignature.DateModified = currentTime
		rawSignature.SignatureReturnURL = returnURL
		rawSignature.SignatureReturnURLType = returnURLType
		rawSignature.SignatureCallbackURL = callbackURL
		rawSignature.SignatureACL = acl
		rawSignature.SignatureDocumentMajorVersion = majorVersion
		rawSignature.SignatureDocumentMinorVersion = minorVersion
		rawSignature.SignatureEmbargoAcked = true
		itemSignature = *rawSignature
	}
	return itemSignature, nil
}

// regenerateSignURL is the shared regenerate flow for GitHub/GitLab and Gerrit ICLAs when the
// user already holds a signature for the current document major version: rebuild the stored row
// losslessly, re-stamp the signer identity, request a fresh DocuSign sign URL and build the API
// output. A row-load error aborts the request rather than risking a lossy rewrite
func (s *service) regenerateSignURL(ctx context.Context, f logrus.Fields, latestSignature *v1Models.Signature, user *v1Models.User, returnURL, returnURLType, callbackURL string, acl []string, majorVersion, minorVersion int, defaultValues map[string]interface{}, preferredEmail, projectID string) (*models.IndividualSignatureOutput, error) {
	itemSignature, regenErr := s.regeneratedItemSignature(ctx, latestSignature, returnURL, returnURLType, callbackURL, acl, majorVersion, minorVersion)
	if regenErr != nil {
		log.WithFields(f).WithError(regenErr).Warnf("unable to regenerate the signature record: %s", latestSignature.SignatureID)
		return nil, regenErr
	}
	stampUserIdentity(&itemSignature, user)
	if signErr := s.populateSignURL(ctx, &itemSignature, callbackURL, "", "", false, "", "", defaultValues, preferredEmail); signErr != nil {
		log.WithFields(f).WithError(signErr).Warnf("unable to populate sign url for signature: %s", latestSignature.SignatureID)
		return nil, signErr
	}

	return &models.IndividualSignatureOutput{
		SignURL:     itemSignature.SignatureSignURL,
		SignatureID: latestSignature.SignatureID,
		UserID:      latestSignature.SignatureReferenceID,
		ProjectID:   projectID,
	}, nil
}

func getUserName(user *v1Models.User) string {

	if user.Username != "" {
		return user.Username
	}
	if user.LfUsername != "" {
		return user.LfUsername
	}

	if user.GithubUsername != "" {
		return user.GithubUsername
	}
	if user.GitlabUsername != "" {
		return user.GitlabUsername
	}
	return ""
}

// metadataStringValue extracts a string value from metadata and validates it.
func metadataStringValue(metadata map[string]interface{}, key string) (string, error) {
	if metadata == nil {
		return "", fmt.Errorf("missing %s in metadata", key)
	}
	v, ok := metadata[key]
	if !ok || v == nil {
		return "", fmt.Errorf("missing %s in metadata", key)
	}
	s := strings.TrimSpace(fmt.Sprintf("%v", v))
	if s == "" || s == "<nil>" {
		return "", fmt.Errorf("missing %s in metadata", key)
	}
	return s, nil
}

func (s *service) getIndividualSignatureCallbackURLGitlab(ctx context.Context, userID string, metadata map[string]interface{}) (string, error) {
	f := logrus.Fields{
		"functionName": "sign.getIndividualSignatureCallbackURLGitlab",
		"userID":       userID,
	}

	log.WithFields(f).Debugf("generating signature callback url...")
	var err error
	var repositoryID string
	var mergeRequestID string

	if metadata == nil {
		metadata, err = s.storeRepository.GetActiveSignatureMetaData(ctx, userID)
		if err != nil {
			log.WithFields(f).WithError(err).Warnf("unable to get active signature meta data for user: %s", userID)
			return "", err
		}
	}

	if utils.IsSelfServeActiveSignature(metadata) {
		log.WithFields(f).Debug("self serve signing session - using the no merge request callback")
		return fmt.Sprintf("%s/v4/signed/self-serve/individual/%s", s.ClaV4ApiURL, userID), nil
	}

	repositoryID, err = metadataStringValue(metadata, "repository_id")
	if err != nil {
		log.WithFields(f).WithError(err).Warnf("unable to get repository ID for user: %s", userID)
		return "", err
	}

	mergeRequestID, err = metadataStringValue(metadata, "merge_request_id")
	if err != nil {
		log.WithFields(f).WithError(err).Warnf("unable to get merge request ID for user: %s", userID)
		return "", err
	}

	// Get repository
	log.WithFields(f).Debugf("getting repository by external ID: %s", repositoryID)
	gitlabRepo, err := s.repositoryService.GetRepositoryByExternalID(ctx, repositoryID)
	if err != nil {
		log.WithFields(f).WithError(err).Warnf("unable to get organization ID for repository ID: %s", repositoryID)
		return "", err
	}

	log.WithFields(f).Debugf("searching for gitlab organization by name: %s", gitlabRepo.RepositoryOrganizationName)
	gitlabOrg, err := s.gitlabOrgService.GetGitLabOrganizationByName(ctx, gitlabRepo.RepositoryOrganizationName)
	if err != nil {
		log.WithFields(f).WithError(err).Warnf("unable to get organization ID for repository ID: %s", repositoryID)
		return "", err
	}

	if gitlabOrg.OrganizationID == "" {
		err = errors.New("missing organization ID for GitLab repository")
		log.WithFields(f).WithError(err).Warnf("unable to get organization ID for repository ID: %s", repositoryID)
		return "", err
	}

	// s.ClaV4ApiURL = "https://a970-102-217-56-29.ngrok-free.app"
	return fmt.Sprintf("%s/v4/signed/gitlab/individual/%s/%s/%s/%s", s.ClaV4ApiURL, userID, gitlabOrg.OrganizationID, repositoryID, mergeRequestID), nil

}

func (s *service) getIndividualSignatureCallbackURL(ctx context.Context, userID string, metadata map[string]interface{}) (string, error) {
	f := logrus.Fields{
		"functionName": "sign.getIndividualSignatureCallbackURL",
		"userID":       userID,
	}

	log.WithFields(f).Debugf("generating signature callback url...")
	var err error
	var installationId int64
	var repositoryID string
	var pullRequestID string

	if metadata == nil {
		metadata, err = s.storeRepository.GetActiveSignatureMetaData(ctx, userID)
		if err != nil {
			log.WithFields(f).WithError(err).Warnf("unable to get active signature meta data for user: %s", userID)
			return "", err
		}
	}

	if utils.IsSelfServeActiveSignature(metadata) {
		log.WithFields(f).Debug("self serve signing session - using the no pull request callback")
		return fmt.Sprintf("%s/v4/signed/self-serve/individual/%s", s.ClaV4ApiURL, userID), nil
	}

	repositoryID, err = metadataStringValue(metadata, "repository_id")
	if err != nil {
		log.WithFields(f).WithError(err).Warnf("unable to get repository ID for user: %s", userID)
		return "", err
	}

	log.WithFields(f).Debugf("found repository ID: %s", repositoryID)

	pullRequestID, err = metadataStringValue(metadata, "pull_request_id")
	if err != nil {
		log.WithFields(f).WithError(err).Warnf("unable to get pull request ID for user: %s", userID)
		return "", err
	}

	log.WithFields(f).Debugf("found pull request ID: %s", pullRequestID)

	// Get installation ID through a helper function
	installationId, err = s.getInstallationIDFromRepositoryID(ctx, repositoryID)
	if err != nil {
		log.WithFields(f).WithError(err).Warnf("unable to get github organization for repository ID: %s", repositoryID)
		return "", err
	}

	callbackURL := fmt.Sprintf("%s/v4/signed/individual/%d/%s/%s", s.ClaV4ApiURL, installationId, repositoryID, pullRequestID)
	return callbackURL, nil
}

func (s *service) getInstallationIDFromRepositoryID(ctx context.Context, repositoryID string) (int64, error) {
	var installationId int64
	f := logrus.Fields{
		"functionName": "sign.getInstallationIDFromRepositoryID",
		"repositoryID": repositoryID,
	}
	// Get installation ID through a helper function
	log.WithFields(f).Debugf("getting repository for ID=%s...", repositoryID)
	githubRepository, err := s.repositoryService.GetRepositoryByExternalID(ctx, repositoryID)
	if err != nil {
		log.WithFields(f).WithError(err).Warnf("unable to get installation ID for repository ID: %s", repositoryID)
		return 0, err
	}

	// Get github organization
	log.WithFields(f).Debugf("getting github organization...")
	githubOrg, err := s.githubOrgService.GetGitHubOrganizationByName(ctx, githubRepository.RepositoryOrganizationName)

	if err != nil {
		log.WithFields(f).WithError(err).Warnf("unable to get github organization for repository ID: %s", repositoryID)
		return 0, err
	}

	installationId = githubOrg.OrganizationInstallationID
	if installationId == 0 {
		err = fmt.Errorf("installation ID missing for repository ID: %s", repositoryID)
		log.WithFields(f).WithError(err).Warnf("unable to get installation ID for repository ID: %s", repositoryID)
		return 0, err
	}

	return installationId, nil
}

//nolint:gocyclo
func (s *service) populateSignURL(ctx context.Context,
	latestSignature *signatures.ItemSignature, callbackURL string,
	authorityOrSignatoryName, authorityOrSignatoryEmail string,
	sendAsEmail bool,
	claManagerName, claManagerEmail string,
	defaultValues map[string]interface{}, preferredEmail string) error {

	f := logrus.Fields{
		"functionName": "sign.populateSignURL",
		"callbackURL":  callbackURL,
	}
	log.WithFields(f).Debugf("populating sign url...")
	signatureReferenceType := latestSignature.SignatureReferenceType

	log.WithFields(f).Debugf("signatureReferenceType: %s", signatureReferenceType)
	log.WithFields(f).Debugf("processing signing request...")
	log.WithFields(f).Debugf("latestSignature: %s", latestSignature.SignatureID)

	var userSignatureName string
	var userSignatureEmail string
	var document v1Models.ClaGroupDocument
	var project *v1Models.ClaGroup
	var companyModel *v1Models.Company
	var err error
	var signer DocuSignRecipient
	var emailBody string
	var emailSubject string

	// populate user details
	userDetails, err := s.populateUserDetails(ctx, signatureReferenceType, latestSignature, claManagerName, claManagerEmail, sendAsEmail, preferredEmail)
	if err != nil {
		log.WithFields(f).WithError(err).Warnf("unable to populate user details for signatureReferenceType: %s", signatureReferenceType)
		return err
	}

	userSignatureName = userDetails.userSignatureName
	userSignatureEmail = userDetails.userSignatureEmail
	companyModel = userDetails.company

	// Get the document template to sign
	log.WithFields(f).Debugf("getting document template to sign...")
	project, err = s.projectRepo.GetCLAGroupByID(ctx, latestSignature.SignatureProjectID, DontLoadRepoDetails)
	if err != nil {
		log.WithFields(f).WithError(err).Warnf("unable to lookup project by ID: %s", latestSignature.SignatureProjectID)
		return err
	}

	if project == nil {
		log.WithFields(f).WithError(err).Warnf("unable to lookup project by ID: %s", latestSignature.SignatureProjectID)
		return errors.New("no project lookup error")
	}

	if signatureReferenceType == utils.SignatureReferenceTypeCompany {
		log.WithFields(f).Debugf("loading project corporate document...")
		document, err = common.GetCurrentDocument(ctx, project.ProjectCorporateDocuments)
		if err != nil {
			log.WithFields(f).WithError(err).Warnf("unable to lookup project corporate document for project: %s", latestSignature.SignatureProjectID)
			return err
		}
	} else {
		log.WithFields(f).Debugf("loading project individual document...")
		document, err = common.GetCurrentDocument(ctx, project.ProjectIndividualDocuments)
		if err != nil {
			log.WithFields(f).WithError(err).Warnf("unable to lookup project individual document for project: %s", latestSignature.SignatureProjectID)
			return err
		}
	}

	// Void the existing envelope to prevent multiple envelopes pending for a signer
	envelopeID := latestSignature.SignatureEnvelopeID
	if envelopeID != "" {
		message := fmt.Sprintf("You are getting this message because your DocuSign Session for project %s expired. A new session will be in place for your signing process.", project.ProjectName)
		log.WithFields(f).Debug(message)
		err = s.VoidEnvelope(ctx, envelopeID, message)
		if err != nil {
			log.WithFields(f).WithError(err).Warnf("DocuSign error while voiding the envelope - regardless, continuing on..., error: %s", err)
		}
	}

	// create a new source and rand object
	src := rand.NewSource(time.Now().UnixNano())
	r := rand.New(src) //nolint:gosec

	randomInteger := r.Intn(1000000) //nolint:gosec
	documentID := strconv.Itoa(randomInteger)

	tab := getTabsFromDocument(&document, documentID, defaultValues)

	// # Create the envelope request object

	if sendAsEmail {
		log.WithFields(f).Warn("assigning signatory name/email")
		signatoryEmail := authorityOrSignatoryEmail
		signatoryName := authorityOrSignatoryName

		var projectName string
		var companyName string

		if project != nil {
			projectName = project.ProjectName
		}

		if companyModel != nil {
			companyName = companyModel.CompanyName
		}

		pcgs, pcgErr := s.projectClaGroupsRepo.GetProjectsIdsForClaGroup(ctx, project.ProjectID)
		if pcgErr != nil {
			log.WithFields(f).Debugf("problem fetching project cla groups by id :%s, err: %+v", project.ProjectID, pcgErr)
			return pcgErr
		}

		if len(pcgs) == 0 {
			log.WithFields(f).Debugf("no project cla groups found for project id :%s", project.ProjectID)
			return errors.New("no project cla groups found for project id")
		}

		var projectNames []string
		for _, pcg := range pcgs {
			projectNames = append(projectNames, pcg.ProjectName)
		}

		if len(projectNames) == 0 {
			projectNames = []string{projectName}
		}

		claSignatoryParams := &ClaSignatoryEmailParams{
			ClaGroupName:    project.ProjectName,
			SignatoryName:   signatoryName,
			CompanyName:     companyName,
			ProjectNames:    projectNames,
			ProjectVersion:  project.Version,
			ClaManagerName:  claManagerName,
			ClaManagerEmail: claManagerEmail,
		}

		emailSubject, emailBody = claSignatoryEmailContent(*claSignatoryParams)
		log.WithFields(f).Debugf("subject: %s, body: %d bytes", emailSubject, len(emailBody))

		signer = DocuSignRecipient{
			Email:       signatoryEmail,
			Name:        signatoryName,
			Tabs:        tab,
			RecipientId: "1",
			RoleName:    "signer",
		}

	} else {
		// This will be the Initial CLA Manager
		signatoryName := userSignatureName
		signatoryEmail := userSignatureEmail

		// Assigning a clientUserId does not send an email.
		// It assumes that the user handles the communication with the client.
		// In this case, the user opened the docusign document to manually sign it.
		// Thus the email does not need to be sent.

		// # Max length for emailSubject is 100 characters - guard/truncate if necessary
		emailSubject = fmt.Sprintf("EasyCLA: CLA Signature Request for %s", project.ProjectName)
		if len(emailSubject) > 100 {
			emailSubject = emailSubject[:97] + "..."
		}

		// # Update Signed for label according to signature_type (company or name)
		var userIdentifier string
		if signatureReferenceType == utils.SignatureReferenceTypeCompany && companyModel != nil {
			userIdentifier = companyModel.CompanyName
		} else {
			if signatoryName == "Unknown" || signatoryName == "" {
				userIdentifier = signatoryEmail
			} else {
				userIdentifier = signatoryName
			}
		}

		emailBody = fmt.Sprintf("CLA Sign Request for %s", userIdentifier)

		signer = DocuSignRecipient{
			Email:        signatoryEmail,
			Name:         signatoryName,
			Tabs:         tab,
			RecipientId:  "1",
			ClientUserId: latestSignature.SignatureID,
			RoleName:     "signer",
		}
	}

	contentType := document.DocumentContentType
	var pdf []byte

	if document.DocumentS3URL != "" {
		log.WithFields(f).Debugf("getting document resource from s3: %s...", document.DocumentS3URL)
		pdf, err = s.getDocumentResource(document.DocumentS3URL)
		if err != nil {
			log.WithFields(f).WithError(err).Warnf("unable to get document resource from s3 for document: %s", document.DocumentS3URL)
			return err
		}
	} else if strings.HasPrefix(contentType, "url+") {
		log.WithFields(f).Debugf("getting document resource from url...")
		pdfURL := document.DocumentContent
		pdf, err = s.getDocumentResource(pdfURL)
		if err != nil {
			log.WithFields(f).WithError(err).Warnf("unable to get document resource from url: %s", pdfURL)
			return err
		}
	} else if strings.HasPrefix(contentType, "storage+") {
		documentFileID := strings.TrimSpace(document.DocumentFileID)
		if documentFileID == "" {
			return fmt.Errorf("storage document has empty document_file_id for signature %s", latestSignature.SignatureID)
		}

		log.WithFields(f).Debugf("getting document resource from storage: %s...", documentFileID)
		pdf, err = utils.DownloadFromS3(documentFileID)
		if err != nil {
			log.WithFields(f).WithError(err).Warnf("unable to get document resource from storage: %s", documentFileID)
			return err
		}
	} else {
		log.WithFields(f).Debugf("getting document resource from content...")
		content := document.DocumentContent
		pdf = []byte(content)
	}

	documentName := document.DocumentName
	log.WithFields(f).Debugf("documentName: %s", documentName)
	log.WithFields(f).Debugf("contentType: %s", contentType)

	docusignDocument := DocuSignDocument{
		Name:           documentName,
		DocumentId:     documentID,
		FileExtension:  "pdf",
		FileFormatHint: "pdf",
		Order:          "1",
		DocumentBase64: base64.StdEncoding.EncodeToString(pdf),
	}

	var envelopeRequest DocuSignEnvelopeRequest

	if callbackURL != "" {
		// Webhook properties for callbacks after the user signs the document.
		// Ensure that a webhook is returned on the status "Completed" where
		// all signers on a document finish signing the document.
		log.WithFields(f).Debugf("setting up webhook properties with callback url: %s", callbackURL)
		recipientEvents := []DocuSignRecipientEvent{
			{
				// EnvelopeEventStatusCode: "Completed",
				RecipientEventStatusCode: "Completed",
			},
		}

		eventNotification := DocuSignEventNotification{
			URL:            callbackURL,
			LoggingEnabled: true,
			// EnvelopeEvents: recipientEvents,
			RecipientEvents: recipientEvents,
		}

		envelopeRequest = DocuSignEnvelopeRequest{
			Documents: []DocuSignDocument{
				docusignDocument,
			},
			EmailSubject:      emailSubject,
			EmailBlurb:        emailBody,
			EventNotification: eventNotification,
			Status:            "sent",
			Recipients: DocuSignRecipientType{
				Signers: []DocuSignRecipient{
					signer,
				},
			},
		}

	} else {

		envelopeRequest = DocuSignEnvelopeRequest{
			Documents: []DocuSignDocument{
				docusignDocument,
			},
			EmailSubject: emailSubject,
			EmailBlurb:   emailBody,
			Status:       "sent",
			Recipients: DocuSignRecipientType{
				Signers: []DocuSignRecipient{
					signer,
				},
			},
		}

	}

	envelopeResponse, err := s.PrepareSignRequest(ctx, &envelopeRequest)

	if err != nil {
		log.WithFields(f).WithError(err).Warnf("unable to create envelope for user: %s", latestSignature.SignatureReferenceID)
		return err
	}

	log.WithFields(f).Debugf("envelopeID: %s", envelopeResponse.EnvelopeId)

	if !sendAsEmail {
		// The URL the user will be redirected to after signing.
		// This route will be in charge of extracting the signature's return_url and redirecting.
		recipients, recipientErr := s.getEnvelopeRecipients(ctx, envelopeResponse.EnvelopeId)
		if recipientErr != nil {
			log.WithFields(f).Debugf("unable to fetch recipients for envelope: %s", envelopeResponse.EnvelopeId)
			return recipientErr
		}

		if len(recipients) == 0 {
			log.WithFields(f).Debugf("no envelope recipients found : %s", envelopeResponse.EnvelopeId)
			return errors.New("no envelope recipients found")
		}
		recipient := recipients[0]
		returnURL := fmt.Sprintf("%s/v2/return-url/%s", s.ClaV1ApiURL, recipient.ClientUserId)

		log.WithFields(f).Debugf("generating signature sign_url, using return-url as: %s", returnURL)
		signURL, signErr := s.GetSignURL(signer.Email, signer.RecipientId, signer.Name, signer.ClientUserId, envelopeResponse.EnvelopeId, returnURL)

		if signErr != nil {
			log.WithFields(f).WithError(err).Warnf("unable to get sign url for user: %s", latestSignature.SignatureReferenceID)
			return signErr
		}

		log.WithFields(f).Debug("setting signature sign_url")
		latestSignature.SignatureSignURL = signURL
	}

	// Save Envelope ID in signature.
	log.WithFields(f).Debugf("saving signature to database...")
	latestSignature.SignatureEnvelopeID = envelopeResponse.EnvelopeId

	log.WithFields(f).Debugf("signature: %s, envelope: %s", latestSignature.SignatureID, latestSignature.SignatureEnvelopeID)

	if err != nil {
		log.WithFields(f).WithError(err).Warnf("unable to save signature to database for user: %s", latestSignature.SignatureID)
		return err
	}

	err = s.signatureService.SaveOrUpdateSignature(ctx, latestSignature)
	if err != nil {
		log.WithFields(f).WithError(err).Warnf("unable to save signature to database for user: %s", latestSignature.SignatureID)
		return err
	}

	return nil
}

type UserSignDetails struct {
	userSignatureName  string
	userSignatureEmail string
	company            *v1Models.Company
}

func (s *service) populateUserDetails(ctx context.Context, signatureReferenceType string, latestSignature *signatures.ItemSignature, claManagerName, claManagerEmail string, sendAsEmail bool, preferredEmail string) (*UserSignDetails, error) {
	f := logrus.Fields{
		"functionName": "sign.populateUserDetails",
	}
	log.WithFields(f).Debugf("populating user details...")
	userSignDetails := &UserSignDetails{
		userSignatureName:  Unknown,
		userSignatureEmail: Unknown,
	}

	if signatureReferenceType == utils.SignatureReferenceTypeCompany {
		companyModel, err := s.companyRepo.GetCompany(ctx, latestSignature.SignatureReferenceID)
		if err != nil {
			log.WithFields(f).WithError(err).Warnf("unable to lookup company by ID: %s", latestSignature.SignatureReferenceID)
			return nil, err
		}
		if companyModel == nil {
			log.WithFields(f).WithError(err).Warnf("unable to lookup company by ID: %s", latestSignature.SignatureReferenceID)
			return nil, errors.New("no CLA manager lookup error")
		}
		userSignDetails.company = companyModel
		userSignDetails.userSignatureEmail = claManagerEmail
		userSignDetails.userSignatureName = claManagerName

	} else if signatureReferenceType == utils.SignatureReferenceTypeUser {
		if !sendAsEmail {
			userModel, userErr := s.userService.GetUser(latestSignature.SignatureReferenceID)
			if userErr != nil {
				log.WithFields(f).WithError(userErr).Warnf("unable to lookup user by ID: %s", latestSignature.SignatureReferenceID)
				return nil, userErr
			}
			log.WithFields(f).Debugf("loaded user : %s", latestSignature.SignatureReferenceID)

			if userModel == nil {
				log.WithFields(f).WithError(userErr).Warnf("unable to lookup user by ID: %s", latestSignature.SignatureReferenceID)
				msg := fmt.Sprintf("No user lookup error for user ID: %s", latestSignature.SignatureReferenceID)
				return nil, errors.New(msg)
			}

			allowLFEmail := strings.EqualFold(latestSignature.SignatureReturnURLType, "gerrit")
			if userModel.Username != "" {
				userSignDetails.userSignatureName = userModel.Username
			}
			if userEmail := getUserEmail(userModel, preferredEmail, latestSignature.SignatureReturnURLType, allowLFEmail); userEmail != "" {
				userSignDetails.userSignatureEmail = userEmail
			}
		}
	} else {
		log.WithFields(f).Warnf("unknown signature reference type: %s", signatureReferenceType)
		return nil, errors.New("unknown signature reference type")
	}
	return userSignDetails, nil
}

func (s *service) getDocumentResource(urlString string) ([]byte, error) {

	// validate the URL
	u, err := url.ParseRequestURI(urlString)
	if err != nil {
		return nil, err
	}

	resp, err := http.Get(u.String())
	if err != nil {
		return nil, err
	}

	defer func() {
		if err := resp.Body.Close(); err != nil {
			log.Warnf("error closing response body: %v", err)
		}
	}()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("failed to get document resource from url: %s, status code: %d", urlString, resp.StatusCode)
	}

	return io.ReadAll(resp.Body)
}

// Helper function to extract the docusign tabs from the document
func getTabsFromDocument(document *v1Models.ClaGroupDocument, documentID string, defaultValues map[string]interface{}) DocuSignTab {
	var docTab DocuSignTab
	f := logrus.Fields{
		"functionName": "sign.getTabsFromDocument",
		"documentID":   documentID,
	}
	log.WithFields(f).Debugf("getting tabs from document...")
	for _, tab := range document.DocumentTabs {
		var args DocuSignTabDetails
		args.DocumentId = documentID
		args.PageNumber = strconv.FormatInt(tab.DocumentTabPage, 10)
		args.XPosition = strconv.FormatInt(tab.DocumentTabPositionx, 10)
		args.YPosition = strconv.FormatInt(tab.DocumentTabPositiony, 10)
		args.Width = strconv.FormatInt(tab.DocumentTabWidth, 10)
		args.Height = strconv.FormatInt(tab.DocumentTabHeight, 10)
		args.CustomTabId = tab.DocumentTabID
		args.TabLabel = tab.DocumentTabID
		args.Name = tab.DocumentTabName

		if tab.DocumentTabAnchorString != "" {
			args.AnchorString = tab.DocumentTabAnchorString
			args.AnchorIgnoreIfNotPresent = strconv.FormatBool(tab.DocumentTabAnchorIgnoreIfNotPresent)
			args.AnchorXOffset = strconv.FormatInt(tab.DocumentTabAnchorxOffset, 10)
			args.AnchorYOffset = strconv.FormatInt(tab.DocumentTabAnchoryOffset, 10)
		}

		if defaultValues != nil {
			if value, ok := defaultValues[tab.DocumentTabID].(string); ok {
				args.Value = value
				log.WithFields(f).Debugf("setting default value for tab: %s", tab.DocumentTabID)
			} else {
				log.WithFields(f).Debugf("no default value found for tab: %s", tab.DocumentTabID)
			}
		}

		switch tab.DocumentTabType {
		case "text":
			docTab.TextTabs = append(docTab.TextTabs, args)
		case "text_unlocked":
			args.Locked = DocSignFalse
			docTab.TextTabs = append(docTab.TextTabs, args)
		case "text_optional":
			args.Required = DocSignFalse
			docTab.TextOptionalTabs = append(docTab.TextOptionalTabs, args)
		case "number":
			docTab.NumberTabs = append(docTab.NumberTabs, args)
		case "sign":
			docTab.SignHereTabs = append(docTab.SignHereTabs, args)
		case "sign_optional":
			args.Optional = "true"
			docTab.SignHereOptionalTabs = append(docTab.SignHereOptionalTabs, args)
		case "date":
			docTab.DateSignedTabs = append(docTab.DateSignedTabs, args)
		default:
			log.WithFields(f).Warnf("unknown document tab type: %s", tab.DocumentTabType)
			continue
		}
	}

	return docTab
}

// helper function to get user email
func getUserEmail(user *v1Models.User, preferredEmail string, providerType string, allowLFEmail bool) string {
	if user == nil {
		return ""
	}
	if preferredEmail != "" {
		if strings.EqualFold(providerType, "github") || strings.EqualFold(providerType, "gitlab") {
			return preferredEmail
		}

		if utils.StringInSlice(preferredEmail, user.Emails) || (allowLFEmail && user.LfEmail == strfmt.Email(preferredEmail)) {
			return preferredEmail
		}
		// For GitHub/GitLab individual-signature flows, preferredEmail comes
		// from upstream identity data and may not exist in the locally cached
		// EasyCLA emails yet. In those flows allowLFEmail is false.
		if !allowLFEmail {
			return preferredEmail
		}
	}
	if allowLFEmail && user.LfEmail != "" {
		return string(user.LfEmail)
	}
	if len(user.Emails) > 0 {
		return user.Emails[0]
	}
	return ""
}

func (s *service) createDefaultIndividualValues(user *v1Models.User, preferredEmail string, allowLFEmail bool) map[string]interface{} {
	f := logrus.Fields{
		"functionName": "sign.createDefaultIndiviualValues",
	}
	log.WithFields(f).Debug("creating individual default values...")

	defaultValues := make(map[string]interface{})

	if user != nil {
		if user.Username != "" {
			defaultValues["sign"] = user.Username
			defaultValues["full_name"] = user.Username
		}
	}

	if userEmail := getUserEmail(user, preferredEmail, "", allowLFEmail); userEmail != "" {
		defaultValues["email"] = userEmail
	}

	return defaultValues
}

func (s *service) createDefaultCorporateValues(company *v1Models.Company, signatoryName string, signatoryEmail string, managerName string, managerEmail string) map[string]interface{} {
	f := logrus.Fields{
		"functionName": "sign.createDefaultCorporateValues",
	}
	log.WithFields(f).Debugf("creating corporate default values...")

	defaultValues := make(map[string]interface{})

	if company != nil {
		if company.CompanyName != "" {
			defaultValues["corporation"] = company.CompanyName
		}
		if company.SigningEntityName != "" {
			defaultValues["corporation_name"] = company.SigningEntityName
		} else {
			defaultValues["corporation_name"] = company.CompanyName
		}
	}
	if signatoryName != "" {
		defaultValues["signatory_name"] = signatoryName
	}
	if signatoryEmail != "" {
		defaultValues["signatory_email"] = signatoryEmail
	}

	if managerName != "" {
		defaultValues["point_of_contact"] = managerName
		defaultValues["cla_manager_name"] = managerName
	}

	if managerEmail != "" {
		defaultValues["email"] = managerEmail
		defaultValues["cla_manager_email"] = managerEmail
	}

	if signatoryName != "" && signatoryEmail != "" {
		defaultValues["scheduleA"] = fmt.Sprintf("CLA Manager: %s, %s", signatoryName, signatoryEmail)
	}

	return defaultValues
}

func getLatestSignature(signatures []*v1Models.Signature) *v1Models.Signature {
	var latestSignature *v1Models.Signature
	for _, signature := range signatures {
		if latestSignature == nil {
			latestSignature = signature
		} else {
			if signature.SignatureMajorVersion > latestSignature.SignatureMajorVersion {
				latestSignature = signature
			} else if signature.SignatureMajorVersion == latestSignature.SignatureMajorVersion {
				if signature.SignatureMinorVersion > latestSignature.SignatureMinorVersion {
					latestSignature = signature
				}
			}
		}
	}
	return latestSignature
}

func hasInvalidatedIcla(signatures []*v1Models.Signature) bool {
	for _, signature := range signatures {
		if signature != nil && signature.SignatureSigned && !signature.SignatureApproved {
			return true
		}
	}
	return false
}

// iclaBlockPageSize is the per-call cap for the invalidated-ICLA lookup, far above the
// default page of 10; the helper pages past it when needed.
const iclaBlockPageSize int64 = 1000

// userHasInvalidatedIcla runs the invalidated-ICLA check on a dedicated lookup, following the
// pagination cursor until a hit or exhaustion, leaving the caller's default-sized lookup untouched.
func (s *service) userHasInvalidatedIcla(ctx context.Context, params sigs.GetUserSignaturesParams, projectID *string) (bool, error) {
	pageSize := iclaBlockPageSize
	params.PageSize = &pageSize
	for {
		userSignatures, err := s.signatureService.GetUserSignatures(ctx, params, projectID)
		if err != nil {
			return false, err
		}
		if hasInvalidatedIcla(userSignatures.Signatures) {
			return true, nil
		}
		if userSignatures.LastKeyScanned == "" {
			return false, nil
		}
		nextKey := userSignatures.LastKeyScanned
		params.NextKey = &nextKey
	}
}

func (s *service) RequestIndividualSignatureGerrit(ctx context.Context, input *models.IndividualSignatureInput) (*models.IndividualSignatureOutput, error) {
	f := logrus.Fields{
		"functionName":  "sign.RequestIndividualSignatureGerrit",
		"projectID":     input.ProjectID,
		"userID":        input.UserID,
		"returnURL":     input.ReturnURL,
		"returnURLType": input.ReturnURLType,
	}

	log.WithFields(f).Debugf("requesting individual signature for user: %s...", *input.UserID)

	// Get the user
	user, err := s.userService.GetUser(*input.UserID)
	if err != nil || user == nil {
		log.WithFields(f).WithError(err).Warnf("unable to lookup user by ID: %s", *input.UserID)
		return nil, err
	}

	// Get the project
	project, err := s.projectRepo.GetCLAGroupByID(ctx, *input.ProjectID, DontLoadRepoDetails)
	if err != nil || project == nil {
		log.WithFields(f).WithError(err).Warnf("unable to lookup project by ID: %s", *input.ProjectID)
		return nil, err
	}

	// s.ClaV4ApiURL = "https://e08f-102-219-103-105.ngrok-free.app"
	callbackURL := fmt.Sprintf("%s/v4/signed/gerrit/individual/%s", s.ClaV4ApiURL, *input.UserID)

	preferredEmail := ""
	if len(user.Emails) > 0 {
		preferredEmail = user.Emails[0]
	}

	defaultValues := s.createDefaultIndividualValues(user, preferredEmail, true)

	log.WithFields(f).Debugf("defaultValues: %d", len(defaultValues))

	sigParams := sigs.GetUserSignaturesParams{
		UserID:   *input.UserID,
		UserName: &user.Username,
	}
	userSignatures, err := s.signatureService.GetUserSignatures(ctx, sigParams, input.ProjectID)
	if err != nil {
		log.WithFields(f).WithError(err).Warnf("unable to lookup user signatures by user ID: %s", *input.UserID)
		return nil, err
	}

	blocked, blockErr := s.userHasInvalidatedIcla(ctx, sigParams, input.ProjectID)
	if blockErr != nil {
		log.WithFields(f).WithError(blockErr).Warnf("unable to check for an invalidated ICLA for user: %s", *input.UserID)
		return nil, blockErr
	}
	if blocked {
		log.WithFields(f).Warnf("user %s has an invalidated ICLA for project %s - blocking a new individual signature", *input.UserID, *input.ProjectID)
		return nil, ErrIclaInvalidated
	}

	latestSignature := getLatestSignature(userSignatures.Signatures)

	//loading latest document
	log.WithFields(f).Debugf("loading latest individual document for project: %s", *input.ProjectID)
	latestDocument, err := common.GetCurrentDocument(ctx, project.ProjectIndividualDocuments)

	if err != nil {
		log.WithFields(f).WithError(err).Warnf("unable to lookup latest individual document for project: %s", *input.ProjectID)
		return nil, err
	}

	if common.AreClaGroupDocumentsEqual(latestDocument, v1Models.ClaGroupDocument{}) {
		log.WithFields(f).WithError(err).Warnf("unable to lookup latest individual document for project: %s", *input.ProjectID)
		return nil, errors.New("unable to lookup latest individual document for project")
	}

	majorVersion, err := strconv.Atoi(latestDocument.DocumentMajorVersion)

	if err != nil {
		log.WithFields(f).WithError(err).Warnf("unable to convert document major version to int: %s", latestDocument.DocumentMajorVersion)
		return nil, err
	}

	minorVersion, err := strconv.Atoi(latestDocument.DocumentMinorVersion)

	if err != nil {
		log.WithFields(f).WithError(err).Warnf("unable to convert document minor version to int: %s", latestDocument.DocumentMinorVersion)
		return nil, err
	}

	// Get gerrits by claGroupID
	gerrits, err := s.gerritService.GetClaGroupGerrits(ctx, *input.ProjectID)
	if err != nil {
		log.WithFields(f).WithError(err).Warnf("unable to lookup gerrits by project ID: %s", *input.ProjectID)
		return nil, err
	}

	if len(gerrits.List) == 0 {
		log.WithFields(f).Warnf("no gerrits found for project ID: %s", *input.ProjectID)
		return nil, errors.New("no gerrits found for project")
	}

	returnURL := input.ReturnURL
	log.WithFields(f).Debugf("returnURL: %s", returnURL)

	if latestSignature != nil {
		log.WithFields(f).Debugf("comparing latest signature document version: %s to latest document version: %s", latestSignature.SignatureDocumentMajorVersion, latestDocument.DocumentMajorVersion)
		if latestDocument.DocumentMajorVersion == latestSignature.SignatureDocumentMajorVersion {

			log.WithFields(f).Warnf("user: already has a signature with this project: %s", *input.ProjectID)

			// Regenerate and set the signing URL - This will update the signature record
			log.WithFields(f).Debugf("regenerating signing URL for user: %s", *input.UserID)
			return s.regenerateSignURL(ctx, f, latestSignature, user, string(returnURL), input.ReturnURLType, callbackURL, []string{user.LfUsername}, majorVersion, minorVersion, defaultValues, preferredEmail, *input.ProjectID)
		} else {
			log.WithFields(f).Debugf("user does NOT have a signature with this project : %s", *input.ProjectID)
		}
	}

	// Create a new signature object
	_, currentTime := utils.CurrentTime()
	signatureID := uuid.Must(uuid.NewV4()).String()

	itemSignature := signatures.ItemSignature{
		SignatureID:                   signatureID,
		DateCreated:                   currentTime,
		DateModified:                  currentTime,
		SignatureReferenceType:        utils.SignatureReferenceTypeUser,
		SignatureSigned:               false,
		SignatureApproved:             true,
		SignatureEmbargoAcked:         true,
		SignatureType:                 utils.SignatureTypeCLA,
		SignatureReferenceID:          *input.UserID,
		SignatureReturnURLType:        input.ReturnURLType,
		SignatureProjectID:            *input.ProjectID,
		SignatureReturnURL:            string(returnURL),
		SignatureCallbackURL:          callbackURL,
		SignatureACL:                  []string{user.LfUsername},
		SignatureDocumentMajorVersion: majorVersion,
		SignatureDocumentMinorVersion: minorVersion,
		SignatureReferenceNameLower:   strings.ToLower(getUserName(user)),
	}
	stampUserIdentity(&itemSignature, user)

	log.WithFields(f).Debugf("populating sign url for user: %s...", *input.UserID)

	signErr := s.populateSignURL(ctx, &itemSignature, callbackURL, "", "", false, "", "", defaultValues, preferredEmail)
	if signErr != nil {
		log.WithFields(f).WithError(err).Warnf("unable to populate sign url for user: %s", *input.UserID)
		return nil, signErr
	}

	return &models.IndividualSignatureOutput{
		SignURL:     itemSignature.SignatureSignURL,
		SignatureID: signatureID,
		UserID:      *input.UserID,
		ProjectID:   *input.ProjectID,
	}, nil

}

func (s *service) requestCorporateSignature(ctx context.Context, apiURL string, input *requestCorporateSignatureInput, comp *v1Models.Company, proj *v1Models.ClaGroup, lfUsername string, currentUserEmail string) (*v1Models.Signature, error) {
	f := logrus.Fields{
		"functionName":      "requestCorporateSignature",
		"apiURL":            apiURL,
		"CompanyID":         input.CompanyID,
		"ProjectID":         input.ProjectID,
		"SigningEntityName": input.SigningEntityName,
		"ReturnURL":         input.ReturnURL,
		"SendAsEmail":       input.SendAsEmail,
	}
	/**
		1. Ensure User exists in easycla db, if not then create one by getting user by user service
	   	2. Create individual default values
		3. Load latest document
		4. Check for active corporate signature record for this project/company combination
		5. if signature doesn't exists then Create new signature object
		6. Set signature ACL
		7. Populate sign url
		8. Save signature
	**/
	// 1. Ensure User exists in easycla db, if not then create one by getting user by user service
	usc := userService.GetClient()
	log.WithFields(f).Debugf("Get UserProfile from easycla: %s...", lfUsername)
	claUser, err := s.userService.GetUserByUserName(lfUsername, true)
	if err != nil {
		return nil, err
	}
	if claUser == nil {
		log.WithFields(f).Debugf("Loading user by username from username: %s...", lfUsername)
		userModel, userErr := usc.GetUserByUsername(lfUsername)
		if userErr != nil {
			return nil, userErr
		}
		var lfEmail string
		var emailList []string
		emails := userModel.Emails
		if len(emails) > 0 {
			for _, email := range emails {
				if *email.IsPrimary {
					lfEmail = *email.EmailAddress
				}
				emailList = append(emailList, *email.EmailAddress)
			}
		}

		claUser, err = s.userService.CreateUser(&v1Models.User{
			Username:       userModel.Name,
			UserExternalID: userModel.ID,
			LfUsername:     lfUsername,
			Admin:          false,
			LfEmail:        strfmt.Email(lfEmail),
			Emails:         emailList,
		}, nil)
		if err != nil {
			return nil, err
		}
	}
	signatoryName := input.AuthorityName
	signatoryEmail := input.AuthorityEmail

	if input.AuthorityName == "" || input.AuthorityEmail == "" {
		signatoryName = claUser.Username
		signatoryEmail = currentUserEmail
	}

	// 2. Create individual default values
	log.WithFields(f).Debugf("creating corporate default values...")
	defaultValues := s.createDefaultCorporateValues(comp, signatoryName, signatoryEmail, claUser.Username, currentUserEmail)

	// 3. Load latest document
	log.WithFields(f).Debugf("loading latest corporate document for project: %s", input.ProjectID)
	latestDocument, err := common.GetCurrentDocument(ctx, proj.ProjectCorporateDocuments)
	if err != nil {
		log.WithFields(f).WithError(err).Warnf("unable to lookup latest corporate document for project: %s", input.ProjectID)
		return nil, err
	}

	if common.AreClaGroupDocumentsEqual(latestDocument, v1Models.ClaGroupDocument{}) {
		log.WithFields(f).WithError(err).Warnf("unable to lookup latest corporate document for project: %s", input.ProjectID)
		return nil, errors.New("unable to lookup latest corporate document for project")
	}

	// 3.5 First CCLA for this organization: create (or adopt) the company row now that the request is valid
	if comp.CompanyID == "" {
		if ensureErr := s.ensureSigningCompanyRow(ctx, comp, claUser, lfUsername); ensureErr != nil {
			return nil, ensureErr
		}
		input.CompanyID = comp.CompanyID
		f["CompanyID"] = input.CompanyID
	}

	// 4. Check for active corporate signature record for this project/company combination
	approved := true
	log.WithFields(f).Debug("requestCorporateSignature...")
	companySignatures, err := s.signatureService.GetCorporateSignatures(ctx, input.ProjectID, input.CompanyID, &approved, nil)
	if err != nil {
		log.WithFields(f).WithError(err).Warnf("unable to lookup user signatures by Company ID: %s, Project ID: %s", input.CompanyID, input.ProjectID)
		return nil, err
	}

	log.WithFields(f).Debugf("found %d corporate signatures", len(companySignatures))

	haveSigned := false
	for _, s := range companySignatures {
		if s.SignatureSigned {
			haveSigned = true
			break
		}
	}
	if haveSigned {
		haveSignedErr := fmt.Errorf("one or more corporate valid signature exists for Company ID: %s, Project ID: %s", input.CompanyID, input.ProjectID)
		log.WithFields(f).WithError(err).Warnf("%s", haveSignedErr.Error())
		return nil, haveSignedErr
	}
	callbackURL := s.getCorporateSignatureCallbackUrl(input.ProjectID, input.CompanyID)
	var companySignature *v1Models.Signature
	var itemSignature *signatures.ItemSignature
	var signed bool
	if len(companySignatures) > 0 {
		companySignature = companySignatures[0]
		log.WithFields(f).Debugf("found %d corporate signatures - using first one with signatureID: %s", len(companySignatures), companySignature.SignatureID)
		_, currentTime := utils.CurrentTime()
		majorVersion := 2
		minorVersion := 0
		var majorVersionErr error
		var minorVersionErr error
		if companySignature.SignatureDocumentMajorVersion != "" {
			majorVersion, majorVersionErr = strconv.Atoi(companySignature.SignatureDocumentMajorVersion)
			if majorVersionErr != nil {
				log.WithFields(f).WithError(err).Warnf("unable to convert document major version to int: %s", companySignature.SignatureDocumentMajorVersion)
			}
		}

		if companySignature.SignatureDocumentMinorVersion != "" {
			minorVersion, minorVersionErr = strconv.Atoi(companySignature.SignatureDocumentMinorVersion)
			if minorVersionErr != nil {
				log.WithFields(f).WithError(err).Warnf("unable to convert document minor version to int: %s", companySignature.SignatureDocumentMinorVersion)
			}
		}

		itemSignature = &signatures.ItemSignature{
			SignatureID:                   companySignature.SignatureID,
			SignatureReferenceType:        companySignature.SignatureReferenceType,
			SignatureProjectID:            companySignature.ProjectID,
			SignatureEnvelopeID:           companySignature.SignatureEnvelopeID,
			SignatureCallbackURL:          companySignature.SignatureCallbackURL,
			SignatureReturnURL:            companySignature.SignatureReturnURL,
			SignatureType:                 companySignature.SignatureType,
			SignatoryName:                 signatoryName,
			SignatureSigned:               companySignature.SignatureSigned,
			SignatureApproved:             companySignature.SignatureApproved,
			SignatureEmbargoAcked:         true,
			DateCreated:                   companySignature.Created,
			SignatureDocumentMajorVersion: majorVersion,
			SignatureDocumentMinorVersion: minorVersion,
			SignatureReferenceNameLower:   companySignature.SignatureReferenceNameLower,
			SigtypeSignedApprovedID:       companySignature.SigTypeSignedApprovedID,
			DateModified:                  currentTime,
			SignatureReferenceID:          companySignature.SignatureReferenceID,
		}

	} else {
		// 5. if signature doesn't exists then Create new signature object
		log.WithFields(f).Debugf("creating new signature object...")
		signatureID := uuid.Must(uuid.NewV4()).String()
		_, currentTime := utils.CurrentTime()
		signed = false
		approved = true
		majorVersion, majorErr := strconv.Atoi(latestDocument.DocumentMajorVersion)
		if majorErr != nil {
			log.WithFields(f).WithError(err).Warnf("unable to convert document major version to int: %s", latestDocument.DocumentMajorVersion)
			return nil, majorErr
		}
		minorVersion, minorErr := strconv.Atoi(latestDocument.DocumentMinorVersion)
		if minorErr != nil {
			log.WithFields(f).WithError(err).Warnf("unable to convert document minor version to int: %s", latestDocument.DocumentMinorVersion)
			return nil, minorErr
		}
		itemSignature = &signatures.ItemSignature{
			SignatureID:                   signatureID,
			SignatureDocumentMajorVersion: majorVersion,
			SignatureDocumentMinorVersion: minorVersion,
			SignatureReferenceID:          comp.CompanyID,
			SignatureReferenceType:        utils.SignatureReferenceTypeCompany,
			SignatureReferenceName:        comp.CompanyName,
			SignatureProjectID:            input.ProjectID,
			DateCreated:                   currentTime,
			DateModified:                  currentTime,
			SignatureType:                 utils.SignatureTypeCCLA,
			SignatoryName:                 signatoryName,
			SignatureSigned:               false,
			SignatureApproved:             true,
			SignatureEmbargoAcked:         true,
			SignatureCallbackURL:          callbackURL,
			SignatureReturnURL:            input.ReturnURL,
			SigtypeSignedApprovedID:       fmt.Sprintf("%s#%v#%v#%s", utils.SignatureTypeCCLA, signed, approved, signatureID),
			SignatureReferenceNameLower:   strings.ToLower(comp.CompanyName),
		}
	}

	if !input.SendAsEmail {
		itemSignature.SignatureReturnURL = input.ReturnURL
	}

	// 6. Set signature ACL
	log.WithFields(f).Debugf("setting signature ACL...")
	itemSignature.SignatureACL = []string{claUser.LfUsername}

	// 7. Populate sign url
	log.WithFields(f).Debugf("populating sign url...")
	log.WithFields(f).Debugf("itemSignature: %s", itemSignature.SignatureID)
	err = s.populateSignURL(ctx, itemSignature, callbackURL, input.AuthorityName, input.AuthorityEmail, input.SendAsEmail, claUser.Username, currentUserEmail, defaultValues, currentUserEmail)
	if err != nil {
		log.WithFields(f).WithError(err).Warnf("unable to populate sign url for company: %s", input.CompanyID)
		return nil, err
	}

	return &v1Models.Signature{
		SignatureID:      itemSignature.SignatureID,
		SignatureSignURL: itemSignature.SignatureSignURL,
	}, nil
}

// test seams for the ACS-backed helpers below
var (
	prepareUserForSigningFn = prepareUserForSigning
	removeSignatoryRoleFn   = removeSignatoryRole
)

// signatoryRollbackTimeout bounds the grant cleanup, which must outlive a canceled request context
const signatoryRollbackTimeout = 30 * time.Second

// rollbackSignatoryGrants removes the cla-signatory grants that this failed corporate signature request created
func rollbackSignatoryGrants(ctx context.Context, f logrus.Fields, authorityEmail, currentUserEmail, companySFID, projectSFID string, authoritySignatoryGranted, directSignatoryGranted bool) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), signatoryRollbackTimeout)
	defer cancel()
	if authorityEmail != "" && authoritySignatoryGranted {
		if removeErr := removeSignatoryRoleFn(ctx, authorityEmail, companySFID, projectSFID); removeErr != nil {
			log.WithFields(f).WithError(removeErr).Warnf("failed to remove signatory role. companySFID :%s error: %+v", companySFID, removeErr)
		}
	}
	if directSignatoryGranted && currentUserEmail != "" && (!authoritySignatoryGranted || !strings.EqualFold(currentUserEmail, authorityEmail)) {
		if removeErr := removeSignatoryRoleFn(ctx, currentUserEmail, companySFID, projectSFID); removeErr != nil {
			log.WithFields(f).WithError(removeErr).Warnf("failed to remove the signatory role granted for this request. companySFID :%s error: %+v", companySFID, removeErr)
		}
	}
}

func removeSignatoryRole(ctx context.Context, userEmail string, companySFID string, projectSFID string) error {
	f := logrus.Fields{"functionName": "removeSignatoryRole", "company_sfid": companySFID, "project_sfid": projectSFID}
	log.WithFields(f).Debug("removing role for user")

	usc := userService.GetClient()
	// search user
	log.WithFields(f).Debug("searching user by email")
	user, err := usc.SearchUsersByEmailContext(ctx, userEmail)
	if err != nil {
		log.WithFields(f).Debug("Failed to get user")
		return err
	}

	log.WithFields(f).Debug("Getting role id")
	acsClient := acsService.GetClient()
	roleID, roleErr := acsClient.GetRoleID("cla-signatory")
	if roleErr != nil {
		log.WithFields(f).Debug("Failed to get role id for cla-signatory")
		return roleErr
	}
	// Get scope id
	log.WithFields(f).Debug("getting scope id")
	orgClient := organizationService.GetClient()
	scopeID, scopeErr := acsClient.FindUserGrantID(ctx, companySFID, projectSFID, "cla-signatory", user.Username)

	if scopeErr != nil {
		log.WithFields(f).Debug("Failed to get scope id for cla-signatory role")
		return scopeErr
	}

	//Unassign role
	log.WithFields(f).Debug("Unassigning role")
	deleteErr := orgClient.DeleteOrgUserRoleOrgScopeProjectOrg(ctx, companySFID, roleID, scopeID, &user.Username, &userEmail)

	if deleteErr != nil {
		log.WithFields(f).Debug("Failed to remove cla-signatory role")
		return deleteErr
	}

	return nil

}

// prepareUserForSigning assigns the cla-signatory role; created is true only when this call made the grant
func prepareUserForSigning(ctx context.Context, userEmail string, companySFID, projectSFID, signedEntityName string) (created bool, err error) {
	f := logrus.Fields{
		"functionName":     "sign.prepareUserForSigning",
		utils.XREQUESTID:   ctx.Value(utils.XREQUESTID),
		"company_sfid":     companySFID,
		"project_sfid":     projectSFID,
		"signedEntityName": signedEntityName,
	}

	role := utils.CLASignatoryRole
	log.WithFields(f).Debug("called")
	usc := userService.GetClient()
	// search user
	log.WithFields(f).Debug("searching user by email")
	user, err := usc.SearchUsersByEmailContext(ctx, userEmail)
	if err != nil {
		log.WithFields(f).WithError(err).Debug("the user does not have an LF login")
		return false, nil
	}

	ac := acsService.GetClient()
	log.WithFields(f).Debugf("getting role_id for %s", role)
	roleID, err := ac.GetRoleID(role)
	if err != nil {
		log.WithFields(f).WithError(err).Warnf("getting role_id for %s failed: %v", role, err.Error())
		return false, err
	}
	log.WithFields(f).Debugf("fetched role %s, role_id %s", role, roleID)
	// assign user role of cla signatory for this project
	osc := organizationService.GetClient()

	// Attempt to assign the cla-signatory role
	log.WithFields(f).Debugf("assigning user role of %s...", role)
	err = osc.CreateOrgUserRoleOrgScopeProjectOrg(ctx, userEmail, projectSFID, companySFID, roleID)
	if err != nil {
		// Log the error - but assigning the cla-signatory role is not a requirement as most users do not have a LF Login - do not throw an error
		if strings.Contains(err.Error(), "associated with some organization") {
			msg := fmt.Sprintf("user: %s already associated with some organization", user.Username)
			log.WithFields(f).WithError(err).Warn(msg)
			// return errors.New(msg)
		} else if _, ok := err.(*organizations.CreateOrgUsrRoleScopesConflict); !ok {
			log.WithFields(f).WithError(err).Warnf("assigning user role of %s failed - user already assigned the role: %v", role, err)
			// return err
		} else {
			log.WithFields(f).WithError(err).Warnf("assigning user role of %s failed: %v", role, err)
		}
		return false, nil
	}

	return true, nil
}

func claSignatoryEmailContent(params ClaSignatoryEmailParams) (string, string) {
	projectNamesList := strings.Join(params.ProjectNames, ", ")

	emailSubject := fmt.Sprintf("EasyCLA: CLA Signature Request for %s", params.ClaGroupName)
	emailBody := fmt.Sprintf("<p>Hello %s,<p>", params.SignatoryName)
	emailBody += fmt.Sprintf("<p>This is a notification email from EasyCLA regarding the project(s) %s associated with the CLA Group %s. %s has designated you as an authorized signatory for the organization %s. In order for employees of your company to contribute to any of the above project(s), they must do so under a Contributor License Agreement signed by someone with authority on behalf of your company.</p>", projectNamesList, params.ClaGroupName, params.ClaManagerName, params.CompanyName)
	emailBody += fmt.Sprintf("<p>After you sign, %s (as the initial CLA Manager for your company) will be able to maintain the list of specific employees authorized to contribute to the project(s) under this signed CLA.</p>", params.ClaManagerName)
	emailBody += fmt.Sprintf("<p>If you are authorized to sign on your company’s behalf, and if you approve %s as your initial CLA Manager, please review the document and sign the CLA. If you have questions, or if you are not an authorized signatory of this company, please contact the requester at %s.</p>", params.ClaManagerName, params.ClaManagerEmail)
	// You would need to implement the appendEmailHelpSignOffContent function in Go separately

	return emailSubject, emailBody
}

func (s *service) getActiveSignatureReturnURL(ctx context.Context, userID string, metadata map[string]interface{}) (string, error) {

	f := logrus.Fields{
		"functionName": "sign.getActiveSignatureReturnURL",
	}

	var returnURL, rId string
	var err, err2 error
	var pullRequestID int
	var repositoryID int64
	var installationID int64

	if utils.IsSelfServeActiveSignature(metadata) {
		if selfServeReturnURL, ok := metadata["return_url"].(string); ok {
			returnURL = selfServeReturnURL
		}
		return returnURL, nil
	}

	if found, ok := metadata["pull_request_id"]; ok && found != nil {
		prId := fmt.Sprintf("%v", found)
		pullRequestID, err2 = strconv.Atoi(prId)
		if err2 != nil {
			log.WithFields(f).WithError(err2).Warnf("unable to get pull request ID for user: %s", userID)
			return "", err2
		}
	} else {
		err2 = errors.New("missing pull_request_id in metadata")
		log.WithFields(f).WithError(err2).Warnf("unable to get pull request ID for user: %s", userID)
		return "", err2
	}

	if found, ok := metadata["repository_id"]; ok && found != nil {
		rId = fmt.Sprintf("%v", found)
		repositoryID, err2 = strconv.ParseInt(rId, 10, 64)
		if err2 != nil {
			log.WithFields(f).WithError(err2).Warnf("unable to get repository ID for user: %s", userID)
			return "", err2
		}
	} else {
		err2 = errors.New("missing repository_id in metadata")
		log.WithFields(f).WithError(err2).Warnf("unable to get repository ID for user: %s", userID)
		return "", err2
	}

	// Get installation ID through a helper function
	installationID, err = s.getInstallationIDFromRepositoryID(ctx, rId)
	if err != nil {
		log.WithFields(f).WithError(err).Warnf("unable to get github organization for repository ID: %v", repositoryID)
		return "", err
	}

	returnURL, err = github.GetReturnURL(ctx, installationID, repositoryID, pullRequestID)

	if err != nil {
		return "", err
	}

	return returnURL, nil
}

func (s *service) GetUserActiveSignature(ctx context.Context, userID string) (*models.UserActiveSignature, error) {
	f := logrus.Fields{
		"functionName":   "sign.GetUserActiveSignature",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"userID":         userID,
	}
	activeSignatureMetadata, err := s.storeRepository.GetActiveSignatureMetaData(ctx, userID)
	if err != nil {
		log.WithFields(f).WithError(err).Warnf("unable to get active signature meta data for user: %s", userID)
		return nil, err
	}
	log.WithFields(f).Debugf("active signature metadata: %+v", activeSignatureMetadata)
	if len(activeSignatureMetadata) == 0 {
		return nil, nil
	}
	var (
		mergeRequestId *string
		isGitlab       bool
		returnURL      string
		pullRequestId  string
		repositoryId   string
	)
	if mrId, ok := activeSignatureMetadata["merge_request_id"]; ok && mrId != nil {
		mrStr := fmt.Sprintf("%v", mrId)
		mergeRequestId = &mrStr
		isGitlab = true
	}
	if isGitlab {
		var ok bool
		returnURL, ok = activeSignatureMetadata["return_url"].(string)
		if !ok {
			log.WithFields(f).Warnf("missing return_url in metadata while merge_request_id is present: %+v", activeSignatureMetadata)
		}
	} else {
		returnURL, err = s.getActiveSignatureReturnURL(ctx, userID, activeSignatureMetadata)
		if err != nil {
			log.WithFields(f).WithError(err).Warnf("unable to get active signature return url for user: %s", userID)
			return nil, err
		}
	}
	projectId, ok := activeSignatureMetadata["project_id"].(string)
	if !ok {
		log.WithFields(f).Warnf("missing project_id in metadata: %+v", activeSignatureMetadata)
	}
	if val, ok := activeSignatureMetadata["pull_request_id"]; ok && val != nil {
		pullRequestId = fmt.Sprintf("%v", val)
	}
	if val, ok := activeSignatureMetadata["repository_id"]; ok && val != nil {
		repositoryId = fmt.Sprintf("%v", val)
	}
	return &models.UserActiveSignature{
		MergeRequestID: mergeRequestId,
		ProjectID:      projectId,
		PullRequestID:  pullRequestId,
		RepositoryID:   repositoryId,
		ReturnURL:      strfmt.URI(returnURL),
		UserID:         userID,
	}, nil
}

// checkCompanyCompliance queries the Sanctions Screening Service for the given company
// and persists the result. Returns (sanctioned, error).
// ensureSigningCompanyRow creates (or adopts) the company row for a transient signing company and
// copies it into comp; an adopted row that is sanctioned stops the request (#2751)
func (s *service) ensureSigningCompanyRow(ctx context.Context, comp *v1Models.Company, claUser *v1Models.User, lfUsername string) error {
	f := logrus.Fields{
		"functionName":      "sign.ensureSigningCompanyRow",
		utils.XREQUESTID:    ctx.Value(utils.XREQUESTID),
		"companySFID":       comp.CompanyExternalID,
		"signingEntityName": comp.SigningEntityName,
	}
	ensured, created, err := s.companyRepo.EnsureCompanyForExternalID(ctx, comp.CompanyExternalID, comp.CompanyName, comp.SigningEntityName)
	if err != nil {
		log.WithFields(f).WithError(err).Warn("unable to create the company record for the signing organization")
		return err
	}
	if !created {
		// a row appeared since the request was resolved - its stored compliance state decides
		wasSanctioned := ensured.IsSanctioned
		sanctioned, sanctionErr := s.checkCompanyCompliance(ctx, ensured)
		if sanctionErr != nil {
			return sanctionErr
		}
		if sanctioned {
			if !wasSanctioned {
				s.logCompanySanctionedEvent(ctx, ensured, claUser, lfUsername)
			}
			return &utils.SanctionedCompanyError{
				CompanyID:   ensured.CompanyID,
				CompanySFID: ensured.CompanyExternalID,
				CompanyName: ensured.CompanyName,
				Guidance:    utils.CompanySanctionedSigningGuidance,
			}
		}
	}
	*comp = *ensured
	return nil
}

func (s *service) checkCompanyCompliance(ctx context.Context, company *v1Models.Company) (bool, error) {
	sssMode := "optional"
	if s.sssRequired {
		sssMode = "required"
	}
	f := logrus.Fields{
		"functionName":      "sign.checkCompanyCompliance",
		utils.XREQUESTID:    ctx.Value(utils.XREQUESTID),
		"companyID":         company.CompanyID,
		"companyName":       company.CompanyName,
		"companyExternalID": company.CompanyExternalID,
		"sssMode":           sssMode,
	}
	log.WithFields(f).Debugf("starting company trade compliance screening (mode=%s)", sssMode)

	// Short-circuit for manually/admin-set blocks (sanction_origin != "sss" or no origin).
	// SSS-origin blocks fall through so a now-clean result can clear them.
	if company.IsSanctioned && company.SanctionOrigin != sanctionOriginSSS {
		log.WithFields(f).Warnf("company has non-SSS sanction block (origin=%q), blocking without SSS call", company.SanctionOrigin)
		return true, nil
	}

	if !s.sssEnabled {
		log.WithFields(f).Warn("sanctions screening disabled (cla-sss-enabled=false); skipping SSS check")
		return false, nil
	}

	cacheKey := s.complianceCacheKey(company)
	if cached, ok := s.getComplianceCache(cacheKey); ok {
		log.WithFields(f).Debugf("using cached compliance result for organization/company: %s", cacheKey)
		// Mirror the cached decision onto the loaded model so downstream gates in this
		// request stay consistent. Manual/admin blocks already short-circuited above, so a
		// cached-clean result here cannot be masking such a block.
		s.applyComplianceToModel(company, cached.sanctioned)
		return cached.sanctioned, nil
	}

	if s.sssClient == nil {
		if s.sssRequired {
			resultErr := fmt.Errorf("checkCompanyCompliance: SSS is required but the client is not configured")
			log.WithFields(f).WithError(resultErr).Error("SSS client not configured")
			return false, resultErr
		}
		log.WithFields(f).Debug("SSS client not configured; honoring persisted sanction state without a live compliance check")
		return company.IsSanctioned, nil
	}

	// No external (SFDC) ID means there is no org record to resolve a domain from —
	// skip the upstream lookup and treat it as "no live result".
	if strings.TrimSpace(company.CompanyExternalID) == "" {
		return s.complianceUnavailable(f, company, fmt.Errorf("checkCompanyCompliance: company %s has no external ID for domain resolution", company.CompanyID))
	}

	// Fetch org from organization service to get the website/domain.
	orgClient := organizationService.GetClient()
	if orgClient == nil {
		return s.complianceUnavailable(f, company, fmt.Errorf("checkCompanyCompliance: organization service client is not configured"))
	}
	catalogueReads := organizationService.CatalogueReadsEnabled()
	org, err := orgClient.ReadOrganization(ctx, company.CompanyExternalID)
	var orgNotFound *organizations.GetOrgNotFound
	if !catalogueReads && acsService.DirectCLARolesEnabled() && errors.As(err, &orgNotFound) {
		org, err = s.memberOrganizationForScreening(ctx, company.CompanyExternalID)
	}
	if err != nil {
		log.WithFields(f).WithError(err).Warnf("failed to get organization %s for domain resolution", company.CompanyExternalID)
		return s.complianceUnavailable(f, company, fmt.Errorf("checkCompanyCompliance: failed to get organization %s: %w", company.CompanyExternalID, err))
	}
	if org == nil {
		log.WithFields(f).Warnf("organization record is nil for %s", company.CompanyExternalID)
		return s.complianceUnavailable(f, company, fmt.Errorf("checkCompanyCompliance: organization record is nil for %s", company.CompanyExternalID))
	}

	// Resolve domain: prefer Domains field, fallback to Link field.
	domain := s.resolveDomain(f, org)
	if domain == "" {
		return s.complianceUnavailable(f, company, fmt.Errorf("checkCompanyCompliance: unable to resolve domain for organization %s", company.CompanyExternalID))
	}

	log.WithFields(f).Debugf("resolved domain: %s for SSS check", domain)

	req := sss.OrganizationStatusRequest{
		Domain:  domain,
		OrgName: company.CompanyName,
	}
	if strings.HasPrefix(company.CompanyExternalID, "001") {
		req.SFDCID = company.CompanyExternalID
	}

	log.WithFields(f).Infof("calling SSS GetOrganizationStatus: domain=%s, orgName=%s, sfdcID=%q (mode=%s)", req.Domain, req.OrgName, req.SFDCID, sssMode)
	result, err := s.sssClient.GetOrganizationStatus(ctx, req)
	if err != nil {
		blocked, herr := s.handleSSSError(f, company.CompanyID, err)
		// Optional mode allows on SSS errors, but a company already persisted as
		// SSS-sanctioned must keep blocking until a live clean result can clear it.
		if herr == nil && !blocked && company.IsSanctioned {
			log.WithFields(f).Warnf("SSS call failed for company %s; honoring persisted sanction until a live clean result (mode=%s)", company.CompanyID, sssMode)
			return true, nil
		}
		return blocked, herr
	}
	log.WithFields(f).Infof("SSS GetOrganizationStatus result for company %s: status=%q (domain=%s, mode=%s)", company.CompanyID, result.Status, req.Domain, sssMode)

	// Only an explicit clean/flagged is actionable. Any other status is ambiguous: block
	// when required; otherwise honor the persisted sanction state without clearing or
	// caching (never auto-clear an SSS-origin block on an unknown status).
	if !sssStatusActionable(result.Status) {
		return s.complianceUnavailable(f, company, fmt.Errorf("checkCompanyCompliance: unexpected SSS status %q for company %s", result.Status, company.CompanyID))
	}

	sanctioned := result.Status == sss.StatusFlagged

	// Persist result and reflect it on the in-memory model so downstream gates in this
	// same request (e.g. ProcessEmployeeSignature) see the just-updated state instead of
	// the stale value loaded before this check ran.
	if company.CompanyID == "" {
		// transient company (no row yet): nothing to persist, the decision lives on the model and in the cache
		s.applyComplianceToModel(company, sanctioned)
	} else if sanctioned {
		log.WithFields(f).Warnf("SSS returned flagged status for company %s, persisting sanction with origin=sss", company.CompanyID)
		if persistErr := s.companyRepo.UpdateCompanySanctionStatus(ctx, company.CompanyID, true, sanctionOriginSSS); persistErr != nil {
			log.WithFields(f).WithError(persistErr).Warnf("failed to persist sanction status for company %s", company.CompanyID)
			return false, fmt.Errorf("failed to persist sanction status for company %s: %w", company.CompanyID, persistErr)
		}
		// Flagged always blocks downstream, so reflecting it is safe even if a concurrent
		// manual/admin block now owns the persisted record (that also blocks).
		s.applyComplianceToModel(company, true)
	} else {
		// Clear only when previously set by SSS; manual blocks are left untouched.
		// ClearCompanySanctionStatusIfSSS reports whether it actually cleared; a non-nil
		// error is a real persistence failure (not a benign conditional-check no-op), so in
		// required mode we fail closed rather than allow with a stale persisted sanction.
		log.WithFields(f).Debugf("SSS returned clean status for company %s; attempting conditional clear", company.CompanyID)
		cleared, clearErr := s.companyRepo.ClearCompanySanctionStatusIfSSS(ctx, company.CompanyID)
		if clearErr != nil {
			log.WithFields(f).WithError(clearErr).Warnf("failed to conditionally clear sanction status for company %s", company.CompanyID)
			if s.sssRequired {
				return false, fmt.Errorf("checkCompanyCompliance: SSS returned clean but clearing the persisted sanction failed for company %s: %w", company.CompanyID, clearErr)
			}
		}
		// Only mirror the clear on the in-memory model when it actually applied. If we
		// loaded an SSS-origin block but the conditional did not match, the persisted
		// record changed underneath us (e.g. a concurrent manual/admin block transition):
		// the state is uncertain and may now be a manual block, so fail closed and do not
		// cache the clean result.
		if cleared {
			s.applyComplianceToModel(company, false)
		} else if company.IsSanctioned && company.SanctionOrigin == sanctionOriginSSS {
			log.WithFields(f).Warnf("SSS returned clean for company %s but the persisted SSS block could not be cleared (record changed concurrently); blocking", company.CompanyID)
			return true, nil
		}
	}

	s.setComplianceCache(cacheKey, sanctioned)
	return sanctioned, nil
}

// logCompanySanctionedEvent records the audit event for a company newly flagged as sanctioned
func (s *service) logCompanySanctionedEvent(ctx context.Context, comp *v1Models.Company, userModel *v1Models.User, lfUsername string) {
	if s.eventsService == nil || comp == nil || (userModel == nil && lfUsername == "") {
		return
	}
	args := &events.LogEventArgs{
		EventType:    events.CompanySanctioned,
		UserModel:    userModel,
		LfUsername:   lfUsername,
		CompanyModel: comp,
		EventData:    &events.CompanySanctionedEventData{},
	}
	// LogEventWithContext requires a top-level UserID or LfUsername before it consults UserModel.
	if userModel != nil {
		args.UserID = userModel.UserID
		if args.LfUsername == "" {
			args.LfUsername = userModel.LfUsername
		}
	}
	s.eventsService.LogEventWithContext(ctx, args)
}

// complianceUnavailable returns the screening decision for a path that could not
// produce a live SSS result: block when SSS is required, otherwise honor the
// persisted sanction state. The specific cause is carried by resultErr.
func (s *service) complianceUnavailable(f logrus.Fields, company *v1Models.Company, resultErr error) (bool, error) {
	if s.sssRequired {
		log.WithFields(f).WithError(resultErr).Error("blocking: SSS required but no live compliance result available")
		return false, resultErr
	}
	log.WithFields(f).WithError(resultErr).Warn("SSS is not required; honoring persisted sanction state without a live compliance result")
	return company.IsSanctioned, nil
}

// sssStatusActionable reports whether an SSS status is one checkCompanyCompliance can act
// on directly (clean or flagged). Any other (ambiguous/unknown) status must be treated as
// "no live result" rather than silently as clean.
func sssStatusActionable(status string) bool {
	return status == sss.StatusClean || status == sss.StatusFlagged
}

// applyComplianceToModel updates the in-memory company model to reflect a compliance
// decision so downstream gates in the same request stay consistent with this check.
func (s *service) applyComplianceToModel(company *v1Models.Company, sanctioned bool) {
	if company == nil {
		return
	}
	company.IsSanctioned = sanctioned
	if sanctioned {
		company.SanctionOrigin = sanctionOriginSSS
	} else {
		company.SanctionOrigin = ""
	}
}

func (s *service) complianceCacheKey(company *v1Models.Company) string {
	if company == nil {
		return ""
	}
	if key := strings.TrimSpace(company.CompanyExternalID); key != "" {
		return key
	}
	return strings.TrimSpace(company.CompanyID)
}

func (s *service) getComplianceCache(key string) (complianceCacheEntry, bool) {
	if key == "" || s.complianceCache == nil {
		return complianceCacheEntry{}, false
	}
	s.complianceCacheMu.Lock()
	defer s.complianceCacheMu.Unlock()

	entry, ok := s.complianceCache[key]
	if !ok {
		return complianceCacheEntry{}, false
	}
	if time.Now().After(entry.expiresAt) {
		delete(s.complianceCache, key)
		return complianceCacheEntry{}, false
	}
	return entry, true
}

func (s *service) setComplianceCache(key string, sanctioned bool) {
	if key == "" {
		return
	}
	s.complianceCacheMu.Lock()
	defer s.complianceCacheMu.Unlock()
	if s.complianceCache == nil {
		s.complianceCache = make(map[string]complianceCacheEntry)
	}
	if len(s.complianceCache) >= maxComplianceCacheSize {
		// Evict one expired entry or, if none, the first entry found.
		evicted := false
		now := time.Now()
		for k, v := range s.complianceCache {
			if now.After(v.expiresAt) {
				delete(s.complianceCache, k)
				evicted = true
				break
			}
		}
		if !evicted {
			for k := range s.complianceCache {
				delete(s.complianceCache, k)
				break
			}
		}
	}
	s.complianceCache[key] = complianceCacheEntry{
		sanctioned: sanctioned,
		expiresAt:  time.Now().Add(complianceCacheTTL),
	}
}

// resolveDomain returns the best domain for an org: first entry from Domains, else host from Link.
func (s *service) resolveDomain(f logrus.Fields, org *orgModels.Organization) string {
	if org == nil {
		return ""
	}
	domains := strings.Split(org.Domains, ",")

	for _, d := range domains {
		d = strings.TrimPrefix(strings.TrimSpace(d), "www.")
		if d != "" {
			log.WithFields(f).Debugf("resolved domain from Domains field: %s", d)
			return d
		}
	}
	if org.Link != "" {
		if d := s.parseDomain(org.Link); d != "" {
			return d
		}
	}
	return ""
}

// parseDomain extracts the hostname from a URL string.
// If the URL lacks a scheme, it prepends https:// for parsing.
func (s *service) parseDomain(urlStr string) string {
	urlStr = strings.TrimSpace(urlStr)
	if urlStr == "" {
		return ""
	}

	// Prepend https:// if no scheme is present
	if !strings.Contains(urlStr, "://") {
		urlStr = "https://" + urlStr
	}

	u, err := url.Parse(urlStr)
	if err != nil {
		return ""
	}

	hostname := u.Hostname()
	if hostname == "" {
		return ""
	}

	// Strip leading www.
	hostname = strings.TrimPrefix(hostname, "www.")
	return hostname
}

// handleSSSError differentiates between various SSS error types and logs appropriately.
// Returns a non-nil error for SSS failures that should block signing.
func (s *service) handleSSSError(f logrus.Fields, companyID string, err error) (bool, error) {
	var badReqErr *sss.BadRequestError
	var authErr *sss.AuthError
	var retryErr *sss.RetryableError
	var notFoundErr *sss.NotFoundError
	var timeoutErr *sss.TimeoutError
	allowWhenOptional := func(message string) (bool, error) {
		if s.sssRequired {
			return false, fmt.Errorf("%s for company %s: %w", message, companyID, err)
		}
		log.WithFields(f).WithError(err).Warnf("%s for company %s; SSS is not required, continuing", message, companyID)
		return false, nil
	}

	switch {
	case errors.As(err, &timeoutErr):
		log.WithFields(f).WithError(err).Warnf("SSS request timed out for company %s", companyID)
		return allowWhenOptional("SSS screening unavailable (timeout)")

	case errors.As(err, &authErr):
		log.WithFields(f).WithError(err).Errorf("SSS authentication/configuration error for company %s", companyID)
		return allowWhenOptional("SSS authentication error (check configuration)")

	case errors.As(err, &retryErr):
		log.WithFields(f).WithError(err).Warnf("SSS request failed with retryable error for company %s", companyID)
		return allowWhenOptional("SSS screening unavailable (transient failure)")

	case errors.As(err, &notFoundErr):
		log.WithFields(f).WithError(err).Warnf("SSS organization not found for company %s", companyID)
		return allowWhenOptional("SSS organization not found")

	case errors.As(err, &badReqErr):
		log.WithFields(f).WithError(err).Warnf("SSS bad request for company %s", companyID)
		return allowWhenOptional("SSS bad request")

	default:
		log.WithFields(f).WithError(err).Warnf("SSS request failed with unexpected error for company %s", companyID)
		return allowWhenOptional("SSS request failed")
	}
}
