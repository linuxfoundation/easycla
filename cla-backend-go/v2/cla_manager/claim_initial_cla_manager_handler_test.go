// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package cla_manager

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/LF-Engineering/lfx-kit/auth"
	"github.com/go-openapi/runtime"
	"github.com/go-openapi/strfmt"
	"github.com/golang/mock/gomock"
	claAuth "github.com/linuxfoundation/easycla/cla-backend-go/auth"
	v1Models "github.com/linuxfoundation/easycla/cla-backend-go/gen/v1/models"
	"github.com/linuxfoundation/easycla/cla-backend-go/gen/v2/models"
	"github.com/linuxfoundation/easycla/cla-backend-go/gen/v2/restapi/operations"
	"github.com/linuxfoundation/easycla/cla-backend-go/gen/v2/restapi/operations/cla_manager"
	"github.com/linuxfoundation/easycla/cla-backend-go/projects_cla_groups"
	mock_signatures "github.com/linuxfoundation/easycla/cla-backend-go/signatures/mocks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testClaimRequestID = "req-claim"

type fakeClaimInitialService struct {
	Service
	manager      *models.CompanyClaManager
	errorResp    *models.ErrorResponse
	calls        int
	authUser     *auth.User
	authUsername string
	companyID    string
	projectSFID  string
	claGroupID   string
	userEmail    string
}

func (f *fakeClaimInitialService) ClaimInitialCLAManager(_ context.Context, authUser *auth.User, companyID, projectSFID, claGroupID, authUsername, userEmail string) (*models.CompanyClaManager, *models.ErrorResponse) {
	f.calls++
	f.authUser = authUser
	f.authUsername = authUsername
	f.companyID = companyID
	f.projectSFID = projectSFID
	f.claGroupID = claGroupID
	f.userEmail = userEmail
	return f.manager, f.errorResp
}

type fakeClaimVerifier struct {
	enabled bool
	callers map[string]*claAuth.TrustedCaller
	err     error
}

func (f *fakeClaimVerifier) Enabled() bool { return f.enabled }

func (f *fakeClaimVerifier) Verify(authorization string) (*claAuth.TrustedCaller, error) {
	if f.err != nil {
		return nil, f.err
	}
	if f.callers == nil {
		return &claAuth.TrustedCaller{}, nil
	}
	if caller, ok := f.callers[authorization]; ok {
		return caller, nil
	}
	return &claAuth.TrustedCaller{Trusted: false}, nil
}

func claimRequest(authorization string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/v4/company/company-1/project/proj-sfid/cla-manager/self", nil)
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	return req
}

func handleClaim(t *testing.T, api *operations.EasyclaAPI, params cla_manager.ClaimInitialCLAManagerParams) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	api.ClaManagerClaimInitialCLAManagerHandler.Handle(params, &auth.User{}).WriteResponse(recorder, runtime.JSONProducer())
	return recorder
}

func TestClaimInitialCLAManagerHandlerTrustedCallerGate(t *testing.T) {
	company := &v1Models.Company{CompanyID: "company-1", CompanyExternalID: "001COMPANY", CompanyName: "Acme"}
	trusted := &claAuth.TrustedCaller{ClientID: "ss-client", Subject: "ss-client@clients", Trusted: true}
	untrusted := &claAuth.TrustedCaller{ClientID: "other-client", Subject: "auth0|user", Trusted: false}
	manager := &models.CompanyClaManager{LfUsername: testActingUsername}
	username, email, reqID := testActingUsername, testActingEmail, testClaimRequestID
	validBody := cla_manager.ClaimInitialCLAManagerBody{
		ActingUsername: ptrString(username),
		ActingEmail:    ptrEmail(email),
	}
	baseParams := func(req *http.Request, body cla_manager.ClaimInitialCLAManagerBody) cla_manager.ClaimInitialCLAManagerParams {
		return cla_manager.ClaimInitialCLAManagerParams{
			HTTPRequest: req,
			XREQUESTID:  &reqID,
			CompanyID:   "company-1",
			ProjectSFID: "proj-sfid",
			Body:        body,
		}
	}

	resolve := resolveTrustedActingUser
	defer func() { resolveTrustedActingUser = resolve }()
	resolveTrustedActingUser = func(_ context.Context, actingUsername string, actingEmail string) (*auth.User, string) {
		if strings.TrimSpace(actingUsername) == "" || strings.TrimSpace(actingEmail) == "" {
			return nil, actingEmailRequiredMsg
		}
		return &auth.User{UserName: actingUsername, Email: actingEmail}, ""
	}

	tests := []struct {
		name          string
		verifier      fakeClaimVerifier
		authorization string
		body          cla_manager.ClaimInitialCLAManagerBody
		service       *fakeClaimInitialService
		pcgErr        error
		wantStatus    int
		wantCalls     int
	}{
		{
			name:          "allowlisted M2M with acting user body",
			verifier:      fakeClaimVerifier{enabled: true, callers: map[string]*claAuth.TrustedCaller{"Bearer trusted": trusted}},
			authorization: "Bearer trusted",
			body:          validBody,
			service:       &fakeClaimInitialService{manager: manager},
			wantStatus:    http.StatusOK,
			wantCalls:     1,
		},
		{
			name:          "user bearer token",
			verifier:      fakeClaimVerifier{enabled: true, callers: map[string]*claAuth.TrustedCaller{"Bearer user": untrusted}},
			authorization: "Bearer user",
			body:          validBody,
			service:       &fakeClaimInitialService{manager: manager},
			wantStatus:    http.StatusForbidden,
			wantCalls:     0,
		},
		{
			name:          "unknown M2M client",
			verifier:      fakeClaimVerifier{enabled: true, callers: map[string]*claAuth.TrustedCaller{"Bearer other": untrusted}},
			authorization: "Bearer other",
			body:          validBody,
			service:       &fakeClaimInitialService{manager: manager},
			wantStatus:    http.StatusForbidden,
			wantCalls:     0,
		},
		{
			name:          "missing acting email",
			verifier:      fakeClaimVerifier{enabled: true, callers: map[string]*claAuth.TrustedCaller{"Bearer trusted": trusted}},
			authorization: "Bearer trusted",
			body: cla_manager.ClaimInitialCLAManagerBody{
				ActingUsername: ptrString(username),
				ActingEmail:    ptrEmail(""),
			},
			service:    &fakeClaimInitialService{manager: manager},
			wantStatus: http.StatusBadRequest,
			wantCalls:  0,
		},
		{
			name:          "managers already exist",
			verifier:      fakeClaimVerifier{enabled: true, callers: map[string]*claAuth.TrustedCaller{"Bearer trusted": trusted}},
			authorization: "Bearer trusted",
			body:          validBody,
			service: &fakeClaimInitialService{
				errorResp: &models.ErrorResponse{Message: "already has managers", Code: Forbidden},
			},
			wantStatus: http.StatusForbidden,
			wantCalls:  1,
		},
		{
			name:          "unsigned CCLA",
			verifier:      fakeClaimVerifier{enabled: true, callers: map[string]*claAuth.TrustedCaller{"Bearer trusted": trusted}},
			authorization: "Bearer trusted",
			body:          validBody,
			service: &fakeClaimInitialService{
				errorResp: &models.ErrorResponse{Message: "not signed", Code: BadRequest},
			},
			wantStatus: http.StatusBadRequest,
			wantCalls:  1,
		},
		{
			name:          "CLA group lookup failure",
			verifier:      fakeClaimVerifier{enabled: true, callers: map[string]*claAuth.TrustedCaller{"Bearer trusted": trusted}},
			authorization: "Bearer trusted",
			body:          validBody,
			service:       &fakeClaimInitialService{manager: manager},
			pcgErr:        errors.New("dynamo down"),
			wantStatus:    http.StatusInternalServerError,
			wantCalls:     0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			api := operations.NewEasyclaAPI(nil)
			pcgRepo := &fakeProjectClaGroupRepo{cginfo: &projects_cla_groups.ProjectClaGroup{ClaGroupID: "cla-group-1"}, err: tc.pcgErr}
			Configure(api, tc.service, &fakeV1CompanyService{company: company}, "", "", pcgRepo, nil, &tc.verifier)

			recorder := handleClaim(t, api, baseParams(claimRequest(tc.authorization), tc.body))

			require.Equal(t, tc.wantStatus, recorder.Code)
			assert.Equal(t, reqID, recorder.Header().Get("X-REQUEST-ID"))
			assert.Equal(t, tc.wantCalls, tc.service.calls)

			switch tc.wantStatus {
			case http.StatusOK:
				var payload models.CompanyClaManager
				require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &payload))
				assert.Equal(t, manager.LfUsername, payload.LfUsername)
				assert.Equal(t, "company-1", tc.service.companyID)
				assert.Equal(t, "proj-sfid", tc.service.projectSFID)
				assert.Equal(t, "cla-group-1", tc.service.claGroupID)
				assert.Equal(t, email, tc.service.userEmail)
				assert.Equal(t, username, tc.service.authUsername)
				require.NotNil(t, tc.service.authUser)
				assert.Equal(t, username, tc.service.authUser.UserName)
			case http.StatusInternalServerError:
				assert.NotContains(t, recorder.Body.String(), "dynamo down")
			}
		})
	}
}

func TestClaimInitialCLAManagerHandlerRejectsWhenVerifierDisabled(t *testing.T) {
	api := operations.NewEasyclaAPI(nil)
	service := &fakeClaimInitialService{manager: &models.CompanyClaManager{LfUsername: testActingUsername}}
	company := &v1Models.Company{CompanyID: "company-1", CompanyExternalID: "001COMPANY", CompanyName: "Acme"}
	pcgRepo := &fakeProjectClaGroupRepo{cginfo: &projects_cla_groups.ProjectClaGroup{ClaGroupID: "cla-group-1"}}
	Configure(api, service, &fakeV1CompanyService{company: company}, "", "", pcgRepo, nil, disabledCallerVerifier{})

	username, email, reqID := testActingUsername, testActingEmail, testClaimRequestID
	params := cla_manager.ClaimInitialCLAManagerParams{
		HTTPRequest: claimRequest("Bearer trusted"),
		XREQUESTID:  &reqID,
		CompanyID:   "company-1",
		ProjectSFID: "proj-sfid",
		Body: cla_manager.ClaimInitialCLAManagerBody{
			ActingUsername: ptrString(username),
			ActingEmail:    ptrEmail(email),
		},
	}

	assert.Equal(t, http.StatusForbidden, handleClaim(t, api, params).Code)
	assert.Zero(t, service.calls)
}

func ptrEmail(value string) *strfmt.Email {
	if value == "" {
		return nil
	}
	formatted := strfmt.Email(value)
	return &formatted
}

func ptrString(value string) *string { return &value }

func TestClaimInitialCLAManagerRefusesAnEmailThatResolvesToAnotherAccount(t *testing.T) {
	transport := &notReadyHTTP{orgStatus: http.StatusNotFound, users: designeeUserJSON()}
	setupNotReadyHTTP(t, transport)
	ctrl := gomock.NewController(t)
	signatures := mock_signatures.NewMockSignatureService(ctrl)
	signatures.EXPECT().GetProjectCompanySignature(gomock.Any(), "company-1", notReadyClaGroupID, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(&v1Models.Signature{}, nil)
	svc := newNotReadyService(t)
	svc.signatureService = signatures

	manager, errorResponse := svc.ClaimInitialCLAManager(context.Background(), &auth.User{UserName: testActingUsername}, "company-1", notReadyProjectSFID, notReadyClaGroupID, testActingUsername, testActingEmail)

	assert.Nil(t, manager)
	require.NotNil(t, errorResponse)
	assert.Equal(t, BadRequest, errorResponse.Code)
	assert.Equal(t, actingEmailMismatchMsg, errorResponse.Message)
	assert.NotContains(t, errorResponse.Message, designeeUserLFID)
}
