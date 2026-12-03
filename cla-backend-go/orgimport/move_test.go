// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package orgimport

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseMappingMoveRows(t *testing.T) {
	m, err := ParseMapping(strings.NewReader("old_id,new_id,action,approved\n" + liveSFID + "," + targetSFID + ",move,true\n" + deadSFID + "," + targetSFID + ",move,false\n" + lfID + "," + targetSFID2 + ",matched,true\n"))
	require.NoError(t, err)
	id, action, reason := m.Resolve(liveSFID)
	assert.Equal(t, targetSFID, id)
	assert.Equal(t, ActionMove, action)
	assert.Empty(t, reason)
	assert.True(t, m.Moves(liveSFID))
	_, action, reason = m.Resolve(deadSFID)
	assert.Equal(t, ActionMove, action)
	assert.Equal(t, "mapping_not_approved", reason)
	assert.False(t, m.Moves(deadSFID), "a move row that is not approved moves nothing")
	assert.False(t, m.Moves(lfID), "a matched row is not a move")
	assert.False(t, m.Moves("unknown"))
	assert.False(t, (*Mapping)(nil).Moves(liveSFID))
	assert.Equal(t, 2, m.Targets[targetSFID])

	m, err = ParseMapping(strings.NewReader("old_id,new_id,action,approved\n" + liveSFID + "," + liveSFID[:15] + ",move,true\n"))
	require.NoError(t, err)
	_, _, reason = m.Resolve(liveSFID)
	assert.Equal(t, ReasonMappingSameID, reason)
	assert.False(t, m.Moves(liveSFID))

	for _, bad := range []string{
		"old_id,new_id,action,approved\n" + liveSFID + ",,move,true",
		"old_id,new_id,action,approved\n" + liveSFID + ",not-an-sfid,move,true",
	} {
		_, err = ParseMapping(strings.NewReader(bad))
		assert.Error(t, err, bad)
	}
}

// An approved move row rewrites a company off an Account that is live in Salesforce.
func TestLiveAccountWithApprovedMoveRowIsRewritten(t *testing.T) {
	fx := newFixture()
	fx.company("c-dup", "Lambda", "", liveSFID, "cg-1")
	fx.platform.sfAccounts[liveSFID] = true
	fx.platform.sfAccounts[targetSFID] = true
	fx.platform.orgs[liveSFID] = &Org{ID: liveSFID, Name: "Lambda", Website: "https://lambda.example"}
	fx.platform.orgs[targetSFID] = &Org{ID: targetSFID, Name: "Lambda Labs Inc"}
	fx.platform.addGrant(liveSFID, "alice", "role-cla-manager", "")
	dir := t.TempDir()
	mapping := writeMapping(t, dir, liveSFID+","+targetSFID+",move,true")
	opts := Options{Stage: "dev", Apply: true, Mapping: mapping, State: filepath.Join(dir, "state.jsonl"), Routes: []Route{RouteRewrite}}

	plan, err := BuildPlan(context.Background(), fx.deps(), opts)
	require.NoError(t, err)
	g := groupByKey(plan.Groups, liveSFID)
	require.NotNil(t, g)
	assert.Equal(t, LiveLive, g.Live)
	assert.Equal(t, RouteRewrite, g.Route)
	assert.Equal(t, targetSFID, g.NewID)
	assert.Equal(t, ActionMove, g.Action)
	assert.Empty(t, g.ManualReason)
	require.Len(t, plan.Rewrite, 1)
	assert.Empty(t, plan.Register)

	sum, err := Execute(context.Background(), fx.deps(), opts, plan)
	require.NoError(t, err)
	assert.Equal(t, 1, sum.Rewritten)
	assert.Zero(t, sum.Registered)
	assert.Zero(t, sum.Failed)
	assert.Equal(t, []string{"c-dup:" + liveSFID + "->" + targetSFID}, fx.companies.updates)
	assert.Equal(t, targetSFID, fx.companies.rows["c-dup"].CompanyExternalID)
	assert.Equal(t, liveSFID, fx.companies.rows["c-dup"].PreviousCompanyExternalID)
	assert.Len(t, mustListOrgGrants(t, fx, targetSFID), 1)
	assert.Empty(t, mustListOrgGrants(t, fx, liveSFID))
	assert.Equal(t, []string{targetSFID}, fx.platform.registered, "the old id is not registered again")
}

// Only an approved move row takes a company off a live Account: every other row leaves it on the register route.
func TestLiveAccountWithoutAnApprovedMoveRowIsRegistered(t *testing.T) {
	for name, row := range map[string]string{
		"matched row":               liveSFID + "," + targetSFID + ",matched,true",
		"created row":               liveSFID + "," + targetSFID + ",created,true",
		"move row, not approved":    liveSFID + "," + targetSFID + ",move,false",
		"move row onto itself":      liveSFID + "," + liveSFID[:15] + ",move,true",
		"row of another old id":     deadSFID + "," + targetSFID + ",move,true",
		"no mapping row for the id": "",
	} {
		t.Run(name, func(t *testing.T) {
			fx := newFixture()
			fx.company("c-live", "Live Corp", "", liveSFID, "cg-1")
			fx.platform.sfAccounts[liveSFID] = true
			fx.platform.sfAccounts[targetSFID] = true
			var rows []string
			if row != "" {
				rows = append(rows, row)
			}
			mapping := writeMapping(t, t.TempDir(), rows...)

			plan, err := BuildPlan(context.Background(), fx.deps(), Options{Mapping: mapping})
			require.NoError(t, err)
			g := groupByKey(plan.Groups, liveSFID)
			require.NotNil(t, g)
			assert.Equal(t, LiveLive, g.Live)
			assert.Equal(t, RouteRegister, g.Route)
			assert.Empty(t, g.NewID)
			assert.Empty(t, g.ManualReason)
			assert.Empty(t, plan.Rewrite)
			require.Len(t, plan.Register, 1)
		})
	}
}

// runIngestAt plans and executes one run whose journal records carry the time at.
func runIngestAt(t *testing.T, fx *fixture, opts Options, at time.Time) (Summary, error) {
	t.Helper()
	fx.out.Reset()
	deps := fx.deps()
	deps.Now = func() time.Time { return at }
	plan, err := BuildPlan(context.Background(), deps, opts)
	require.NoError(t, err)
	return Execute(context.Background(), deps, opts, plan)
}

func moveFixture(company, external string) *fixture {
	fx := newFixture()
	fx.company(company, "Lambda", "", external, "cg-1")
	fx.platform.sfAccounts[liveSFID] = true
	fx.platform.sfAccounts[targetSFID] = true
	fx.platform.orgs[liveSFID] = &Org{ID: liveSFID, Name: "Lambda"}
	fx.platform.orgs[targetSFID] = &Org{ID: targetSFID, Name: "Lambda Labs Inc"}
	return fx
}

// A move off the Account an earlier rewrite of the journal landed on: that rewrite's recheck follows the company
// instead of failing, and re-keys its stragglers to where the company is now.
func TestMoveAfterAnEarlierRewriteKeepsTheJournalUsable(t *testing.T) {
	fx := moveFixture("c-x", lfID)
	fx.platform.addGrant(lfID, "alice", "role-cla-manager", "")
	dir := t.TempDir()
	opts := Options{Stage: "dev", Apply: true, State: filepath.Join(dir, "state.jsonl"), Routes: []Route{RouteRewrite}}
	start := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)

	opts.Mapping = writeMapping(t, dir, lfID+","+liveSFID+",matched,true")
	sum, err := runIngestAt(t, fx, opts, start)
	require.NoError(t, err)
	assert.Equal(t, 1, sum.Rewritten)
	assert.Equal(t, liveSFID, fx.companies.rows["c-x"].CompanyExternalID)

	fx.events.sfidByEvent["late"] = lfID
	opts.Mapping = writeMapping(t, dir, lfID+","+liveSFID+",matched,true", liveSFID+","+targetSFID+",move,true")
	sum, err = runIngestAt(t, fx, opts, start.Add(24*time.Hour))
	require.NoError(t, err)
	assert.Equal(t, 1, sum.Rewritten)
	assert.Zero(t, sum.Failed)
	assert.Equal(t, targetSFID, fx.companies.rows["c-x"].CompanyExternalID)
	assert.Len(t, mustListOrgGrants(t, fx, targetSFID), 1)
	assert.NotContains(t, fx.out.String(), "FAILED events recheck")
	assert.Equal(t, lfID, fx.events.sfidByEvent["late"], "the run that moves the company on leaves the earlier rewrite to the next run")

	fx.events.sfidByEvent["later"] = lfID
	sum, err = runIngestAt(t, fx, opts, start.Add(48*time.Hour))
	require.NoError(t, err)
	assert.Zero(t, sum.Rewritten)
	assert.Zero(t, sum.Failed)
	assert.Equal(t, targetSFID, fx.events.sfidByEvent["late"], "the stragglers of the first id follow the company")
	assert.Equal(t, targetSFID, fx.events.sfidByEvent["later"])
	assert.Contains(t, fx.out.String(), "events recheck "+lfID+" -> "+targetSFID+": 2 listed, 2 re-keyed\n")
	assert.NotContains(t, fx.out.String(), "FAILED events recheck")
}

// A move that was interrupted before its rows were rewritten is resumed from the journal: the earlier rewrite that
// landed on its Account is not re-checked against the stale inventory of that run.
func TestResumedMoveAfterAnEarlierRewriteDoesNotFailItsRecheck(t *testing.T) {
	fx := moveFixture("c-x", liveSFID)
	fx.platform.addGrant(liveSFID, "alice", "role-cla-manager", "")
	fx.events.sfidByEvent["late"] = lfID
	dir := t.TempDir()
	statePath := filepath.Join(dir, "state.jsonl")
	start := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	st, err := LoadState(statePath)
	require.NoError(t, err)
	require.NoError(t, st.Append(StateRecord{OldID: lfID, NewID: liveSFID, CompanyIDs: []string{"c-x"}, Step: StepDone, Status: statusOK}, start))
	require.NoError(t, st.Append(StateRecord{OldID: liveSFID, NewID: targetSFID, CompanyIDs: []string{"c-x"}, Step: StepGrants, Status: statusOK}, start.Add(24*time.Hour)))
	opts := Options{Stage: "dev", Apply: true, State: statePath, Routes: []Route{RouteRewrite},
		Mapping: writeMapping(t, dir, lfID+","+liveSFID+",matched,true", liveSFID+","+targetSFID+",move,true")}

	sum, err := runIngestAt(t, fx, opts, start.Add(25*time.Hour))
	require.NoError(t, err)
	assert.Equal(t, 1, sum.Rewritten)
	assert.Zero(t, sum.Failed)
	assert.Equal(t, targetSFID, fx.companies.rows["c-x"].CompanyExternalID)
	assert.NotContains(t, fx.out.String(), "FAILED events recheck")
	assert.Equal(t, lfID, fx.events.sfidByEvent["late"])

	sum, err = runIngestAt(t, fx, opts, start.Add(48*time.Hour))
	require.NoError(t, err)
	assert.Zero(t, sum.Failed)
	assert.Equal(t, targetSFID, fx.events.sfidByEvent["late"])
	assert.NotContains(t, fx.out.String(), "FAILED events recheck")
}

// A move cannot run in the plan that rewrites another group onto the Account it leaves: it waits for the next run
// and then carries both companies.
func TestMoveChainedBehindAnotherRewriteIsStopped(t *testing.T) {
	fx := moveFixture("c-b", liveSFID)
	fx.company("c-a", "Lambda Research", "", lfID, "cg-1")
	fx.platform.addGrant(lfID, "alice", "role-cla-manager", "")
	dir := t.TempDir()
	opts := Options{Stage: "dev", Apply: true, State: filepath.Join(dir, "state.jsonl"), Routes: []Route{RouteRewrite},
		Mapping:   writeMapping(t, dir, lfID+","+liveSFID+",matched,true", liveSFID+","+targetSFID+",move,true"),
		Decisions: writeDecisions(t, dir, "collapse,"+lfID+","+liveSFID+",michal,same legal entity")}
	start := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)

	plan, err := BuildPlan(context.Background(), fx.deps(), opts)
	require.NoError(t, err)
	first, move := groupByKey(plan.Groups, lfID), groupByKey(plan.Groups, liveSFID)
	require.NotNil(t, first)
	require.NotNil(t, move)
	assert.Equal(t, RouteRewrite, first.Route)
	assert.Empty(t, first.ManualReason)
	assert.Equal(t, RouteManual, move.Route)
	assert.Equal(t, ReasonMoveChain, move.ManualReason)
	require.Len(t, plan.Rewrite, 1)
	assert.Equal(t, lfID, plan.Rewrite[0].OldID)

	sum, err := runIngestAt(t, fx, opts, start)
	require.NoError(t, err)
	assert.Equal(t, 1, sum.Rewritten)
	assert.Equal(t, 1, sum.Manual)
	assert.Equal(t, liveSFID, fx.companies.rows["c-a"].CompanyExternalID)
	assert.Equal(t, liveSFID, fx.companies.rows["c-b"].CompanyExternalID)
	assert.Len(t, mustListOrgGrants(t, fx, liveSFID), 1)

	sum, err = runIngestAt(t, fx, opts, start.Add(24*time.Hour))
	require.NoError(t, err)
	assert.Equal(t, 1, sum.Rewritten)
	assert.Zero(t, sum.Failed)
	assert.Equal(t, targetSFID, fx.companies.rows["c-a"].CompanyExternalID)
	assert.Equal(t, targetSFID, fx.companies.rows["c-b"].CompanyExternalID)
	assert.Len(t, mustListOrgGrants(t, fx, targetSFID), 1, "the grants follow the rows")
	assert.Empty(t, mustListOrgGrants(t, fx, liveSFID))
}

// A move can be taken back by a move the other way, and made again: the journal of the first move does not hide the Account.
func TestMoveBackAndAgain(t *testing.T) {
	fx := moveFixture("c-dup", liveSFID)
	dir := t.TempDir()
	opts := Options{Stage: "dev", Apply: true, State: filepath.Join(dir, "state.jsonl"), Routes: []Route{RouteRewrite}}
	start := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	there, back := liveSFID+","+targetSFID+",move,true", targetSFID+","+liveSFID+",move,true"

	for i, step := range []struct{ row, want string }{{there, targetSFID}, {back, liveSFID}, {there, targetSFID}} {
		opts.Mapping = writeMapping(t, dir, step.row)
		sum, err := runIngestAt(t, fx, opts, start.Add(time.Duration(i)*24*time.Hour))
		require.NoError(t, err)
		assert.Equal(t, 1, sum.Rewritten, "run %d", i)
		assert.Zero(t, sum.Failed, "run %d", i)
		assert.Equal(t, step.want, fx.companies.rows["c-dup"].CompanyExternalID, "run %d", i)
		assert.NotContains(t, fx.out.String(), "FAILED events recheck", "run %d", i)
	}

	opts.Mapping = writeMapping(t, dir)
	sum, err := runIngestAt(t, fx, opts, start.Add(72*time.Hour))
	require.NoError(t, err)
	assert.Zero(t, sum.Rewritten)
	assert.Zero(t, sum.Failed)
	assert.NotContains(t, fx.out.String(), "FAILED events recheck")
}
