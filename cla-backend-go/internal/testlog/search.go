// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package testlog

import (
	"io"
	"strings"
	"testing"

	log "github.com/linuxfoundation/easycla/cla-backend-go/logging"
	"github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"
)

// SearchTerm has a stable marker even after URL encoding, case folding or trimming.
const SearchTerm = "Canary7765+Search@Example.org"

// CheckSearch checks messages and structured fields from the real application logger.
// Tests changing this logger must run serially.
func CheckSearch(t *testing.T) *logtest.Hook {
	t.Helper()
	logger := log.GetLogger()
	level, output := logger.GetLevel(), logger.Out
	hooks := logger.ReplaceHooks(make(logrus.LevelHooks))
	logger.SetOutput(io.Discard)
	logger.SetLevel(logrus.DebugLevel)
	hook := logtest.NewLocal(logger)
	t.Cleanup(func() {
		logger.ReplaceHooks(hooks)
		logger.SetLevel(level)
		logger.SetOutput(output)
		entries := hook.AllEntries()
		if len(entries) == 0 {
			t.Error("expected search logs")
		}
		for _, entry := range entries {
			line, err := entry.String()
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(strings.ToLower(line), "canary7765") {
				t.Errorf("search term in %s log: %s", entry.Level, line)
			}
		}
	})
	return hook
}
