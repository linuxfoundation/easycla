// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package cla_manager

import (
	"testing"

	platformModels "github.com/linuxfoundation/easycla/cla-backend-go/v2/user-service/models"
	"github.com/stretchr/testify/assert"
)

const (
	testActingUsername = "writer-user"
	testActingEmail    = "writer@example.org"
)

func TestEmailBelongsToLFUser(t *testing.T) {
	primary := testActingEmail
	secondary := "other@example.org"
	user := &platformModels.User{
		Email: &primary,
		Emails: []*platformModels.Email{
			{EmailAddress: &secondary},
		},
	}
	assert.True(t, emailBelongsToLFUser(user, testActingEmail))
	assert.True(t, emailBelongsToLFUser(user, "other@example.org"))
	assert.False(t, emailBelongsToLFUser(user, "someone@example.org"))
}
