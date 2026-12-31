// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package events

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/LF-Engineering/lfx-kit/auth"
	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/aws/credentials"
	"github.com/aws/aws-sdk-go/aws/session"
	"github.com/aws/aws-sdk-go/service/dynamodb"
	"github.com/go-openapi/runtime"
	"github.com/golang/mock/gomock"
	v1Events "github.com/linuxfoundation/easycla/cla-backend-go/events"
	v1Models "github.com/linuxfoundation/easycla/cla-backend-go/gen/v1/models"
	"github.com/linuxfoundation/easycla/cla-backend-go/gen/v2/models"
	"github.com/linuxfoundation/easycla/cla-backend-go/gen/v2/restapi/operations"
	"github.com/linuxfoundation/easycla/cla-backend-go/gen/v2/restapi/operations/events"
	"github.com/linuxfoundation/easycla/cla-backend-go/internal/testlog"
	mockProject "github.com/linuxfoundation/easycla/cla-backend-go/project/mocks"
	mockSignatures "github.com/linuxfoundation/easycla/cla-backend-go/signatures/mocks"
	"github.com/linuxfoundation/easycla/cla-backend-go/v2/signatures"
	mockUsers "github.com/linuxfoundation/easycla/cla-backend-go/v2/signatures/mock_users"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Only return the stored event when the query uses the correct index and partition key.
func activityTable(t *testing.T) *session.Session {
	t.Helper()
	var mu sync.Mutex
	var item map[string]*dynamodb.AttributeValue
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Header.Get("X-Amz-Target") {
		case "DynamoDB_20120810.PutItem":
			var put dynamodb.PutItemInput
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&put))
			assert.Nil(t, item)
			item = put.Item
			assert.NoError(t, json.NewEncoder(w).Encode(struct{}{}))
		case "DynamoDB_20120810.Query":
			var query dynamodb.QueryInput
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&query))
			key := map[string]string{
				v1Events.EventCLAGroupIDEpochIndex:     "event_cla_group_id",
				v1Events.EventFoundationSFIDEpochIndex: "event_parent_project_sfid",
			}[aws.StringValue(query.IndexName)]
			var out dynamodb.QueryOutput
			name, value, ok := strings.Cut(aws.StringValue(query.KeyConditionExpression), " = ")
			partition := query.ExpressionAttributeValues[value]
			if ok && key != "" && item[key] != nil && partition != nil && aws.StringValue(query.ExpressionAttributeNames[name]) == key &&
				aws.StringValue(item[key].S) == aws.StringValue(partition.S) {
				out.Items = []map[string]*dynamodb.AttributeValue{item}
			}
			assert.NoError(t, json.NewEncoder(w).Encode(out))
		default:
			http.Error(w, "unexpected operation", http.StatusBadRequest)
		}
	}))
	t.Cleanup(server.Close)
	return session.Must(session.NewSession(&aws.Config{
		Region: aws.String("us-east-1"), Endpoint: aws.String(server.URL),
		Credentials: credentials.NewStaticCredentials("test", "test", ""), MaxRetries: aws.Int(0),
	}))
}

// adminLookup resolves the administrator who invalidated the ICLA as the event user
type adminLookup struct {
	v1Events.CombinedRepo
}

func (adminLookup) GetUserByUserName(string, bool) (*v1Models.User, error) {
	return &v1Models.User{UserID: "admin-id", Username: "Admin Display", LfUsername: "admin"}, nil
}

func TestICLAInvalidationInProjectAndFoundationActivity(t *testing.T) {
	t.Setenv("DISABLE_LOCAL_PERMISSION_CHECKS", "false")
	const project, foundation, group = "a09000000000001AAA", "a09000000000002AAA", "cla-group-1"
	ctx := t.Context()
	sess := activityTable(t)
	service := v1Events.NewService(v1Events.NewRepository(sess, "test"), adminLookup{})
	ctrl := gomock.NewController(t)
	projects := mockProject.NewMockService(ctrl)
	projects.EXPECT().GetCLAGroupByID(ctx, group).Return(&v1Models.ClaGroup{
		ProjectID: group, ProjectName: "Example", FoundationSFID: foundation, Version: "v2",
	}, nil)
	users := mockUsers.NewMockService(ctrl)
	users.EXPECT().GetUser("user-1").Return(&v1Models.User{UserID: "user-1", Username: "Contributor"}, nil)
	sigs := mockSignatures.NewMockSignatureService(ctrl)
	sigs.EXPECT().GetIndividualSignature(ctx, group, "user-1", aws.Bool(true), aws.Bool(true)).Return(&v1Models.Signature{SignatureID: "sig-1"}, nil)
	repo := mockSignatures.NewMockSignatureRepository(ctrl)
	repo.EXPECT().InvalidateProjectRecordWithMetadata(ctx, "sig-1", gomock.Any(), gomock.Any()).Return(nil)
	admin := &auth.User{UserName: "admin", Email: "admin@example.org", ACL: auth.ACL{Allowed: true, Admin: true}}
	invalidator := signatures.NewService(sess, "", projects, nil, sigs, nil, repo, users, nil)
	require.NoError(t, invalidator.InvalidateICLA(ctx, group, "user-1", admin, service, &v1Events.LogEventArgs{
		EventType: v1Events.InvalidatedSignature, EventData: &v1Events.SignatureProjectInvalidatedEventData{InvalidatedCount: 1},
	}, &models.IclaInvalidationInput{Reason: "compliance", Note: testlog.SearchTerm}))

	testlog.CheckSearch(t)
	api := operations.NewEasyclaAPI(nil)
	Configure(api, service, nil, &fakeProjectClaGroupRepo{}, nil)
	var id string
	for _, term := range []*string{nil, aws.String(strings.ToLower(testlog.SearchTerm)), aws.String("absent")} {
		for _, path := range []string{"/v4/events/project/" + project, "/v4/events/foundation/" + foundation} {
			r := httptest.NewRequest(http.MethodGet, path, nil)
			rec := httptest.NewRecorder()
			if strings.HasSuffix(path, project) {
				api.EventsGetProjectEventsHandler.Handle(events.GetProjectEventsParams{
					HTTPRequest: r, XUSERNAME: &admin.UserName, XEMAIL: &admin.Email, ProjectSFID: project, SearchTerm: term,
				}, admin).WriteResponse(rec, runtime.JSONProducer())
			} else {
				api.EventsGetFoundationEventsHandler.Handle(events.GetFoundationEventsParams{
					HTTPRequest: r, XUSERNAME: &admin.UserName, XEMAIL: &admin.Email, FoundationSFID: foundation, SearchTerm: term,
				}, admin).WriteResponse(rec, runtime.JSONProducer())
			}
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			var list models.EventList
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &list))
			assert.Equal(t, int64(len(list.Events)), list.ResultCount)
			if aws.StringValue(term) == "absent" {
				assert.Empty(t, list.Events)
				continue
			}
			require.Len(t, list.Events, 1, path)
			event := list.Events[0]
			require.NotEmpty(t, event.EventID)
			if id == "" {
				id = event.EventID
			}
			assert.Equal(t, id, event.EventID)
			assert.Equal(t, v1Events.InvalidatedSignature, event.EventType)
			assert.Equal(t, group, event.EventCLAGroupID)
			assert.Equal(t, foundation, event.EventParentProjectSFID)
			assert.Equal(t, "Admin Display", event.UserName, "the administrator is credited, not the contributor")
			assert.Equal(t, "admin", event.LfUsername)
			assert.Equal(t, "admin-id", event.UserID)
			assert.Contains(t, event.EventData, "for the user Contributor")
			assert.Contains(t, event.EventData, "by the administrator admin, reason: compliance, note: "+testlog.SearchTerm)
		}
	}
}
