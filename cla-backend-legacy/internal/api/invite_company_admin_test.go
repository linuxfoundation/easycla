// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package api

import (
	"net/http"
	"strings"
	"testing"
)

// lfx-self-serve-ops#1568: the legacy invitation route is retired - it answers 410 and writes nothing, whoever calls it
func TestInviteCompanyAdminIsRetired(t *testing.T) {
	hz := newLegacyAuthzHarness(t)
	const path = "/v2/user/" + authzUserAlice + "/invite-company-admin"
	body := map[string]any{"contributor_name": "Alice", "contributor_email": "alice@example.com", "cla_manager_name": "Bob", "cla_manager_email": "bob@example.com",
		"project_name": "Project", "company_name": "Company"}

	for _, caller := range []string{"", "alice", "manager-a"} {
		hz.dyn.resetWrites()
		code, reply := hz.call(t, caller, http.MethodPost, path, body)
		if message, _ := reply["message"].(string); code != http.StatusGone || !strings.Contains(message, "/v4/user/{userID}/invite-company-admin") {
			t.Fatalf("caller %q: expected 410 naming the v4 route, got %d %v", caller, code, reply)
		}
		hz.assertNoWrites(t)
	}
}
