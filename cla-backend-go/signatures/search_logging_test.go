// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package signatures

import (
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go/aws"
	ops "github.com/linuxfoundation/easycla/cla-backend-go/gen/v1/restapi/operations/signatures"
	"github.com/linuxfoundation/easycla/cla-backend-go/internal/testlog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSignatureSearchLogs(t *testing.T) {
	hook := testlog.CheckSearch(t)
	ctx := t.Context()
	term := testlog.SearchTerm
	row := fakeEclaItem(1, strings.ToLower(term))
	repo, _ := newCorporateContributorsRepo(t, []map[string]interface{}{row, fakeEclaItem(2, "other@example.org")})
	company := aws.String("company-1")
	filtered, err := repo.GetClaGroupCorporateContributors(ctx, "cla-group-1", company, aws.Int64(1), nil, &term)
	require.NoError(t, err)
	require.Len(t, filtered.List, 1)
	assert.Equal(t, "sig-001", filtered.List[0].SignatureID)
	assert.EqualValues(t, 1, filtered.TotalCount)
	all, err := repo.GetClaGroupCorporateContributors(ctx, "cla-group-1", company, aws.Int64(1), nil, nil)
	require.NoError(t, err)
	assert.EqualValues(t, 2, all.TotalCount)
	assert.NotEmpty(t, all.NextKey)

	// These searches pass the term to DynamoDB as a filter, including on an empty page.
	empty, _ := newCorporateContributorsRepo(t, nil)
	_, err = empty.GetProjectSignatures(ctx, ops.GetProjectSignaturesParams{ProjectID: "cla-group-1", SearchTerm: &term})
	require.NoError(t, err)
	failing, table := newCorporateContributorsRepo(t, nil)
	table.failQueryAt = 1
	_, err = failing.CreateProjectSummaryReport(ctx, ops.CreateProjectSummaryReportParams{ProjectID: "cla-group-1", SearchTerm: &term})
	require.ErrorContains(t, err, "injected query failure")
	_, err = empty.GetProjectCompanyEmployeeSignatures(ctx, ops.GetProjectCompanyEmployeeSignaturesParams{ProjectID: "cla-group-1", CompanyID: *company, SearchTerm: &term}, nil)
	require.NoError(t, err)
	_, err = empty.GetClaGroupICLASignatures(ctx, "cla-group-1", &term, nil, nil, 10, "", false)
	require.NoError(t, err)
	seen := map[bool]bool{}
	for _, entry := range hook.AllEntries() {
		if hasTerm, ok := entry.Data["hasSearchTerm"].(bool); ok {
			seen[hasTerm] = true
		}
	}
	assert.True(t, seen[true] && seen[false], "record search presence without its value")
}
