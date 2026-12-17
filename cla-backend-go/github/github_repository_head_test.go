// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	gh "github.com/google/go-github/v93/github"
	"github.com/linuxfoundation/easycla/cla-backend-go/utils"
	"github.com/stretchr/testify/assert"
)

const testPullPath = "/repos/o/r/pulls/7"

func TestEvaluatedCommitsCoverHead(t *testing.T) {
	summaries := []*UserCommitSummary{{SHA: "a1"}, nil, {SHA: ""}, {SHA: "a2"}}
	assert.True(t, evaluatedCommitsCoverHead(summaries, "a2"))
	assert.True(t, evaluatedCommitsCoverHead(summaries, "a1"))
	assert.False(t, evaluatedCommitsCoverHead(summaries, "b1"))
	assert.True(t, evaluatedCommitsCoverHead(nil, "b1"))
	assert.True(t, evaluatedCommitsCoverHead([]*UserCommitSummary{{SHA: ""}}, "b1"))
}

func TestPullRequestHeadSHA(t *testing.T) {
	body := `{"number":7,"head":{"sha":"a2"}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, testPullPath, r.URL.Path)
		_, _ = fmt.Fprint(w, body)
	}))
	defer srv.Close()
	client := newTestGithubClient(t, srv)

	sha, err := pullRequestHeadSHA(context.Background(), client, "o", "r", 7)
	assert.NoError(t, err)
	assert.Equal(t, "a2", sha)

	body = `{"number":7}`
	_, err = pullRequestHeadSHA(context.Background(), client, "o", "r", 7)
	assert.Error(t, err)
}

func TestGetPullRequestCommitAuthorsAtHeadStopsWithoutAHead(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, testPullPath, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	useTestGithubAppClient(t, srv)

	summaries, anyMissing, sha, err := GetPullRequestCommitAuthorsAtHead(context.Background(), nil, 1, 7, "o", "r", false)
	assert.Error(t, err)
	assert.Nil(t, summaries)
	assert.False(t, anyMissing)
	assert.Empty(t, sha)
}

func TestHeadMovedErrorIsRecognizable(t *testing.T) {
	err := fmt.Errorf("%w: o/r PR #7 head a2", ErrPullRequestHeadMoved)
	assert.True(t, errors.Is(err, ErrPullRequestHeadMoved))
}

func TestUpdatePullRequestPostsTheStatusToTheEvaluatedHead(t *testing.T) {
	cases := []struct {
		name          string
		legacy        bool
		headSHA       string
		wantStatusSHA string
		wantHeadReads int
	}{
		{"pinned", false, "evaluated", "evaluated", 0},
		{"pinned legacy", true, "evaluated", "evaluated", 0},
		{"not pinned reads the live head", false, "", "moved", 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var statuses []string
			headReads := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/issues/7/comments":
					_, _ = fmt.Fprint(w, "[]")
				case r.Method == http.MethodGet && r.URL.Path == testPullPath:
					headReads++
					_, _ = fmt.Fprint(w, `{"number":7,"head":{"sha":"moved"}}`)
				case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/repos/o/r/statuses/"):
					statuses = append(statuses, strings.TrimPrefix(r.URL.Path, "/repos/o/r/statuses/"))
					w.WriteHeader(http.StatusCreated)
					_, _ = fmt.Fprint(w, "{}")
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusInternalServerError)
				}
			}))
			defer srv.Close()
			useTestGithubAppClient(t, srv)

			repoID := int64(11)
			login := "signer"
			userID := int64(21)
			signed := []*UserCommitSummary{{SHA: "evaluated", CommitAuthor: &gh.User{ID: &userID, Login: &login}, Affiliated: true, Authorized: true}}

			err := updatePullRequest(context.Background(), 1, 7, "o", "r", &repoID, signed, nil, false, "https://api.example", "https://landing.example", "https://logo.example", utils.V2, tc.legacy, tc.headSHA)

			assert.NoError(t, err)
			assert.Equal(t, []string{tc.wantStatusSHA}, statuses)
			assert.Equal(t, tc.wantHeadReads, headReads)
		})
	}
}

func useTestGithubAppClient(t *testing.T, srv *httptest.Server) {
	t.Helper()
	old := newGithubAppClient
	newGithubAppClient = func(int64) (*gh.Client, error) { return newTestGithubClient(t, srv), nil }
	t.Cleanup(func() { newGithubAppClient = old })
}
