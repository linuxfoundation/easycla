// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package events

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

const (
	testUser = "john"
)

func TestCLAGroupUpdatedEventData_GetEventSummaryString(t *testing.T) {

	testCases := []struct {
		name       string
		eventData  *CLAGroupUpdatedEventData
		summaryStr string
	}{
		{
			name:       "empty",
			eventData:  &CLAGroupUpdatedEventData{},
			summaryStr: "The CLA Group was updated by the user john.",
		},
		{
			name: "only name updated",
			eventData: &CLAGroupUpdatedEventData{
				NewClaGroupName: "updatedNameValue",
			},
			summaryStr: "The CLA Group name was updated to 'updatedNameValue' by the user john.",
		},
		{
			name: "only name updated but old description still passed",
			eventData: &CLAGroupUpdatedEventData{
				NewClaGroupName:        "updatedNameValue",
				NewClaGroupDescription: "oldDescriptionValue",
				OldClaGroupDescription: "oldDescriptionValue",
			},
			summaryStr: "The CLA Group name was updated to 'updatedNameValue' by the user john.",
		},
		{
			name: "only description updated",
			eventData: &CLAGroupUpdatedEventData{
				NewClaGroupDescription: "updatedDescriptionValue",
			},
			summaryStr: "The CLA Group description was updated to 'updatedDescriptionValue' by the user john.",
		},
		{
			name: "only description updated but old name still passed",
			eventData: &CLAGroupUpdatedEventData{
				NewClaGroupDescription: "updatedDescriptionValue",
				NewClaGroupName:        "oldNameValue",
				OldClaGroupName:        "oldNameValue",
			},
			summaryStr: "The CLA Group description was updated to 'updatedDescriptionValue' by the user john.",
		},
		{
			name: "name and description updated",
			eventData: &CLAGroupUpdatedEventData{
				NewClaGroupName:        "updatedNameValue",
				NewClaGroupDescription: "updatedDescriptionValue",
			},
			summaryStr: "The CLA Group name was updated to 'updatedNameValue' and the description was updated to 'updatedDescriptionValue' by the user john.",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(tt *testing.T) {
			summary, _ := tc.eventData.GetEventSummaryString(&LogEventArgs{UserName: testUser})
			assert.Equal(tt, tc.summaryStr, summary)
		})
	}
}

func TestCLAGroupUpdatedEventData_GetEventDetailsString(t *testing.T) {
	projectID := "projectIDValue"

	testCases := []struct {
		name      string
		eventData *CLAGroupUpdatedEventData
		detailStr string
	}{
		{
			name:      "empty",
			eventData: &CLAGroupUpdatedEventData{},
			detailStr: "The CLA Group was updated by the user john.",
		},
		{
			name: "only name updated",
			eventData: &CLAGroupUpdatedEventData{
				NewClaGroupName: "updatedNameValue",
				OldClaGroupName: "oldNameValue",
			},
			detailStr: "The CLA Group name was updated to 'updatedNameValue' by the user john.",
		},
		{
			name: "only name updated but old description still passed",
			eventData: &CLAGroupUpdatedEventData{
				NewClaGroupName:        "updatedNameValue",
				OldClaGroupName:        "oldNameValue",
				NewClaGroupDescription: "oldDescriptionValue",
				OldClaGroupDescription: "oldDescriptionValue",
			},
			detailStr: "The CLA Group name was updated to 'updatedNameValue' by the user john.",
		},
		{
			name: "only description updated",
			eventData: &CLAGroupUpdatedEventData{
				NewClaGroupDescription: "updatedDescriptionValue",
				OldClaGroupDescription: "oldDescriptionValue",
			},
			detailStr: "The CLA Group description was updated to 'updatedDescriptionValue' by the user john.",
		},
		{
			name: "only description updated but old name still passed",
			eventData: &CLAGroupUpdatedEventData{
				NewClaGroupDescription: "updatedDescriptionValue",
				OldClaGroupDescription: "oldDescriptionValue",
				NewClaGroupName:        "oldNameValue",
				OldClaGroupName:        "oldNameValue",
			},
			detailStr: "The CLA Group description was updated to 'updatedDescriptionValue' by the user john.",
		},
		{
			name: "name and description updated",
			eventData: &CLAGroupUpdatedEventData{
				NewClaGroupName:        "updatedNameValue",
				OldClaGroupName:        "oldNameValue",
				NewClaGroupDescription: "updatedDescriptionValue",
				OldClaGroupDescription: "oldDescriptionValue",
			},
			detailStr: "The CLA Group name was updated to 'updatedNameValue' and the description was updated to 'updatedDescriptionValue' by the user john.",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(tt *testing.T) {
			summary, _ := tc.eventData.GetEventDetailsString(&LogEventArgs{
				UserName:  testUser,
				ProjectID: projectID,
			})
			assert.Equal(tt, tc.detailStr, summary)
		})
	}
}

func TestContactCLAManagerRequestCreatedEventData(t *testing.T) {
	eventData := &ContactCLAManagerRequestCreatedEventData{
		RequestID:   "request-1",
		RequestType: "removal",
		SignatureID: "sig-1",
		Recipients:  []string{"manager-one"},
	}
	args := &LogEventArgs{UserName: testUser, CompanyName: "Good Corp", ProjectName: "My Project"}

	details, _ := eventData.GetEventDetailsString(args)
	assert.NotContains(t, details, "with the message")
	summary, _ := eventData.GetEventSummaryString(args)
	assert.NotContains(t, summary, "with a message")

	eventData.Message = "please remove me"
	details, _ = eventData.GetEventDetailsString(args)
	assert.Contains(t, details, "with the message: please remove me", "the receipt carries the contributor message")
	summary, _ = eventData.GetEventSummaryString(args)
	assert.Contains(t, summary, "with a message")
}

func TestSignatureProjectInvalidatedEventDataSingleSignature(t *testing.T) {
	bulk := &SignatureProjectInvalidatedEventData{InvalidatedCount: 3}
	args := &LogEventArgs{UserName: testUser, ProjectName: "My Project"}

	details, containsPII := bulk.GetEventDetailsString(args)
	assert.True(t, containsPII)
	assert.Contains(t, details, "3 Signatures were invalidated (approved set to false) due to CLA Group/Project: My Project deletion")

	// the event user is the administrator; the contributor comes from the event data
	args.UserName = "Admin Display"
	single := &SignatureProjectInvalidatedEventData{
		SignatureID:      "sig-1",
		Contributor:      testUser,
		InvalidatedBy:    "admin-user",
		Reason:           "compliance",
		InvalidationNote: "per legal review",
	}
	details, containsPII = single.GetEventDetailsString(args)
	assert.True(t, containsPII)
	assert.Equal(t, "The signature sig-1 was invalidated (approved set to false) for the user john for the project My Project by the administrator admin-user, reason: compliance, note: per legal review.", details)
	summary, _ := single.GetEventSummaryString(args)
	assert.Equal(t, "the signature sig-1 was invalidated (approved set to false) for the user john for the project My Project by the administrator admin-user, reason: compliance, note: per legal review.", summary)

	// Resolving the foundation can replace ProjectName with its Salesforce name.
	args.CLAGroupName, args.ProjectName = args.ProjectName, "Parent Foundation"
	resolvedDetails, _ := single.GetEventDetailsString(args)
	resolvedSummary, _ := single.GetEventSummaryString(args)
	assert.Equal(t, details, resolvedDetails)
	assert.Equal(t, summary, resolvedSummary)

	bare := &SignatureProjectInvalidatedEventData{SignatureID: "sig-2"}
	details, _ = bare.GetEventDetailsString(&LogEventArgs{})
	assert.Equal(t, "The signature sig-2 was invalidated (approved set to false).", details)
}

func TestEventDetailsStringUsesProjectSFID(t *testing.T) {
	// covers the 16 formatters that printed args.ProjectName after the "with project SFID" label
	args := &LogEventArgs{UserName: testUser, ProjectName: "Sample Project", ProjectSFID: "proj-sfid-123"}

	testCases := []struct {
		name      string
		eventData EventData
	}{
		{name: "SignatureAutoCreateECLAUpdated", eventData: &SignatureAutoCreateECLAUpdatedEventData{}},
		{name: "GitLabOrganizationUpdated", eventData: &GitLabOrganizationUpdatedEventData{}},
		{name: "CLAManagerDeleted", eventData: &CLAManagerDeletedEventData{}},
		{name: "CLAApprovalListAddEmail", eventData: &CLAApprovalListAddEmailData{}},
		{name: "CLAApprovalListRemoveEmail", eventData: &CLAApprovalListRemoveEmailData{}},
		{name: "CLAApprovalListAddDomain", eventData: &CLAApprovalListAddDomainData{}},
		{name: "CLAApprovalListRemoveDomain", eventData: &CLAApprovalListRemoveDomainData{}},
		{name: "CLAApprovalListAddGitHubUsername", eventData: &CLAApprovalListAddGitHubUsernameData{}},
		{name: "CLAApprovalListRemoveGitHubUsername", eventData: &CLAApprovalListRemoveGitHubUsernameData{}},
		{name: "CLAApprovalListAddGitHubOrg", eventData: &CLAApprovalListAddGitHubOrgData{}},
		{name: "CLAApprovalListRemoveGitHubOrg", eventData: &CLAApprovalListRemoveGitHubOrgData{}},
		{name: "CLAApprovalListAddGitLabUsername", eventData: &CLAApprovalListAddGitLabUsernameData{}},
		{name: "CLAApprovalListRemoveGitLabUsername", eventData: &CLAApprovalListRemoveGitLabUsernameData{}},
		{name: "CLAApprovalListAddGitLabGroup", eventData: &CLAApprovalListAddGitLabGroupData{}},
		{name: "CLAApprovalListRemoveGitLabGroup", eventData: &CLAApprovalListRemoveGitLabGroupData{}},
		{name: "AssignRoleScope", eventData: &AssignRoleScopeData{}},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(tt *testing.T) {
			details, _ := tc.eventData.GetEventDetailsString(args)
			assert.Contains(tt, details, " with project SFID proj-sfid-123")
			assert.NotContains(tt, details, "with project SFID Sample Project")
		})
	}
}

func TestCompanySanctionedEventData(t *testing.T) {
	eventData := &CompanySanctionedEventData{}
	args := &LogEventArgs{CompanyName: "Flagged Corp"}

	details, containsPII := eventData.GetEventDetailsString(args)
	assert.True(t, containsPII)
	assert.Equal(t, "The company Flagged Corp was flagged as sanctioned by sanctions screening.", details)
	summary, containsPII := eventData.GetEventSummaryString(args)
	assert.True(t, containsPII)
	assert.Equal(t, "The company Flagged Corp was flagged as sanctioned by sanctions screening.", summary)
}

func TestECLAInvalidatedEventData(t *testing.T) {
	full := &ECLAInvalidatedEventData{Contributor: "jane", CompanyName: "Acme Inc", CLAGroupName: "Acme CLA", InvalidatedBy: "michal", Reason: "left the company", InvalidationNote: "ticket 42"}
	details, pii := full.GetEventDetailsString(&LogEventArgs{})
	assert.True(t, pii)
	assert.Equal(t, "The acknowledgment of jane for Acme Inc was invalidated for the CLA Group Acme CLA by the CLA Manager michal, reason: left the company, note: ticket 42.", details)
	summary, _ := full.GetEventSummaryString(&LogEventArgs{})
	assert.Equal(t, "the acknowledgment of jane for Acme Inc was invalidated for the CLA Group Acme CLA by the CLA Manager michal, reason: left the company, note: ticket 42.", summary)
	bare := &ECLAInvalidatedEventData{Contributor: "jane", CompanyName: "Acme Inc", CLAGroupName: "Acme CLA", InvalidatedBy: "michal"}
	details, _ = bare.GetEventDetailsString(&LogEventArgs{})
	assert.Equal(t, "The acknowledgment of jane for Acme Inc was invalidated for the CLA Group Acme CLA by the CLA Manager michal.", details)
	// the resolved event user (display name) wins over the raw login, matching the BY column
	details, _ = bare.GetEventDetailsString(&LogEventArgs{UserName: "Michal Lehotsky"})
	assert.Equal(t, "The acknowledgment of jane for Acme Inc was invalidated for the CLA Group Acme CLA by the CLA Manager Michal Lehotsky.", details)
	summary, _ = bare.GetEventSummaryString(&LogEventArgs{UserName: "Michal Lehotsky"})
	assert.Equal(t, "the acknowledgment of jane for Acme Inc was invalidated for the CLA Group Acme CLA by the CLA Manager Michal Lehotsky.", summary)
	details, _ = bare.GetEventDetailsString(nil)
	assert.Equal(t, "The acknowledgment of jane for Acme Inc was invalidated for the CLA Group Acme CLA by the CLA Manager michal.", details)
}
