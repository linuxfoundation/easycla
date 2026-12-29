// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/linuxfoundation/easycla/cla-backend-legacy/internal/store"
)

func cclaItem(id string, overrides map[string]types.AttributeValue) map[string]types.AttributeValue {
	item := map[string]types.AttributeValue{
		"signature_id":             &types.AttributeValueMemberS{Value: id},
		"signature_reference_type": &types.AttributeValueMemberS{Value: "company"},
		"signature_type":           &types.AttributeValueMemberS{Value: "ccla"},
		"signature_signed":         &types.AttributeValueMemberBOOL{Value: true},
		"signature_approved":       &types.AttributeValueMemberBOOL{Value: true},
	}
	for key, value := range overrides {
		if value == nil {
			delete(item, key)
			continue
		}
		item[key] = value
	}
	return item
}

func signatureIDs(items []map[string]types.AttributeValue) []string {
	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, getAttrString(item, "signature_id"))
	}
	return ids
}

func TestActiveCompanyCCLAs(t *testing.T) {
	items := []map[string]types.AttributeValue{
		cclaItem("active", nil),
		cclaItem("upper-case", map[string]types.AttributeValue{
			"signature_reference_type": &types.AttributeValueMemberS{Value: " Company "},
			"signature_type":           &types.AttributeValueMemberS{Value: "CCLA"},
		}),
		cclaItem("user-reference", map[string]types.AttributeValue{"signature_reference_type": &types.AttributeValueMemberS{Value: "user"}}),
		cclaItem("icla", map[string]types.AttributeValue{"signature_type": &types.AttributeValueMemberS{Value: "cla"}}),
		cclaItem("employee", map[string]types.AttributeValue{"signature_user_ccla_company_id": &types.AttributeValueMemberS{Value: "company-1"}}),
		cclaItem("unsigned", map[string]types.AttributeValue{"signature_signed": &types.AttributeValueMemberBOOL{Value: false}}),
		cclaItem("no-signed-flag", map[string]types.AttributeValue{"signature_signed": nil}),
		cclaItem("unapproved", map[string]types.AttributeValue{"signature_approved": &types.AttributeValueMemberBOOL{Value: false}}),
		cclaItem("no-approved-flag", map[string]types.AttributeValue{"signature_approved": nil}),
	}

	if got, want := signatureIDs(activeCompanyCCLAs(items)), []string{"active", "upper-case"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("expected %v, got %v", want, got)
	}
	if got := activeCompanyCCLAs(nil); len(got) != 0 {
		t.Fatalf("expected no match for no items, got %v", got)
	}
}

// The precheck uses another company row of the same Salesforce ID when that row holds the CCLA (lfx-self-serve#7484)
func TestSiblingCompanyWithCCLA(t *testing.T) {
	row := func(id string) map[string]types.AttributeValue {
		return map[string]types.AttributeValue{"company_id": &types.AttributeValueMemberS{Value: id}}
	}
	rows := []map[string]types.AttributeValue{row("picked"), row(""), row("pending"), row("holder"), row("later-holder")}
	signatures := map[string][]map[string]types.AttributeValue{
		"picked":       {cclaItem("picked-ccla", nil)},
		"pending":      {cclaItem("pending-ccla", map[string]types.AttributeValue{"signature_signed": &types.AttributeValueMemberBOOL{Value: false}})},
		"holder":       {cclaItem("holder-ccla", nil)},
		"later-holder": {cclaItem("later-ccla", nil)},
	}
	lookupErr := errors.New("signatures unavailable")

	for _, tc := range []struct {
		name        string
		rows        []map[string]types.AttributeValue
		lookupErr   error
		wantCompany string
		wantMatches []string
		wantLookups []string
		wantErr     error
	}{
		{name: "the first other row with an active CCLA", rows: rows, wantCompany: "holder", wantMatches: []string{"holder-ccla"}, wantLookups: []string{"pending", "holder"}},
		{name: "no other row with an active CCLA", rows: rows[:3], wantLookups: []string{"pending"}},
		{name: "only the given row", rows: rows[:1]},
		{name: "no rows"},
		{name: "a lookup error is returned", rows: rows, lookupErr: lookupErr, wantLookups: []string{"pending"}, wantErr: lookupErr},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var lookups []string
			company, matches, err := siblingCompanyWithCCLA(tc.rows, "picked", func(companyID string) ([]map[string]types.AttributeValue, error) {
				lookups = append(lookups, companyID)
				if tc.lookupErr != nil {
					return nil, tc.lookupErr
				}
				return signatures[companyID], nil
			})
			if !reflect.DeepEqual(lookups, tc.wantLookups) {
				t.Fatalf("expected lookups %v, got %v", tc.wantLookups, lookups)
			}
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("expected error %v, got %v", tc.wantErr, err)
			}
			if got := getAttrString(company, "company_id"); got != tc.wantCompany {
				t.Fatalf("expected company %q, got %q", tc.wantCompany, got)
			}
			if got := signatureIDs(matches); len(got)+len(tc.wantMatches) > 0 && !reflect.DeepEqual(got, tc.wantMatches) {
				t.Fatalf("expected matches %v, got %v", tc.wantMatches, got)
			}
		})
	}
}

// fakePrecheckTables answers the DynamoDB reads of employeeSignaturePrecheck up to the CCLA lookup
type fakePrecheckTables struct {
	t          *testing.T
	companies  []map[string]any
	signatures map[string][]map[string]any
	user       map[string]any
	allRows    int
}

func (f *fakePrecheckTables) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	var req struct {
		TableName                 string
		Key                       map[string]map[string]string
		ExpressionAttributeValues map[string]map[string]string
	}
	if err := json.Unmarshal(body, &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	resp := map[string]any{}
	switch r.Header.Get("X-Amz-Target") + " " + req.TableName {
	case "DynamoDB_20120810.GetItem cla-test-projects":
		resp["Item"] = map[string]any{"project_id": req.Key["project_id"], "project_name": map[string]string{"S": "Project"}}
	case "DynamoDB_20120810.GetItem cla-test-users":
		item := map[string]any{"user_id": req.Key["user_id"]}
		for key, value := range f.user {
			item[key] = value
		}
		resp["Item"] = item
	case "DynamoDB_20120810.GetItem cla-test-companies":
		for _, row := range f.companies {
			if reflect.DeepEqual(row["company_id"], map[string]any{"S": req.Key["company_id"]["S"]}) {
				resp["Item"] = row
			}
		}
	case "DynamoDB_20120810.Query cla-test-companies":
		f.allRows++
		items := []map[string]any{}
		for _, row := range f.companies {
			if reflect.DeepEqual(row["company_external_id"], map[string]any{"S": req.ExpressionAttributeValues[":e"]["S"]}) {
				items = append(items, row)
			}
		}
		resp["Items"], resp["Count"] = items, len(items)
	case "DynamoDB_20120810.Query cla-test-signatures":
		items := f.signatures[req.ExpressionAttributeValues[":rid"]["S"]]
		if items == nil {
			items = []map[string]any{}
		}
		resp["Items"], resp["Count"] = items, len(items)
	default:
		f.t.Errorf("unexpected DynamoDB call: %s %s", r.Header.Get("X-Amz-Target"), req.TableName)
		w.Header().Set("Content-Type", "application/x-amz-json-1.0")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"__type":"com.amazon.coral.validate#ValidationException","message":"unexpected call"}`))
		return
	}
	w.Header().Set("Content-Type", "application/x-amz-json-1.0")
	_ = json.NewEncoder(w).Encode(resp)
}

func precheckHandlers(t *testing.T, tables *fakePrecheckTables) *Handlers {
	t.Helper()
	tables.t = t
	server := httptest.NewServer(tables)
	t.Cleanup(server.Close)
	empty := filepath.Join(t.TempDir(), "aws")
	for key, value := range map[string]string{
		"AWS_ENDPOINT_URL_DYNAMODB": server.URL, "AWS_ACCESS_KEY_ID": "test", "AWS_SECRET_ACCESS_KEY": "test", "AWS_SESSION_TOKEN": "",
		"AWS_PROFILE": "", "AWS_CONFIG_FILE": empty, "AWS_SHARED_CREDENTIALS_FILE": empty, "AWS_EC2_METADATA_DISABLED": "true",
		"AWS_REGION": "us-east-1", "DYNAMODB_AWS_REGION": "us-east-1", "STAGE": "test",
	} {
		t.Setenv(key, value)
	}
	ctx := context.Background()
	projects, err := store.NewProjectsStoreFromEnv(ctx)
	if err != nil {
		t.Fatal(err)
	}
	companies, err := store.NewCompaniesStoreFromEnv(ctx)
	if err != nil {
		t.Fatal(err)
	}
	users, err := store.NewUsersStoreFromEnv(ctx)
	if err != nil {
		t.Fatal(err)
	}
	signatures, err := store.NewSignaturesStoreFromEnv(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return &Handlers{projects: projects, companies: companies, users: users, signatures: signatures}
}

// A Salesforce ID sent as company_id resolves to the row of the account that holds the CCLA of the CLA group;
// an internal company id is used as given (lfx-self-serve#7484)
func TestEmployeeSignaturePrecheckUsesTheRowHoldingTheCCLA(t *testing.T) {
	const (
		sfid      = "0014100000Te0yqQAB"
		parentID  = "9b8e7d66-40a5-4cde-9f00-3e1d1a2b3c4d"
		siblingID = "3c1d2e4f-5a6b-4c7d-8e9f-0a1b2c3d4e5f"
		projectID = "aa47b3e1-6f9c-4b6a-9f16-0f9d6a2e1c11"
		userID    = "7f6f0b4a-1f9c-4d3e-8a2b-0c1d2e3f4a5b"
	)
	str := func(value string) map[string]any { return map[string]any{"S": value} }
	row := func(id, name, created string) map[string]any {
		return map[string]any{"company_id": str(id), "company_name": str(name), "company_external_id": str(sfid), "date_created": str(created)}
	}
	ccla := func(id string) []map[string]any {
		return []map[string]any{{
			"signature_id": str(id), "signature_reference_type": str("company"), "signature_type": str("ccla"),
			"signature_signed": map[string]any{"BOOL": true}, "signature_approved": map[string]any{"BOOL": true},
		}}
	}
	rows := []map[string]any{row(siblingID, "Acme Labs", "2021-01-01T00:00:00Z"), row(parentID, "Acme", "2019-01-01T00:00:00Z")}

	for _, tc := range []struct {
		name        string
		companyRef  string
		signatures  map[string][]map[string]any
		wantError   string
		wantCompany string
		wantName    string
		wantAllRows int
	}{
		{name: "a Salesforce ID uses the sibling row holding the CCLA", companyRef: sfid, signatures: map[string][]map[string]any{siblingID: ccla("sibling-ccla")},
			wantError: "ccla_approval_list", wantCompany: siblingID, wantName: "Acme Labs", wantAllRows: 2},
		{name: "a Salesforce ID keeps the parent row holding the CCLA", companyRef: sfid, signatures: map[string][]map[string]any{parentID: ccla("parent-ccla"), siblingID: ccla("sibling-ccla")},
			wantError: "ccla_approval_list", wantCompany: parentID, wantName: "Acme", wantAllRows: 1},
		{name: "a Salesforce ID without any CCLA reports the parent row", companyRef: sfid,
			wantError: "missing_ccla", wantCompany: parentID, wantName: "Acme", wantAllRows: 2},
		{name: "an internal company id is never replaced", companyRef: parentID, signatures: map[string][]map[string]any{siblingID: ccla("sibling-ccla")},
			wantError: "missing_ccla", wantCompany: parentID, wantName: "Acme"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tables := &fakePrecheckTables{companies: rows, signatures: tc.signatures}
			h := precheckHandlers(t, tables)

			_, company, _, _, errResp, err := h.employeeSignaturePrecheck(context.Background(), projectID, tc.companyRef, userID)

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			errs, _ := errResp["errors"].(map[string]any)
			if _, ok := errs[tc.wantError]; !ok {
				t.Fatalf("expected the %s error, got %v", tc.wantError, errResp)
			}
			if errs["company_id"] != tc.wantCompany || errs["company_name"] != tc.wantName || errs["company_external_id"] != sfid {
				t.Fatalf("expected company %s (%s) of %s, got %v", tc.wantCompany, tc.wantName, sfid, errs)
			}
			if got := getAttrString(company, "company_id"); got != tc.wantCompany {
				t.Fatalf("expected the returned company row %s, got %s", tc.wantCompany, got)
			}
			if tables.allRows != tc.wantAllRows {
				t.Fatalf("expected %d queries of the rows of the Salesforce ID, got %d", tc.wantAllRows, tables.allRows)
			}
			if strings.Contains(tc.wantError, "missing") && errResp["code"] != nil {
				t.Fatalf("unexpected code in %v", errResp)
			}
		})
	}
}

// The sanctions gate of the precheck runs on the row that is used, not on the default row (lfx-self-serve#7484)
func TestEmployeeSignaturePrecheckChecksSanctionsOfTheRowHoldingTheCCLA(t *testing.T) {
	const (
		sfid      = "0014100000Te0yqQAB"
		parentID  = "9b8e7d66-40a5-4cde-9f00-3e1d1a2b3c4d"
		siblingID = "3c1d2e4f-5a6b-4c7d-8e9f-0a1b2c3d4e5f"
		projectID = "aa47b3e1-6f9c-4b6a-9f16-0f9d6a2e1c11"
		userID    = "7f6f0b4a-1f9c-4d3e-8a2b-0c1d2e3f4a5b"
		email     = "contributor@example.org"
	)
	str := func(value string) map[string]any { return map[string]any{"S": value} }
	tables := &fakePrecheckTables{
		companies: []map[string]any{
			{"company_id": str(parentID), "company_name": str("Acme"), "company_external_id": str(sfid), "date_created": str("2019-01-01T00:00:00Z")},
			{"company_id": str(siblingID), "company_name": str("Acme Labs"), "company_external_id": str(sfid), "date_created": str("2021-01-01T00:00:00Z"),
				"is_sanctioned": map[string]any{"BOOL": true}},
		},
		signatures: map[string][]map[string]any{siblingID: {{
			"signature_id": str("sibling-ccla"), "signature_reference_type": str("company"), "signature_type": str("ccla"),
			"signature_signed": map[string]any{"BOOL": true}, "signature_approved": map[string]any{"BOOL": true},
			"email_whitelist": map[string]any{"L": []map[string]any{str(email)}},
		}}},
		user: map[string]any{"lf_email": str(email), "user_company_id": str(siblingID)},
	}
	h := precheckHandlers(t, tables)

	_, company, _, cclaSig, errResp, err := h.employeeSignaturePrecheck(context.Background(), projectID, sfid, userID)

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	errs, _ := errResp["errors"].(map[string]any)
	sanctioned, _ := errs["sanctioned"].(string)
	if errResp["code"] != 403 || !strings.Contains(sanctioned, "company "+siblingID) || errs["company_id"] != siblingID {
		t.Fatalf("expected the sanctions block of company %s, got %v", siblingID, errResp)
	}
	if getAttrString(company, "company_id") != siblingID || getAttrString(cclaSig, "signature_id") != "sibling-ccla" {
		t.Fatalf("expected the sibling row and its CCLA, got %s / %s", getAttrString(company, "company_id"), getAttrString(cclaSig, "signature_id"))
	}
}
