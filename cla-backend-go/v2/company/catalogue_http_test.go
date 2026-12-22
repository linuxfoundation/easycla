// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package company

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/linuxfoundation/easycla/cla-backend-go/token"
	orgService "github.com/linuxfoundation/easycla/cla-backend-go/v2/organization-service"
)

const (
	catalogueHost     = "platform.catalogue.invalid"
	catalogueAuthHost = "auth.catalogue.invalid"
	catalogueSFID     = "0014100000Te0G7AAJ"
	catalogueOrgPath  = "/organization-service/v1/orgs/" + catalogueSFID
)

// catalogueHTTP answers the lookup and the organization read of the Organization Service; anything else fails the test
type catalogueHTTP struct {
	t          *testing.T
	tokenReady chan struct{}
	orgStatus  int

	mu       sync.Mutex
	orgReads int
}

func (h *catalogueHTTP) RoundTrip(r *http.Request) (*http.Response, error) {
	response := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Request: r}
	var body string
	switch {
	case r.URL.Host == catalogueAuthHost && r.URL.Path == msOAuthPath:
		response.Body = &claGroupsTokenBody{Reader: strings.NewReader(`{"access_token":"unit-test-token","token_type":"Bearer","expires_in":3600}`), ready: h.tokenReady}
		return response, nil
	case r.URL.Host == catalogueHost && r.Method == http.MethodGet && r.URL.Path == msLookupPath:
		body = `{"ID":"` + catalogueSFID + `","Name":"Acme Corp","Link":"https://acme.example","Employees":"100","Industry":"Software","Sector":"Technology","Source":"clearbit"}`
	case r.URL.Host == catalogueHost && r.Method == http.MethodGet && r.URL.Path == catalogueOrgPath:
		h.mu.Lock()
		h.orgReads++
		h.mu.Unlock()
		body = `{"ID":"` + catalogueSFID + `","Name":"Acme Corp","SigningEntityName":["Platform Entity"]}`
		if h.orgStatus != 0 {
			response.StatusCode, body = h.orgStatus, `{"Message":"not found"}`
		}
	default:
		h.t.Errorf("unexpected HTTP request (no network allowed): %s %s", r.Method, r.URL)
		return nil, fmt.Errorf("unexpected HTTP request: %s %s", r.Method, r.URL)
	}
	response.Body = io.NopCloser(strings.NewReader(body))
	return response, nil
}

func (h *catalogueHTTP) reads() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.orgReads
}

func setupCatalogueHTTP(t *testing.T, orgStatus int) *catalogueHTTP { // nolint:unparam
	t.Helper()
	transport := &catalogueHTTP{t: t, tokenReady: make(chan struct{}), orgStatus: orgStatus}
	oldTransport, oldClient := http.DefaultTransport, http.DefaultClient
	http.DefaultTransport = transport
	http.DefaultClient = &http.Client{Transport: transport}
	t.Cleanup(func() { http.DefaultTransport, http.DefaultClient = oldTransport, oldClient })
	token.Init("test-client", "test-secret", "https://"+catalogueAuthHost+msOAuthPath, "test-audience")
	select {
	case <-transport.tokenReady:
	case <-time.After(5 * time.Second):
		t.Fatal("mock token initialization did not complete")
	}
	orgService.InitClient("https://"+catalogueHost, nil)
	return transport
}
