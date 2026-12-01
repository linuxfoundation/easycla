// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package dynamo_events

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/aws/aws-lambda-go/events"
	"github.com/golang/mock/gomock"
	"github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sync/errgroup"

	"github.com/linuxfoundation/easycla/cla-backend-go/gen/v1/models"
	"github.com/linuxfoundation/easycla/cla-backend-go/github_organizations"
	log "github.com/linuxfoundation/easycla/cla-backend-go/logging"
	"github.com/linuxfoundation/easycla/cla-backend-go/projects_cla_groups"
	mock_pcg_repo "github.com/linuxfoundation/easycla/cla-backend-go/projects_cla_groups/mocks"
	repositoriesmock "github.com/linuxfoundation/easycla/cla-backend-go/repositories/mock"
)

func TestProcessEventsContainsAPanicOfOneHandler(t *testing.T) {
	const table = "cla-test-signatures"
	var mu sync.Mutex
	var ran []string
	note := func(what string) {
		mu.Lock()
		defer mu.Unlock()
		ran = append(ran, what)
	}
	s := &service{functions: map[string][]EventHandlerFunc{}}
	s.registerCallback(table, Modify, func(e events.DynamoDBEventRecord) error {
		if e.EventID == "bad" {
			panic("handler failed on this record")
		}
		note("first:" + e.EventID)
		return nil
	})
	s.registerCallback(table, Modify, func(e events.DynamoDBEventRecord) error {
		note("second:" + e.EventID)
		return nil
	})
	record := func(id string) events.DynamoDBEventRecord {
		return events.DynamoDBEventRecord{EventID: id, EventName: Modify, EventSourceArn: "arn:aws:dynamodb:us-east-1:000000000000:table/" + table + "/stream/2026-01-01T00:00:00.000"}
	}

	s.ProcessEvents(events.DynamoDBEvent{Records: []events.DynamoDBEventRecord{record("bad"), record("good")}})

	assert.ElementsMatch(t, []string{"second:bad", "first:good", "second:good"}, ran, "the other handler of the record and the next record are still processed")
}

func TestProcessEventsLogsTheKeysOfAFailedRecordNotTheRecord(t *testing.T) {
	logger := log.GetLogger()
	oldLevel := logger.GetLevel()
	oldHooks := logger.ReplaceHooks(make(logrus.LevelHooks))
	logger.SetLevel(logrus.DebugLevel)
	t.Cleanup(func() {
		logger.ReplaceHooks(oldHooks)
		logger.SetLevel(oldLevel)
	})
	hook := logtest.NewLocal(logger)

	const table = "cla-test-signatures"
	s := &service{functions: map[string][]EventHandlerFunc{}}
	s.registerCallback(table, Modify, func(events.DynamoDBEventRecord) error { return errors.New("handler failed") })
	record := events.DynamoDBEventRecord{EventID: "e1", EventName: Modify, EventSourceArn: "arn:aws:dynamodb:us-east-1:000000000000:table/" + table + "/stream/2026-01-01T00:00:00.000", Change: events.DynamoDBStreamRecord{
		Keys: map[string]events.DynamoDBAttributeValue{"signature_id": events.NewStringAttribute("sig-1")},
		NewImage: map[string]events.DynamoDBAttributeValue{
			"signature_id":       events.NewStringAttribute("sig-1"),
			"signature_sign_url": events.NewStringAttribute("https://docusign.example/signing/secret"),
			"user_email":         events.NewStringAttribute("jane.signer@corp.example"),
		},
	}}

	s.ProcessEvents(events.DynamoDBEvent{Records: []events.DynamoDBEventRecord{record}})

	failures := 0
	for _, entry := range hook.AllEntries() {
		if entry.Message != "unable to process event" {
			continue
		}
		failures++
		assert.Equal(t, record.Change.Keys, entry.Data["recordKeys"])
		line, err := entry.String()
		require.NoError(t, err)
		assert.Contains(t, line, "sig-1")
		assert.NotContains(t, line, "docusign.example")
		assert.NotContains(t, line, "jane.signer@corp.example")
	}
	assert.Equal(t, 1, failures)
}

func TestAutoEnabledForGithubOrgSkipsTheNotificationWithoutACLAService(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	const projectSFID, claGroupID = "a09410000182dD2AAI", "da04291f-75d1-4e84-8275-9bc008205837"
	enabled := true
	repos := repositoriesmock.NewMockService(ctrl)
	repos.EXPECT().ListProjectRepositories(gomock.Any(), projectSFID, &enabled).Return(&models.GithubListRepositories{
		List: []*models.GithubRepository{{RepositoryID: "d7c1050b-2f32-44ea-bad2-3c8ff980ccd4", RepositoryProjectSfid: projectSFID, RepositoryClaGroupID: claGroupID}},
	}, nil)

	// the provider as NewService builds it for the stream lambdas
	a := &autoEnableServiceProvider{repositoryService: repos}
	err := a.AutoEnabledForGithubOrg(logrus.Fields{"functionName": "TestAutoEnable"}, github_organizations.GithubOrganization{
		OrganizationInstallationID: 12354,
		ProjectSFID:                projectSFID,
		AutoEnabled:                true,
		AutoEnabledClaGroupID:      claGroupID,
	}, true)
	require.NoError(t, err)
}

func TestProjectMappingsOfACLAGroupWithoutOneAreAnError(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mapped := []*projects_cla_groups.ProjectClaGroup{{ProjectSFID: "p1", FoundationSFID: "f1"}}
	pcgRepo := mock_pcg_repo.NewMockRepository(ctrl)
	pcgRepo.EXPECT().GetProjectsIdsForClaGroup(gomock.Any(), "cla-group-none").Return([]*projects_cla_groups.ProjectClaGroup{}, nil)
	pcgRepo.EXPECT().GetProjectsIdsForClaGroup(gomock.Any(), "cla-group-1").Return(mapped, nil)
	pcgRepo.EXPECT().GetProjectsIdsForClaGroup(gomock.Any(), "cla-group-down").Return(nil, errors.New("table unavailable"))
	s := &service{projectsClaGroupRepo: pcgRepo}

	_, err := s.projectMappings(context.Background(), "cla-group-none")
	require.ErrorContains(t, err, "no project mapping for CLA Group: cla-group-none")

	mappings, err := s.projectMappings(context.Background(), "cla-group-1")
	require.NoError(t, err)
	assert.Equal(t, mapped, mappings)

	_, err = s.projectMappings(context.Background(), "cla-group-down")
	require.ErrorContains(t, err, "table unavailable")
}

func TestContainedTurnsAPanicOfATaskIntoItsError(t *testing.T) {
	var eg errgroup.Group
	eg.Go(contained(logrus.Fields{}, "task one", func() error { panic("task failed") }))
	eg.Go(contained(logrus.Fields{}, "task two", func() error { return nil }))
	require.ErrorContains(t, eg.Wait(), "panic in task one: task failed")

	require.NoError(t, contained(logrus.Fields{}, "task", func() error { return nil })())
	cause := errors.New("refused")
	require.ErrorIs(t, contained(logrus.Fields{}, "task", func() error { return cause })(), cause)
}

func TestAssignCLAManagerReturnsAnErrorWhenAnAssignmentPanics(t *testing.T) {
	previousLookup, previousCreator := claManagerRoleIDLookup, claManagerRoleScopeCreator
	t.Cleanup(func() { claManagerRoleIDLookup, claManagerRoleScopeCreator = previousLookup, previousCreator })
	claManagerRoleIDLookup = func() (string, error) { return "role-id", nil }
	var mu sync.Mutex
	var attempted []string
	claManagerRoleScopeCreator = func(_ context.Context, _, _, projectSFID, _, _ string) error {
		mu.Lock()
		attempted = append(attempted, projectSFID)
		mu.Unlock()
		if projectSFID == "proj-a" {
			panic("assignment failed")
		}
		return nil
	}
	projects := []*projects_cla_groups.ProjectClaGroup{{ProjectSFID: "proj-a"}, {ProjectSFID: "proj-b"}}

	err := service{}.assignCLAManager(context.Background(), "jane@example.invalid", "jane", "company-sfid", projects)

	require.ErrorContains(t, err, "panic in assign CLA manager role: assignment failed")
	assert.ElementsMatch(t, []string{"proj-a", "proj-b"}, attempted, "the other project is still attempted")
}

// callsOneOf reports whether the code under n calls one of the named functions
func callsOneOf(n ast.Node, names ...string) bool {
	found := false
	ast.Inspect(n, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			if ident, isIdent := call.Fun.(*ast.Ident); isIdent {
				for _, name := range names {
					found = found || ident.Name == name
				}
			}
		}
		return !found
	})
	return found
}

// lfx-self-serve-ops#1659: a goroutine that a stream handler starts must not take the process down with a panic
func TestEveryGoroutineOfTheStreamHandlersIsContained(t *testing.T) {
	entries, err := os.ReadDir(".")
	require.NoError(t, err)
	fset := token.NewFileSet()
	goroutines, tasks := 0, 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		require.NoError(t, err)
		ast.Inspect(file, func(n ast.Node) bool {
			switch node := n.(type) {
			case *ast.GoStmt:
				goroutines++
				assert.Truef(t, callsOneOf(node.Call, "recoverEventHandler", "contained"), "%s starts a goroutine without a recover", fset.Position(node.Pos()))
			case *ast.CallExpr:
				method, ok := node.Fun.(*ast.SelectorExpr)
				if !ok || method.Sel.Name != "Go" || len(node.Args) != 1 {
					return true
				}
				tasks++
				task, isCall := node.Args[0].(*ast.CallExpr)
				assert.Truef(t, isCall && types.ExprString(task.Fun) == "contained", "%s starts a task without a recover", fset.Position(node.Pos()))
			}
			return true
		})
	}
	assert.GreaterOrEqual(t, goroutines, 4, "the goroutines of the package were read")
	assert.GreaterOrEqual(t, tasks, 5, "the tasks of the package were read")
}
