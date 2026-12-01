// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package logging

import (
	"os"
	"testing"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
)

// a deployment without LOG_LEVEL logs at info: debug is set explicitly where it is wanted
func TestLogLevelWithoutLOGLEVELIsInfo(t *testing.T) {
	if os.Getenv("LOG_LEVEL") != "" {
		t.Skip("LOG_LEVEL is set in this environment")
	}
	assert.Equal(t, logrus.InfoLevel, GetLogger().GetLevel())
}
