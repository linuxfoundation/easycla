// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"

	gh "github.com/google/go-github/v93/github"
	"github.com/linuxfoundation/easycla/cla-backend-go/utils"
	"github.com/stretchr/testify/assert"
)

const (
	testPullPath    = "/repos/o/r/pulls/7"
	testCommitsPath = "/repos/o/r/pulls/7/commits"
)

func testCommitJSON(sha string) string {
	return fmt.Sprintf(`{"sha":%q,"commit":{"message":"m","author":{"name":"n","email":"e@example.com"}},"author":{"id":1,"login":"u1"}}`, sha)
}

func testCommitsJSON(shas ...string) string {
	commits := make([]string, 0, len(shas))
	for _, sha := range shas {
		commits = append(commits, testCommitJSON(sha))
	}
	return "[" + strings.Join(commits, ",") + "]"
}

func summarySHAs(summaries []*UserCommitSummary) []string {
	shas := make([]string, 0, len(summaries))
	for _, summary := range summaries {
		shas = append(shas, summary.SHA)
	}
	sort.Strings(shas)
	return shas
}

type headTestServer struct {
	mu          sync.Mutex
	pullBodies  []string
	pullReads   int
	compares    map[string]string
	compareCode int
	commitsBody string
	requests    []string
}

func (s *headTestServer) handler(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.requests = append(s.requests, r.URL.Path)
		switch {
		case r.URL.Path == testPullPath:
			if len(s.pullBodies) == 0 {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			body := s.pullBodies[len(s.pullBodies)-1]
			if s.pullReads < len(s.pullBodies) {
				body = s.pullBodies[s.pullReads]
			}
			s.pullReads++
			if body == "" {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			_, _ = fmt.Fprint(w, body)
		case strings.HasPrefix(r.URL.Path, "/repos/o/r/compare/"):
			if s.compareCode != 0 {
				w.WriteHeader(s.compareCode)
				return
			}
			body, ok := s.compares[strings.TrimPrefix(r.URL.Path, "/repos/o/r/compare/")]
			if !ok {
				t.Errorf("unexpected compare %s", r.URL.Path)
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			_, _ = fmt.Fprint(w, body)
		case r.URL.Path == testCommitsPath:
			_, _ = fmt.Fprint(w, s.commitsBody)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusInternalServerError)
		}
	}
}

func (s *headTestServer) requested(path string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, request := range s.requests {
		if request == path {
			return true
		}
	}
	return false
}

func testPullJSON(head string, commits int) string {
	return fmt.Sprintf(`{"number":7,"commits":%d,"base":{"sha":"base"},"head":{"sha":%q}}`, commits, head)
}

func TestGetPullRequestCommitAuthorsAtHeadReturnsTheComparedHead(t *testing.T) {
	state := &headTestServer{
		pullBodies: []string{testPullJSON("a2", 2)},
		compares:   map[string]string{"base...a2": `{"commits":` + testCommitsJSON("a1", "a2") + `}`},
	}
	srv := httptest.NewServer(state.handler(t))
	defer srv.Close()
	useTestGithubAppClient(t, srv)

	summaries, anyMissing, sha, err := GetPullRequestCommitAuthorsAtHead(context.Background(), nil, 1, 7, "o", "r", false)

	assert.NoError(t, err)
	assert.False(t, anyMissing)
	assert.Equal(t, "a2", sha)
	assert.Equal(t, []string{"a1", "a2"}, summarySHAs(summaries))
	assert.False(t, state.requested(testCommitsPath))
}

func TestGetPullRequestCommitAuthorsAtHeadFollowsAHeadThatAdvancesBeforeTheCompare(t *testing.T) {
	state := &headTestServer{
		pullBodies: []string{testPullJSON("a2", 2), testPullJSON("b1", 3)},
		compares:   map[string]string{"base...b1": `{"commits":` + testCommitsJSON("a1", "a2", "b1") + `}`},
	}
	srv := httptest.NewServer(state.handler(t))
	defer srv.Close()
	useTestGithubAppClient(t, srv)

	summaries, _, sha, err := GetPullRequestCommitAuthorsAtHead(context.Background(), nil, 1, 7, "o", "r", false)

	assert.NoError(t, err)
	assert.Equal(t, "b1", sha)
	assert.Equal(t, []string{"a1", "a2", "b1"}, summarySHAs(summaries))
	assert.False(t, state.requested("/repos/o/r/compare/base...a2"))
}

func TestGetPullRequestCommitAuthorsAtHeadSurvivesAFailedFirstRead(t *testing.T) {
	state := &headTestServer{
		pullBodies: []string{"", testPullJSON("a2", 2)},
		compares:   map[string]string{"base...a2": `{"commits":` + testCommitsJSON("a1", "a2") + `}`},
	}
	srv := httptest.NewServer(state.handler(t))
	defer srv.Close()
	useTestGithubAppClient(t, srv)

	summaries, _, sha, err := GetPullRequestCommitAuthorsAtHead(context.Background(), nil, 1, 7, "o", "r", false)

	assert.NoError(t, err)
	assert.Equal(t, "a2", sha)
	assert.Equal(t, []string{"a1", "a2"}, summarySHAs(summaries))
}

func TestGetPullRequestCommitAuthorsAtHeadStopsWithoutAHead(t *testing.T) {
	state := &headTestServer{}
	srv := httptest.NewServer(state.handler(t))
	defer srv.Close()
	useTestGithubAppClient(t, srv)

	summaries, anyMissing, sha, err := GetPullRequestCommitAuthorsAtHead(context.Background(), nil, 1, 7, "o", "r", false)

	assert.Error(t, err)
	assert.Nil(t, summaries)
	assert.False(t, anyMissing)
	assert.Empty(t, sha)
}

func TestGetPullRequestCommitAuthorsAtHeadRestFallback(t *testing.T) {
	cases := []struct {
		name       string
		pull       string
		listed     []string
		wantSHA    string
		wantMoved  bool
		wantErr    bool
		wantListed bool
	}{
		{"the listing ends at the head", testPullJSON("a2", 2), []string{"a1", "a2"}, "a2", false, false, true},
		{"the listing ends at a newer commit", testPullJSON("a2", 2), []string{"a1", "a2", "b1"}, "", true, true, true},
		{"no commit count", testPullJSON("a2", 0), nil, "", false, true, false},
		{"too many commits", testPullJSON("a2", 251), nil, "", false, true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			state := &headTestServer{
				pullBodies:  []string{tc.pull},
				compareCode: http.StatusForbidden,
				commitsBody: testCommitsJSON(tc.listed...),
			}
			srv := httptest.NewServer(state.handler(t))
			defer srv.Close()
			useTestGithubAppClient(t, srv)

			summaries, _, sha, err := GetPullRequestCommitAuthorsAtHead(context.Background(), nil, 1, 7, "o", "r", false)

			assert.Equal(t, tc.wantErr, err != nil)
			assert.Equal(t, tc.wantMoved, errors.Is(err, ErrPullRequestHeadMoved))
			assert.Equal(t, tc.wantSHA, sha)
			assert.Equal(t, tc.wantListed, state.requested(testCommitsPath))
			if tc.wantErr {
				assert.Nil(t, summaries)
			} else {
				assert.Equal(t, tc.listed, summarySHAs(summaries))
			}
		})
	}
}

func TestLastCommitSHA(t *testing.T) {
	assert.Equal(t, "a2", lastCommitSHA([]*UserCommitSummary{{SHA: "a1"}, {SHA: "a2"}, {SHA: ""}, nil}))
	assert.Empty(t, lastCommitSHA(nil))
	assert.Empty(t, lastCommitSHA([]*UserCommitSummary{{SHA: ""}}))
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
					_, _ = fmt.Fprint(w, testPullJSON("moved", 1))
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
