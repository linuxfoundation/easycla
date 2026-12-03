// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package cla_manager

import claAuth "github.com/linuxfoundation/easycla/cla-backend-go/auth"

// disabledCallerVerifier stands in when tests configure handlers that must not enable the claim gate.
type disabledCallerVerifier struct{}

func (disabledCallerVerifier) Enabled() bool { return false }

func (disabledCallerVerifier) Verify(string) (*claAuth.TrustedCaller, error) { return nil, nil }