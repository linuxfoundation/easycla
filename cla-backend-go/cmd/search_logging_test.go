// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package cmd

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/linuxfoundation/easycla/cla-backend-go/internal/testlog"
	"github.com/linuxfoundation/easycla/cla-backend-go/telemetry"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestSearchTermStaysOutOfRequestLogsAndSpans(t *testing.T) {
	hook := testlog.CheckSearch(t)
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	ctx, parent := provider.Tracer("test").Start(t.Context(), "test")
	defer parent.End()
	path := "/v4/events/project/a09000000000001AAA"
	term := url.QueryEscape(testlog.SearchTerm)
	handler := telemetry.WrapHTTPHandler(responseLoggingMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, []string{testlog.SearchTerm, strings.ToLower(testlog.SearchTerm)}, r.URL.Query()["searchTerm"])
		assert.Equal(t, "3", r.URL.Query().Get("pageSize"))
		w.WriteHeader(http.StatusOK)
	})))
	for _, response := range []*http.Response{nil, {StatusCode: http.StatusOK, Status: "200 OK"}} {
		r := httptest.NewRequestWithContext(ctx, http.MethodGet, path+"?searchTerm="+term+"&pageSize=3&search%54erm="+strings.ToLower(term), nil)
		r.Response = response
		handler.ServeHTTP(httptest.NewRecorder(), r)
	}
	require.Len(t, recorder.Ended(), 2)
	for _, span := range recorder.Ended() {
		assert.NotContains(t, strings.ToLower(fmt.Sprint(span.Attributes())), "canary7765")
	}
	var requests int
	for _, entry := range hook.AllEntries() {
		if strings.HasPrefix(entry.Message, "BEGIN -") || strings.HasPrefix(entry.Message, "END -") {
			assert.Contains(t, entry.Message, path)
			requests++
		}
	}
	assert.Equal(t, 4, requests)
}
