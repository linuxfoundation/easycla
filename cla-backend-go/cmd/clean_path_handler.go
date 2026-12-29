// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package cmd

import (
	"net/http"
	"strings"
)

// cleanPathHandler answers 400 to a request whose path has a "." or ".." segment
func cleanPathHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, segment := range strings.Split(r.URL.Path, "/") {
			if segment == "." || segment == ".." {
				http.Error(w, "invalid request path", http.StatusBadRequest)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
