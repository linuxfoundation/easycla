// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package events

import (
	"context"
	"testing"

	log "github.com/linuxfoundation/easycla/cla-backend-go/logging"
	"github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// an event without a project is normal; only a project id that is not a Salesforce id is worth a warning
func TestLoadSFProjectWarnsOnlyForAMalformedProjectID(t *testing.T) {
	for _, tc := range []struct {
		name string
		args LogEventArgs
		want int
	}{
		{name: "no project", args: LogEventArgs{}},
		{name: "a CLA group without a Salesforce project", args: LogEventArgs{ProjectID: "d8cead54-92b7-48c5-a2c8-b1e295e8f7f1"}},
		{name: "a malformed project id", args: LogEventArgs{ProjectSFID: "not-a-salesforce-id"}, want: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logger := log.GetLogger()
			oldLevel := logger.GetLevel()
			oldHooks := logger.ReplaceHooks(make(logrus.LevelHooks))
			logger.SetLevel(logrus.DebugLevel)
			t.Cleanup(func() {
				logger.ReplaceHooks(oldHooks)
				logger.SetLevel(oldLevel)
			})
			hook := logtest.NewLocal(logger)
			args := tc.args

			require.NoError(t, (&service{}).loadSFProject(context.Background(), &args))

			warnings := 0
			for _, entry := range hook.AllEntries() {
				if entry.Level == logrus.WarnLevel {
					warnings++
				}
			}
			assert.Equal(t, tc.want, warnings)
		})
	}
}
