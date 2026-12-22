// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package member_service

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeQueryService answers the token route and GET /query/resources, recording every search
type fakeQueryService struct {
	t          *testing.T
	tokenCalls int
	queries    []url.Values
	status     int
	body       string
	respond    func(url.Values) string
}

func (f *fakeQueryService) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case claAdminsOAuthPath:
		f.tokenCalls++
		f.write(w, `{"access_token":"member-token","token_type":"Bearer","expires_in":3600}`)
	case "/query/resources":
		assert.Equal(f.t, http.MethodGet, r.Method)
		assert.Equal(f.t, "Bearer member-token", r.Header.Get("Authorization"))
		f.queries = append(f.queries, r.URL.Query())
		if f.status != 0 {
			w.WriteHeader(f.status)
		}
		if f.respond != nil {
			f.write(w, f.respond(r.URL.Query()))
			return
		}
		f.write(w, f.body)
	default:
		f.t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}
}

func (f *fakeQueryService) write(w http.ResponseWriter, body string) {
	if _, err := w.Write([]byte(body)); err != nil {
		f.t.Error(err)
	}
}

func newQueryTestClient(t *testing.T, fake *fakeQueryService) *Client {
	fake.t = t
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	client, err := NewClient(Config{BaseURL: server.URL + "/", Audience: "https://member.example/", OAuthTokenURL: server.URL + "/oauth/token", ClientID: "id", ClientSecret: "secret"})
	require.NoError(t, err)
	return client
}

const catalogueTwoRows = `{"resources":[
	{"type":"b2b_org","id":"b2b_org:0014100000Te0G7AAJ","data":{"uid":"0014100000Te0G7AAJ","name":"Acme Limited","website":"http://acme.example","primary_domain":"acme.example","domain_aliases":["acme.invalid"],"industry":"IT","number_of_employees":1000}},
	{"type":"b2b_org","id":"b2b_org:0014100000Te02DAAR","data":{"name":"Example LLC","website":"http://example.org"}},
	{"type":"b2b_org","id":"b2b_org:not-an-account","data":{"name":"Broken"}},
	{"type":"b2b_org","id":"b2b_org:0014100000Te2QjAAJ"}
],"page_token":"next"}`

func TestSearchB2BOrgs(t *testing.T) {
	fake := &fakeQueryService{body: catalogueTwoRows}
	client := newQueryTestClient(t, fake)

	orgs, more, err := client.SearchB2BOrgs(context.Background(), "  info ", 25)
	require.NoError(t, err)
	assert.True(t, more, "a page token means the catalogue has more matches")
	require.Len(t, orgs, 2, "rows without an Account id or without data are left out")
	assert.Equal(t, &B2BOrg{UID: "0014100000Te0G7AAJ", Name: "Acme Limited", Website: "http://acme.example", PrimaryDomain: "acme.example",
		DomainAliases: []string{"acme.invalid"}, Industry: "IT", NumberOfEmployees: 1000}, orgs[0])
	assert.Equal(t, "0014100000Te02DAAR", orgs[1].UID, "the id of the row stands in for a missing uid")
	require.Len(t, fake.queries, 1)
	assert.Equal(t, url.Values{"type": {"b2b_org"}, "name": {"info"}, "sort": {"best_match"}, "page_size": {"25"}, "v": {"1"}}, fake.queries[0])
}

func TestSearchB2BOrgsWithoutANameAsksNothing(t *testing.T) {
	fake := &fakeQueryService{body: catalogueTwoRows}
	client := newQueryTestClient(t, fake)

	orgs, more, err := client.SearchB2BOrgs(context.Background(), "  ", 25)
	require.NoError(t, err)
	assert.Empty(t, orgs)
	assert.False(t, more)
	assert.Empty(t, fake.queries)
	assert.Zero(t, fake.tokenCalls)
}

func TestFindB2BOrgsByDomain(t *testing.T) {
	fake := &fakeQueryService{body: `{"resources":[
		{"type":"b2b_org","id":"b2b_org:0014100000Te0G7AAJ","data":{"uid":"0014100000Te0G7AAJ","name":"Acme Limited","primary_domain":"WWW.Acme.Example"}},
		{"type":"b2b_org","id":"b2b_org:0014100000Te02DAAR","data":{"uid":"0014100000Te02DAAR","name":"Acme Example","primary_domain":"acme.example"}},
		{"type":"b2b_org","id":"b2b_org:0014100000Te2QjAAJ","data":{"uid":"0014100000Te2QjAAJ","name":"Acme Org","primary_domain":"acme.example.org","domain_aliases":["acme.example"]}},
		{"type":"b2b_org","id":"b2b_org:0014100000Te2RjAAJ","data":{"uid":"0014100000Te2RjAAJ","name":"acme.example fans"}}
	],"page_token":null}`}
	client := newQueryTestClient(t, fake)

	for _, website := range []string{"acme.example", "https://www.Acme.example/about?x=1", " HTTP://ACME.EXAMPLE:443 "} {
		orgs, more, err := client.FindB2BOrgsByDomain(context.Background(), website, 0)
		require.NoError(t, err, website)
		assert.False(t, more, website)
		require.Len(t, orgs, 2, website)
		assert.Equal(t, []string{"0014100000Te0G7AAJ", "0014100000Te02DAAR"}, []string{orgs[0].UID, orgs[1].UID}, website)
	}
	require.Len(t, fake.queries, 6)
	for i, query := range fake.queries {
		term := []string{"acme.example", "www.acme.example"}[i%2]
		assert.Equal(t, url.Values{"type": {"b2b_org"}, "name": {term}, "page_size": {"1000"}, "v": {"1"}}, query)
	}

	orgs, _, err := client.FindB2BOrgsByDomain(context.Background(), " ", 10)
	require.NoError(t, err)
	assert.Empty(t, orgs)
	assert.Len(t, fake.queries, 6, "no website, no search")

	fake.body = `{"resources":[
		{"type":"b2b_org","id":"b2b_org:0014100000Te0G7AAJ","data":{"uid":"0014100000Te0G7AAJ","name":"Acme Limited","primary_domain":"acme.example"}},
		{"type":"b2b_org","id":"b2b_org:0014100000Te02DAAR","data":{"uid":"0014100000Te02DAAR","name":"Acme Example","primary_domain":"acme.example"}}
	],"page_token":null}`
	orgs, more, err := client.FindB2BOrgsByDomain(context.Background(), "acme.example", 1)
	require.NoError(t, err)
	assert.True(t, more, "more organizations of the domain than the limit")
	assert.Len(t, orgs, 1)
}

func TestFindB2BOrgsByDomainFollowsTheSearchCursor(t *testing.T) {
	const other = `{"type":"b2b_org","id":"b2b_org:0014100000Te02DAAR","data":{"uid":"0014100000Te02DAAR","name":"acme.example fans","primary_domain":"fans.example"}}`
	const match = `{"type":"b2b_org","id":"b2b_org:0014100000Te0G7AAJ","data":{"uid":"0014100000Te0G7AAJ","name":"Acme Limited","primary_domain":"Acme.Example"}}`

	t.Run("a full page of other matches does not hide the one organization of the domain", func(t *testing.T) {
		fake := &fakeQueryService{respond: func(q url.Values) string {
			switch q.Get("name") + "|" + q.Get("page_token") {
			case "acme.example|":
				return `{"resources":[` + other + `],"page_token":"p2"}`
			case "acme.example|p2":
				return `{"resources":[` + match + `],"page_token":null}`
			}
			return `{"resources":[]}`
		}}
		client := newQueryTestClient(t, fake)

		orgs, more, err := client.FindB2BOrgsByDomain(context.Background(), "acme.example", 10)

		require.NoError(t, err)
		assert.False(t, more, "the search was read to its end")
		require.Len(t, orgs, 1)
		assert.Equal(t, "0014100000Te0G7AAJ", orgs[0].UID)
		require.Len(t, fake.queries, 3)
		assert.Equal(t, []string{"acme.example|", "acme.example|p2", "www.acme.example|"},
			[]string{fake.queries[0].Get("name") + "|" + fake.queries[0].Get("page_token"), fake.queries[1].Get("name") + "|" + fake.queries[1].Get("page_token"), fake.queries[2].Get("name") + "|" + fake.queries[2].Get("page_token")})
	})

	t.Run("a search that does not end is reported as cut", func(t *testing.T) {
		fake := &fakeQueryService{body: `{"resources":[` + match + `],"page_token":"next"}`}
		client := newQueryTestClient(t, fake)

		orgs, more, err := client.FindB2BOrgsByDomain(context.Background(), "acme.example", 10)

		require.NoError(t, err)
		assert.True(t, more)
		assert.Len(t, orgs, 1)
		assert.Len(t, fake.queries, 2*domainSearchPages)
	})
}

func TestCatalogueSearchPageSizeIsCapped(t *testing.T) {
	fake := &fakeQueryService{body: `{"resources":[]}`}
	client := newQueryTestClient(t, fake)

	_, _, err := client.SearchB2BOrgs(context.Background(), "acme", 5000)
	require.NoError(t, err)
	require.Len(t, fake.queries, 1)
	assert.Equal(t, "1000", fake.queries[0].Get("page_size"))
}

func TestCatalogueSearchErrors(t *testing.T) {
	t.Run("401 drops the token", func(t *testing.T) {
		fake := &fakeQueryService{status: http.StatusUnauthorized, body: `{"message":"expired"}`}
		client := newQueryTestClient(t, fake)

		_, _, err := client.SearchB2BOrgs(context.Background(), "acme", 10)
		var authErr *AuthError
		require.True(t, errors.As(err, &authErr))
		assert.Equal(t, http.StatusUnauthorized, authErr.Status)
		_, _, err = client.SearchB2BOrgs(context.Background(), "acme", 10)
		require.Error(t, err)
		assert.Equal(t, 2, fake.tokenCalls)
	})
	t.Run("403 is an authorization error", func(t *testing.T) {
		fake := &fakeQueryService{status: http.StatusForbidden, body: `{"message":"denied"}`}
		client := newQueryTestClient(t, fake)

		_, _, err := client.FindB2BOrgsByDomain(context.Background(), "acme.example", 10)
		var authErr *AuthError
		require.True(t, errors.As(err, &authErr))
		assert.Equal(t, http.StatusForbidden, authErr.Status)
		assert.False(t, authErr.Token)
	})
	t.Run("another status names the query service", func(t *testing.T) {
		fake := &fakeQueryService{status: http.StatusBadGateway, body: `{"message":"upstream"}`}
		client := newQueryTestClient(t, fake)

		_, _, err := client.SearchB2BOrgs(context.Background(), "acme", 10)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "query-service")
		assert.Contains(t, err.Error(), "502")
	})
	t.Run("a body that is not the search answer is an error", func(t *testing.T) {
		fake := &fakeQueryService{body: `<html>`}
		client := newQueryTestClient(t, fake)

		_, _, err := client.SearchB2BOrgs(context.Background(), "acme", 10)
		require.Error(t, err)
	})
}

func TestWebsiteDomain(t *testing.T) {
	for website, want := range map[string]string{
		"":                              "",
		"  ":                            "",
		"acme.example":                  "acme.example",
		"www.acme.example":              "acme.example",
		"HTTPS://WWW.Acme.Example/a/b":  "acme.example",
		"http://shop.acme.example:8080": "shop.acme.example",
		"http://[::1":                   "",
	} {
		assert.Equal(t, want, WebsiteDomain(website), website)
	}
}
