// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package emails

import (
	"context"
	"testing"

	"github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	log "github.com/linuxfoundation/easycla/cla-backend-go/logging"
	"github.com/linuxfoundation/easycla/cla-backend-go/utils"
)

// the link an e-mail gets is logged at info, so it can be checked on a deployment that does not log at debug
func TestOrgLensURLLogsTheLinkChoiceAtInfo(t *testing.T) {
	logger := log.GetLogger()
	oldLevel := logger.GetLevel()
	oldHooks := logger.ReplaceHooks(make(logrus.LevelHooks))
	logger.SetLevel(logrus.InfoLevel)
	t.Cleanup(func() {
		logger.ReplaceHooks(oldHooks)
		logger.SetLevel(oldLevel)
	})
	hook := logtest.NewLocal(logger)
	utils.SetOrgLensLiveCheck(func(context.Context, string) bool { return true })
	t.Cleanup(func() { utils.SetOrgLensLiveCheck(nil) })
	const account, claGroup = "0014100000Te02DAAR", "cla-group-1"
	params := CLAGroupTemplateParams{OrgLensBase: "app.lfx.example", CLAGroupID: claGroup}

	require.NotEmpty(t, params.OrgLensURL(account))
	require.Empty(t, params.OrgLensURL("lfNotAnAccount"))

	var lines []string
	for _, entry := range hook.AllEntries() {
		if entry.Level == logrus.InfoLevel {
			lines = append(lines, entry.Message)
		}
	}
	assert.Equal(t, []string{
		"e-mail link for company " + account + " and CLA Group " + claGroup + ": Organization lens",
		"e-mail link for company lfNotAnAccount and CLA Group " + claGroup + ": Corporate Console",
	}, lines)
}
