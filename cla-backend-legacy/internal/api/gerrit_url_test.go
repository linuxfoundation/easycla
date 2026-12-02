// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package api

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

var refusedGerritURLs = []string{
	"http://gerrit.example.org",
	"javascript://gerrit.example.org/%0aalert(1)",
	"https://127.0.0.1",
	"https://[::1]/",
	"https://2130706433",
	"https://localhost",
	"https://user:secret@gerrit.example.org",
	"https://gerrit.example.org/#fragment",
	"https://gerrit.example.org#",
	"ftp://gerrit.example.org",
	"https:///r",
	"//gerrit.example.org",
}

// lfx-self-serve-ops#1585: a Gerrit instance is stored only with an https URL on a host name
func TestValidateGerritURL(t *testing.T) {
	for _, accepted := range []string{"https://gerrit.example.org", "https://gerrit.o-ran-sc.org/r/", "https://Gerrit.Example.org:8443/infra?x=1", "https://gerrit.example.xn--p1ai"} {
		got, err := validateGerritURL(accepted)
		if err != nil || got != accepted {
			t.Errorf("%q must be accepted unchanged, got %q %v", accepted, got, err)
		}
	}
	for _, refused := range refusedGerritURLs {
		if _, err := validateGerritURL(refused); err == nil {
			t.Errorf("%q must be refused", refused)
		}
	}
}

func TestCreateGerritInstanceRefusesOtherURLs(t *testing.T) {
	hz := newLegacyAuthzHarness(t)
	for _, refused := range refusedGerritURLs {
		hz.dyn.resetWrites()
		code, body := hz.call(t, "manager-a", http.MethodPost, "/v1/gerrit", map[string]any{"project_id": authzCLAGroupA, "gerrit_name": "Gerrit", "gerrit_url": refused, "group_id_icla": "ldap-icla"})
		errs, _ := body["errors"].(map[string]any)
		if code != http.StatusBadRequest || errs["gerrit_url"] == nil {
			t.Errorf("%q: expected 400 with a gerrit_url error, got %d %v", refused, code, body)
		}
		hz.assertNoWrites(t)
	}
}

// the Gerrit URL is one encoded query value of the console link, whatever it contains
func TestGerritConsoleURLEncodesTheRedirect(t *testing.T) {
	const gerritURL = "https://gerrit.example.org/r/?a=1&redirect=https://evil.example#x y+z"
	link := gerritConsoleURL("console.example.org", "p1", "individual", gerritURL)
	const prefix = "https://console.example.org/#/cla/gerrit/project/p1/individual?redirect="
	if !strings.HasPrefix(link, prefix) {
		t.Fatalf("unexpected link %q", link)
	}
	encoded := strings.TrimPrefix(link, prefix)
	if strings.ContainsAny(encoded, "&#:/? ") {
		t.Errorf("the redirect value is not encoded: %q", encoded)
	}
	values, err := url.ParseQuery("redirect=" + encoded)
	if err != nil || len(values) != 1 || values.Get("redirect") != gerritURL {
		t.Errorf("the redirect does not decode back to the Gerrit URL: %v %v", values, err)
	}
}
