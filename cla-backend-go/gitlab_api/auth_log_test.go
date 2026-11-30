// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package gitlab

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"net/url"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
