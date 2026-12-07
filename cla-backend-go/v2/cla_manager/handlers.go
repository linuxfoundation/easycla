// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package cla_manager

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/sirupsen/logrus"

	"github.com/linuxfoundation/easycla/cla-backend-go/projects_cla_groups"

	"github.com/linuxfoundation/easycla/cla-backend-go/utils"

	"github.com/LF-Engineering/lfx-kit/auth"

	v1Company "github.com/linuxfoundation/easycla/cla-backend-go/company"
	"github.com/linuxfoundation/easycla/cla-backend-go/gen/v2/models"
	"github.com/linuxfoundation/easycla/cla-backend-go/gen/v2/restapi/operations"
	"github.com/linuxfoundation/easycla/cla-backend-go/gen/v2/restapi/operations/cla_manager"
	v1User "github.com/linuxfoundation/easycla/cla-backend-go/user"
	"github.com/linuxfoundation/easycla/cla-backend-go/v2/my_clas"

	"github.com/go-openapi/runtime/middleware"
	"github.com/go-openapi/strfmt"
	log "github.com/linuxfoundation/easycla/cla-backend-go/logging"
)

const (
	//BadRequest error Response code
	BadRequest = "400"
	//Conflict error Response code
	Conflict = "409"
	// Forbidden error Response code
	Forbidden = "403"
	// InternalServerError error Response code
	InternalServerError = "500"
	// NotFound error Response code
	NotFound = "404"
	//Accepted Response code
	Accepted = "202"

	trustedCallerRequiredMsg = "this operation requires a trusted LFX Self Serve caller"
	unverifiedCallerMsg      = "unable to verify the caller's bearer token"
	untrustedCallerMsg       = "this operation is not available to the caller's bearer token"

	initialManagerFieldsRequiredMsg = "firstName, lastName and userEmail are required"
	initialManagerActorRequiredMsg  = "the caller's token does not identify a user"
)

// Configure is the API handler routine for CLA Manager routes
func Configure(api *operations.EasyclaAPI, service Service, v1CompanyService v1Company.IService, LfxPortalURL, CorporateConsoleV2URL string, projectClaGroupRepo projects_cla_groups.Repository, easyCLAUserRepo v1User.RepositoryService, callerVerifier my_clas.CallerVerifier) { // nolint
	api.ClaManagerCreateCLAManagerHandler = cla_manager.CreateCLAManagerHandlerFunc(func(params cla_manager.CreateCLAManagerParams, authUser *auth.User) middleware.Responder {
		reqID := utils.GetRequestID(params.XREQUESTID)
		ctx := utils.ContextWithRequestAndUser(params.HTTPRequest.Context(), reqID, authUser) // nolint
		utils.SetAuthUserProperties(authUser, params.XUSERNAME, params.XEMAIL)

		f := logrus.Fields{
			"functionName":   "v2.cla_manager.handlers.ClaManagerCreateCLAManagerHandler",
			utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
			"CompanyID":      params.CompanyID,
			"ProjectSFID":    params.ProjectSFID,
			"authUser":       utils.StringValue(params.XUSERNAME),
		}

		// Lookup the company by internal ID
		log.WithFields(f).Debugf("looking up company by internal ID...")
		v1CompanyModel, err := v1CompanyService.GetCompany(ctx, params.CompanyID)
		if err != nil || v1CompanyModel == nil {
			msg := fmt.Sprintf("unable to lookup company by ID: %s", params.CompanyID)
			log.WithFields(f).WithError(err).Warn(msg)
			return cla_manager.NewCreateCLAManagerBadRequest().WithXRequestID(reqID).WithPayload(utils.ErrorResponseBadRequestWithError(reqID, msg, err))
		}

		log.WithFields(f).Debug("checking permissions...")
		if !utils.IsUserAuthorizedForProjectOrganizationTree(ctx, authUser, params.ProjectSFID, v1CompanyModel.CompanyExternalID, utils.DISALLOW_ADMIN_SCOPE) {
			msg := fmt.Sprintf("user %s does not have access to CreateCLAManager with Project|Organization scope of %s | %s", authUser.UserName, params.ProjectSFID, v1CompanyModel.CompanyExternalID)
			log.WithFields(f).Warn(msg)
			return cla_manager.NewCreateCLAManagerForbidden().WithXRequestID(reqID).WithPayload(utils.ErrorResponseForbidden(reqID, msg))
		}

		if sanctionedResp := utils.RejectIfCompanySanctioned(ctx, v1CompanyModel); sanctionedResp != nil {
			log.WithFields(f).Warnf("company %s is sanctioned - rejecting CreateCLAManager", v1CompanyModel.CompanyID)
			return sanctionedResp
		}

		log.WithFields(f).Debug("looking up CLA Group for projectSFID...")
		cginfo, err := projectClaGroupRepo.GetClaGroupIDForProject(ctx, params.ProjectSFID)
		if err != nil {
			if err == projects_cla_groups.ErrProjectNotAssociatedWithClaGroup {
				msg := fmt.Sprintf("no CLA Group associated with this project: %s", params.ProjectSFID)
				log.WithFields(f).WithError(err).Warn(msg)
				return cla_manager.NewCreateCLAManagerBadRequest().WithXRequestID(reqID).WithPayload(utils.ErrorResponseBadRequestWithError(reqID, msg, err))
			}
			return cla_manager.NewCreateCLAManagerInternalServerError().WithXRequestID(reqID).WithPayload(utils.ErrorResponseInternalServerErrorWithError(reqID, err.Error(), err))
		}

		compCLAManager, errorResponse := service.CreateCLAManager(ctx, authUser, cginfo.ClaGroupID, params, authUser.UserName)
		if errorResponse != nil {
			switch errorResponse.Code {
			case BadRequest:
				return cla_manager.NewCreateCLAManagerBadRequest().WithXRequestID(reqID).WithPayload(errorResponse)
			case Conflict:
				return cla_manager.NewCreateCLAManagerConflict().WithXRequestID(reqID).WithPayload(errorResponse)
			default:
				return cla_manager.NewCreateCLAManagerInternalServerError().WithXRequestID(reqID).WithPayload(errorResponse)
			}
		}

		return cla_manager.NewCreateCLAManagerOK().WithXRequestID(reqID).WithPayload(compCLAManager)
	})

	api.ClaManagerCreateInitialCLAManagerHandler = cla_manager.CreateInitialCLAManagerHandlerFunc(func(params cla_manager.CreateInitialCLAManagerParams, authUser *auth.User) middleware.Responder {
		reqID := utils.GetRequestID(params.XREQUESTID)
		ctx := context.WithValue(params.HTTPRequest.Context(), utils.XREQUESTID, reqID) // nolint

		f := logrus.Fields{
			"functionName":   "v2.cla_manager.handlers.ClaManagerCreateInitialCLAManagerHandler",
			utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
			"CompanyID":      params.CompanyID,
			"ProjectSFID":    params.ProjectSFID,
		}

		if callerVerifier == nil || !callerVerifier.Enabled() {
			log.WithFields(f).Warn(trustedCallerRequiredMsg)
			return cla_manager.NewCreateInitialCLAManagerForbidden().WithXRequestID(reqID).WithPayload(utils.ErrorResponseForbidden(reqID, trustedCallerRequiredMsg))
		}

		trustedCaller, err := my_clas.VerifyCaller(callerVerifier, params.HTTPRequest, f)
		if err != nil {
			log.WithFields(f).WithError(err).Warn(unverifiedCallerMsg)
			return cla_manager.NewCreateInitialCLAManagerUnauthorized().WithXRequestID(reqID).WithPayload(utils.ErrorResponseUnauthorized(reqID, unverifiedCallerMsg))
		}
		if trustedCaller != nil {
			f["trustedClientID"] = trustedCaller.ClientID
		}
		if trustedCaller == nil || !trustedCaller.Trusted {
			log.WithFields(f).Warn(untrustedCallerMsg)
			return cla_manager.NewCreateInitialCLAManagerForbidden().WithXRequestID(reqID).WithPayload(utils.ErrorResponseForbidden(reqID, untrustedCallerMsg))
		}

		if authUser == nil {
			log.WithFields(f).Warn(initialManagerActorRequiredMsg)
			return cla_manager.NewCreateInitialCLAManagerUnauthorized().WithXRequestID(reqID).WithPayload(utils.ErrorResponseUnauthorized(reqID, initialManagerActorRequiredMsg))
		}
		utils.SetAuthUserProperties(authUser, params.XUSERNAME, params.XEMAIL)
		actorUsername := strings.TrimSpace(authUser.UserName)
		if actorUsername == "" {
			log.WithFields(f).Warn(initialManagerActorRequiredMsg)
			return cla_manager.NewCreateInitialCLAManagerUnauthorized().WithXRequestID(reqID).WithPayload(utils.ErrorResponseUnauthorized(reqID, initialManagerActorRequiredMsg))
		}
		f["actorUsername"] = actorUsername

		firstName := strings.TrimSpace(utils.StringValue(params.Body.FirstName))
		lastName := strings.TrimSpace(utils.StringValue(params.Body.LastName))
		if firstName == "" || lastName == "" || params.Body.UserEmail == nil || strings.TrimSpace(params.Body.UserEmail.String()) == "" {
			log.WithFields(f).Warn(initialManagerFieldsRequiredMsg)
			return cla_manager.NewCreateInitialCLAManagerBadRequest().WithXRequestID(reqID).WithPayload(utils.ErrorResponseBadRequest(reqID, initialManagerFieldsRequiredMsg))
		}

		log.WithFields(f).Debug("looking up company by internal ID...")
		v1CompanyModel, err := v1CompanyService.GetCompany(ctx, params.CompanyID)
		if err != nil || v1CompanyModel == nil {
			msg := fmt.Sprintf("unable to lookup company by ID: %s", params.CompanyID)
			log.WithFields(f).WithError(err).Warn(msg)
			return cla_manager.NewCreateInitialCLAManagerBadRequest().WithXRequestID(reqID).WithPayload(utils.ErrorResponseBadRequest(reqID, msg))
		}

		if sanctionedResp := utils.RejectIfCompanySanctioned(ctx, v1CompanyModel); sanctionedResp != nil {
			log.WithFields(f).Warnf("company %s is sanctioned - rejecting CreateInitialCLAManager", v1CompanyModel.CompanyID)
			return sanctionedResp
		}

		log.WithFields(f).Debug("looking up CLA Group for projectSFID...")
		cginfo, err := projectClaGroupRepo.GetClaGroupIDForProject(ctx, params.ProjectSFID)
		if err != nil {
			if err == projects_cla_groups.ErrProjectNotAssociatedWithClaGroup {
				msg := fmt.Sprintf("no CLA Group associated with this project: %s", params.ProjectSFID)
				log.WithFields(f).WithError(err).Warn(msg)
				return cla_manager.NewCreateInitialCLAManagerBadRequest().WithXRequestID(reqID).WithPayload(utils.ErrorResponseBadRequestWithError(reqID, msg, err))
			}
			msg := fmt.Sprintf("unable to lookup CLA Group for project: %s", params.ProjectSFID)
			log.WithFields(f).WithError(err).Warn(msg)
			return cla_manager.NewCreateInitialCLAManagerInternalServerError().WithXRequestID(reqID).WithPayload(utils.ErrorResponseInternalServerError(reqID, msg))
		}

		userEmail := strfmt.Email(strings.TrimSpace(params.Body.UserEmail.String()))
		createParams := cla_manager.CreateCLAManagerParams{
			CompanyID:   v1CompanyModel.CompanyID,
			ProjectSFID: params.ProjectSFID,
			XREQUESTID:  params.XREQUESTID,
			Body: models.ClaManagerUser{
				FirstName: &firstName,
				LastName:  &lastName,
				UserEmail: &userEmail,
			},
		}
		compCLAManager, errorResponse := service.CreateInitialCLAManager(ctx, authUser, cginfo.ClaGroupID, createParams)
		if errorResponse != nil {
			switch errorResponse.Code {
			case Forbidden:
				return cla_manager.NewCreateInitialCLAManagerForbidden().WithXRequestID(reqID).WithPayload(errorResponse)
			case Conflict:
				return cla_manager.NewCreateInitialCLAManagerConflict().WithXRequestID(reqID).WithPayload(errorResponse)
			case InternalServerError:
				return cla_manager.NewCreateInitialCLAManagerInternalServerError().WithXRequestID(reqID).WithPayload(errorResponse)
			default:
				return cla_manager.NewCreateInitialCLAManagerBadRequest().WithXRequestID(reqID).WithPayload(errorResponse)
			}
		}

		return cla_manager.NewCreateInitialCLAManagerOK().WithXRequestID(reqID).WithPayload(compCLAManager)
	})

	api.ClaManagerDeleteCLAManagerHandler = cla_manager.DeleteCLAManagerHandlerFunc(func(params cla_manager.DeleteCLAManagerParams, authUser *auth.User) middleware.Responder {
		reqID := utils.GetRequestID(params.XREQUESTID)
		ctx := utils.ContextWithRequestAndUser(params.HTTPRequest.Context(), reqID, authUser) // nolint
		utils.SetAuthUserProperties(authUser, params.XUSERNAME, params.XEMAIL)
		f := logrus.Fields{
			"functionName":   "v2.cla_manager.handlers.ClaManagerDeleteCLAManagerHandler",
			utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
			"CompanyID":      params.CompanyID,
			"ProjectSFID":    params.ProjectSFID,
			"userLFID":       params.UserLFID,
			"authUser":       utils.StringValue(params.XUSERNAME),
		}

		// Lookup the company by internal ID
		log.WithFields(f).Debugf("looking up company by internal ID...")
		v1CompanyModel, err := v1CompanyService.GetCompany(ctx, params.CompanyID)
		if err != nil || v1CompanyModel == nil {
			msg := fmt.Sprintf("unable to lookup company by ID: %s", params.CompanyID)
			log.WithFields(f).WithError(err).Warn(msg)
			return cla_manager.NewDeleteCLAManagerBadRequest().WithXRequestID(reqID).WithPayload(utils.ErrorResponseBadRequestWithError(reqID, msg, err))
		}

		log.WithFields(f).Debug("checking permissions...")
		if !utils.IsUserAuthorizedForProjectOrganizationTree(ctx, authUser, params.ProjectSFID, v1CompanyModel.CompanyExternalID, utils.DISALLOW_ADMIN_SCOPE) {
			msg := fmt.Sprintf("user %s does not have access to DeleteCLAManager with Project|Organization scope of %s | %s", authUser.UserName, params.ProjectSFID, v1CompanyModel.CompanyExternalID)
			log.WithFields(f).Warn(msg)
			return cla_manager.NewDeleteCLAManagerForbidden().WithXRequestID(reqID).WithPayload(utils.ErrorResponseForbidden(reqID, msg))
		}

		if sanctionedResp := utils.RejectIfCompanySanctioned(ctx, v1CompanyModel); sanctionedResp != nil {
			log.WithFields(f).Warnf("company %s is sanctioned - rejecting DeleteCLAManager", v1CompanyModel.CompanyID)
			return sanctionedResp
		}

		cginfo, err := projectClaGroupRepo.GetClaGroupIDForProject(ctx, params.ProjectSFID)
		if err != nil {
			msg := fmt.Sprintf("no CLA Group associated with this project: %s", params.ProjectSFID)
			log.WithFields(f).WithError(err).Warn(msg)
			return cla_manager.NewDeleteCLAManagerBadRequest().WithXRequestID(reqID).WithPayload(utils.ErrorResponseBadRequestWithError(reqID, msg, err))
		}

		errResponse := service.DeleteCLAManager(ctx, authUser, cginfo.ClaGroupID, params)
		if errResponse != nil {
			return cla_manager.NewDeleteCLAManagerBadRequest().WithXRequestID(reqID).WithPayload(errResponse)
		}

		return cla_manager.NewDeleteCLAManagerNoContent().WithXRequestID(reqID)
	})

	api.ClaManagerCreateCLAManagerDesigneeHandler = cla_manager.CreateCLAManagerDesigneeHandlerFunc(func(params cla_manager.CreateCLAManagerDesigneeParams, authUser *auth.User) middleware.Responder {
		reqID := utils.GetRequestID(params.XREQUESTID)
		ctx := utils.ContextWithRequestAndUser(params.HTTPRequest.Context(), reqID, authUser) // nolint
		utils.SetAuthUserProperties(authUser, params.XUSERNAME, params.XEMAIL)
		f := logrus.Fields{
			"functionName":   "v2.cla_manager.handlers.ClaManagerCreateCLAManagerDesigneeHandler",
			utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
			"CompanyID":      params.CompanyID,
			"ProjectSFID":    params.ProjectSFID,
			"authUser":       utils.StringValue(params.XUSERNAME),
		}

		// Lookup the company by internal ID or SFID (virtual company when no row exists yet)
		log.WithFields(f).Debugf("looking up company by ID...")
		v1CompanyModel, err := v1CompanyService.ResolveCompany(ctx, params.CompanyID)
		if err != nil || v1CompanyModel == nil {
			msg := fmt.Sprintf("unable to lookup company by ID: %s", params.CompanyID)
			log.WithFields(f).WithError(err).Warn(msg)
			return cla_manager.NewCreateCLAManagerDesigneeBadRequest().WithXRequestID(reqID).WithPayload(utils.ErrorResponseBadRequestWithError(reqID, msg, err))
		}

		if sanctionedResp := utils.RejectIfCompanySanctioned(ctx, v1CompanyModel); sanctionedResp != nil {
			log.WithFields(f).Warnf("company %s is sanctioned - rejecting CreateCLAManagerDesignee", v1CompanyModel.CompanyID)
			return sanctionedResp
		}

		// Note: anyone create assign a CLA manager designee...no permissions checks
		log.WithFields(f).Debugf("processing create CLA Manager Desginee request")
		utils.SetAuthUserProperties(authUser, params.XUSERNAME, params.XEMAIL)
		claManagerDesignee, err := service.CreateCLAManagerDesignee(ctx, v1CompanyModel.CompanyID, params.ProjectSFID, params.Body.UserEmail.String())
		if err != nil {
			if errors.Is(err, ErrCLADependencyFailed) {
				log.WithField(utils.XREQUESTID, reqID).Warn(ErrCLADependencyFailed)
				return cla_manager.NewCreateCLAManagerDesigneeInternalServerError().WithXRequestID(reqID).WithPayload(
					utils.ErrorResponseInternalServerError(reqID, ErrCLADependencyFailed.Error()))
			}
			if err == ErrCLAManagerDesigneeConflict {
				msg := fmt.Sprintf("Conflict assigning cla manager role for Project SFID: %s ", params.ProjectSFID)
				return cla_manager.NewCreateCLAManagerDesigneeByGroupConflict().WithXRequestID(reqID).WithPayload(utils.ErrorResponseConflictWithError(reqID, msg, err))
			}
			msg := fmt.Sprintf("user :%s, error: %+v ", authUser.Email, err)
			return cla_manager.NewCreateCLAManagerBadRequest().WithXRequestID(reqID).WithPayload(utils.ErrorResponseBadRequestWithError(reqID, msg, err))
		}

		log.Debugf("CLA Manager designee created : %+v", claManagerDesignee)
		return cla_manager.NewCreateCLAManagerDesigneeOK().WithXRequestID(reqID).WithPayload(claManagerDesignee)
	})

	api.ClaManagerCreateCLAManagerDesigneeByGroupHandler = cla_manager.CreateCLAManagerDesigneeByGroupHandlerFunc(
		func(params cla_manager.CreateCLAManagerDesigneeByGroupParams, authUser *auth.User) middleware.Responder {
			reqID := utils.GetRequestID(params.XREQUESTID)
			ctx := utils.ContextWithRequestAndUser(params.HTTPRequest.Context(), reqID, authUser) // nolint
			utils.SetAuthUserProperties(authUser, params.XUSERNAME, params.XEMAIL)
			f := logrus.Fields{
				"functionName":   "v2.cla_manager.handlers.ClaManagerCreateCLAManagerDesigneeByGroupHandler",
				utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
				"CompanySFID":    params.CompanyID,
				"ClaGroupID":     params.ClaGroupID,
				"Email":          params.Body.UserEmail.String(),
				"authUser":       utils.StringValue(params.XUSERNAME),
			}

			// Note: anyone create assign a CLA manager designee...no permissions checks
			log.WithFields(f).Debugf("processing CLA Manager Designee by group request")

			log.WithFields(f).Debugf("getting project IDs for CLA group")
			projectCLAGroups, getErr := projectClaGroupRepo.GetProjectsIdsForClaGroup(ctx, params.ClaGroupID)
			if getErr != nil {
				msg := fmt.Sprintf("error getting SF projects for claGroup: %s ", params.ClaGroupID)
				log.WithFields(f).WithError(getErr).Warn(msg)
				return cla_manager.NewCreateCLAManagerDesigneeByGroupBadRequest().WithXRequestID(reqID).WithPayload(
					utils.ErrorResponseBadRequestWithError(reqID, msg, getErr))
			}

			log.WithFields(f).Debugf("found %d project IDs for CLA group", len(projectCLAGroups))
			if len(projectCLAGroups) == 0 {
				msg := fmt.Sprintf("no projects associated with CLA Group: %s", params.ClaGroupID)
				log.WithFields(f).Warn(msg)
				return cla_manager.NewCreateCLAManagerDesigneeByGroupNotFound().WithXRequestID(reqID).WithPayload(utils.ErrorResponseBadRequest(reqID, msg))
			}

			v1CompanyModel, companyErr := v1CompanyService.ResolveCompany(ctx, params.CompanyID)
			if companyErr != nil || v1CompanyModel == nil {
				msg := fmt.Sprintf("unable to lookup company by ID: %s", params.CompanyID)
				log.WithFields(f).WithError(companyErr).Warn(msg)
				return cla_manager.NewCreateCLAManagerDesigneeByGroupBadRequest().WithXRequestID(reqID).WithPayload(
					utils.ErrorResponseBadRequestWithError(reqID, msg, companyErr))
			}
			if sanctionedResp := utils.RejectIfCompanySanctioned(ctx, v1CompanyModel); sanctionedResp != nil {
				log.WithFields(f).Warnf("company %s is sanctioned - rejecting CreateCLAManagerDesigneeByGroup", params.CompanyID)
				return sanctionedResp
			}
			params.CompanyID = v1CompanyModel.CompanyID

			designeeScopes, msg, err := service.CreateCLAManagerDesigneeByGroup(ctx, params, projectCLAGroups)
			if err != nil {
				if errors.Is(err, ErrCLADependencyFailed) {
					log.WithField(utils.XREQUESTID, reqID).Warn(ErrCLADependencyFailed)
					return cla_manager.NewCreateCLAManagerDesigneeByGroupInternalServerError().WithXRequestID(reqID).WithPayload(
						utils.ErrorResponseInternalServerError(reqID, ErrCLADependencyFailed.Error()))
				}
				log.WithFields(f).WithError(err).Warnf("problem creating cla manager designee for CLA Group: %s with user email: %s", params.ClaGroupID, params.Body.UserEmail)
				if err == ErrCLAManagerDesigneeConflict {
					return cla_manager.NewCreateCLAManagerDesigneeByGroupConflict().WithXRequestID(reqID).WithPayload(utils.ErrorResponseConflictWithError(reqID, msg, err))
				}
				return cla_manager.NewCreateCLAManagerDesigneeByGroupBadRequest().WithXRequestID(reqID).WithPayload(utils.ErrorResponseBadRequestWithError(reqID, msg, err))
			}

			return cla_manager.NewCreateCLAManagerDesigneeByGroupOK().WithXRequestID(reqID).WithPayload(&models.ClaManagerDesignees{
				List: designeeScopes,
			})
		})

	api.ClaManagerIsCLAManagerDesigneeHandler = cla_manager.IsCLAManagerDesigneeHandlerFunc(func(params cla_manager.IsCLAManagerDesigneeParams) middleware.Responder {
		reqID := utils.GetRequestID(params.XREQUESTID)
		ctx := context.WithValue(context.Background(), utils.XREQUESTID, reqID) // nolint

		userRoleStatus, err := service.IsCLAManagerDesignee(ctx, params.CompanySFID, params.ClaGroupID, params.UserLFID)
		if err != nil {
			msg := fmt.Sprintf("Problem checking cla-manager-designee role status for user: %s, error: %+v  ", params.UserLFID, err)
			return cla_manager.NewIsCLAManagerDesigneeBadRequest().WithXRequestID(reqID).WithPayload(
				&models.ErrorResponse{
					Code:       BadRequest,
					Message:    msg,
					XRequestID: reqID,
				})
		}

		return cla_manager.NewIsCLAManagerDesigneeOK().WithXRequestID(reqID).WithPayload(userRoleStatus)
	})

	api.ClaManagerInviteCompanyAdminHandler = cla_manager.InviteCompanyAdminHandlerFunc(func(params cla_manager.InviteCompanyAdminParams) middleware.Responder {
		reqID := utils.GetRequestID(params.XREQUESTID)
		ctx := context.WithValue(context.Background(), utils.XREQUESTID, reqID) // nolint

		// Get Contributor details
		user, userErr := easyCLAUserRepo.GetUser(params.UserID)
		if userErr != nil {
			msg := fmt.Sprintf("Problem getting user by ID : %s, error: %+v ", params.UserID, userErr)
			return cla_manager.NewInviteCompanyAdminBadRequest().WithXRequestID(reqID).WithPayload(utils.ErrorResponseBadRequestWithError(reqID, msg, userErr))
		}

		if params.Body.CompanyID != "" {
			v1CompanyModel, companyErr := v1CompanyService.ResolveCompany(ctx, params.Body.CompanyID)
			if companyErr != nil || v1CompanyModel == nil {
				msg := fmt.Sprintf("Problem getting company by ID : %s, error: %+v ", params.Body.CompanyID, companyErr)
				return cla_manager.NewInviteCompanyAdminBadRequest().WithXRequestID(reqID).WithPayload(utils.ErrorResponseBadRequestWithError(reqID, msg, companyErr))
			}
			if sanctionedResp := utils.RejectIfCompanySanctioned(ctx, v1CompanyModel); sanctionedResp != nil {
				return sanctionedResp
			}
			params.Body.CompanyID = v1CompanyModel.CompanyID
		}

		claManagerDesignees, err := service.InviteCompanyAdmin(ctx, params.Body.ContactAdmin, params.Body.CompanyID, *params.Body.ClaGroupID, params.Body.UserEmail.String(), params.Body.Name, &user, params.Body.PullRequestURL)

		if err != nil {
			if errors.Is(err, ErrCLADependencyFailed) {
				log.WithField(utils.XREQUESTID, reqID).Warn(ErrCLADependencyFailed)
				return cla_manager.NewInviteCompanyAdminInternalServerError().WithXRequestID(reqID).WithPayload(
					utils.ErrorResponseInternalServerError(reqID, ErrCLADependencyFailed.Error()))
			}
			statusCode := buildErrorStatusCode(err)
			if statusCode == NotFound {
				return cla_manager.NewInviteCompanyAdminNotFound().WithXRequestID(reqID).WithPayload(
					&models.ErrorResponse{
						Message:    err.Error(),
						Code:       NotFound,
						XRequestID: reqID,
					})
			}
			if statusCode == Conflict {
				msg := fmt.Sprintf("User %s already has role scope assigned ", params.Body.UserEmail)
				return cla_manager.NewInviteCompanyAdminConflict().WithXRequestID(reqID).WithPayload(
					&models.ErrorResponse{
						Message:    msg,
						Code:       Conflict,
						XRequestID: reqID,
					})
			}
			if statusCode == Accepted {
				msg := fmt.Sprintf("User %s has no LF Login account ", params.Body.UserEmail)
				return cla_manager.NewInviteCompanyAdminAccepted().WithXRequestID(reqID).WithPayload(
					&models.SuccessResponse{
						Message:    msg,
						Code:       Accepted,
						XRequestID: reqID,
					})
			}

			return cla_manager.NewInviteCompanyAdminBadRequest().WithXRequestID(reqID).WithPayload(
				&models.ErrorResponse{
					Message:    err.Error(),
					Code:       BadRequest,
					XRequestID: reqID,
				})
			//return cla_manager.NewInviteCompanyAdminBadRequest().WithPayload(err)
		}

		// successfully created cla manager designee and sent invite
		return cla_manager.NewInviteCompanyAdminOK().WithXRequestID(reqID).WithPayload(&models.ClaManagerDesignees{
			List: claManagerDesignees,
		})
	})

	api.ClaManagerCreateCLAManagerRequestHandler = cla_manager.CreateCLAManagerRequestHandlerFunc(func(params cla_manager.CreateCLAManagerRequestParams, authUser *auth.User) middleware.Responder {
		reqID := utils.GetRequestID(params.XREQUESTID)
		ctx := utils.ContextWithRequestAndUser(params.HTTPRequest.Context(), reqID, authUser) // nolint
		utils.SetAuthUserProperties(authUser, params.XUSERNAME, params.XEMAIL)
		f := logrus.Fields{
			"functionName":   "v2.cla_manager.handlers.ClaManagerCreateCLAManagerRequestHandler",
			utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
			"CompanyID":      params.CompanyID,
			"ProjectSFID":    params.ProjectSFID,
			"contactAdmin":   params.Body.ContactAdmin,
			"userFullName":   utils.StringValue(params.Body.FullName),
			"userEmail":      params.Body.UserEmail.String(),
			"authUserName":   utils.StringValue(params.XUSERNAME),
			"authUserEmail":  utils.StringValue(params.XEMAIL),
		}

		// Lookup the company by internal ID or SFID (virtual company when no row exists yet)
		log.WithFields(f).Debugf("looking up company by ID...")
		v1CompanyModel, err := v1CompanyService.ResolveCompany(ctx, params.CompanyID)
		if err != nil || v1CompanyModel == nil {
			msg := fmt.Sprintf("unable to lookup company by ID: %s", params.CompanyID)
			log.WithFields(f).WithError(err).Warn(msg)
			return cla_manager.NewCreateCLAManagerRequestBadRequest().WithXRequestID(reqID).WithPayload(utils.ErrorResponseBadRequestWithError(reqID, msg, err))
		}

		// Check perms...
		if !utils.IsUserAuthorizedForOrganization(ctx, authUser, v1CompanyModel.CompanyExternalID, utils.ALLOW_ADMIN_SCOPE) {
			msg := fmt.Sprintf("user %s does not have access to CreateCLAManagerRequest with Project|Organization scope of %s | %s",
				authUser.UserName, params.ProjectSFID, v1CompanyModel.CompanyExternalID)
			log.WithFields(f).Warn(msg)
			return cla_manager.NewCreateCLAManagerRequestForbidden().WithXRequestID(reqID).WithPayload(utils.ErrorResponseForbidden(reqID, msg))
		}

		if sanctionedResp := utils.RejectIfCompanySanctioned(ctx, v1CompanyModel); sanctionedResp != nil {
			log.WithFields(f).Warnf("company %s is sanctioned - rejecting CreateCLAManagerRequest", v1CompanyModel.CompanyID)
			return sanctionedResp
		}

		claManagerDesignee, err := service.CreateCLAManagerRequest(ctx, params.Body.ContactAdmin, v1CompanyModel.CompanyID, params.ProjectSFID, params.Body.UserEmail.String(),
			*params.Body.FullName, authUser)

		if err != nil {
			if errors.Is(err, ErrCLADependencyFailed) {
				log.WithField(utils.XREQUESTID, reqID).Warn(ErrCLADependencyFailed)
				return cla_manager.NewCreateCLAManagerRequestInternalServerError().WithXRequestID(reqID).WithPayload(
					utils.ErrorResponseInternalServerError(reqID, ErrCLADependencyFailed.Error()))
			}
			statusCode := buildErrorStatusCode(err)
			if statusCode == NotFound {
				return cla_manager.NewCreateCLAManagerRequestNotFound().WithXRequestID(reqID).WithPayload(
					&models.ErrorResponse{
						Message:    err.Error(),
						Code:       NotFound,
						XRequestID: reqID,
					})
			}
			if statusCode == Conflict {
				msg := fmt.Sprintf("User %s already has role scope assigned ", *params.Body.FullName)
				return cla_manager.NewCreateCLAManagerRequestConflict().WithXRequestID(reqID).WithPayload(
					&models.ErrorResponse{
						Message:    msg,
						Code:       Conflict,
						XRequestID: reqID,
					})
			}

			// Return Bad Request
			return cla_manager.NewCreateCLAManagerRequestBadRequest().WithXRequestID(reqID).WithPayload(
				&models.ErrorResponse{
					Message:    err.Error(),
					Code:       BadRequest,
					XRequestID: reqID,
				})
		}
		if params.Body.ContactAdmin {
			return cla_manager.NewCreateCLAManagerRequestNoContent().WithXRequestID(reqID)
		}
		return cla_manager.NewCreateCLAManagerRequestOK().WithXRequestID(reqID).WithPayload(claManagerDesignee)
	})

	api.ClaManagerNotifyCLAManagersHandler = cla_manager.NotifyCLAManagersHandlerFunc(
		func(params cla_manager.NotifyCLAManagersParams) middleware.Responder {
			reqID := utils.GetRequestID(params.XREQUESTID)
			ctx := context.WithValue(context.Background(), utils.XREQUESTID, reqID) // nolint
			f := logrus.Fields{
				"functionName":      "v2.cla_manager.handlers.ClaManagerNotifyCLAManagersHandler",
				utils.XREQUESTID:    ctx.Value(utils.XREQUESTID),
				"companyName":       params.Body.CompanyName,
				"signingEntityName": params.Body.SigningEntityName,
				"userID":            params.Body.UserID,
				"claGroupName":      params.Body.ClaGroupID,
			}
			log.WithFields(f).Debug("notifying CLA managers...")
			err := service.NotifyCLAManagers(ctx, params.Body, CorporateConsoleV2URL)
			if err != nil {
				if err == ErrCLAUserNotFound {
					msg := fmt.Sprintf("unable to notify cla managers - user not found: %s", params.Body.UserID)
					log.WithFields(f).WithError(err).Warn(err)
					return cla_manager.NewNotifyCLAManagersNotFound().WithXRequestID(reqID).WithPayload(
						utils.ErrorResponseNotFound(reqID, msg))
				}

				msg := fmt.Sprintf("unable to notify cla managers - cla group: %s, company: %s", params.Body.ClaGroupID, params.Body.CompanyName)
				log.WithFields(f).WithError(err).Warn(err)
				return cla_manager.NewNotifyCLAManagersBadRequest().WithXRequestID(reqID).WithPayload(utils.ErrorResponseBadRequestWithError(reqID, msg, err))
			}

			return cla_manager.NewNotifyCLAManagersNoContent().WithXRequestID(reqID)
		})

	api.ClaManagerGetCLAManagerRequestsHandler = cla_manager.GetCLAManagerRequestsHandlerFunc(func(params cla_manager.GetCLAManagerRequestsParams, authUser *auth.User) middleware.Responder {
		reqID := utils.GetRequestID(params.XREQUESTID)
		ctx := utils.ContextWithRequestAndUser(params.HTTPRequest.Context(), reqID, authUser) // nolint
		utils.SetAuthUserProperties(authUser, params.XUSERNAME, params.XEMAIL)
		f := logrus.Fields{
			"functionName":   "v2.cla_manager.handlers.ClaManagerGetCLAManagerRequestsHandler",
			utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
			"CompanyID":      params.CompanyID,
			"ProjectSFID":    params.ProjectSFID,
			"authUser":       utils.StringValue(params.XUSERNAME),
		}

		log.WithFields(f).Debugf("looking up company by internal ID...")
		v1CompanyModel, err := v1CompanyService.GetCompany(ctx, params.CompanyID)
		if err != nil || v1CompanyModel == nil {
			msg := fmt.Sprintf("unable to lookup company by ID: %s", params.CompanyID)
			log.WithFields(f).WithError(err).Warn(msg)
			return cla_manager.NewGetCLAManagerRequestsBadRequest().WithXRequestID(reqID).WithPayload(utils.ErrorResponseBadRequestWithError(reqID, msg, err))
		}

		log.WithFields(f).Debug("checking permissions...")
		if !utils.IsUserAuthorizedForProjectOrganizationTree(ctx, authUser, params.ProjectSFID, v1CompanyModel.CompanyExternalID, utils.DISALLOW_ADMIN_SCOPE) {
			msg := fmt.Sprintf("user %s does not have access to GetCLAManagerRequests with Project|Organization scope of %s | %s", authUser.UserName, params.ProjectSFID, params.CompanyID)
			log.WithFields(f).Warn(msg)
			return cla_manager.NewGetCLAManagerRequestsForbidden().WithXRequestID(reqID).WithPayload(utils.ErrorResponseForbidden(reqID, msg))
		}

		log.WithFields(f).Debug("looking up CLA Group for projectSFID...")
		cginfo, err := projectClaGroupRepo.GetClaGroupIDForProject(ctx, params.ProjectSFID)
		if err != nil || cginfo == nil {
			msg := fmt.Sprintf("no CLA Group associated with this project: %s", params.ProjectSFID)
			log.WithFields(f).WithError(err).Warn(msg)
			return cla_manager.NewGetCLAManagerRequestsBadRequest().WithXRequestID(reqID).WithPayload(utils.ErrorResponseBadRequestWithError(reqID, msg, err))
		}

		requestList, err := service.GetCLAManagerRequests(ctx, v1CompanyModel, cginfo.ClaGroupID, params.PageSize, params.Offset)
		if err != nil {
			msg := fmt.Sprintf("unable to lookup CLA Manager requests for Company ID: %s, Project ID: %s", params.CompanyID, params.ProjectSFID)
			log.WithFields(f).WithError(err).Warn(msg)
			return cla_manager.NewGetCLAManagerRequestsInternalServerError().WithXRequestID(reqID).WithPayload(utils.ErrorResponseInternalServerErrorWithError(reqID, msg, err))
		}

		return cla_manager.NewGetCLAManagerRequestsOK().WithXRequestID(reqID).WithPayload(requestList)
	})

	api.ClaManagerGetCLAManagerRequestHandler = cla_manager.GetCLAManagerRequestHandlerFunc(func(params cla_manager.GetCLAManagerRequestParams, authUser *auth.User) middleware.Responder {
		reqID := utils.GetRequestID(params.XREQUESTID)
		ctx := utils.ContextWithRequestAndUser(params.HTTPRequest.Context(), reqID, authUser) // nolint
		utils.SetAuthUserProperties(authUser, params.XUSERNAME, params.XEMAIL)
		f := logrus.Fields{
			"functionName":   "v2.cla_manager.handlers.ClaManagerGetCLAManagerRequestHandler",
			utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
			"CompanyID":      params.CompanyID,
			"ProjectSFID":    params.ProjectSFID,
			"RequestID":      params.RequestID,
			"authUser":       utils.StringValue(params.XUSERNAME),
		}

		log.WithFields(f).Debugf("looking up company by internal ID...")
		v1CompanyModel, err := v1CompanyService.GetCompany(ctx, params.CompanyID)
		if err != nil || v1CompanyModel == nil {
			msg := fmt.Sprintf("unable to lookup company by ID: %s", params.CompanyID)
			log.WithFields(f).WithError(err).Warn(msg)
			return cla_manager.NewGetCLAManagerRequestBadRequest().WithXRequestID(reqID).WithPayload(utils.ErrorResponseBadRequestWithError(reqID, msg, err))
		}

		log.WithFields(f).Debug("checking permissions...")
		if !utils.IsUserAuthorizedForProjectOrganizationTree(ctx, authUser, params.ProjectSFID, v1CompanyModel.CompanyExternalID, utils.DISALLOW_ADMIN_SCOPE) {
			msg := fmt.Sprintf("user %s does not have access to GetCLAManagerRequest with Project|Organization scope of %s | %s", authUser.UserName, params.ProjectSFID, params.CompanyID)
			log.WithFields(f).Warn(msg)
			return cla_manager.NewGetCLAManagerRequestForbidden().WithXRequestID(reqID).WithPayload(utils.ErrorResponseForbidden(reqID, msg))
		}

		log.WithFields(f).Debug("looking up CLA Group for projectSFID...")
		cginfo, err := projectClaGroupRepo.GetClaGroupIDForProject(ctx, params.ProjectSFID)
		if err != nil || cginfo == nil {
			msg := fmt.Sprintf("no CLA Group associated with this project: %s", params.ProjectSFID)
			log.WithFields(f).WithError(err).Warn(msg)
			return cla_manager.NewGetCLAManagerRequestBadRequest().WithXRequestID(reqID).WithPayload(utils.ErrorResponseBadRequestWithError(reqID, msg, err))
		}

		request, err := service.GetCLAManagerRequest(ctx, v1CompanyModel, cginfo.ClaGroupID, params.RequestID)
		if err != nil {
			if errors.Is(err, errRequestNotFound) {
				msg := fmt.Sprintf("request not found for Company ID: %s, Project ID: %s, Request ID: %s", params.CompanyID, params.ProjectSFID, params.RequestID)
				log.WithFields(f).Warn(msg)
				return cla_manager.NewGetCLAManagerRequestNotFound().WithXRequestID(reqID).WithPayload(utils.ErrorResponseNotFound(reqID, msg))
			}
			msg := fmt.Sprintf("unable to lookup CLA Manager request for Company ID: %s, Project ID: %s, Request ID: %s", params.CompanyID, params.ProjectSFID, params.RequestID)
			log.WithFields(f).WithError(err).Warn(msg)
			return cla_manager.NewGetCLAManagerRequestInternalServerError().WithXRequestID(reqID).WithPayload(utils.ErrorResponseInternalServerErrorWithError(reqID, msg, err))
		}

		return cla_manager.NewGetCLAManagerRequestOK().WithXRequestID(reqID).WithPayload(request)
	})

	api.ClaManagerApproveCLAManagerRequestHandler = cla_manager.ApproveCLAManagerRequestHandlerFunc(func(params cla_manager.ApproveCLAManagerRequestParams, authUser *auth.User) middleware.Responder {
		reqID := utils.GetRequestID(params.XREQUESTID)
		ctx := utils.ContextWithRequestAndUser(params.HTTPRequest.Context(), reqID, authUser) // nolint
		utils.SetAuthUserProperties(authUser, params.XUSERNAME, params.XEMAIL)
		f := logrus.Fields{
			"functionName":   "v2.cla_manager.handlers.ClaManagerApproveCLAManagerRequestHandler",
			utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
			"CompanyID":      params.CompanyID,
			"ProjectSFID":    params.ProjectSFID,
			"RequestID":      params.RequestID,
			"authUser":       utils.StringValue(params.XUSERNAME),
		}

		log.WithFields(f).Debugf("looking up company by internal ID...")
		v1CompanyModel, err := v1CompanyService.GetCompany(ctx, params.CompanyID)
		if err != nil || v1CompanyModel == nil {
			msg := fmt.Sprintf("unable to lookup company by ID: %s", params.CompanyID)
			log.WithFields(f).WithError(err).Warn(msg)
			return cla_manager.NewApproveCLAManagerRequestBadRequest().WithXRequestID(reqID).WithPayload(utils.ErrorResponseBadRequestWithError(reqID, msg, err))
		}

		log.WithFields(f).Debug("checking permissions...")
		if !utils.IsUserAuthorizedForProjectOrganizationTree(ctx, authUser, params.ProjectSFID, v1CompanyModel.CompanyExternalID, utils.DISALLOW_ADMIN_SCOPE) {
			msg := fmt.Sprintf("user %s does not have access to ApproveCLAManagerRequest with Project|Organization scope of %s | %s", authUser.UserName, params.ProjectSFID, params.CompanyID)
			log.WithFields(f).Warn(msg)
			return cla_manager.NewApproveCLAManagerRequestForbidden().WithXRequestID(reqID).WithPayload(utils.ErrorResponseForbidden(reqID, msg))
		}

		if sanctionedResp := utils.RejectIfCompanySanctioned(ctx, v1CompanyModel); sanctionedResp != nil {
			log.WithFields(f).Warnf("company %s is sanctioned - rejecting ApproveCLAManagerRequest", v1CompanyModel.CompanyID)
			return sanctionedResp
		}

		log.WithFields(f).Debug("looking up CLA Group for projectSFID...")
		cginfo, err := projectClaGroupRepo.GetClaGroupIDForProject(ctx, params.ProjectSFID)
		if err != nil || cginfo == nil {
			msg := fmt.Sprintf("no CLA Group associated with this project: %s", params.ProjectSFID)
			log.WithFields(f).WithError(err).Warn(msg)
			return cla_manager.NewApproveCLAManagerRequestBadRequest().WithXRequestID(reqID).WithPayload(utils.ErrorResponseBadRequestWithError(reqID, msg, err))
		}

		request, err := service.ApproveCLAManagerRequest(ctx, authUser, v1CompanyModel, cginfo.ClaGroupID, params.RequestID)
		if err != nil {
			if errors.Is(err, errRequestNotFound) {
				msg := fmt.Sprintf("request not found for Company ID: %s, Project ID: %s, Request ID: %s", params.CompanyID, params.ProjectSFID, params.RequestID)
				log.WithFields(f).Warn(msg)
				return cla_manager.NewApproveCLAManagerRequestNotFound().WithXRequestID(reqID).WithPayload(utils.ErrorResponseNotFound(reqID, msg))
			}
			if errors.Is(err, ErrCLAManagerRequestAlreadyDecided) {
				msg := fmt.Sprintf("CLA Manager request already decided for Company ID: %s, Project ID: %s, Request ID: %s", params.CompanyID, params.ProjectSFID, params.RequestID)
				log.WithFields(f).Warn(msg)
				return cla_manager.NewApproveCLAManagerRequestConflict().WithXRequestID(reqID).WithPayload(utils.ErrorResponseConflict(reqID, msg))
			}
			msg := fmt.Sprintf("unable to approve CLA Manager request for Company ID: %s, Project ID: %s, Request ID: %s", params.CompanyID, params.ProjectSFID, params.RequestID)
			log.WithFields(f).WithError(err).Warn(msg)
			return cla_manager.NewApproveCLAManagerRequestInternalServerError().WithXRequestID(reqID).WithPayload(utils.ErrorResponseInternalServerErrorWithError(reqID, msg, err))
		}

		return cla_manager.NewApproveCLAManagerRequestOK().WithXRequestID(reqID).WithPayload(request)
	})

	api.ClaManagerDenyCLAManagerRequestHandler = cla_manager.DenyCLAManagerRequestHandlerFunc(func(params cla_manager.DenyCLAManagerRequestParams, authUser *auth.User) middleware.Responder {
		reqID := utils.GetRequestID(params.XREQUESTID)
		ctx := utils.ContextWithRequestAndUser(params.HTTPRequest.Context(), reqID, authUser) // nolint
		utils.SetAuthUserProperties(authUser, params.XUSERNAME, params.XEMAIL)
		f := logrus.Fields{
			"functionName":   "v2.cla_manager.handlers.ClaManagerDenyCLAManagerRequestHandler",
			utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
			"CompanyID":      params.CompanyID,
			"ProjectSFID":    params.ProjectSFID,
			"RequestID":      params.RequestID,
			"authUser":       utils.StringValue(params.XUSERNAME),
		}

		log.WithFields(f).Debugf("looking up company by internal ID...")
		v1CompanyModel, err := v1CompanyService.GetCompany(ctx, params.CompanyID)
		if err != nil || v1CompanyModel == nil {
			msg := fmt.Sprintf("unable to lookup company by ID: %s", params.CompanyID)
			log.WithFields(f).WithError(err).Warn(msg)
			return cla_manager.NewDenyCLAManagerRequestBadRequest().WithXRequestID(reqID).WithPayload(utils.ErrorResponseBadRequestWithError(reqID, msg, err))
		}

		log.WithFields(f).Debug("checking permissions...")
		if !utils.IsUserAuthorizedForProjectOrganizationTree(ctx, authUser, params.ProjectSFID, v1CompanyModel.CompanyExternalID, utils.DISALLOW_ADMIN_SCOPE) {
			msg := fmt.Sprintf("user %s does not have access to DenyCLAManagerRequest with Project|Organization scope of %s | %s", authUser.UserName, params.ProjectSFID, params.CompanyID)
			log.WithFields(f).Warn(msg)
			return cla_manager.NewDenyCLAManagerRequestForbidden().WithXRequestID(reqID).WithPayload(utils.ErrorResponseForbidden(reqID, msg))
		}

		if sanctionedResp := utils.RejectIfCompanySanctioned(ctx, v1CompanyModel); sanctionedResp != nil {
			log.WithFields(f).Warnf("company %s is sanctioned - rejecting DenyCLAManagerRequest", v1CompanyModel.CompanyID)
			return sanctionedResp
		}

		log.WithFields(f).Debug("looking up CLA Group for projectSFID...")
		cginfo, err := projectClaGroupRepo.GetClaGroupIDForProject(ctx, params.ProjectSFID)
		if err != nil || cginfo == nil {
			msg := fmt.Sprintf("no CLA Group associated with this project: %s", params.ProjectSFID)
			log.WithFields(f).WithError(err).Warn(msg)
			return cla_manager.NewDenyCLAManagerRequestBadRequest().WithXRequestID(reqID).WithPayload(utils.ErrorResponseBadRequestWithError(reqID, msg, err))
		}

		request, err := service.DenyCLAManagerRequest(ctx, authUser, v1CompanyModel, cginfo.ClaGroupID, params.RequestID)
		if err != nil {
			if errors.Is(err, errRequestNotFound) {
				msg := fmt.Sprintf("request not found for Company ID: %s, Project ID: %s, Request ID: %s", params.CompanyID, params.ProjectSFID, params.RequestID)
				log.WithFields(f).Warn(msg)
				return cla_manager.NewDenyCLAManagerRequestNotFound().WithXRequestID(reqID).WithPayload(utils.ErrorResponseNotFound(reqID, msg))
			}
			if errors.Is(err, ErrCLAManagerRequestAlreadyDecided) {
				msg := fmt.Sprintf("CLA Manager request already decided for Company ID: %s, Project ID: %s, Request ID: %s", params.CompanyID, params.ProjectSFID, params.RequestID)
				log.WithFields(f).Warn(msg)
				return cla_manager.NewDenyCLAManagerRequestConflict().WithXRequestID(reqID).WithPayload(utils.ErrorResponseConflict(reqID, msg))
			}
			msg := fmt.Sprintf("unable to deny CLA Manager request for Company ID: %s, Project ID: %s, Request ID: %s", params.CompanyID, params.ProjectSFID, params.RequestID)
			log.WithFields(f).WithError(err).Warn(msg)
			return cla_manager.NewDenyCLAManagerRequestInternalServerError().WithXRequestID(reqID).WithPayload(utils.ErrorResponseInternalServerErrorWithError(reqID, msg, err))
		}

		return cla_manager.NewDenyCLAManagerRequestOK().WithXRequestID(reqID).WithPayload(request)
	})
}
