// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package company

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/LF-Engineering/lfx-kit/auth"
	"github.com/go-openapi/runtime"
	"github.com/go-openapi/strfmt"
	"github.com/linuxfoundation/easycla/cla-backend-go/gen/v2/models"
	"github.com/linuxfoundation/easycla/cla-backend-go/gen/v2/restapi/operations"
	v2CompanyOps "github.com/linuxfoundation/easycla/cla-backend-go/gen/v2/restapi/operations/company"
	log "github.com/linuxfoundation/easycla/cla-backend-go/logging"
	"github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeAssociationService struct {
	Service
	calls []string
}

func (f *fakeAssociationService) AssociateContributor(_ context.Context, companySFID, userEmail string) (*models.Contributor, error) {
	f.calls = append(f.calls, companySFID+" "+userEmail)
	return &models.Contributor{}, nil
}

// lfx-self-serve-ops#1580: the contributor role is written for the signed-in user only
func TestContributorAssociationHandlerBindsTheCaller(t *testing.T) {
	const companySFID = "0014100000Te0G7AAJ"
	jane := func() *auth.User {
		return &auth.User{UserName: "jane", Email: "jane@example.invalid", ACL: auth.ACL{Allowed: true}}
	}
	gatewayEmail := "jane.work@example.invalid"
	t.Setenv("USER_AUTH_TRACING", "true")
	logger := log.GetLogger()
	oldLevel := logger.GetLevel()
	oldHooks := logger.ReplaceHooks(make(logrus.LevelHooks))
	logger.SetLevel(logrus.DebugLevel)
	t.Cleanup(func() {
		logger.ReplaceHooks(oldHooks)
		logger.SetLevel(oldLevel)
	})
	cases := []struct {
		name      string
		authUser  *auth.User
		xEmail    *string
		bodyEmail string
		status    int
		calls     []string
	}{
		{"own e-mail", jane(), nil, "Jane@Example.invalid", http.StatusOK, []string{companySFID + " Jane@Example.invalid"}},
		{"own e-mail from the gateway header", jane(), &gatewayEmail, gatewayEmail, http.StatusOK, []string{companySFID + " " + gatewayEmail}},
		{"another user's e-mail", jane(), nil, "victim@example.invalid", http.StatusForbidden, nil},
		{"the principal's e-mail when the gateway names another", jane(), &gatewayEmail, "jane@example.invalid", http.StatusForbidden, nil},
		{"a principal without an e-mail", &auth.User{UserName: "ghost", ACL: auth.ACL{Allowed: true}}, nil, "ghost@example.invalid", http.StatusForbidden, nil},
		{"no principal", nil, nil, "jane@example.invalid", http.StatusForbidden, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hook := logtest.NewLocal(logger)
			api := operations.NewEasyclaAPI(nil)
			service := &fakeAssociationService{}
			Configure(api, service, nil, "")
			require.NotNil(t, api.CompanyContributorAssociationHandler)
			params := v2CompanyOps.ContributorAssociationParams{
				HTTPRequest: httptest.NewRequest(http.MethodPost, "/v4/company/"+companySFID+"/contributorAssociation", nil),
				CompanySFID: companySFID,
				XEMAIL:      tc.xEmail,
			}
			params.Body.UserEmail = strfmt.Email(tc.bodyEmail)
			recorder := httptest.NewRecorder()
			api.CompanyContributorAssociationHandler.Handle(params, tc.authUser).WriteResponse(recorder, runtime.JSONProducer())
			assert.Equal(t, tc.status, recorder.Code)
			assert.Equal(t, tc.calls, service.calls)
			require.NotEmpty(t, hook.AllEntries())
			for _, entry := range hook.AllEntries() {
				line, err := entry.String()
				require.NoError(t, err)
				assert.NotContains(t, strings.ToLower(line), strings.ToLower(tc.bodyEmail), "the e-mail of the body is not logged")
			}
		})
	}
}
