// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package logging

import (
	"net/url"
	"os"
	"testing"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
)

func TestRequestTarget(t *testing.T) {
	const path = "/v4/signatures/project/test%2Fgroup"
	for _, q := range []string{"", "?pageSize=3&nextKey=a%2Bb", "?field=searchTerm"} {
		u, err := url.Parse(path + q)
		assert.NoError(t, err)
		assert.Equal(t, path+q, RequestTarget(u))
	}
	for _, q := range []string{"?searchTerm=x", "?pageSize=3&SEARCH%54ERM=x", "?searchTerm=&searchTerm=x", "?bad%ZZ=x"} {
		u, err := url.Parse(path + q)
		assert.NoError(t, err)
		assert.Equal(t, path, RequestTarget(u))
		assert.Equal(t, path+q, u.RequestURI())
	}
}

// a deployment without LOG_LEVEL logs at info: debug is set explicitly where it is wanted
func TestLogLevelWithoutLOGLEVELIsInfo(t *testing.T) {
	if os.Getenv("LOG_LEVEL") != "" {
		t.Skip("LOG_LEVEL is set in this environment")
	}
	assert.Equal(t, logrus.InfoLevel, GetLogger().GetLevel())
}
