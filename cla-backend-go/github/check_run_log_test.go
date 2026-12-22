// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package github

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/aws/aws-sdk-go/aws"
	gh "github.com/google/go-github/v93/github"
	log "github.com/linuxfoundation/easycla/cla-backend-go/logging"
	"github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// the GitHub App holds no Checks permission: the 403 that asks for it is logged at debug, any other refusal stays a warning
func TestCreateLegacyActionRequiredCheckRunLogLevel(t *testing.T) {
	for _, tc := range []struct {
		name     string
		status   int
		accepted string
		want     logrus.Level
	}{
		{name: "403 that asks for the Checks permission", status: http.StatusForbidden, accepted: "checks=write", want: logrus.DebugLevel},
		{name: "another 403", status: http.StatusForbidden, want: logrus.WarnLevel},
		{name: "another status", status: http.StatusUnprocessableEntity, accepted: "checks=write", want: logrus.WarnLevel},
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
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tc.accepted != "" {
					w.Header().Set("X-Accepted-GitHub-Permissions", tc.accepted)
				}
				w.WriteHeader(tc.status)
				_, err := io.WriteString(w, `{"message":"refused"}`)
				assert.NoError(t, err)
			}))
			defer srv.Close()

			repoID := int64(2002)
			missing := []*UserCommitSummary{{SHA: "abc123", CommitAuthor: &gh.User{ID: aws.Int64(1234), Login: aws.String("jane")}}}
			err := createLegacyActionRequiredCheckRun(context.Background(), newTestGithubClient(t, srv), "o", "r", "abc123", 1001, &repoID, 7, missing, "https://api.invalid", "v2")

			require.Error(t, err, "the refusal is still returned to the caller")
			var levels []logrus.Level
			for _, entry := range hook.AllEntries() {
				if entry.Data["functionName"] == "github.github_repository.createLegacyActionRequiredCheckRun" {
					levels = append(levels, entry.Level)
					assert.Equal(t, tc.accepted, entry.Data["x-accepted-github-perms"])
				}
			}
			assert.Equal(t, []logrus.Level{tc.want}, levels)
		})
	}
}
