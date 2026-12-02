// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package signatures

import "testing"

func TestRemovalTypesAreDistinct(t *testing.T) {
	seen := map[string]bool{}
	for _, removalType := range []string{CCLA, ICLA, CCLAICLA, CCLAECLA, CCLAICLAECLA} {
		if seen[removalType] {
			t.Fatalf("removal type %q is declared twice", removalType)
		}
		seen[removalType] = true
	}
}
