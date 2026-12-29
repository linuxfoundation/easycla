// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package cmd

import (
	"testing"

	"github.com/linuxfoundation/easycla/cla-backend-go/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOrganizationReadSwitchNeedsTheMemberServiceClient(t *testing.T) {
	cfg := config.Config{
		MemberService: config.MemberService{BaseURL: "https://member.invalid", Audience: "member-audience", ReadOrgEnabled: true},
		Auth0Platform: config.Auth0Platform{URL: "https://auth.member.invalid/oauth/token", ClientID: "test-client", ClientSecret: "test-secret"},
	}
	member, err := newMemberServiceClient(cfg)
	require.NoError(t, err)
	require.NotNil(t, member, "the read switch alone creates the client")

	cfg.MemberService.BaseURL = ""
	member, err = newMemberServiceClient(cfg)
	assert.Nil(t, member)
	require.Error(t, err, "an enabled dependency must not silently disappear")
}
