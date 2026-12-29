// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package gitlab_activity

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v2Models "github.com/linuxfoundation/easycla/cla-backend-go/gen/v2/models"
	"github.com/linuxfoundation/easycla/cla-backend-go/v2/gitlab_organizations"
)

type organizationsWithoutTheRow struct {
	gitlab_organizations.ServiceInterface
	lookupErr error
}

func (organizationsWithoutTheRow) GetGitLabOrganizationByFullPath(context.Context, string) (*v2Models.GitlabOrganization, error) {
	return &v2Models.GitlabOrganization{OrganizationID: "org-1"}, nil
}

func (o organizationsWithoutTheRow) GetGitLabOrganization(context.Context, string) (*v2Models.GitlabOrganization, error) {
	return nil, o.lookupErr
}

// easycla#5353: a GitLab organization that cannot be read by its id is an error, not a nil result or a panic
func TestGitlabOrganizationFromProjectPathWithoutTheOrganizationRow(t *testing.T) {
	for _, tc := range []struct {
		name      string
		lookupErr error
	}{{"the row is missing", nil}, {"the lookup fails", errors.New("table unavailable")}} {
		t.Run(tc.name, func(t *testing.T) {
			s := &service{gitlabOrgService: organizationsWithoutTheRow{lookupErr: tc.lookupErr}}

			org, err := s.getGitlabOrganizationFromProjectPath(context.Background(), "group/project", "group")

			require.ErrorContains(t, err, "fetching gitlab org : org-1 failed")
			assert.Nil(t, org)
		})
	}
}
