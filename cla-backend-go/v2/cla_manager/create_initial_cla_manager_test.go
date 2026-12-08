// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package cla_manager

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/LF-Engineering/lfx-kit/auth"
	"github.com/go-openapi/runtime"
	"github.com/go-openapi/strfmt"
	"github.com/golang/mock/gomock"
	claAuth "github.com/linuxfoundation/easycla/cla-backend-go/auth"
	v1ClaManager "github.com/linuxfoundation/easycla/cla-backend-go/cla_manager"
	v1Models "github.com/linuxfoundation/easycla/cla-backend-go/gen/v1/models"
	"github.com/linuxfoundation/easycla/cla-backend-go/gen/v2/models"
	"github.com/linuxfoundation/easycla/cla-backend-go/gen/v2/restapi/operations"
	"github.com/linuxfoundation/easycla/cla-backend-go/gen/v2/restapi/operations/cla_manager"
	"github.com/linuxfoundation/easycla/cla-backend-go/projects_cla_groups"
	mock_signatures "github.com/linuxfoundation/easycla/cla-backend-go/signatures/mocks"
	easyCLAUser "github.com/linuxfoundation/easycla/cla-backend-go/users"
	"github.com/linuxfoundation/easycla/cla-backend-go/v2/my_clas"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testInitialRequestID = "req-initial"
	testInitialActor     = "company-admin"
	testInitialEmail     = "first-manager@example.org"
	testInitialFirstName = "Ada"
	testInitialLastName  = "Lovelace"
)

type fakeInitialService struct {
	Service
	manager    *models.CompanyClaManager
	errorResp  *models.ErrorResponse
	calls      int
	authUser   *auth.User
	claGroupID string
	params     cla_manager.CreateCLAManagerParams
}

func (f *fakeInitialService) CreateInitialCLAManager(_ context.Context, authUser *auth.User, claGroupID string, params cla_manager.CreateCLAManagerParams) (*models.CompanyClaManager, *models.ErrorResponse) {
	f.calls++
	f.authUser = authUser
	f.claGroupID = claGroupID
	f.params = params
	return f.manager, f.errorResp
}

type fakeInitialVerifier struct {
	enabled bool
	callers map[string]*claAuth.TrustedCaller
	err     error
}

func (f *fakeInitialVerifier) Enabled() bool { return f.enabled }

func (f *fakeInitialVerifier) Verify(authorization string) (*claAuth.TrustedCaller, error) {
	if f.err != nil {
		return nil, f.err
	}
	if caller, ok := f.callers[authorization]; ok {
		return caller, nil
	}
	return &claAuth.TrustedCaller{Trusted: false}, nil
}

func initialRequest(authorization string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/v4/company/company-1/project/proj-sfid/cla-manager/initial", nil)
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	return req
}

func initialBody(firstName, email string) cla_manager.CreateInitialCLAManagerBody {
	body := cla_manager.CreateInitialCLAManagerBody{
		FirstName: ptrString(firstName),
		LastName:  ptrString(testInitialLastName),
	}
	if email != "" {
		formatted := strfmt.Email(email)
		body.UserEmail = &formatted
	}
	return body
}

func ptrString(value string) *string { return &value }

func TestCreateInitialCLAManagerHandler(t *testing.T) {
	company := &v1Models.Company{CompanyID: "company-1", CompanyExternalID: "001COMPANY", CompanyName: "Acme"}
	trusted := &claAuth.TrustedCaller{ClientID: "ss-client", Subject: "ss-client@clients", Trusted: true}
	untrusted := &claAuth.TrustedCaller{ClientID: "other-client", Subject: "auth0|user", Trusted: false}
	trustedVerifier := fakeInitialVerifier{enabled: true, callers: map[string]*claAuth.TrustedCaller{"Bearer trusted": trusted, "Bearer user": untrusted}}
	manager := &models.CompanyClaManager{LfUsername: "first-manager"}
	validBody := initialBody(testInitialFirstName, testInitialEmail)
	actor := testInitialActor
	blank := "  "

	tests := []struct {
		name          string
		verifier      my_clas.CallerVerifier
		authorization string
		xUsername     *string
		body          cla_manager.CreateInitialCLAManagerBody
		service       *fakeInitialService
		pcgErr        error
		wantStatus    int
		wantCalls     int
	}{
		{name: "allow-listed Self Serve user token adds the named person", verifier: &trustedVerifier, authorization: "Bearer trusted", xUsername: &actor, body: validBody, service: &fakeInitialService{manager: manager}, wantStatus: http.StatusOK, wantCalls: 1},
		{name: "token from a client off the first-manager list", verifier: &trustedVerifier, authorization: "Bearer user", xUsername: &actor, body: validBody, service: &fakeInitialService{manager: manager}, wantStatus: http.StatusForbidden},
		{name: "unknown client", verifier: &trustedVerifier, authorization: "Bearer other", xUsername: &actor, body: validBody, service: &fakeInitialService{manager: manager}, wantStatus: http.StatusForbidden},
		{name: "verifier disabled", verifier: disabledCallerVerifier{}, authorization: "Bearer trusted", body: validBody, service: &fakeInitialService{manager: manager}, wantStatus: http.StatusForbidden},
		{name: "token cannot be verified", verifier: &fakeInitialVerifier{enabled: true, err: errors.New("bad token")}, authorization: "Bearer trusted", body: validBody, service: &fakeInitialService{manager: manager}, wantStatus: http.StatusUnauthorized},
		{name: "token names no user", verifier: &trustedVerifier, authorization: "Bearer trusted", xUsername: &blank, body: validBody, service: &fakeInitialService{manager: manager}, wantStatus: http.StatusUnauthorized},
		{name: "missing first name", verifier: &trustedVerifier, authorization: "Bearer trusted", xUsername: &actor, body: initialBody(" ", testInitialEmail), service: &fakeInitialService{manager: manager}, wantStatus: http.StatusBadRequest},
		{name: "missing email", verifier: &trustedVerifier, authorization: "Bearer trusted", xUsername: &actor, body: initialBody(testInitialFirstName, ""), service: &fakeInitialService{manager: manager}, wantStatus: http.StatusBadRequest},
		{name: "managers already stored", verifier: &trustedVerifier, authorization: "Bearer trusted", xUsername: &actor, body: validBody, service: &fakeInitialService{errorResp: &models.ErrorResponse{Message: "already has CLA managers", Code: Conflict}}, wantStatus: http.StatusConflict, wantCalls: 1},
		{name: "stored list unreadable", verifier: &trustedVerifier, authorization: "Bearer trusted", xUsername: &actor, body: validBody, service: &fakeInitialService{errorResp: &models.ErrorResponse{Message: initialACLLookupFailedMsg, Code: InternalServerError}}, wantStatus: http.StatusInternalServerError, wantCalls: 1},
		{name: "unsigned CCLA", verifier: &trustedVerifier, authorization: "Bearer trusted", xUsername: &actor, body: validBody, service: &fakeInitialService{errorResp: &models.ErrorResponse{Message: "not signed", Code: BadRequest}}, wantStatus: http.StatusBadRequest, wantCalls: 1},
		{name: "CLA group lookup failure", verifier: &trustedVerifier, authorization: "Bearer trusted", xUsername: &actor, body: validBody, service: &fakeInitialService{manager: manager}, pcgErr: errors.New("dynamo down"), wantStatus: http.StatusInternalServerError},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			api := operations.NewEasyclaAPI(nil)
			pcgRepo := &fakeProjectClaGroupRepo{cginfo: &projects_cla_groups.ProjectClaGroup{ClaGroupID: "cla-group-1"}, err: tc.pcgErr}
			Configure(api, tc.service, &fakeV1CompanyService{company: company}, "", "", pcgRepo, nil, tc.verifier)
			reqID := testInitialRequestID

			recorder := httptest.NewRecorder()
			api.ClaManagerCreateInitialCLAManagerHandler.Handle(cla_manager.CreateInitialCLAManagerParams{
				HTTPRequest: initialRequest(tc.authorization),
				XREQUESTID:  &reqID,
				CompanyID:   "company-1",
				ProjectSFID: "proj-sfid",
				XUSERNAME:   tc.xUsername,
				Body:        tc.body,
			}, &auth.User{}).WriteResponse(recorder, runtime.JSONProducer())

			require.Equal(t, tc.wantStatus, recorder.Code)
			assert.Equal(t, reqID, recorder.Header().Get("X-REQUEST-ID"))
			assert.Equal(t, tc.wantCalls, tc.service.calls)
			assert.NotContains(t, recorder.Body.String(), testInitialEmail)

			if tc.wantStatus == http.StatusOK {
				var payload models.CompanyClaManager
				require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &payload))
				assert.Equal(t, manager.LfUsername, payload.LfUsername)
				assert.Equal(t, "cla-group-1", tc.service.claGroupID)
				assert.Equal(t, "company-1", tc.service.params.CompanyID)
				assert.Equal(t, "proj-sfid", tc.service.params.ProjectSFID)
				assert.Equal(t, testInitialFirstName, *tc.service.params.Body.FirstName)
				assert.Equal(t, testInitialLastName, *tc.service.params.Body.LastName)
				assert.Equal(t, testInitialEmail, tc.service.params.Body.UserEmail.String())
				require.NotNil(t, tc.service.authUser)
				assert.Equal(t, testInitialActor, tc.service.authUser.UserName, "the event actor is the Self Serve user, not the added person")
			}
		})
	}
}

type fakeInitialManagerService struct {
	v1ClaManager.IService
	authUser *auth.User
	added    []string
}

func (f *fakeInitialManagerService) AddClaManager(_ context.Context, authUser *auth.User, _ string, _ string, lfid string, _ string) (*v1Models.Signature, error) {
	f.authUser = authUser
	f.added = append(f.added, lfid)
	return &v1Models.Signature{SignatureID: "sig-1"}, nil
}

type fakeInitialEasyCLAUsers struct {
	easyCLAUser.Service
}

func (fakeInitialEasyCLAUsers) GetUserByLFUserName(lfUserName string) (*v1Models.User, error) {
	return &v1Models.User{LfUsername: lfUserName}, nil
}

func TestCreateInitialCLAManagerService(t *testing.T) {
	signedCCLA := &v1Models.Signature{SignatureID: "sig-1"}
	actor := &auth.User{UserName: testInitialActor}
	params := func() cla_manager.CreateCLAManagerParams {
		firstName, lastName, email := testInitialFirstName, testInitialLastName, strfmt.Email(testInitialEmail)
		return cla_manager.CreateCLAManagerParams{
			CompanyID:   "company-not-ready",
			ProjectSFID: notReadyProjectSFID,
			Body:        models.ClaManagerUser{FirstName: &firstName, LastName: &lastName, UserEmail: &email},
		}
	}
	newService := func(t *testing.T, setup func(*mock_signatures.MockSignatureService)) (*service, *fakeInitialManagerService) {
		t.Helper()
		setupNotReadyHTTP(t, &notReadyHTTP{orgStatus: http.StatusOK, users: designeeUserJSON()})
		signatures := mock_signatures.NewMockSignatureService(gomock.NewController(t))
		setup(signatures)
		managers := &fakeInitialManagerService{}
		svc := newNotReadyService(t)
		svc.signatureService = signatures
		svc.managerService = managers
		svc.easyCLAUserService = fakeInitialEasyCLAUsers{}
		return svc, managers
	}

	t.Run("a CCLA with no stored list gets the named person", func(t *testing.T) {
		svc, managers := newService(t, func(sigs *mock_signatures.MockSignatureService) {
			sigs.EXPECT().GetProjectCompanySignature(gomock.Any(), "company-not-ready", notReadyClaGroupID, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(signedCCLA, nil)
			sigs.EXPECT().GetSignatureACL(gomock.Any(), "sig-1").Return(nil, nil)
		})

		manager, errorResponse := svc.CreateInitialCLAManager(context.Background(), actor, notReadyClaGroupID, params())

		require.Nil(t, errorResponse)
		require.NotNil(t, manager)
		assert.Equal(t, designeeUserLFID, manager.LfUsername)
		assert.Equal(t, []string{designeeUserLFID}, managers.added, "the person found by the e-mail is added")
		require.NotNil(t, managers.authUser)
		assert.Equal(t, testInitialActor, managers.authUser.UserName, "the event actor is the caller")
	})

	t.Run("a stored list the loaded list dropped still counts as managers", func(t *testing.T) {
		svc, managers := newService(t, func(sigs *mock_signatures.MockSignatureService) {
			sigs.EXPECT().GetProjectCompanySignature(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(&v1Models.Signature{SignatureID: "sig-1", SignatureACL: nil}, nil)
			sigs.EXPECT().GetSignatureACL(gomock.Any(), "sig-1").Return([]string{"unresolvable-manager"}, nil)
		})

		manager, errorResponse := svc.CreateInitialCLAManager(context.Background(), actor, notReadyClaGroupID, params())

		assert.Nil(t, manager)
		require.NotNil(t, errorResponse)
		assert.Equal(t, Conflict, errorResponse.Code)
		assert.Empty(t, managers.added)
	})

	t.Run("an unreadable stored list is refused without a write", func(t *testing.T) {
		svc, managers := newService(t, func(sigs *mock_signatures.MockSignatureService) {
			sigs.EXPECT().GetProjectCompanySignature(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(signedCCLA, nil)
			sigs.EXPECT().GetSignatureACL(gomock.Any(), "sig-1").Return(nil, errors.New("throttled"))
		})

		manager, errorResponse := svc.CreateInitialCLAManager(context.Background(), actor, notReadyClaGroupID, params())

		assert.Nil(t, manager)
		require.NotNil(t, errorResponse)
		assert.Equal(t, InternalServerError, errorResponse.Code)
		assert.Empty(t, managers.added)
	})

	t.Run("a failed signature lookup is a server error, not an unsigned CCLA", func(t *testing.T) {
		svc, managers := newService(t, func(sigs *mock_signatures.MockSignatureService) {
			sigs.EXPECT().GetProjectCompanySignature(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, errors.New("throttled"))
		})

		_, errorResponse := svc.CreateInitialCLAManager(context.Background(), actor, notReadyClaGroupID, params())

		require.NotNil(t, errorResponse)
		assert.Equal(t, InternalServerError, errorResponse.Code)
		assert.Empty(t, managers.added)
	})

	t.Run("no signed CCLA is a bad request", func(t *testing.T) {
		svc, managers := newService(t, func(sigs *mock_signatures.MockSignatureService) {
			sigs.EXPECT().GetProjectCompanySignature(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, nil)
		})

		_, errorResponse := svc.CreateInitialCLAManager(context.Background(), actor, notReadyClaGroupID, params())

		require.NotNil(t, errorResponse)
		assert.Equal(t, BadRequest, errorResponse.Code)
		assert.Empty(t, managers.added)
	})
}

func TestCreateCLAManagerRefusalsCarryNoAddress(t *testing.T) {
	for name, users := range map[string]string{
		"no LF Login": `{"Data":[],"Metadata":{"TotalSize":0}}`,
		"no username": `{"Data":[{"ID":"` + designeeUserSFID + `","Username":""}],"Metadata":{"TotalSize":1}}`,
	} {
		t.Run(name, func(t *testing.T) {
			setupNotReadyHTTP(t, &notReadyHTTP{orgStatus: http.StatusOK, users: users})
			svc := newNotReadyService(t)
			firstName, lastName, email := testInitialFirstName, testInitialLastName, strfmt.Email(testInitialEmail)

			_, errorResponse := svc.CreateCLAManager(context.Background(), &auth.User{UserName: testInitialActor}, notReadyClaGroupID, cla_manager.CreateCLAManagerParams{
				CompanyID:   "company-not-ready",
				ProjectSFID: notReadyProjectSFID,
				Body:        models.ClaManagerUser{FirstName: &firstName, LastName: &lastName, UserEmail: &email},
			}, testInitialActor)

			require.NotNil(t, errorResponse)
			assert.Equal(t, BadRequest, errorResponse.Code)
			assert.NotContains(t, errorResponse.Message, testInitialEmail)
			assert.NotContains(t, errorResponse.Message, testInitialLastName)
		})
	}
}

func TestCreateCLAManagerUserServiceOutageIsAServerError(t *testing.T) {
	setupNotReadyHTTP(t, &notReadyHTTP{orgStatus: http.StatusOK, userStatus: http.StatusServiceUnavailable})
	svc := newNotReadyService(t)
	firstName, lastName, email := testInitialFirstName, testInitialLastName, strfmt.Email(testInitialEmail)

	_, errorResponse := svc.CreateCLAManager(context.Background(), &auth.User{UserName: testInitialActor}, notReadyClaGroupID, cla_manager.CreateCLAManagerParams{
		CompanyID:   "company-not-ready",
		ProjectSFID: notReadyProjectSFID,
		Body:        models.ClaManagerUser{FirstName: &firstName, LastName: &lastName, UserEmail: &email},
	}, testInitialActor)

	require.NotNil(t, errorResponse)
	assert.Equal(t, InternalServerError, errorResponse.Code)
	assert.Equal(t, userLookupFailedMsg, errorResponse.Message)
	assert.NotContains(t, errorResponse.Message, testInitialEmail)
}

type fakeCreateRefusalService struct {
	Service
	errorResp *models.ErrorResponse
}

func (f *fakeCreateRefusalService) CreateCLAManager(_ context.Context, _ *auth.User, _ string, _ cla_manager.CreateCLAManagerParams, _ string) (*models.CompanyClaManager, *models.ErrorResponse) {
	return nil, f.errorResp
}

func TestCreateCLAManagerHandlerNeverAnswersOKForARefusal(t *testing.T) {
	t.Setenv("DISABLE_LOCAL_PERMISSION_CHECKS", "false")
	managerUser := &auth.User{UserName: "manager-user", Email: "manager@example.com", ACL: auth.ACL{Allowed: true, Scopes: []auth.Scope{{Type: auth.ProjectOrganization, ID: "proj-sfid|comp-sfid"}}}}

	for code, want := range map[string]int{
		BadRequest:          http.StatusBadRequest,
		Conflict:            http.StatusConflict,
		InternalServerError: http.StatusInternalServerError,
		Forbidden:           http.StatusInternalServerError,
	} {
		t.Run(code, func(t *testing.T) {
			api := operations.NewEasyclaAPI(nil)
			service := &fakeCreateRefusalService{errorResp: &models.ErrorResponse{Code: code, Message: "refused"}}
			companyService := &fakeV1CompanyService{company: &v1Models.Company{CompanyID: "company-1", CompanyName: "Acme", CompanyExternalID: "comp-sfid"}}
			pcgRepo := &fakePCGRepoWithProjects{fakeProjectClaGroupRepo{cginfo: &projects_cla_groups.ProjectClaGroup{ClaGroupID: "cla-group-1"}}}
			Configure(api, service, companyService, "", "", pcgRepo, &fakeEasyCLAUserRepo{}, disabledCallerVerifier{})

			status, _, _ := callWriteOp(t, api, opCreateManager, managerUser)

			assert.Equal(t, want, status)
		})
	}
}
