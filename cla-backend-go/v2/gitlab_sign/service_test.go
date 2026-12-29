// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package gitlab_sign

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v2Models "github.com/linuxfoundation/easycla/cla-backend-go/gen/v2/models"
	"github.com/linuxfoundation/easycla/cla-backend-go/v2/gitlab_organizations"
)

type unknownOrganizations struct {
	gitlab_organizations.ServiceInterface
}

func (unknownOrganizations) GetGitLabOrganization(context.Context, string) (*v2Models.GitlabOrganization, error) {
	return nil, nil
}

// easycla#5353: the sign redirect for an id that is not a known GitLab organization answers 404
func TestGetOriginURLOfAnUnknownOrganizationIsNotFound(t *testing.T) {
	_, err := service{gitlabOrgService: unknownOrganizations{}}.GetOriginURL(context.Background(), "1", "1", "1")

	require.ErrorIs(t, err, ErrOrganizationNotFound)
	assert.ErrorContains(t, err, "gitlab organization not found: 1")
	assert.Equal(t, http.StatusNotFound, originURLStatus(err))
	assert.Equal(t, http.StatusInternalServerError, originURLStatus(errors.New("table unavailable")))
}
