// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package docraptor

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const testKey = "secret-test-key"

func TestNewDocraptorClientKeyNotInURL(t *testing.T) {
	c, err := NewDocraptorClient(testKey, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(c.url, testKey) {
		t.Fatalf("api key must not be part of the client url: %s", c.url)
	}
}

func TestCreatePDFSendsKeyAsBasicAuth(t *testing.T) {
	var gotUser, gotPass string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUser, gotPass, _ = r.BasicAuth()
		if _, err := w.Write([]byte("pdf")); err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()

	c, err := NewDocraptorClient(testKey, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	c.url = srv.URL
	body, err := c.CreatePDF("<html></html>", "icla")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	defer func() { _ = body.Close() }()
	if _, err = io.ReadAll(body); err != nil {
		t.Fatalf("read body: %v", err)
	}
	if gotUser != testKey || gotPass != "" {
		t.Fatalf("expected key as basic auth username with empty password, got %q / %q", gotUser, gotPass)
	}
}

func TestCreatePDFErrorsDoNotContainKey(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusPaymentRequired)
	}))
	c, err := NewDocraptorClient(testKey, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	c.url = srv.URL
	_, err = c.CreatePDF("<html></html>", "icla")
	srv.Close()
	if err == nil || strings.Contains(err.Error(), testKey) {
		t.Fatalf("expected non-2xx error without the key, got %v", err)
	}

	// transport failure: server is closed now
	_, err = c.CreatePDF("<html></html>", "icla")
	if err == nil || strings.Contains(err.Error(), testKey) {
		t.Fatalf("expected transport error without the key, got %v", err)
	}
}
