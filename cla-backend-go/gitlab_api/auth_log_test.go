// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package gitlab

import (
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/linuxfoundation/easycla/cla-backend-go/config"
	log "github.com/linuxfoundation/easycla/cla-backend-go/logging"
)

// the refresh token, the authorization code and the application credentials are sent to GitLab, never put into log fields
func TestOauthLogFieldsCarryNoCredential(t *testing.T) {
	credential := regexp.MustCompile(`refreshToken|\bcode\b|AppClientID|AppClientSecret`)
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "auth.go", nil, 0)
	require.NoError(t, err)
	fields := 0
	ast.Inspect(file, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.CompositeLit:
			if node.Type == nil || types.ExprString(node.Type) != "logrus.Fields" {
				return true
			}
			for _, element := range node.Elts {
				if field, ok := element.(*ast.KeyValueExpr); ok {
					fields++
					assert.Falsef(t, credential.MatchString(types.ExprString(field.Value)), "%s puts %s into the log fields", fset.Position(field.Pos()), types.ExprString(field.Value))
				}
			}
		case *ast.AssignStmt:
			if target, ok := node.Lhs[0].(*ast.IndexExpr); ok && types.ExprString(target.X) == "f" {
				fields++
				assert.Falsef(t, credential.MatchString(types.ExprString(node.Rhs[0])), "%s puts %s into the log fields", fset.Position(node.Pos()), types.ExprString(node.Rhs[0]))
			}
		}
		return true
	})
	assert.GreaterOrEqual(t, fields, 3, "the log fields of auth.go were read")
}

// a failed connection reports the request URL, and the OAuth calls send the credentials as query parameters
func TestWithoutURLKeepsTheCredentialsOutOfATransportError(t *testing.T) {
	cause := errors.New("dial tcp: lookup gitlab.com: no such host")
	transport := &url.Error{Op: "Post", URL: oauthURL + "?client_id=app-id-1234&client_secret=s3cr3t-value&refresh_token=r3fresh-value", Err: cause}

	for _, err := range []error{transport, fmt.Errorf("request failed: %w", transport)} {
		cleaned := withoutURL(err)
		for _, credential := range []string{"app-id-1234", "s3cr3t-value", "r3fresh-value", "client_secret"} {
			assert.NotContains(t, cleaned.Error(), credential)
		}
		assert.Equal(t, "Post "+oauthURL+": dial tcp: lookup gitlab.com: no such host", cleaned.Error())
		assert.ErrorIs(t, cleaned, cause)
	}
	assert.Same(t, cause, withoutURL(cause), "another error is passed on as it is")
	assert.NoError(t, withoutURL(nil))
}

// the OAuth calls send their parameters in the form body, as GitLab documents it, so no credential is ever part of a URL
func TestOauthCallsSendTheCredentialsInTheBodyAndNeverLogThem(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	require.NoError(t, os.WriteFile(path, []byte(`{"gitlab":{"app_client_id":"app-id-1234","app_client_secret":"s3cr3t-value","app_redirect_uri":"https://easycla.invalid/callback"}}`), 0600))
	previous, err := json.Marshal(config.GetConfig())
	require.NoError(t, err)
	previousPath := filepath.Join(t.TempDir(), "previous.json")
	require.NoError(t, os.WriteFile(previousPath, previous, 0o600))
	t.Cleanup(func() {
		_, restoreErr := config.LoadConfig(previousPath, nil, "")
		assert.NoError(t, restoreErr)
	})
	_, err = config.LoadConfig(path, nil, "")
	require.NoError(t, err)
	logger := log.GetLogger()
	oldLevel := logger.GetLevel()
	oldHooks := logger.ReplaceHooks(make(logrus.LevelHooks))
	logger.SetLevel(logrus.DebugLevel)
	previousURL := oauthURL
	t.Cleanup(func() {
		logger.ReplaceHooks(oldHooks)
		logger.SetLevel(oldLevel)
		oauthURL = previousURL
	})
	hook := logtest.NewLocal(logger)

	var queries, bodies []url.Values
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, r.ParseForm())
		queries, bodies = append(queries, r.URL.Query()), append(bodies, r.PostForm)
		w.Header().Set("Content-Type", "application/json")
		_, writeErr := w.Write([]byte(`{"access_token":"new-access","refresh_token":"new-refresh"}`))
		assert.NoError(t, writeErr)
	}))
	oauthURL = server.URL + "/oauth/token"

	_, err = RefreshOauthToken("r3fresh-value")
	require.NoError(t, err)
	_, err = FetchOauthCredentials("c0de-value")
	require.NoError(t, err)
	require.Len(t, bodies, 2)
	for i, want := range []url.Values{
		{"client_id": {"app-id-1234"}, "client_secret": {"s3cr3t-value"}, "refresh_token": {"r3fresh-value"}, "grant_type": {"refresh_token"}, "redirect_uri": {"https://easycla.invalid/callback"}},
		{"client_id": {"app-id-1234"}, "client_secret": {"s3cr3t-value"}, "code": {"c0de-value"}, "grant_type": {"authorization_code"}, "redirect_uri": {"https://easycla.invalid/callback"}},
	} {
		assert.Empty(t, queries[i], "nothing is sent in the URL")
		assert.Equal(t, want, bodies[i])
	}

	server.Close()
	_, refreshErr := RefreshOauthToken("r3fresh-value")
	_, fetchErr := FetchOauthCredentials("c0de-value")
	require.Error(t, refreshErr)
	require.Error(t, fetchErr)
	texts := []string{refreshErr.Error(), fetchErr.Error()}
	for _, entry := range hook.AllEntries() {
		line, lineErr := entry.String()
		require.NoError(t, lineErr)
		texts = append(texts, line)
	}
	for _, text := range texts {
		for _, credential := range []string{"app-id-1234", "s3cr3t-value", "r3fresh-value", "c0de-value"} {
			assert.NotContains(t, text, credential)
		}
	}
}
