// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package acs_service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestListOrgRoleUsernames(t *testing.T) {
	const org = "0014100000Te0G7AAJ"
	initFakeToken(t)

	grant := func(role, objectID string) map[string]interface{} {
		return map[string]interface{}{"role_name": role, "scopes": []map[string]interface{}{{"object_id": objectID}}}
	}
	pages := map[string]map[string]interface{}{
		"0": {
			"userroles": map[string]interface{}{
				"zoe": []map[string]interface{}{grant("company-admin", org)},
				"amy": []map[string]interface{}{grant("cla-manager", "p1|"+org), grant("company-admin", org), grant("company-admin", "p1|"+org)},
			},
			"metadata": map[string]int{"TotalSize": 4},
		},
		"2": {
			"userroles": map[string]interface{}{
				"bob": []map[string]interface{}{grant("contact", org)},
				"eve": []map[string]interface{}{grant("company-admin", "0014100000Other00")},
			},
			"metadata": map[string]int{"TotalSize": 4},
		},
	}
	var requests []*http.Request
	status := http.StatusOK
	acs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r)
		if status != http.StatusOK {
			w.WriteHeader(status)
			if _, err := w.Write([]byte(`{"Message":"upstream detail"}`)); err != nil {
				t.Error(err)
			}
			return
		}
		page, ok := pages[r.URL.Query().Get("offset")]
		if r.URL.Path != orgGrantsPath || !ok {
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		if err := json.NewEncoder(w).Encode(page); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(acs.Close)
	client := &Client{apiGwURL: acs.URL}

	usernames, err := client.ListOrgRoleUsernames(context.Background(), org, "company-admin")
	require.NoError(t, err)
	assert.Equal(t, []string{"amy", "zoe"}, usernames, "holders of the role on this organization, once each, sorted")
	require.Len(t, requests, 2, "follows metadata.TotalSize across pages")
	for _, r := range requests {
		assert.Equal(t, "Bearer fake-token", r.Header.Get("Authorization"))
		assert.Equal(t, "false", r.Header.Get("X-LFX-CACHE"))
		assert.Equal(t, org, r.URL.Query().Get("orgid"))
		assert.Equal(t, "all", r.URL.Query().Get("scopetype"))
		assert.Equal(t, "company-admin", r.URL.Query().Get("rolenames"), "ACS filters by the role")
		assert.Equal(t, strconv.Itoa(orgGrantsPageSize), r.URL.Query().Get("limit"))
	}

	status = http.StatusNotFound
	usernames, err = client.ListOrgRoleUsernames(context.Background(), org, "company-admin")
	require.NoError(t, err)
	assert.Empty(t, usernames)

	status = http.StatusInternalServerError
	_, err = client.ListOrgRoleUsernames(context.Background(), org, "company-admin")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "500")
	assert.NotContains(t, err.Error(), "upstream detail")

	sent := len(requests)
	for _, args := range [][2]string{{" ", "company-admin"}, {org, " "}} {
		_, err = client.ListOrgRoleUsernames(context.Background(), args[0], args[1])
		assert.Error(t, err)
	}
	assert.Len(t, requests, sent, "nothing is asked without an organization and a role")
}
