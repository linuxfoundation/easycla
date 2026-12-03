// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package signatures

import (
	"context"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/linuxfoundation/easycla/cla-backend-go/events"
	"github.com/linuxfoundation/easycla/cla-backend-go/gen/v1/models"
	"github.com/linuxfoundation/easycla/cla-backend-go/v2/approvals"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// orderedApprovalRepo records the signature's column at every approvals table write
type orderedApprovalRepo struct {
	fakeApprovalRepo
	table  *fakeSignaturesTable
	column string
	seen   []interface{}
}

func (r *orderedApprovalRepo) snapshot() {
	r.table.mu.Lock()
	defer r.table.mu.Unlock()
	r.seen = append(r.seen, r.table.find("ccla-sig")[r.column])
}

func (r *orderedApprovalRepo) AddApprovalList(approvalItem approvals.ApprovalItem) error {
	r.snapshot()
	return r.fakeApprovalRepo.AddApprovalList(approvalItem)
}

func (r *orderedApprovalRepo) UpdateApprovalItem(approvalItem approvals.ApprovalItem) error {
	r.snapshot()
	return r.fakeApprovalRepo.UpdateApprovalItem(approvalItem)
}

func approvalTableOrderRepo(t *testing.T, table *fakeSignaturesTable, column string) (repository, *orderedApprovalRepo) {
	t.Helper()
	logins := map[string]string{"user-001": "alice"}
	ctrl := gomock.NewController(t)
	t.Cleanup(ctrl.Finish)
	repo := gitLabRemovalRepo(t, ctrl, gitLabRemovalSession(t, table), logins)
	approvalTable := &orderedApprovalRepo{table: table, column: column}
	repo.approvalRepo = approvalTable
	stubGitLabGroupMembers(t, func(context.Context, string) ([]string, error) { return nil, nil })
	return repo, approvalTable
}

func approvalTableOrderItems(t *testing.T) []map[string]interface{} {
	t.Helper()
	return gitLabRemovalItems(t, map[string]string{"user-001": "alice"})
}

// lfx-self-serve#5526: the approvals table rows are written after the signature holds the new list
func TestUpdateApprovalListWritesTheApprovalsTableAfterTheSignature(t *testing.T) {
	table := &fakeSignaturesTable{items: approvalTableOrderItems(t), invalidated: map[string]int{}}
	repo, approvalTable := approvalTableOrderRepo(t, table, SignatureEmailApprovalListColumn)

	updated, err := repo.UpdateApprovalList(context.Background(),
		&models.User{LfUsername: "manager-lf"},
		&models.ClaGroup{ProjectID: "cla-group-1", ProjectName: "My Project", Version: "v2"},
		"company-1",
		&models.ApprovalList{AddEmailApprovalList: []string{"erin@corp.example", "frank@corp.example"}},
		&events.LogEventArgs{EventType: events.InvalidatedSignature})
	require.NoError(t, err)
	require.NotNil(t, updated)

	listed := fakeStringList("dave@corp.example", "erin@corp.example", "frank@corp.example")
	table.mu.Lock()
	assert.Equal(t, listed, table.find("ccla-sig")[SignatureEmailApprovalListColumn])
	table.mu.Unlock()
	require.Len(t, approvalTable.added, 2)
	assert.Equal(t, "erin@corp.example", approvalTable.added[0].ApprovalName)
	assert.Equal(t, "frank@corp.example", approvalTable.added[1].ApprovalName)
	assert.Equal(t, []interface{}{listed, listed}, approvalTable.seen)
}

// lfx-self-serve#5526: a failed signature write leaves no approvals table rows behind
func TestUpdateApprovalListFailedSignatureWriteLeavesTheApprovalsTableUntouched(t *testing.T) {
	table := &fakeSignaturesTable{items: approvalTableOrderItems(t), invalidated: map[string]int{}, failUpdateOf: "ccla-sig"}
	repo, approvalTable := approvalTableOrderRepo(t, table, SignatureEmailApprovalListColumn)

	updated, err := repo.UpdateApprovalList(context.Background(),
		&models.User{LfUsername: "manager-lf"},
		&models.ClaGroup{ProjectID: "cla-group-1", ProjectName: "My Project", Version: "v2"},
		"company-1",
		&models.ApprovalList{AddEmailApprovalList: []string{"erin@corp.example"}},
		&events.LogEventArgs{EventType: events.InvalidatedSignature})
	require.Error(t, err)
	assert.Nil(t, updated)

	assert.Empty(t, approvalTable.added)
	assert.Empty(t, approvalTable.updated)
	table.mu.Lock()
	defer table.mu.Unlock()
	assert.Equal(t, fakeStringList("dave@corp.example"), table.find("ccla-sig")[SignatureEmailApprovalListColumn])
}

func TestUpdateApprovalListRemovedColumnWritesTheApprovalsTableAtOnce(t *testing.T) {
	items := approvalTableOrderItems(t)
	items[0]["gitlab_org_approval_list"] = fakeStringList(removedGroupURL)
	table := &fakeSignaturesTable{items: items, invalidated: map[string]int{}}
	repo, approvalTable := approvalTableOrderRepo(t, table, "gitlab_org_approval_list")

	updated, err := repo.UpdateApprovalList(context.Background(),
		&models.User{LfUsername: "manager-lf"},
		&models.ClaGroup{ProjectID: "cla-group-1", ProjectName: "My Project", Version: "v2"},
		"company-1",
		&models.ApprovalList{RemoveGitlabOrgApprovalList: []string{removedGroupURL}},
		&events.LogEventArgs{EventType: events.InvalidatedSignature})
	require.NoError(t, err)
	require.NotNil(t, updated)

	require.Len(t, approvalTable.added, 1)
	assert.Equal(t, removedGroupURL, approvalTable.added[0].ApprovalName)
	assert.False(t, approvalTable.added[0].Active)
	assert.Equal(t, []interface{}{nil}, approvalTable.seen)
}
