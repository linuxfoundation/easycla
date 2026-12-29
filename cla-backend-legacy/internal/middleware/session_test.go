// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// lfx-self-serve-ops#1902: the session id is a key of the store table, which also holds the company create
// locks and the active signature rows
func TestSessionIDTakesOnlyAnIDThisMiddlewareIssued(t *testing.T) {
	issued := uuid.New().String()
	for _, tc := range []struct {
		name, cookie string
		kept         bool
	}{
		{"issued id", issued, true},
		{"company create lock row", "company_create:example.com", false},
		{"active signature row", "active_signature:" + issued, false},
		{"urn form of an id", "urn:uuid:" + issued, false},
		{"upper case id", strings.ToUpper(issued), false},
		{"id without dashes", strings.ReplaceAll(issued, "-", ""), false},
		{"no cookie", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/v2/health", nil)
			if tc.cookie != "" {
				r.AddCookie(&http.Cookie{Name: "cla-sid", Value: tc.cookie})
			}
			got := sessionID(r)
			if id, err := uuid.Parse(got); err != nil || id.String() != got {
				t.Fatalf("session id %q is not an id of this middleware", got)
			}
			if kept := got == tc.cookie; kept != tc.kept {
				t.Fatalf("cookie %q: kept = %v, want %v", tc.cookie, kept, tc.kept)
			}
		})
	}
}

func TestSessionMiddlewareAnswersAForeignCookieWithANewSession(t *testing.T) {
	const foreign = "company_create:example.com"
	handler := SessionMiddleware(nil)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	r := httptest.NewRequest(http.MethodGet, "/v2/health", nil)
	r.AddCookie(&http.Cookie{Name: "cla-sid", Value: foreign})
	w := httptest.NewRecorder()

	handler.ServeHTTP(w, r)

	cookies := w.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != "cla-sid" {
		t.Fatalf("expected one cla-sid cookie, got %v", cookies)
	}
	if id, err := uuid.Parse(cookies[0].Value); err != nil || id.String() != cookies[0].Value {
		t.Fatalf("the answer carries %q, not a new session id", cookies[0].Value)
	}
}
