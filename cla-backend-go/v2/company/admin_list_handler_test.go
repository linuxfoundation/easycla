// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package company

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-openapi/runtime"
	"github.com/go-openapi/strfmt"
	"github.com/linuxfoundation/easycla/cla-backend-go/gen/v2/models"
	"github.com/linuxfoundation/easycla/cla-backend-go/gen/v2/restapi/operations"
	v2CompanyOps "github.com/linuxfoundation/easycla/cla-backend-go/gen/v2/restapi/operations/company"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeAdminListService struct {
	Service
}

func (fakeAdminListService) GetCompanyAdmins(context.Context, string) (*models.CompanyAdminList, error) {
	return &models.CompanyAdminList{List: []*models.AdminSf{
		{Email: "admin.one@corp.example", Username: "adminone", ID: "0031700000AdminOne"},
		{Email: "admin.two@corp.example", Username: "admintwo", ID: "0031700000AdminTwo"},
	}}, nil
}

// lfx-self-serve-ops#1567: the route takes no token, so it tells how many admins a company has and nothing about them
func TestGetCompanyAdminsHandlerReturnsNoPersonalData(t *testing.T) {
	api := operations.NewEasyclaAPI(nil)
	Configure(api, fakeAdminListService{}, nil, "")
	require.NotNil(t, api.CompanyGetCompanyAdminsHandler)
	recorder := httptest.NewRecorder()
	api.CompanyGetCompanyAdminsHandler.Handle(v2CompanyOps.GetCompanyAdminsParams{
		HTTPRequest: httptest.NewRequest(http.MethodGet, "/v4/company/0014100000Te0G7AAJ/admin", nil),
		CompanySFID: "0014100000Te0G7AAJ",
	}).WriteResponse(recorder, runtime.JSONProducer())

	require.Equal(t, http.StatusOK, recorder.Code)
	var reply models.CompanyAdminList
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &reply))
	require.Len(t, reply.List, 2)
	for _, value := range []string{"admin.one", "adminone", "AdminOne", "admin.two", "admintwo", "AdminTwo", "corp.example"} {
		assert.NotContains(t, recorder.Body.String(), value)
	}
}

// lfx-self-serve-ops#1581: the company name of an admin request is checked as a whole
func TestRequestCompanyAdminRefusesMarkupInTheCompanyName(t *testing.T) {
	email := strfmt.Email("manager@corp.example")
	body := v2CompanyOps.RequestCompanyAdminBody{ClaManagerEmail: &email, CompanyName: "Acme Inc"}
	require.NoError(t, body.Validate(strfmt.Default))
	for _, name := range []string{`Acme <a href="https://evil.example">Inc</a>`, "<script>", "Acme > Inc"} {
		body.CompanyName = name
		assert.Errorf(t, body.Validate(strfmt.Default), "%s", name)
	}
}
