# Milestone 5 — EasyCLA API as an LFX v2 service: Kubernetes, Heimdall and OpenFGA, Postgres

**Status**: Proposal (2026-12-15), not approved | **Depends on**: nothing to start; the cutover needs the Corporate CLA Console and the PCC EasyCLA module switched off | **Retires**: the Lambda and API Gateway stacks, the `/v1` to `/v4` API, the DynamoDB tables, the ACS CLA roles | **Effort**: XL
**Spec**: [spec.md](spec.md) | **Overview**: [00-overview-fable.md](00-overview-fable.md)

> This replaces the 2026-07 "Not planned" design option. The facts below were checked on 2026-12-15 in `easycla`, `easycla-contributor-console`, `lfx-gateway`, `lfx-v2-helm`, `lfx-v2-argocd`, `auth0-terraform`, and in the two finished rewrites, `lfx-crowdfunding` and `lfx-mentorship`.

## Goal

EasyCLA runs like every other LFX v2 service: on the Kubernetes cluster, behind the `lfx-api` gateway, with Heimdall and OpenFGA deciding who may do what, and with its data in Postgres. The old stacks are switched off.

The target is **the same behaviour**. Contributors, companies and project teams see the same screens and the same rules. No new feature is part of M5.

## Approach

Three choices shape the plan.

1. **One new service, with the logic carried over.** A new Go service built from the platform template, as Mentorship and Crowdfunding were. The PR check, the signing flow and the approval rules are moved from `cla-backend-go` with their tests, not written again. The service offers only the routes today's callers use, not the about 290 routes of the three API generations.
   *Why:* Heimdall needs the object ID in the URL and one permission check per route, and no permission checks inside the service. Every handler changes either way.

2. **Postgres from the start.** The data moves in the same milestone, not in a later one.
   *Why:* the cluster and the DynamoDB tables are in different AWS regions ([architecture proposal](../../docs/easycla-ss-migration/architecture-proposal.md)), six Lambdas hang off DynamoDB streams, and the data layer is then rewritten once instead of twice. The data set is small.

3. **One cutover, prepared by a shadow run.** The old system stays untouched and live until the cutover. Before it, the new service runs in production without users, on freshly imported data, and its answers are compared with the old system's.
   *Why:* all flows share the same data. Moving one caller at a time would need two databases kept in sync.

```mermaid
flowchart LR
    SS["Self Serve server"] --> GW
    CC["Contributor Console"] --> GW
    GE["Gerrit login check<br/>(Auth0)"] --> GW
    EXT["GitHub, GitLab, DocuSign<br/>webhooks and callbacks"] --> GW
    OLD["Old EasyCLA addresses"] -. forward .-> GW
    GW["lfx-api gateway<br/>Heimdall + OpenFGA"] --> SVC["CLA service<br/>on Kubernetes"]
    SVC --> PG[("Postgres")]
    SVC --> NATS["NATS<br/>permissions, e-mail, events"]
```

Reused from the two rewrites: chart and ArgoCD layout, the database migration job, import and verify scripts, the outbox to NATS, the permission reconcile job, and the cutover runbooks ([Crowdfunding](https://github.com/linuxfoundation/lfx-crowdfunding/blob/main/docs/heimdall-openfga-staging-prod-cutover.md), [Mentorship](https://github.com/linuxfoundation/lfx-mentorship/blob/main/docs/rewrite/08-prod-migration-runbook.md)). The Sanctions Screening Service already runs on the cluster.

## Who calls the API after M5

| Caller | How it gets in | What changes |
|---|---|---|
| Self Serve server (Me, Company and Project Lens) | The user's own v2 token; Heimdall checks the user's relation to the object | The CLA server module points at the new API. No project ID conversion any more |
| Contributor Console | The user's own v2 token; "me" routes for the signed-in user | New token type and one API file (21 calls). No rewrite |
| GitHub and GitLab webhooks | Public route; the service checks the webhook signature | Webhook address in the app settings |
| Contributor's browser: "Details" link on the PR check, GitHub login callback | Public route | Callback address in the app settings. Old links in open pull requests keep working |
| DocuSign callbacks | Public route; the service confirms the envelope with DocuSign | The address is set per envelope when it is created. Old ones are forwarded until open envelopes are finished |
| Gerrit login check ([Auth0 action](https://github.com/linuxfoundation/auth0-terraform/blob/main/src/actions/fetch_groups.js)) | Machine token that is a member of an OpenFGA team | Address in the action, one team grant |
| EasyCLA to GitHub, GitLab, DocuSign | Unchanged | Only where the keys are stored |

A public route means the gateway lets the call through without a token and the service verifies it itself, the way Crowdfunding does for Stripe ([rule](https://github.com/linuxfoundation/lfx-crowdfunding/blob/main/backend/charts/lfx-crowdfunding-backend/templates/ruleset.yaml#L42-L52)).

Four details that are easy to miss:

- **Console token.** The gateway accepts only an access token issued for the v2 API. The Console sends an ID token today, so it must ask Auth0 for the other kind.
- **GitHub login to LF login.** After the GitHub login the service hands the Console a short-lived signed ticket, and the Console exchanges it once the contributor is signed in with LF. A cookie cannot do this: the new API host and the Console are on different sites.
- **Request size.** The gateway limits request bodies (Crowdfunding uses 1 MiB). GitHub events can be up to 25 MB, so the limit for the webhook route is set on purpose.
- **Missed webhooks.** GitHub does not retry a failed delivery. The plan below keeps PR checks running through the cutover and redelivers the events of that window.

## Authorization

A starting point for the design with the architect, not a decision.

| Today | After M5 |
|---|---|
| CLA Manager of a company for a CLA Group (ACS role) | `manager` on a new `ccla` object, linked to its company (`b2b_org`) and its CLA Group. This is the architect's direction from 2026-10-29 |
| Project roles in ACS: program roles, LF staff roles, `admin`, `viewer` | Relations on a new `cla_group` object, derived from the project's existing `writer_guard` and `auditor_guard`, which are the Self Serve Manage and View roles |
| CLA Maintainer (new in [M4](04-milestone-project-lens-pcc-fable.md)) | `maintainer` on `cla_group` |
| Contributor | No relation. "Me" routes act only for the signed-in user |
| Gerrit login check | `member` of a team |

Still to settle in the design: rules that are not one relation today (who may invalidate an ICLA, who may create a CLA Group, staff-only exports), and the designee and signatory steps of CCLA signing.

Moving project rights from ACS roles to Self Serve roles changes who has access. Both lists are compared per project and per company before the cutover, and the product owner signs off the differences.

A one-off import writes the OpenFGA permissions from today's CLA Manager lists and roles. A reconcile job keeps them correct, as in Crowdfunding.

## Scope

| # | Area | What is built |
|---|---|---|
| 1 | Service and deployment | Go service, Helm chart, ArgoCD app per environment, secrets from AWS Secrets Manager |
| 2 | Authorization | CLA types in the platform model; a gateway rule with a real check for every route; permissions published on every change |
| 3 | Data | Postgres schema; import from the about 19 DynamoDB tables that is safe to run again; verify scripts |
| 4 | Contributor flow | PR check for GitHub and GitLab, Gerrit check, ICLA signing, employee acknowledgement |
| 5 | Company flow | CCLA signing, CLA Managers, approval lists |
| 6 | Project flow | CLA Groups, templates, repositories, signatures, activity log |
| 7 | Background work | An outbox and NATS replace the six stream Lambdas; CronJobs replace the four scheduled Lambdas; e-mail goes through the platform e-mail service |
| 8 | Callers | Self Serve server module, Contributor Console, Auth0 action, GitHub and GitLab app settings |
| 9 | Platform services | Projects come from the v2 Project Service and identities from the auth service, which also ends the temporary trust rule P10 in the architecture proposal |
| 10 | Cutover and clean-up | Rehearsals, shadow run, cutover, forwarding from the old addresses, removal of the old stacks |

Not in M5:

- New features or changed rules, except where a role cannot be mapped one to one.
- A rewrite of the Contributor Console, or moving it into Self Serve.
- Changes to Self Serve screens.
- Leaving the v1 Organization Service. That stays its own work ([lfx-self-serve#4993](https://github.com/linuxfoundation/lfx-self-serve/issues/4993)); the new service calls it for whatever is left.

## Phases

| # | Phase | What happens | Done when |
|---|---|---|---|
| 0 | Decide | Authorization model with the architect. 90 days of route usage measured, to fix the route list. The decisions below | The model is reviewed and the route list agreed |
| 1 | Build | Areas 1 to 7 and 9 in dev. The contributor flow goes first, because it does not wait for the model | The E2E suite passes against the new service in dev |
| 2 | Dev cutover | The full cutover in dev, as the first rehearsal | Dev runs only on the new service |
| 3 | Shadow run | The service runs in production without users. The import is repeated. Reads and PR check results are compared with the old system on live events | An agreed number of days with no unexplained difference |
| 4 | Cutover | See below | The exit criteria start counting |
| 5 | Clean-up | Old stacks, gateway config and ACS roles removed. DynamoDB kept read-only, then archived | Nothing of the old deployment is left |

Phase 0 also checks what nobody has looked at yet: the real GitHub App settings, how the GitLab webhooks are registered, and whether the PR check writes any data.

### Cutover

1. **Pause** signing and management on the old system, with a maintenance message. PR checks keep running there, because they mostly read.
2. **Import** one last time and run the verify scripts: counts and content per table, every signature row by row.
3. **Switch**: the old addresses forward to the new service, Self Serve flips its flag, the Console and the Auth0 action are released, the webhook addresses are changed.
4. **Test**: a pull request, an ICLA, a CCLA and a Gerrit login.
5. **Catch up**: GitHub events from the pause are redelivered, and DocuSign is asked for the state of every open envelope.

The point of no return is the first signature recorded in Postgres. Before it, switching back is one step. After it, problems are fixed forward, as in both rewrites.

## Decisions needed

| # | Decision | Recommendation | Who |
|---|---|---|---|
| 1 | Start M5 | Start phase 0 now, next to M4. It costs little and removes the biggest unknown | Engineering leadership |
| 2 | Authorization model | Start from the table above. Settle M4's CLA Maintainer role ([lfx-self-serve#6812](https://github.com/linuxfoundation/lfx-self-serve/issues/6812)) in the same design, so it is not built twice | Architect |
| 3 | Who gains or loses access | Compare, then sign off the differences | Product owner |
| 4 | After the cutover: fix forward, or keep a way back | Fix forward. DynamoDB stays untouched as the record up to the cutover. A way back would mean writing every new signature to both databases | Product owner, engineering lead |
| 5 | Pause of signing and management | Accept a short planned pause. Its length comes from the rehearsals | Product owner |
| 6 | Where the code lives | A new module in this repo, next to `cla-backend-go`, so the moved logic keeps its history | EasyCLA team |

## Risks

| Risk | Handling |
|---|---|
| The authorization model takes longer than the build | It starts first. The contributor flow is built meanwhile |
| The PR check decides differently | Logic and tests are moved, not rewritten. The shadow run compares results on live events |
| A signature is lost or imported wrongly | The import can be repeated, every signature is verified, and DynamoDB is not touched. ICLA and CCLA documents also stay in S3 and DocuSign; an employee acknowledgement exists only as a database row |
| An outside address breaks: open pull requests, unsigned envelopes, webhooks | The old addresses keep forwarding. Redelivery and the DocuSign check close the gap |
| A caller nobody knows about | Route usage is measured in phase 0. After the cutover the old addresses log every call they cannot forward |
| The Corporate CLA Console or the PCC module is still live | The cutover waits for [lfx-self-serve#6264](https://github.com/linuxfoundation/lfx-self-serve/issues/6264) and for the end of M4's parallel period |
| "While we are rewriting…" | The same behaviour is the spec. Anything else is its own ticket |

## Exit criteria

- Every caller in the table uses the new service in production, and the old addresses only forward.
- Every signature that was in DynamoDB at the cutover is in Postgres, verified row by row.
- For 30 days after the cutover: no lost webhook or callback, and error rate and response time no worse than before (SC-006 in [spec.md](spec.md)).
- Permissions are decided only by Heimdall and OpenFGA. The ACS CLA roles and the `cla-service` gateway config are removed after one clean release cycle.
- The Lambda and API Gateway stacks are deleted. The DynamoDB tables are read-only and have an archive date.
- Runbooks, on-call notes and the production check are updated.

## Numbers (2026-12-15)

- API today: about 100 routes on `/v1` and `/v2`, 64 paths on `/v3`, 127 on `/v4`. About 65 places check permissions inside a handler.
- About 19 DynamoDB tables. Six Lambdas on DynamoDB streams, four on a schedule, one on SNS.
- Contributor Console: 25 backend calls in one file, 4 of them unused.
- Data (production, 2026-12-04): about 65,900 signed ICLAs, 82 CLA Groups, about 4,000 repositories.
- For scale: the Mentorship rewrite took about ten weeks from first commit to cutover. EasyCLA is larger, because four outside systems call it and its signatures are legal records.

## What changed from the 2026-07 version

- **Order.** Then: move to Kubernetes first, keep DynamoDB, and move to Postgres later table by table. Now: one new service on Postgres. Heimdall changes every handler anyway, and both rewrites went this way.
- **Gateway.** Then: "already behind the platform gateway, the cutover re-points existing routes". Only `/v4` is behind the v1 gateway with ACS; `/v1` to `/v3`, where GitHub and the Console call, are on API Gateway directly. M5 is a full onboarding to a new gateway: new host, new token, new rules.
- **Routes.** Then: fold every legacy route into the service. Now: only the routes that still have a caller after M3.3 and M4.
- **Streams.** Then: the stream Lambda may stay. Now: an outbox replaces it, because the streams go away with DynamoDB.
