// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package cmd

import (
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCleanPathHandler(t *testing.T) {
	for _, tc := range []struct {
		name, target string
		want         int
	}{
		{name: "plain path", target: "/v4/ops/health", want: http.StatusOK},
		{name: "root", target: "/", want: http.StatusOK},
		{name: "dots inside a segment", target: "/v4/company/name/acme.example", want: http.StatusOK},
		{name: "segment that starts with a dot", target: "/v4/company/name/.acme", want: http.StatusOK},
		{name: "segment that starts with two dots", target: "/v4/company/name/..acme", want: http.StatusOK},
		{name: "three dots", target: "/v4/company/name/...", want: http.StatusOK},
		{name: "encoded dot inside a segment", target: "/v4/company/name/acme%2Eexample", want: http.StatusOK},
		{name: "parent segments", target: "/v4/ops/health/../../company/name/acme", want: http.StatusBadRequest},
		{name: "one parent segment", target: "/v4/ops/health/../version", want: http.StatusBadRequest},
		{name: "trailing parent segment", target: "/v4/ops/health/..", want: http.StatusBadRequest},
		{name: "current segment", target: "/v4/ops/./health", want: http.StatusBadRequest},
		{name: "trailing current segment", target: "/v4/ops/health/.", want: http.StatusBadRequest},
		{name: "encoded parent segments", target: "/v4/ops/health/%2e%2e/%2E%2E/company/name/acme", want: http.StatusBadRequest},
		{name: "encoded separator after a parent segment", target: "/v4/ops/health/..%2f..%2Fcompany/name/acme", want: http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reached := false
			handler := cleanPathHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				reached = true
				w.WriteHeader(http.StatusOK)
			}))
			target, err := url.Parse(tc.target)
			require.NoError(t, err)
			request := httptest.NewRequest(http.MethodGet, "/", nil)
			request.URL = target
			recorder := httptest.NewRecorder()

			handler.ServeHTTP(recorder, request)

			assert.Equal(t, tc.want, recorder.Code)
			assert.Equal(t, tc.want == http.StatusOK, reached, "the next handler runs only for a clean path")
		})
	}
}

// the path check has to see every request first: server() returns its handler wrapped in it, and nothing else
func TestServerReturnsTheHandlerBehindTheCleanPathHandler(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "server.go", nil, 0)
	require.NoError(t, err)
	var returns []*ast.ReturnStmt
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "server" || fn.Recv != nil {
			continue
		}
		for _, stmt := range fn.Body.List {
			if ret, isReturn := stmt.(*ast.ReturnStmt); isReturn {
				returns = append(returns, ret)
			}
		}
	}
	require.Len(t, returns, 1, "server() has one return at its top level")
	require.Len(t, returns[0].Results, 1)
	call, ok := returns[0].Results[0].(*ast.CallExpr)
	require.True(t, ok, "server() returns a wrapped handler")
	name, ok := call.Fun.(*ast.Ident)
	require.True(t, ok)
	assert.Equal(t, "cleanPathHandler", name.Name)
}
