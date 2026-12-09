// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package signatures

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/linuxfoundation/easycla/cla-backend-go/gen/v1/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func fakeIclaItem(position int) map[string]interface{} {
	item := fakeEclaItem(position, fmt.Sprintf("dev%d@example.com", position))
	delete(item, "signature_user_ccla_company_id")
	return item
}

// lfx-self-serve#6791: the ICLA list returns when, by whom and why an ICLA was invalidated
func TestGetClaGroupICLASignaturesReturnsTheInvalidationDetails(t *testing.T) {
	invalidated := fakeIclaItem(2)
	invalidated["signature_approved"] = fakeFalse()
	invalidated["date_invalidated"] = fakeS("2026-09-01T10:11:12.123456+0000")
	invalidated["invalidated_by"] = fakeS("project-manager")
	invalidated["invalidation_reason"] = fakeS("left the project")
	invalidated["invalidation_note"] = fakeS("asked by the maintainers")
	legacyInvalidated := fakeIclaItem(3)
	legacyInvalidated["signature_approved"] = fakeFalse()
	legacyInvalidated["note"] = fakeS("Signature invalidated (approved set to false) by pcc-admin")
	repo, _ := newCorporateContributorsRepo(t, []map[string]interface{}{fakeIclaItem(1), invalidated, legacyInvalidated})

	for _, withExtraDetails := range []bool{false, true} {
		t.Run(fmt.Sprintf("withExtraDetails=%t", withExtraDetails), func(t *testing.T) {
			notApproved := false
			result, err := repo.GetClaGroupICLASignatures(context.Background(), "cla-group-1", nil, &notApproved, nil, 10, "", withExtraDetails)
			require.NoError(t, err)
			rows := map[string]*models.IclaSignature{}
			for _, row := range result.List {
				rows[row.SignatureID] = row
			}
			require.Len(t, rows, 2)

			withDetails := rows["sig-002"]
			require.NotNil(t, withDetails)
			assert.False(t, withDetails.SignatureApproved)
			assert.Equal(t, "2026-09-01T10:11:12Z", withDetails.InvalidatedAt, "stored date_invalidated, normalized")
			assert.Equal(t, "project-manager", withDetails.InvalidatedBy)
			assert.Equal(t, "left the project", withDetails.InvalidationReason)
			assert.Equal(t, "asked by the maintainers", withDetails.InvalidationNote)
			raw, err := json.Marshal(withDetails)
			require.NoError(t, err)
			assert.Contains(t, string(raw), `"invalidatedAt":"2026-09-01T10:11:12Z"`)
			assert.Contains(t, string(raw), `"invalidatedBy":"project-manager"`)
			assert.Contains(t, string(raw), `"invalidationReason":"left the project"`)
			assert.Contains(t, string(raw), `"invalidationNote":"asked by the maintainers"`)
			assert.Contains(t, string(raw), `"signature_id":"sig-002"`)
			assert.Contains(t, string(raw), `"user_id":"user-002"`)

			legacy := rows["sig-003"]
			require.NotNil(t, legacy)
			raw, err = json.Marshal(legacy)
			require.NoError(t, err)
			assert.NotContains(t, string(raw), "invalidat", "an ICLA invalidated before the values were stored is returned as before")

			approved := true
			result, err = repo.GetClaGroupICLASignatures(context.Background(), "cla-group-1", nil, &approved, nil, 10, "", withExtraDetails)
			require.NoError(t, err)
			require.Len(t, result.List, 1)
			assert.Equal(t, "sig-001", result.List[0].SignatureID)
			raw, err = json.Marshal(result.List[0])
			require.NoError(t, err)
			assert.NotContains(t, string(raw), "invalidat", "an active ICLA is returned as before")
		})
	}
}
