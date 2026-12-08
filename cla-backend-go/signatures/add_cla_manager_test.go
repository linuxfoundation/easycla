// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package signatures

import (
	"context"
	"testing"

	"github.com/aws/aws-sdk-go/service/dynamodb"
	"github.com/golang/mock/gomock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/linuxfoundation/easycla/cla-backend-go/gen/v1/models"
	mock_users "github.com/linuxfoundation/easycla/cla-backend-go/users/mocks"
)

func TestAddCLAManager(t *testing.T) {
	newRepo := func(t *testing.T, table *fakeSignaturesTable) repository {
		t.Helper()
		ctrl := gomock.NewController(t)
		users := mock_users.NewMockUserRepository(ctrl)
		users.EXPECT().GetUserByUserName(gomock.Any(), true).DoAndReturn(func(name string, _ bool) (*models.User, error) {
			return &models.User{LfUsername: name}, nil
		}).AnyTimes()
		awsSession, closeServer := newApprovalRemovalSession(t, table)
		t.Cleanup(closeServer)
		return repository{stage: "test", dynamoDBClient: dynamodb.New(awsSession), signatureTableName: "cla-test-signatures", usersRepo: users}
	}
	storedACL := func(table *fakeSignaturesTable) interface{} {
		table.mu.Lock()
		defer table.mu.Unlock()
		item := table.find("sig-1")
		if item == nil {
			return nil
		}
		return item["signature_acl"]
	}

	t.Run("a signature without signature_acl gets a one-entry set", func(t *testing.T) {
		table := &fakeSignaturesTable{items: []map[string]interface{}{{"signature_id": fakeS("sig-1"), "signature_signed": fakeTrue()}}, invalidated: map[string]int{}}
		repo := newRepo(t, table)

		sig, err := repo.AddCLAManager(context.Background(), "sig-1", "first-manager")

		require.NoError(t, err)
		require.NotNil(t, sig, "an existing record must not be reported as not found")
		assert.Equal(t, map[string]interface{}{"SS": []interface{}{"first-manager"}}, storedACL(table))
		table.mu.Lock()
		defer table.mu.Unlock()
		require.Len(t, table.updates, 1)
		assert.Equal(t, "attribute_exists(#ID)", table.updates[0].ConditionExpression)
		assert.Empty(t, table.upserts, "the write must not create a record")
	})

	t.Run("an existing list is extended", func(t *testing.T) {
		table := &fakeSignaturesTable{items: []map[string]interface{}{{"signature_id": fakeS("sig-1"), "signature_acl": map[string]interface{}{"SS": []interface{}{"manager-a"}}}}, invalidated: map[string]int{}}
		repo := newRepo(t, table)

		sig, err := repo.AddCLAManager(context.Background(), "sig-1", "manager-b")

		require.NoError(t, err)
		require.NotNil(t, sig)
		assert.Equal(t, map[string]interface{}{"SS": []interface{}{"manager-a", "manager-b"}}, storedACL(table))
	})

	t.Run("an empty list attribute counts as no managers and becomes a one-entry set", func(t *testing.T) {
		table := &fakeSignaturesTable{items: []map[string]interface{}{{"signature_id": fakeS("sig-1"), "signature_acl": map[string]interface{}{"L": []interface{}{}}}}, invalidated: map[string]int{}}
		repo := newRepo(t, table)

		acl, err := repo.GetSignatureACL(context.Background(), "sig-1")
		require.NoError(t, err)
		assert.Empty(t, acl)

		sig, err := repo.AddCLAManager(context.Background(), "sig-1", "first-manager")

		require.NoError(t, err)
		require.NotNil(t, sig)
		assert.Equal(t, map[string]interface{}{"SS": []interface{}{"first-manager"}}, storedACL(table))
	})

	t.Run("a list attribute is read as the stored managers", func(t *testing.T) {
		table := &fakeSignaturesTable{items: []map[string]interface{}{{"signature_id": fakeS("sig-1"), "signature_acl": map[string]interface{}{"L": []interface{}{fakeS("manager-a")}}}}, invalidated: map[string]int{}}
		repo := newRepo(t, table)

		acl, err := repo.GetSignatureACL(context.Background(), "sig-1")

		require.NoError(t, err)
		assert.Equal(t, []string{"manager-a"}, acl)
	})

	t.Run("a manager already on the list is refused without a write", func(t *testing.T) {
		table := &fakeSignaturesTable{items: []map[string]interface{}{{"signature_id": fakeS("sig-1"), "signature_acl": map[string]interface{}{"SS": []interface{}{"manager-a"}}}}, invalidated: map[string]int{}}
		repo := newRepo(t, table)

		sig, err := repo.AddCLAManager(context.Background(), "sig-1", "manager-a")

		require.EqualError(t, err, "manager already in signature ACL")
		assert.Nil(t, sig)
		table.mu.Lock()
		defer table.mu.Unlock()
		assert.Empty(t, table.updates)
	})

	t.Run("a missing record is still reported as not found and is not created", func(t *testing.T) {
		table := &fakeSignaturesTable{invalidated: map[string]int{}}
		repo := newRepo(t, table)

		sig, err := repo.AddCLAManager(context.Background(), "sig-1", "first-manager")

		require.NoError(t, err)
		assert.Nil(t, sig)
		table.mu.Lock()
		defer table.mu.Unlock()
		assert.Empty(t, table.updates)
		assert.Empty(t, table.items)
	})

	t.Run("GetSignatureACL reports nil for a record without the attribute", func(t *testing.T) {
		table := &fakeSignaturesTable{items: []map[string]interface{}{{"signature_id": fakeS("sig-1")}}, invalidated: map[string]int{}}
		repo := newRepo(t, table)

		acl, err := repo.GetSignatureACL(context.Background(), "sig-1")

		require.NoError(t, err)
		assert.Nil(t, acl)
	})
}
