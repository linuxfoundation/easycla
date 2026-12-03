// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package cla_manager

import (
	"context"
	"strings"

	"github.com/LF-Engineering/lfx-kit/auth"
	v2UserService "github.com/linuxfoundation/easycla/cla-backend-go/v2/user-service"
	platformModels "github.com/linuxfoundation/easycla/cla-backend-go/v2/user-service/models"
)

const (
	actingEmailRequiredMsg = "the acting user email is required to claim the initial CLA manager role"
	actingEmailMismatchMsg = "the acting user email does not belong to the acting LF username"
)

var resolveTrustedActingUser = resolveTrustedActingUserImpl

func resolveTrustedActingUserImpl(ctx context.Context, actingUsername string, actingEmail string) (*auth.User, string) {
	username := strings.TrimSpace(actingUsername)
	email := strings.TrimSpace(actingEmail)
	normalizedEmail := strings.ToLower(email)
	if username == "" {
		return nil, "the acting LF username is required to claim the initial CLA manager role"
	}
	if normalizedEmail == "" {
		return nil, actingEmailRequiredMsg
	}

	userServiceClient := v2UserService.GetClient()
	byUsername, usernameErr := userServiceClient.GetUserByUsernameContext(ctx, username)
	if usernameErr != nil || byUsername == nil || strings.TrimSpace(byUsername.Username) == "" {
		return nil, "the acting LF username does not resolve to an LF Login account"
	}

	byEmail, emailErr := userServiceClient.SearchUsersByEmailContext(ctx, email)
	if emailErr != nil || byEmail == nil || strings.TrimSpace(byEmail.Username) == "" {
		return nil, "the acting user email does not resolve to an LF Login account"
	}

	if !strings.EqualFold(byUsername.Username, byEmail.Username) {
		return nil, actingEmailMismatchMsg
	}

	if !emailBelongsToLFUser(byUsername, normalizedEmail) {
		return nil, "the acting user email is not on the acting LF username account"
	}

	return &auth.User{
		UserName: byUsername.Username,
		Email:    email,
	}, ""
}

func emailBelongsToLFUser(user *platformModels.User, normalizedEmail string) bool {
	if user == nil || normalizedEmail == "" {
		return false
	}
	if user.Email != nil && strings.EqualFold(strings.TrimSpace(*user.Email), normalizedEmail) {
		return true
	}
	for _, listed := range user.Emails {
		if listed == nil || listed.EmailAddress == nil {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(*listed.EmailAddress), normalizedEmail) {
			return true
		}
	}
	return false
}
