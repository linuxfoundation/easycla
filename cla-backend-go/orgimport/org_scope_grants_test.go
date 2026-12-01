// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package orgimport

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const thirdSFID = "0014100000ThirdOrg"

func TestRewriteMovesOrganizationScopeGrants(t *testing.T) {
	fx, mapping, statePath := rewriteFixture(t)
	fx.platform.oneOrg = true
	fx.platform.addGrant(lfID, "frank", "role-company-admin", "")
	fx.platform.addGrant(lfID, "frank", "role-contact", "")
	fx.platform.addGrant(lfID, "heidi", "role-contact", "")
	fx.platform.addGrant(thirdSFID, "heidi", "role-contact", "")
	frankAdmin, heidiContact := grantIDOf(t, fx, lfID, "frank", "company-admin"), grantIDOf(t, fx, lfID, "heidi", "contact")
	heidiElsewhere := grantIDOf(t, fx, thirdSFID, "heidi", "contact")
	opts := Options{Stage: "dev", Apply: true, Mapping: mapping, State: statePath, Routes: []Route{RouteRewrite}, OutDir: t.TempDir()}
	plan, err := BuildPlan(context.Background(), fx.deps(), opts)
	require.NoError(t, err)

	sum, err := Execute(context.Background(), fx.deps(), opts, plan)

	require.NoError(t, err)
	assert.Equal(t, 1, sum.Rewritten)
	assert.Zero(t, sum.Failed)
	assert.Equal(t, []string{
		"alice:cla-manager:" + targetSFID,
		"bob:cla-manager:proj-1|" + targetSFID,
		"carol:cla-signatory:" + targetSFID,
		"frank:contact:" + targetSFID,
	}, targetGrants(t, fx), "an organization scope grant reaches the Account once the user holds none on the old id")
	assert.Empty(t, mustListOrgGrants(t, fx, lfID))
	assert.Equal(t, heidiElsewhere, grantIDOf(t, fx, thirdSFID, "heidi", "contact"), "the grant in another organization is not touched")
	assert.ElementsMatch(t, [][]string{
		{lfID, targetSFID, "frank", "company-admin", objectTypeOrganization, lfID},
		{lfID, targetSFID, "heidi", "contact", objectTypeOrganization, lfID},
	}, droppedReport(t, opts.OutDir)[1:], "a user who holds an organization role in another organization keeps that one")
	assert.Contains(t, fx.out.String(), "grant deleted without a copy "+lfID+" -> "+targetSFID+": company-admin grant "+frankAdmin+" on "+lfID)
	assert.Contains(t, fx.out.String(), "grant deleted without a copy "+lfID+" -> "+targetSFID+": contact grant "+heidiContact+" on "+lfID)
	journal, err := os.ReadFile(filepath.Clean(statePath))
	require.NoError(t, err)
	for _, user := range []string{"frank", "heidi", "carol"} {
		assert.NotContains(t, string(journal), user)
		assert.NotContains(t, fx.out.String(), user)
	}
}

func TestRewriteRestoresAnOrganizationScopeGrantWhenItsMoveFails(t *testing.T) {
	fx, mapping, statePath := rewriteFixture(t)
	const user = "frank"
	fx.platform.oneOrg = true
	fx.platform.addGrant(lfID, user, "role-contact", "")
	fx.platform.addGrant(lfID, "grace", "role-contact", "")
	failures := 0
	fx.platform.createHook = func(username, orgID, objectType string) error {
		if username != user || orgID != targetSFID {
			return nil
		}
		for _, g := range fx.platform.grants[lfID] {
			if g.Username == user {
				return nil
			}
		}
		failures++
		return errors.New("org-service down")
	}
	opts := Options{Stage: "dev", Apply: true, Mapping: mapping, State: statePath, Routes: []Route{RouteRewrite}, OutDir: t.TempDir()}
	plan, err := BuildPlan(context.Background(), fx.deps(), opts)
	require.NoError(t, err)

	sum, err := Execute(context.Background(), fx.deps(), opts, plan)

	require.Error(t, err)
	assert.Equal(t, 1, sum.Failed)
	assert.Equal(t, 1, failures)
	var restored []string
	for _, g := range mustListOrgGrants(t, fx, lfID) {
		restored = append(restored, g.Username+":"+g.RoleName)
	}
	assert.ElementsMatch(t, []string{user + ":contact", "grace:contact"}, restored, "every grant that waited for its move is back on the old id, so the next run finds it")
	assert.NotContains(t, targetGrants(t, fx), user+":contact:"+targetSFID)
	assert.NotContains(t, targetGrants(t, fx), "grace:contact:"+targetSFID)

	fx.platform.createHook = nil
	plan, err = BuildPlan(context.Background(), fx.deps(), opts)
	require.NoError(t, err)
	sum, err = Execute(context.Background(), fx.deps(), opts, plan)

	require.NoError(t, err)
	assert.Equal(t, 1, sum.Rewritten)
	assert.Contains(t, targetGrants(t, fx), user+":contact:"+targetSFID)
	assert.Contains(t, targetGrants(t, fx), "grace:contact:"+targetSFID)
	assert.Empty(t, mustListOrgGrants(t, fx, lfID))
	assert.Empty(t, droppedReport(t, opts.OutDir)[1:], "a grant that was restored and then moved is not reported as dropped")
}

func TestRewriteRestoresHeldGrantsWhenALaterDeleteFails(t *testing.T) {
	fx, mapping, statePath := rewriteFixture(t)
	fx.platform.oneOrg = true
	fx.platform.addGrant(lfID, "frank", "role-contact", "")
	fx.platform.addGrant(lfID, "heidi", "role-cla-manager", "proj-1")
	moved, last := grantIDOf(t, fx, lfID, "frank", "contact"), grantIDOf(t, fx, lfID, "heidi", "cla-manager")
	require.Less(t, moved, last, "the cleanup deletes in grant id order")
	fx.platform.deleteHook = func(grantID string) error {
		if grantID == last {
			return errors.New("org-service down")
		}
		return nil
	}
	opts := Options{Stage: "dev", Apply: true, Mapping: mapping, State: statePath, Routes: []Route{RouteRewrite}, OutDir: t.TempDir()}
	plan, err := BuildPlan(context.Background(), fx.deps(), opts)
	require.NoError(t, err)

	sum, err := Execute(context.Background(), fx.deps(), opts, plan)

	require.Error(t, err)
	assert.Equal(t, 1, sum.Failed)
	var left []string
	for _, g := range mustListOrgGrants(t, fx, lfID) {
		left = append(left, g.Username+":"+g.RoleName)
	}
	assert.Contains(t, left, "frank:contact", "the grant deleted for its move is back on the old id")
	assert.Contains(t, left, "heidi:cla-manager")
	assert.NotContains(t, targetGrants(t, fx), "frank:contact:"+targetSFID)

	fx.platform.deleteHook = nil
	plan, err = BuildPlan(context.Background(), fx.deps(), opts)
	require.NoError(t, err)
	sum, err = Execute(context.Background(), fx.deps(), opts, plan)

	require.NoError(t, err)
	assert.Equal(t, 1, sum.Rewritten)
	assert.Contains(t, targetGrants(t, fx), "frank:contact:"+targetSFID)
	assert.Empty(t, mustListOrgGrants(t, fx, lfID))
	assert.Empty(t, droppedReport(t, opts.OutDir)[1:])
}

func TestRewriteRestoresAMovingGrantWhoseDeleteAnswerIsLost(t *testing.T) {
	fx, mapping, statePath := rewriteFixture(t)
	fx.platform.oneOrg = true
	fx.platform.addGrant(lfID, "frank", "role-contact", "")
	fx.platform.lostDelete = grantIDOf(t, fx, lfID, "frank", "contact")
	opts := Options{Stage: "dev", Apply: true, Mapping: mapping, State: statePath, Routes: []Route{RouteRewrite}, OutDir: t.TempDir()}
	plan, err := BuildPlan(context.Background(), fx.deps(), opts)
	require.NoError(t, err)

	sum, err := Execute(context.Background(), fx.deps(), opts, plan)

	require.Error(t, err)
	assert.Equal(t, 1, sum.Failed)
	var left []string
	for _, g := range mustListOrgGrants(t, fx, lfID) {
		left = append(left, g.Username+":"+g.RoleName)
	}
	assert.Contains(t, left, "frank:contact", "the grant was deleted although the call failed, so it is put back on the old id")
	assert.NotContains(t, targetGrants(t, fx), "frank:contact:"+targetSFID)

	fx.platform.lostDelete = ""
	plan, err = BuildPlan(context.Background(), fx.deps(), opts)
	require.NoError(t, err)
	sum, err = Execute(context.Background(), fx.deps(), opts, plan)

	require.NoError(t, err)
	assert.Equal(t, 1, sum.Rewritten)
	assert.Contains(t, targetGrants(t, fx), "frank:contact:"+targetSFID)
	assert.Empty(t, mustListOrgGrants(t, fx, lfID))
	assert.Empty(t, droppedReport(t, opts.OutDir)[1:])
}

func TestRewriteReportsTheGrantsOfAUserWhoIsGoneFromThePlatform(t *testing.T) {
	fx, mapping, statePath := rewriteFixture(t)
	fx.platform.addGrant(lfID, "gone", "role-cla-manager", "proj-1")
	fx.platform.addGrant(lfID, "gone", "role-contact", "")
	fx.platform.createHook = func(username, _, _ string) error {
		if username == "gone" {
			return errors.New("[POST /v1/orgs/{salesforceID}/scopes][400] createOrgUsrRoleScopesBadRequest  &{Code:400 Message:organization-service - user does not exist on platform, please invite the user via ACS invite endpoint}")
		}
		return nil
	}
	opts := Options{Stage: "dev", Apply: true, Mapping: mapping, State: statePath, Routes: []Route{RouteRewrite}, OutDir: t.TempDir()}
	plan, err := BuildPlan(context.Background(), fx.deps(), opts)
	require.NoError(t, err)

	sum, err := Execute(context.Background(), fx.deps(), opts, plan)

	require.NoError(t, err)
	assert.Equal(t, 1, sum.Rewritten)
	assert.Zero(t, sum.Failed, "one user who is gone does not stop the organization")
	assert.Empty(t, mustListOrgGrants(t, fx, lfID))
	for _, grant := range targetGrants(t, fx) {
		assert.NotContains(t, grant, "gone:")
	}
	assert.ElementsMatch(t, [][]string{
		{lfID, targetSFID, "gone", "cla-manager", objectTypeProjectOrganization, "proj-1|" + lfID},
		{lfID, targetSFID, "gone", "contact", objectTypeOrganization, lfID},
	}, droppedReport(t, opts.OutDir)[1:], "both grants of that user are reported")
}

// prod create pilot, 2026-11-30: ACS answers this only after the old grant is removed; before that it answers that the user is held elsewhere
func TestRewriteReportsAnOrganizationGrantOfAUserWithoutACorporateEmail(t *testing.T) {
	fx, mapping, statePath := rewriteFixture(t)
	const user = "nomail"
	fx.platform.oneOrg = true
	fx.platform.addGrant(lfID, user, "role-contact", "")
	fx.platform.createHook = func(username, _, objectType string) error {
		if username != user || objectType != objectTypeOrganization {
			return nil
		}
		for _, grant := range fx.platform.grants[lfID] {
			if grant.Username == user && grant.ObjectTypeName == objectTypeOrganization {
				return nil
			}
		}
		return errors.New("[POST /v1/orgs/{salesforceID}/scopes][400] createOrgUsrRoleScopesBadRequest  &{Code:400 Message:organization-service - acs - user does not have valid corporate email XRequestID:efbc51f3}")
	}
	opts := Options{Stage: "dev", Apply: true, Mapping: mapping, State: statePath, Routes: []Route{RouteRewrite}, OutDir: t.TempDir()}
	plan, err := BuildPlan(context.Background(), fx.deps(), opts)
	require.NoError(t, err)

	sum, err := Execute(context.Background(), fx.deps(), opts, plan)

	require.NoError(t, err)
	assert.Equal(t, 1, sum.Rewritten)
	assert.Zero(t, sum.Failed, "a grant that the platform refuses for good does not stop the organization")
	assert.Empty(t, mustListOrgGrants(t, fx, lfID))
	for _, grant := range targetGrants(t, fx) {
		assert.NotContains(t, grant, user+":")
	}
	assert.Contains(t, droppedReport(t, opts.OutDir)[1:], []string{lfID, targetSFID, user, "contact", objectTypeOrganization, lfID})
}

func TestRewriteReportsALateUncopiedGrantWhoseDeleteAnswerIsLost(t *testing.T) {
	fx, mapping, statePath := rewriteFixture(t)
	added := false
	fx.platform.listHook = func(orgID string) {
		journal, readErr := os.ReadFile(filepath.Clean(statePath))
		if readErr != nil || orgID != lfID || added || !strings.Contains(string(journal), StepEvents) {
			return
		}
		added = true
		fx.platform.addGrantLocked(lfID, "frank", "role-company-admin", "")
		for _, g := range fx.platform.grants[lfID] {
			if g.Username == "frank" {
				fx.platform.lostDelete = g.GrantID
			}
		}
	}
	opts := Options{Stage: "dev", Apply: true, Mapping: mapping, State: statePath, Routes: []Route{RouteRewrite}, OutDir: t.TempDir()}
	plan, err := BuildPlan(context.Background(), fx.deps(), opts)
	require.NoError(t, err)

	sum, err := Execute(context.Background(), fx.deps(), opts, plan)

	require.Error(t, err)
	assert.Equal(t, 1, sum.Failed)
	require.True(t, added, "the grant appeared after the copy step")

	fx.platform.listHook, fx.platform.lostDelete = nil, ""
	plan, err = BuildPlan(context.Background(), fx.deps(), opts)
	require.NoError(t, err)
	sum, err = Execute(context.Background(), fx.deps(), opts, plan)

	require.NoError(t, err)
	assert.Equal(t, 1, sum.Rewritten)
	report := droppedReport(t, opts.OutDir)[1:]
	require.Len(t, report, 1, "the grant that was deleted although the call failed is still reported")
	assert.Equal(t, "company-admin", report[0][3])
}

func TestDroppedGrantsReportTellsWhyAGrantWasNotCopied(t *testing.T) {
	fx, mapping, statePath := rewriteFixture(t)
	const user = "nomail"
	fx.platform.oneOrg = true
	fx.platform.addGrant(lfID, user, "role-contact", "")
	fx.platform.addGrant(lfID, "grace", "role-company-admin", "")
	fx.platform.createHook = func(username, _, objectType string) error {
		if username != user || objectType != objectTypeOrganization {
			return nil
		}
		for _, grant := range fx.platform.grants[lfID] {
			if grant.Username == user && grant.ObjectTypeName == objectTypeOrganization {
				return nil
			}
		}
		return errors.New("[POST /v1/orgs/{salesforceID}/scopes][400] createOrgUsrRoleScopesBadRequest  &{Code:400 Message:organization-service - acs - user does not have valid corporate email XRequestID:efbc51f3}")
	}
	opts := Options{Stage: "dev", Apply: true, Mapping: mapping, State: statePath, Routes: []Route{RouteRewrite}, OutDir: t.TempDir()}
	plan, err := BuildPlan(context.Background(), fx.deps(), opts)
	require.NoError(t, err)

	sum, err := Execute(context.Background(), fx.deps(), opts, plan)

	require.NoError(t, err)
	assert.Equal(t, 1, sum.Rewritten)
	rows := readCSV(t, filepath.Join(opts.OutDir, "dropped_grants.csv"))
	reasons := map[string]string{}
	for _, row := range rows[1:] {
		reasons[row[2]+":"+row[3]] = row[len(row)-1]
	}
	assert.Equal(t, map[string]string{user + ":contact": reasonRefused, "grace:company-admin": reasonNotEasyCLA}, reasons)
	assert.Empty(t, dropReason(""), "a journal row without a role name gets no guessed reason")
}

func TestDroppedGrantsReportKeepsTheUserOfAGrantLostByAFailedGroup(t *testing.T) {
	fx, mapping, statePath := rewriteFixture(t)
	const user = "frank"
	fx.platform.oneOrg = true
	fx.platform.addGrant(lfID, user, "role-contact", "")
	grantID := grantIDOf(t, fx, lfID, user, "contact")
	fx.platform.createHook = func(username, _, _ string) error {
		if username != user {
			return nil
		}
		for _, g := range fx.platform.grants[lfID] {
			if g.Username == user {
				return nil
			}
		}
		return errors.New("org-service down")
	}
	opts := Options{Stage: "dev", Apply: true, Mapping: mapping, State: statePath, Routes: []Route{RouteRewrite}, OutDir: t.TempDir()}
	plan, err := BuildPlan(context.Background(), fx.deps(), opts)
	require.NoError(t, err)

	sum, err := Execute(context.Background(), fx.deps(), opts, plan)

	require.Error(t, err)
	assert.Equal(t, 1, sum.Failed)
	for _, g := range mustListOrgGrants(t, fx, lfID) {
		require.NotEqual(t, user, g.Username, "the move failed and the grant could not be put back")
	}
	lostRows := func() (rows [][]string) {
		for _, row := range readCSV(t, filepath.Join(opts.OutDir, "dropped_grants.csv"))[1:] {
			if row[6] == grantID {
				rows = append(rows, row)
			}
		}
		return rows
	}
	assert.Equal(t, [][]string{{lfID, targetSFID, user, "contact", objectTypeOrganization, lfID, grantID, reasonLost}}, lostRows())
	journal, err := os.ReadFile(filepath.Clean(statePath))
	require.NoError(t, err)
	assert.NotContains(t, string(journal), user)
	assert.NotContains(t, fx.out.String(), user)

	fx.platform.createHook = nil
	plan, err = BuildPlan(context.Background(), fx.deps(), opts)
	require.NoError(t, err)
	sum, err = Execute(context.Background(), fx.deps(), opts, plan)

	require.NoError(t, err)
	assert.Equal(t, 1, sum.Rewritten)
	assert.Equal(t, [][]string{{lfID, targetSFID, "", "contact", objectTypeOrganization, lfID, grantID, reasonLost}}, lostRows(),
		"the resumed run reports the grant once, by grant id, with the reason the journal kept")
}
