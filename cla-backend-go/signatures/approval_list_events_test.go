// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package signatures

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/linuxfoundation/easycla/cla-backend-go/events"
	"github.com/linuxfoundation/easycla/cla-backend-go/gen/v1/models"
	"github.com/stretchr/testify/assert"
)

// slowEventsService takes a moment per event, like the lookups of the real one, and records the overlap
type slowEventsService struct {
	events.Service
	mu       sync.Mutex
	logged   []string
	inFlight int
	maxSeen  int
}

func (s *slowEventsService) LogEventWithContext(_ context.Context, args *events.LogEventArgs) {
	s.mu.Lock()
	s.inFlight++
	if s.inFlight > s.maxSeen {
		s.maxSeen = s.inFlight
	}
	s.mu.Unlock()
	time.Sleep(20 * time.Millisecond)
	summary, _ := args.EventData.GetEventSummaryString(args)
	s.mu.Lock()
	s.inFlight--
	s.logged = append(s.logged, summary)
	s.mu.Unlock()
}

// easycla#5360: the events of one approval list update are logged several at a time, all of them before the call returns
func TestCreateEventLogEntriesLogsTheEntriesInParallel(t *testing.T) {
	var domains, emails []string
	for i := 0; i < 30; i++ {
		domains = append(domains, fmt.Sprintf("d%02d.example.invalid", i))
		emails = append(emails, fmt.Sprintf("u%02d@example.invalid", i))
	}
	eventsService := &slowEventsService{}
	svc := service{eventsService: eventsService}

	started := time.Now()
	svc.createEventLogEntries(context.Background(), &models.Company{CompanyID: "company-1", CompanyName: "Acme"},
		&models.ClaGroup{ProjectID: "cla-group-1", ProjectName: "My Project"}, &models.User{UserID: "user-1", LfUsername: "manager-lf"},
		&models.ApprovalList{AddDomainApprovalList: domains, RemoveEmailApprovalList: emails}, "project-sfid")
	took := time.Since(started)

	eventsService.mu.Lock()
	defer eventsService.mu.Unlock()
	assert.Len(t, eventsService.logged, 60, "every entry has its event when the call returns")
	assert.Zero(t, eventsService.inFlight)
	assert.Greater(t, eventsService.maxSeen, 1, "the events are not logged one after another")
	assert.LessOrEqual(t, eventsService.maxSeen, approvalListEventWorkers)
	assert.Less(t, took, 60*20*time.Millisecond/2, "60 events of 20 ms each take far less than 1.2 s")
}
