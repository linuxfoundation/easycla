// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package api

import (
	"net/http"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/linuxfoundation/easycla/cla-backend-legacy/internal/auth"
)

// lfx-self-serve-ops#1568: the invitation is sent only for the signed-in user's own record
func TestInviteCompanyAdminIsBoundToTheSignedInUser(t *testing.T) {
	hz := newLegacyAuthzHarness(t)
	const path = "/v2/user/" + authzUserAlice + "/invite-company-admin"
	body := map[string]any{"contributor_name": "Mallory", "contributor_email": "mallory@example.com", "cla_manager_name": "Bob", "cla_manager_email": "bob@example.com",
		"project_name": "No Such Project", "company_name": "No Such Company"}

	hz.dyn.resetWrites()
	if code, _ := hz.call(t, "", http.MethodPost, path, body); code != http.StatusUnauthorized {
		t.Fatalf("anonymous: expected 401, got %d", code)
	}
	hz.assertNoWrites(t)

	code, reply := hz.call(t, "manager-a", http.MethodPost, path, body)
	if errs, _ := reply["errors"].(map[string]any); code != http.StatusForbidden || errs["user_id"] == nil {
		t.Fatalf("another user's id: expected 403, got %d %v", code, reply)
	}
	hz.assertNoWrites(t)

	// the owner passes the binding and reaches the next step, the project lookup
	code, reply = hz.call(t, "alice", http.MethodPost, path, body)
	if errs, _ := reply["errors"].(map[string]any); code != http.StatusOK || errs["project_name"] != "No Such Project" {
		t.Fatalf("own id: expected the project-not-found reply, got %d %v", code, reply)
	}
	hz.assertNoWrites(t)
}

func TestCallerOwnsUserItemAndContributorOfRecord(t *testing.T) {
	str := func(v string) types.AttributeValue { return &types.AttributeValueMemberS{Value: v} }
	record := map[string]types.AttributeValue{"lf_username": str("alice"), "user_name": str("Alice A"), "lf_email": str("alice@corp.example"),
		"user_emails": &types.AttributeValueMemberSS{Value: []string{"alice.alt@corp.example"}}}
	githubOnly := map[string]types.AttributeValue{"user_emails": &types.AttributeValueMemberSS{Value: []string{"gh@corp.example"}}}

	for name, tc := range map[string]struct {
		caller auth.AuthUser
		record map[string]types.AttributeValue
		owns   bool
	}{
		"same LF username":           {auth.AuthUser{Username: "Alice"}, record, true},
		"LF e-mail":                  {auth.AuthUser{Username: "other", Email: "ALICE@corp.example"}, record, true},
		"alternate e-mail":           {auth.AuthUser{Email: "alice.alt@corp.example"}, record, true},
		"GitHub-only record":         {auth.AuthUser{Username: "x", Email: "gh@corp.example"}, githubOnly, true},
		"another user":               {auth.AuthUser{Username: "mallory", Email: "mallory@corp.example"}, record, false},
		"token without an identity":  {auth.AuthUser{}, record, false},
		"record without an identity": {auth.AuthUser{Username: "alice", Email: "alice@corp.example"}, map[string]types.AttributeValue{}, false},
	} {
		if got := callerOwnsUserItem(&tc.caller, tc.record); got != tc.owns {
			t.Errorf("%s: owns = %v, want %v", name, got, tc.owns)
		}
	}

	if name, email := contributorOfRecord(&auth.AuthUser{Username: "token-user", Email: "token@corp.example"}, record); name != "Alice A" || email != "alice@corp.example" {
		t.Errorf("record values must win, got %q %q", name, email)
	}
	if name, email := contributorOfRecord(&auth.AuthUser{Username: "token-user", Email: "token@corp.example"}, githubOnly); name != "token-user" || email != "gh@corp.example" {
		t.Errorf("token name and record e-mail expected, got %q %q", name, email)
	}
	if name, email := contributorOfRecord(&auth.AuthUser{Username: "token-user", Email: "token@corp.example"}, map[string]types.AttributeValue{}); name != "token-user" || email != "token@corp.example" {
		t.Errorf("token values expected for an empty record, got %q %q", name, email)
	}
	several := map[string]types.AttributeValue{"user_emails": &types.AttributeValueMemberSS{Value: []string{"zeta@corp.example", "noreply@users.example", "alpha@corp.example"}}}
	if _, email := contributorOfRecord(&auth.AuthUser{Email: "Zeta@corp.example"}, several); email != "Zeta@corp.example" {
		t.Errorf("the address the caller signed in with must win among several stored ones, got %q", email)
	}
	if _, email := contributorOfRecord(&auth.AuthUser{Email: "other@corp.example"}, several); email != "alpha@corp.example" {
		t.Errorf("a stored address in a fixed order expected, got %q", email)
	}
}
