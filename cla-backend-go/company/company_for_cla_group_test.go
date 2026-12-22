// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package company

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/aws/credentials"
	"github.com/aws/aws-sdk-go/aws/session"
	"github.com/aws/aws-sdk-go/service/dynamodb"
	"github.com/go-openapi/strfmt"
	"github.com/linuxfoundation/easycla/cla-backend-go/gen/v1/models"
	"github.com/linuxfoundation/easycla/cla-backend-go/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func claGroupRow(id string, created time.Time) *models.Company {
	return &models.Company{CompanyID: id, CompanyExternalID: "0014100000TestSFID", Created: strfmt.DateTime(created)}
}

func TestCompanyWithCCLA(t *testing.T) {
	base := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	picked := claGroupRow("picked", base)
	middle := claGroupRow("middle", base.AddDate(1, 0, 0))
	newest := claGroupRow("newest", base.AddDate(2, 0, 0))
	older := claGroupRow("older", base.AddDate(-1, 0, 0))
	lookupErr := errors.New("signatures unavailable")

	for _, tc := range []struct {
		name        string
		rows        []*models.Company
		holders     []string
		lookupErr   error
		want        string
		wantLookups []string
		wantErr     error
	}{
		{name: "one row is returned without a lookup", rows: []*models.Company{picked}, holders: []string{"picked"}, want: "picked"},
		{name: "the picked row wins when it holds the CCLA", rows: []*models.Company{newest, picked, middle}, holders: []string{"picked", "middle"}, want: "picked", wantLookups: []string{"picked"}},
		{name: "a sibling holding the CCLA replaces the picked row", rows: []*models.Company{newest, picked, middle}, holders: []string{"newest"}, want: "newest", wantLookups: []string{"picked", "middle", "newest"}},
		{name: "the oldest holder wins among siblings", rows: []*models.Company{newest, middle, picked, older}, holders: []string{"newest", "middle"}, want: "middle", wantLookups: []string{"picked", "older", "middle"}},
		{name: "no holder keeps the picked row", rows: []*models.Company{newest, picked}, want: "picked", wantLookups: []string{"picked", "newest"}},
		{name: "a lookup error is returned", rows: []*models.Company{newest, picked}, lookupErr: lookupErr, wantLookups: []string{"picked"}, wantErr: lookupErr},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var lookups []string
			got, err := companyWithCCLA(picked, tc.rows, func(companyID string) (bool, error) {
				lookups = append(lookups, companyID)
				if tc.lookupErr != nil {
					return false, tc.lookupErr
				}
				for _, holder := range tc.holders {
					if holder == companyID {
						return true, nil
					}
				}
				return false, nil
			})
			assert.Equal(t, tc.wantLookups, lookups)
			if tc.wantErr != nil {
				require.ErrorIs(t, err, tc.wantErr)
				assert.Nil(t, got)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got.CompanyID)
		})
	}
}

// fakeCLAGroupTables serves the companies external-id query and the signatures CLA group query
type fakeCLAGroupTables struct {
	mu               sync.Mutex
	rows             []map[string]interface{}
	holders          map[string]bool
	pagedHolder      string
	failSignatures   bool
	signatureQueries []string
	signatureFilters []string
	signatureIndexes []string
	signatureSelects []string
}

func (f *fakeCLAGroupTables) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	var req struct {
		TableName                 string
		IndexName                 string
		Select                    string
		KeyConditionExpression    string
		FilterExpression          string
		ExpressionAttributeNames  map[string]string
		ExpressionAttributeValues map[string]fakeAttr
		ExclusiveStartKey         map[string]fakeAttr
	}
	fakeCompanyDecode(w, body, &req)
	f.mu.Lock()
	defer f.mu.Unlock()
	if req.TableName == "cla-test-companies" {
		fakeCompanyJSON(w, map[string]interface{}{"Items": f.rows, "Count": len(f.rows), "ScannedCount": len(f.rows)})
		return
	}
	if f.failSignatures {
		fakeCompanyError(w, "InternalServerError", "injected")
		return
	}
	keys := map[string]string{}
	for _, m := range fakePlaceholderPair.FindAllStringSubmatch(req.KeyConditionExpression, -1) {
		keys[req.ExpressionAttributeNames[m[1]]] = *req.ExpressionAttributeValues[m[2]].S
	}
	filter := req.FilterExpression
	names := make([]string, 0, len(req.ExpressionAttributeNames))
	for placeholder := range req.ExpressionAttributeNames {
		names = append(names, placeholder)
	}
	sort.Slice(names, func(i, j int) bool { return len(names[i]) > len(names[j]) })
	for _, placeholder := range names {
		filter = strings.ReplaceAll(filter, placeholder, req.ExpressionAttributeNames[placeholder])
	}
	for placeholder, value := range req.ExpressionAttributeValues {
		switch {
		case value.S != nil:
			filter = strings.ReplaceAll(filter, placeholder, *value.S)
		case value.BOOL != nil && *value.BOOL:
			filter = strings.ReplaceAll(filter, placeholder, "true")
		}
	}
	companyID := keys["signature_reference_id"]
	f.signatureQueries = append(f.signatureQueries, keys["signature_project_id"]+"|"+companyID)
	f.signatureFilters = append(f.signatureFilters, filter)
	f.signatureIndexes = append(f.signatureIndexes, req.IndexName)
	f.signatureSelects = append(f.signatureSelects, req.Select)
	if companyID == f.pagedHolder && len(req.ExclusiveStartKey) == 0 {
		fakeCompanyJSON(w, map[string]interface{}{"Count": 0, "ScannedCount": 1, "LastEvaluatedKey": map[string]interface{}{"signature_id": map[string]interface{}{"S": "page-1"}}})
		return
	}
	count := 0
	if f.holders[companyID] {
		count = 1
	}
	fakeCompanyJSON(w, map[string]interface{}{"Count": count, "ScannedCount": count})
}

func newCLAGroupRepo(t *testing.T, tables *fakeCLAGroupTables) repository {
	server := httptest.NewServer(tables)
	t.Cleanup(server.Close)
	awsSession, err := session.NewSession(&aws.Config{
		Region:      aws.String("us-east-1"),
		Endpoint:    aws.String(server.URL),
		Credentials: credentials.NewStaticCredentials("test", "test", ""),
		DisableSSL:  aws.Bool(true),
		MaxRetries:  aws.Int(0),
	})
	require.NoError(t, err)
	return repository{stage: "test", dynamoDBClient: dynamodb.New(awsSession), companyTableName: "cla-test-companies", signatureTableName: "cla-test-signatures"}
}

func TestGetCompanyByExternalIDForCLAGroup(t *testing.T) {
	const sfid, group = "0014100000TestSFID", "cla-group-1"
	item := func(id, created string) map[string]interface{} {
		row := fakeCompanyItem(id, "Acme "+id, "Acme "+id, sfid)
		row["date_created"] = map[string]interface{}{"S": created}
		return row
	}
	oldest := item("oldest", "2019-01-01T00:00:00Z")
	sibling := item("sibling", "2021-01-01T00:00:00Z")

	t.Run("the sibling holding the CCLA is returned", func(t *testing.T) {
		tables := &fakeCLAGroupTables{rows: []map[string]interface{}{sibling, oldest}, holders: map[string]bool{"sibling": true}}
		got, err := newCLAGroupRepo(t, tables).GetCompanyByExternalIDForCLAGroup(context.Background(), sfid, group)
		require.NoError(t, err)
		assert.Equal(t, "sibling", got.CompanyID)
		assert.Equal(t, sfid, got.CompanyExternalID)
		assert.Equal(t, []string{group + "|oldest", group + "|sibling"}, tables.signatureQueries)
		assert.Equal(t, SignatureProjectReferenceIndex, tables.signatureIndexes[0])
		assert.Equal(t, dynamodb.SelectCount, tables.signatureSelects[0])
		filter := tables.signatureFilters[0]
		for _, condition := range []string{
			"signature_type = " + utils.SignatureTypeCCLA,
			"signature_reference_type = " + utils.SignatureReferenceTypeCompany,
			"attribute_not_exists (signature_user_ccla_company_id)",
			"signature_approved = true",
			"signature_signed = true",
		} {
			assert.Contains(t, filter, condition)
		}
	})
	t.Run("a CCLA on a later page is found", func(t *testing.T) {
		tables := &fakeCLAGroupTables{rows: []map[string]interface{}{sibling, oldest}, holders: map[string]bool{"sibling": true}, pagedHolder: "sibling"}
		got, err := newCLAGroupRepo(t, tables).GetCompanyByExternalIDForCLAGroup(context.Background(), sfid, group)
		require.NoError(t, err)
		assert.Equal(t, "sibling", got.CompanyID)
		assert.Equal(t, []string{group + "|oldest", group + "|sibling", group + "|sibling"}, tables.signatureQueries)
	})
	t.Run("no CCLA for the group keeps the default row", func(t *testing.T) {
		tables := &fakeCLAGroupTables{rows: []map[string]interface{}{sibling, oldest}}
		got, err := newCLAGroupRepo(t, tables).GetCompanyByExternalIDForCLAGroup(context.Background(), sfid, group)
		require.NoError(t, err)
		assert.Equal(t, "oldest", got.CompanyID)
	})
	t.Run("one row needs no signature lookup", func(t *testing.T) {
		tables := &fakeCLAGroupTables{rows: []map[string]interface{}{oldest}}
		got, err := newCLAGroupRepo(t, tables).GetCompanyByExternalIDForCLAGroup(context.Background(), sfid, group)
		require.NoError(t, err)
		assert.Equal(t, "oldest", got.CompanyID)
		assert.Empty(t, tables.signatureQueries)
	})
	t.Run("without a CLA group the default row is returned", func(t *testing.T) {
		tables := &fakeCLAGroupTables{rows: []map[string]interface{}{sibling, oldest}, holders: map[string]bool{"sibling": true}}
		got, err := newCLAGroupRepo(t, tables).GetCompanyByExternalIDForCLAGroup(context.Background(), sfid, "")
		require.NoError(t, err)
		assert.Equal(t, "oldest", got.CompanyID)
		assert.Empty(t, tables.signatureQueries)
	})
	t.Run("no row stays not found", func(t *testing.T) {
		_, err := newCLAGroupRepo(t, &fakeCLAGroupTables{}).GetCompanyByExternalIDForCLAGroup(context.Background(), sfid, group)
		var notFound *utils.CompanyNotFound
		require.ErrorAs(t, err, &notFound)
	})
	t.Run("a signature lookup error is returned", func(t *testing.T) {
		tables := &fakeCLAGroupTables{rows: []map[string]interface{}{sibling, oldest}, failSignatures: true}
		got, err := newCLAGroupRepo(t, tables).GetCompanyByExternalIDForCLAGroup(context.Background(), sfid, group)
		require.Error(t, err)
		assert.Nil(t, got)
	})
}
