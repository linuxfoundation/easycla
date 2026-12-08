// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package signatures

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/linuxfoundation/easycla/cla-backend-go/events"
	"github.com/linuxfoundation/easycla/cla-backend-go/gen/v1/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func approvalListLockTiming(t *testing.T, wait, poll time.Duration) {
	t.Helper()
	previousWait, previousPoll := approvalListLockWait, approvalListLockPoll
	approvalListLockWait, approvalListLockPoll = wait, poll
	t.Cleanup(func() { approvalListLockWait, approvalListLockPoll = previousWait, previousPoll })
}

func approvalListLockRepo(t *testing.T) (repository, *fakeSignaturesTable) {
	t.Helper()
	table := &fakeSignaturesTable{items: approvalTableOrderItems(t), invalidated: map[string]int{}}
	repo, _ := approvalTableOrderRepo(t, table, SignatureEmailApprovalListColumn)
	return repo, table
}

func addEmails(repo repository, emails ...string) (*models.Signature, error) {
	return repo.UpdateApprovalList(context.Background(),
		&models.User{LfUsername: "manager-lf"},
		&models.ClaGroup{ProjectID: "cla-group-1", ProjectName: "My Project", Version: "v2"},
		"company-1",
		&models.ApprovalList{AddEmailApprovalList: emails},
		&events.LogEventArgs{EventType: events.InvalidatedSignature})
}

func storedEmails(table *fakeSignaturesTable) interface{} {
	table.mu.Lock()
	defer table.mu.Unlock()
	return table.find(readdCCLAID)[SignatureEmailApprovalListColumn]
}

func storedLock(table *fakeSignaturesTable) interface{} {
	table.mu.Lock()
	defer table.mu.Unlock()
	return table.find(readdCCLAID)[approvalListLockColumn]
}

func lockExpiring(in time.Duration) interface{} {
	return fakeS(strconv.FormatInt(time.Now().Add(in).UnixNano(), 10))
}

// easycla#5363: an update that landed after this one read the CCLA from the index is kept
func TestUpdateApprovalListKeepsAnUpdateThatLandedAfterTheIndexRead(t *testing.T) {
	repo, table := approvalListLockRepo(t)
	var once sync.Once
	table.afterQuery = func(indexName string) {
		if indexName != SignatureProjectReferenceIndex {
			return
		}
		once.Do(func() {
			table.find(readdCCLAID)[SignatureEmailApprovalListColumn] = fakeStringList("dave@corp.example", "other@corp.example")
		})
	}

	updated, err := addEmails(repo, "erin@corp.example")
	require.NoError(t, err)
	require.NotNil(t, updated)

	assert.Equal(t, fakeStringList("dave@corp.example", "other@corp.example", "erin@corp.example"), storedEmails(table))
	assert.Nil(t, storedLock(table), "the lock is released")
}

// easycla#5363: updates sent at the same moment all land
func TestUpdateApprovalListOverlappingUpdatesAllLand(t *testing.T) {
	repo, table := approvalListLockRepo(t)
	approvalListLockTiming(t, 20*time.Second, time.Millisecond)

	const updates = 6
	var wg sync.WaitGroup
	errs := make([]error, updates)
	for i := 0; i < updates; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = addEmails(repo, fmt.Sprintf("user%d@corp.example", i))
		}(i)
	}
	wg.Wait()

	want := []string{"dave@corp.example"}
	for i := 0; i < updates; i++ {
		require.NoError(t, errs[i])
		want = append(want, fmt.Sprintf("user%d@corp.example", i))
	}
	stored, ok := storedEmails(table).(map[string]interface{})
	require.True(t, ok)
	assert.ElementsMatch(t, fakeStringList(want...)["L"], stored["L"])
	assert.Nil(t, storedLock(table))
}

func TestUpdateApprovalListWaitsForARunningUpdate(t *testing.T) {
	repo, table := approvalListLockRepo(t)
	approvalListLockTiming(t, 20*time.Second, 5*time.Millisecond)
	table.mu.Lock()
	table.find(readdCCLAID)[approvalListLockColumn] = lockExpiring(time.Minute)
	table.mu.Unlock()

	done := make(chan error, 1)
	go func() {
		_, err := addEmails(repo, "erin@corp.example")
		done <- err
	}()
	select {
	case err := <-done:
		require.FailNow(t, "the update did not wait for the running one", "%v", err)
	case <-time.After(100 * time.Millisecond):
	}
	assert.Equal(t, fakeStringList("dave@corp.example"), storedEmails(table), "nothing is written while the other update runs")

	// the running update writes its list and releases the lock
	table.mu.Lock()
	table.find(readdCCLAID)[SignatureEmailApprovalListColumn] = fakeStringList("dave@corp.example", "other@corp.example")
	delete(table.find(readdCCLAID), approvalListLockColumn)
	table.mu.Unlock()

	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(10 * time.Second):
		require.FailNow(t, "the update did not continue after the lock was released")
	}
	assert.Equal(t, fakeStringList("dave@corp.example", "other@corp.example", "erin@corp.example"), storedEmails(table))
	assert.Nil(t, storedLock(table))
}

func TestUpdateApprovalListTakesOverAnExpiredLock(t *testing.T) {
	for name, lock := range map[string]interface{}{"expired": lockExpiring(-time.Second), "unreadable": fakeS("not-a-time")} {
		t.Run(name, func(t *testing.T) {
			repo, table := approvalListLockRepo(t)
			approvalListLockTiming(t, 20*time.Second, 5*time.Millisecond)
			table.mu.Lock()
			table.find(readdCCLAID)[approvalListLockColumn] = lock
			table.mu.Unlock()

			_, err := addEmails(repo, "erin@corp.example")
			require.NoError(t, err)

			assert.Equal(t, fakeStringList("dave@corp.example", "erin@corp.example"), storedEmails(table))
			assert.Nil(t, storedLock(table))
		})
	}
}

func TestUpdateApprovalListGivesUpWhenTheLockStaysHeld(t *testing.T) {
	repo, table := approvalListLockRepo(t)
	approvalListLockTiming(t, 50*time.Millisecond, 5*time.Millisecond)
	held := lockExpiring(time.Minute)
	table.mu.Lock()
	table.find(readdCCLAID)[approvalListLockColumn] = held
	table.mu.Unlock()

	updated, err := addEmails(repo, "erin@corp.example")
	require.ErrorIs(t, err, ErrApprovalListLocked)
	assert.Nil(t, updated)

	assert.Equal(t, fakeStringList("dave@corp.example"), storedEmails(table))
	assert.Equal(t, held, storedLock(table), "the lock of the other update is left alone")
}

// an update that lost its lock (it ran longer than the lock lives and another one took over) writes nothing
func TestUpdateApprovalListDoesNotWriteAfterItsLockWasTakenOver(t *testing.T) {
	for name, params := range map[string]*models.ApprovalList{
		"list write":     {AddEmailApprovalList: []string{"erin@corp.example"}},
		"column removal": {RemoveEmailApprovalList: []string{"dave@corp.example"}},
	} {
		t.Run(name, func(t *testing.T) {
			repo, table := approvalListLockRepo(t)
			other := lockExpiring(time.Minute)
			var once sync.Once
			table.beforeUpdate = func(item map[string]interface{}) {
				if fakeItemString(item, "signature_id") == readdCCLAID {
					once.Do(func() { item[approvalListLockColumn] = other })
				}
			}

			updated, err := repo.UpdateApprovalList(context.Background(),
				&models.User{LfUsername: "manager-lf"},
				&models.ClaGroup{ProjectID: "cla-group-1", ProjectName: "My Project", Version: "v2"},
				"company-1", params, &events.LogEventArgs{EventType: events.InvalidatedSignature})
			require.Error(t, err)
			assert.Nil(t, updated)

			assert.Equal(t, fakeStringList("dave@corp.example"), storedEmails(table), "the lists are as the other update left them")
			assert.Equal(t, other, storedLock(table), "the lock of the other update is left alone")
		})
	}
}

// the GitHub organization routes change one of the lists as well, so they take the same lock
func TestGitHubOrgAllowlistWritersTakeTheApprovalListLock(t *testing.T) {
	for name, write := range map[string]func(repo repository) error{
		"add": func(repo repository) error {
			_, err := repo.AddGithubOrganizationToApprovalList(context.Background(), readdCCLAID, "new-org", "manager-lf")
			return err
		},
		"delete": func(repo repository) error {
			_, err := repo.DeleteGithubOrganizationFromApprovalList(context.Background(), readdCCLAID, "new-org", "manager-lf")
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			repo, table := approvalListLockRepo(t)
			approvalListLockTiming(t, 50*time.Millisecond, 5*time.Millisecond)
			held := lockExpiring(time.Minute)
			table.mu.Lock()
			table.find(readdCCLAID)[approvalListLockColumn] = held
			table.mu.Unlock()

			require.ErrorIs(t, write(repo), ErrApprovalListLocked)

			table.mu.Lock()
			defer table.mu.Unlock()
			assert.Empty(t, table.updates, "nothing is written while another update holds the lock")
			assert.Equal(t, held, table.find(readdCCLAID)[approvalListLockColumn])
		})
	}
}

func TestUpdateApprovalListReleasesTheLockWhenTheUpdateFails(t *testing.T) {
	repo, table := approvalListLockRepo(t)
	table.failUpdateOf = readdCCLAID

	_, err := addEmails(repo, "erin@corp.example")
	require.Error(t, err)

	assert.Equal(t, fakeStringList("dave@corp.example"), storedEmails(table))
	assert.Nil(t, storedLock(table))
}

func TestUpdateApprovalListOfAMissingSignatureRow(t *testing.T) {
	repo, table := approvalListLockRepo(t)
	var once sync.Once
	table.afterQuery = func(indexName string) {
		if indexName == SignatureProjectReferenceIndex {
			once.Do(func() { table.removeLocked(readdCCLAID) })
		}
	}

	_, err := addEmails(repo, "erin@corp.example")
	require.Error(t, err)

	table.mu.Lock()
	defer table.mu.Unlock()
	assert.Nil(t, table.find(readdCCLAID), "the lock does not create the row")
}
