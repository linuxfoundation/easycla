# Milestone 5 — EasyCLA as an LFX v2 service: Kubernetes, Heimdall and OpenFGA, Postgres

**Status**: Proposal. Phase 0 (plan and architecture) starts now, next to M4. The build is not approved yet | **Depends on**: nothing to start; the switch needs the Corporate CLA Console and the PCC EasyCLA module switched off | **Retires**: the Lambda and API Gateway stacks, the `/v1` to `/v4` API, the DynamoDB tables, the ACS CLA roles | **Effort**: XL
**Spec**: [spec.md](spec.md) | **Overview**: [00-overview-fable.md](00-overview-fable.md)

> This replaces the 2026-07 "Not planned" design option. The facts below were checked on 2026-12-16 in `easycla`, `easycla-contributor-console`, `lfx-gateway`, `lfx-v2-helm`, `lfx-v2-argocd`, `auth0-terraform`, and in the two finished rewrites, [lfx-mentorship](https://github.com/linuxfoundation/lfx-mentorship) and [lfx-crowdfunding](https://github.com/linuxfoundation/lfx-crowdfunding).

## Goal

EasyCLA runs like every other LFX v2 service: on the Kubernetes cluster, behind the `lfx-api` gateway, with Heimdall and OpenFGA deciding who may do what, and with its data in Postgres. The old stacks and DynamoDB are switched off.

The target is **the same behaviour**. Contributors, companies and project teams see the same screens and the same rules. No new feature is part of M5.

## Decided

- **Postgres replaces DynamoDB.** The new service never reads or writes DynamoDB. DynamoDB is only the source of the import.
- **A new repo, `lfx-easycla`**, laid out like the two rewrites: `backend/` (Go service, chart, database migrations, import scripts), `frontend/`, and `docs/rewrite/` for the detailed design. This repo keeps running today's system until the switch.
- **Built next to today's system, then switched.** Until the switch, today's system stays live and is the only place where data changes.
- **Phase 0 starts now, next to M4.** The authorization model is designed after this plan and the architecture are agreed.

## How it is built and switched

Both rewrites went this way, and it fits EasyCLA.

1. **Build the new system complete in dev.** A new Go service, structured like the two rewrites, and a new Contributor Console (see below). The PR check, the signing flow and the approval rules are copied from `cla-backend-go` with their tests, not written again. The service offers only the routes today's callers use, not the about 290 routes of the three API generations.
2. **Copy the data one way.** An import from DynamoDB to Postgres that is safe to run again. Nothing is synced back and nothing is written twice.
3. **Run it in production before anyone depends on it.** The new system is deployed to production and filled by a test import. It is tested end to end through a second GitHub App that is installed only on a test organization. Its answers are compared with today's system: who is covered for which CLA Group, and what each list shows. Until the switch it posts nothing to real pull requests and sends no e-mail to real users.
4. **Switch everything in one window.** Pause, last import, verify, switch the callers, test. Today's system and its data are not touched, so the way back stays open until the first real change in Postgres.

Why one switch and not one caller at a time: all callers share the same data. Moving them one by one would need two databases kept in sync in both directions.

```mermaid
flowchart LR
    SS["Self Serve server"] --> GW
    CC["New Contributor Console"] --> GW
    GE["Gerrit login check<br/>(Auth0)"] --> GW
    EXT["GitHub, GitLab, DocuSign<br/>webhooks and callbacks"] --> GW
    OLD["Old EasyCLA addresses"] -. forward .-> GW
    GW["lfx-api gateway<br/>Heimdall + OpenFGA"] --> SVC["CLA service<br/>on Kubernetes"]
    SVC --> PG[("Postgres")]
    SVC --> NATS["NATS<br/>permissions, search index, e-mail"]
```

Reused from the two rewrites: chart and ArgoCD layout, the database migration job, import and verify scripts, the outbox to NATS, the permission reconcile job, and the runbooks ([Crowdfunding](https://github.com/linuxfoundation/lfx-crowdfunding/blob/main/docs/heimdall-openfga-staging-prod-cutover.md), [Mentorship](https://github.com/linuxfoundation/lfx-mentorship/blob/main/docs/rewrite/08-prod-migration-runbook.md)). The Sanctions Screening Service already runs on the cluster.

## Callers: how each one gets in, and how it switches

| Caller | How it gets in after M5 | At the switch | Way back |
|---|---|---|---|
| Self Serve server (Me, Company and Project Lens) | The user's own v2 token. Heimdall checks the user's relation to the object | A flag moves the CLA module to the new API | Flip the flag back |
| Contributor Console | The user's own v2 token, on routes that act only for the signed-in user | The Console address and the "Details" link on the PR check lead to the new Console | Point them back |
| GitHub App | Public route. The service checks the webhook signature | The webhook and callback addresses of the App are changed | Change them back |
| GitLab | Public route. The service checks the webhook secret | The old address forwards. The hooks are registered again afterwards | Stop forwarding |
| DocuSign | Public route. The service confirms the envelope with DocuSign | New envelopes carry the new address. The old address forwards the callbacks of envelopes that are still open | Stop forwarding |
| Gerrit login check ([Auth0 action](https://github.com/linuxfoundation/auth0-terraform/blob/main/src/actions/fetch_groups.js)) | Machine token that is a member of an OpenFGA team | The action is released with the new address | Release the old one |
| Links in open pull requests and old e-mails | Public | The old addresses redirect | Remove the redirect |
| EasyCLA to GitHub, GitLab, DocuSign | Unchanged | Only where the keys are stored | Not needed |

Every change in the "At the switch" column is prepared and reviewed before the switch day.

A public route means the gateway lets the call through without a token and the service verifies it itself, the way Crowdfunding does for Stripe ([rule](https://github.com/linuxfoundation/lfx-crowdfunding/blob/main/backend/charts/lfx-crowdfunding-backend/templates/ruleset.yaml#L42-L52)).

Four details that are easy to miss:

- **Tokens.** The gateway accepts only an access token issued for the v2 API. Today's Console sends an ID token.
- **GitHub login to LF login.** The contributor proves both in one visit. The new API host and the Console are on different sites, so a cookie set by the API cannot carry the first login to the second. Either a short-lived signed ticket does, or the Console's own server keeps the session, as the Crowdfunding frontend does.
- **Request size.** The gateway limits request bodies (Crowdfunding uses 1 MiB). GitHub events can be up to 25 MB, so the limit for the webhook route is set on purpose.
- **Missed webhooks.** GitHub does not retry a failed delivery. The switch keeps PR checks running and redelivers the events of that window.

## Contributor Console

Recommendation: **rebuild it in `lfx-easycla/frontend`, with the same screens and the same texts, and switch it together with the API.**

- It cannot stay as it is. The new API needs another token and another login hand-off, and all 21 calls change.
- It is small: 8 routes, 26 components, about 6,400 lines.
- It is on Angular 13, which has been out of support since 2023. Its unit tests do not compile on a fresh checkout and CI runs none.
- It stays for good. Self Serve hands signing over to it, and replacing it by signing inside Self Serve was dropped on 2026-08-06 as too disruptive ([lfx-self-serve#1229](https://github.com/linuxfoundation/lfx-self-serve/issues/1229)).
- Both rewrites rebuilt their UI with the API, in the same repo, and switched them together.

Two conditions. No redesign and no new flow. Browser tests for the three flows (ICLA, company, Gerrit) are written against today's Console first and must pass on the new one.

The price: more new code goes live at the switch, and after the point of no return a UI problem can only be fixed forward. The fallback is to keep today's Console and change only its token and its one API file. The choice is made at the end of phase 0, when the route list is known. The framework is chosen then too; both rewrites use Nuxt 4.

## Authorization

Designed in phase 0, after this plan and the architecture are agreed. Starting points, not decisions:

| Today | Starting point |
|---|---|
| CLA Manager of a company for a CLA Group (ACS role) | `manager` on a new `ccla` object, linked to its company (`b2b_org`) and its CLA Group. This is the architect's direction from 2026-10-29 |
| Project roles in ACS: program roles, LF staff roles, `admin`, `viewer` | Relations on a new `cla_group` object, derived from the project's existing `writer_guard` and `auditor_guard`, which are the Self Serve Manage and View roles |
| CLA Maintainer (new in [M4](04-milestone-project-lens-pcc-fable.md)) | `maintainer` on `cla_group` |
| Contributor | No relation. Routes that act only for the signed-in user; the identity comes from the token, never from the request |
| Gerrit login check | `member` of a team |

Three platform rules shape the architecture already ([service chart patterns](https://github.com/linuxfoundation/lfx-v2-helm/blob/main/docs/service-chart-patterns.md), [entity design](https://github.com/linuxfoundation/lfx-v2-helm/blob/main/docs/entity-design.md), and the architect's review of the Mentorship authorization guide in [lfx-mentorship#157](https://github.com/linuxfoundation/lfx-mentorship/pull/157)):

- **The gateway decides.** The service makes no permission decisions, so every guarded route names its object, normally in the URL.
- **Lists and search come from the platform query service**, which filters by permission. The CLA service publishes its records to the search index and itself offers single-object reads and writes. Which EasyCLA lists move there is part of the design, because signature lists hold personal data.
- **Signed PDFs are downloaded through the service**, not through storage links.

Moving project rights from ACS roles to Self Serve roles changes who has access. Both lists are compared per project and per company before the switch, and the product owner signs off the differences. A one-off import writes the OpenFGA permissions from today's CLA Manager lists and roles, and a reconcile job keeps them correct, as in Crowdfunding.

## Scope

| # | Area | What is built |
|---|---|---|
| 1 | Service and deployment | The `lfx-easycla` repo, Go service, Helm charts, ArgoCD app per environment, secrets from AWS Secrets Manager |
| 2 | Authorization | CLA types in the platform model; a gateway rule with a real check for every guarded route; permissions published on every change |
| 3 | Data | Postgres schema; import from the about 19 DynamoDB tables that is safe to run again; copy of the signed PDFs; verify scripts |
| 4 | Contributor flow | PR check for GitHub and GitLab, Gerrit check, ICLA signing, employee acknowledgement |
| 5 | Company flow | CCLA signing, CLA Managers, approval lists |
| 6 | Project flow | CLA Groups, templates, repositories, signatures, activity log |
| 7 | Background work | An outbox and NATS replace the six stream Lambdas; CronJobs replace the four scheduled Lambdas; e-mail goes through the platform e-mail service |
| 8 | Callers | Self Serve server module, new Contributor Console, Auth0 action, GitHub and GitLab app settings |
| 9 | Platform services | Projects come from the v2 Project Service and identities from the auth service, which also ends the temporary trust rule P10 in the [architecture proposal](../../docs/easycla-ss-migration/architecture-proposal.md) |
| 10 | Switch and clean-up | Rehearsals, production run, switch, forwarding from the old addresses, removal of the old stacks |

Not in M5:

- New features or changed rules, except where a role cannot be mapped one to one.
- A redesign of the Contributor Console, or moving it into Self Serve.
- Changes to Self Serve screens.
- Leaving the v1 Organization Service. That stays its own work ([lfx-self-serve#4993](https://github.com/linuxfoundation/lfx-self-serve/issues/4993)); the new service calls it for whatever is left.

## Phases

| # | Phase | What happens | Done when |
|---|---|---|---|
| 0 | Plan | First this plan and the architecture are reviewed with the architect and the team. Then the authorization model is designed. Alongside: the new repo, 90 days of route usage to fix the route list, and the checks below | Architecture and model are reviewed, the route list is agreed |
| 1 | Build | The service and the Console in dev. The contributor flow goes first, because it does not wait for the model | The E2E suite passes against the new system in dev |
| 2 | Dev switch | The full switch in dev, as the first rehearsal | Dev runs only on the new system |
| 3 | Production run | Step 3 above: deployed to production, test import, end-to-end tests through the test App, answers compared. The import is repeated and timed | An agreed number of days with no unexplained difference |
| 4 | Switch | See below | The exit criteria start counting |
| 5 | Clean-up | The old host names are pointed at the gateway, so forwarding no longer needs the old stacks. Then the old stacks, gateway config, ACS roles and today's Console are removed. DynamoDB is kept read-only, then archived | Nothing of the old deployment is left |

Phase 0 also checks what nobody has looked at yet: the real GitHub App settings, how the GitLab webhooks are registered, and every part of today's system that still writes data while signing is paused (the PR check, GitLab token refresh, the user subscriber).

### Switch

1. **Pause** signing and management in today's system, with a maintenance message. PR checks keep running there.
2. **Import** one last time into empty tables and **verify**: counts and content per table, every signature row by row, the copied PDFs.
3. **Go or no-go.** Everything up to here is undone by lifting the pause.
4. **Switch** the callers as in the table above.
5. **Test**: a pull request, an ICLA, a CCLA and a Gerrit login.
6. **Open and catch up**: GitHub events from the window are redelivered, open GitLab merge requests are checked again, and DocuSign is asked for the state of every open envelope.

The point of no return is the first real change recorded in Postgres: a signature, an approval list entry, a CLA Manager. Before it, switching back is the "Way back" column. After it, problems are fixed forward, as in both rewrites.

## Decisions still open

| # | Decision | Recommendation | Who |
|---|---|---|---|
| 1 | Contributor Console: rebuild or adapt | Rebuild like for like in the new repo. Decide at the end of phase 0 | EasyCLA tech lead, product owner |
| 2 | Authorization model | Start from the table above. Settle M4's CLA Maintainer role ([lfx-self-serve#6812](https://github.com/linuxfoundation/lfx-self-serve/issues/6812)) in the same design, so it is not built twice | Architect |
| 3 | Who gains or loses access | Compare, then sign off the differences | Product owner |
| 4 | After the point of no return | Fix forward. Today's data stays untouched as the record up to the switch | Product owner, engineering lead |
| 5 | Pause of signing and management | Accept a short planned pause. Crowdfunding planned 45 to 60 minutes; the length here comes from the rehearsals | Product owner |
| 6 | Approval to build | Decide when phase 0 is done | Engineering leadership |

## Risks

| Risk | Handling |
|---|---|
| The authorization model takes longer than the build | It starts as soon as the architecture is agreed. The contributor flow is built meanwhile |
| The PR check decides differently | Logic and tests are copied, not rewritten. In phase 3 both systems answer the same questions and the answers are compared |
| A signature is lost or imported wrongly | The import can be repeated, every signature is verified, and DynamoDB is not touched. The old bucket and DocuSign keep the signed documents; an employee acknowledgement exists only as a database row |
| Today's system keeps changing while the new one is built (M4, fixes) | The route list is fixed in phase 0. After that, every change to today's API is also made in the new one |
| The new Console behaves differently | Same screens and texts. The browser tests written for today's Console must pass on the new one |
| An outside address breaks: open pull requests, unsigned envelopes, webhooks | The old addresses keep forwarding. Redelivery and the DocuSign check close the gap |
| A caller nobody knows about | Route usage is measured in phase 0. After the switch the old addresses log every call they cannot forward |
| The Corporate CLA Console or the PCC module is still live | The switch waits for [lfx-self-serve#6264](https://github.com/linuxfoundation/lfx-self-serve/issues/6264) and for the end of M4's parallel period |
| "While we are rewriting…" | The same behaviour is the spec. Anything else is its own ticket |

## Exit criteria

- Every caller in the table uses the new service in production, and the old addresses only forward.
- Every signature that was in DynamoDB at the switch is in Postgres, verified row by row.
- For 30 days after the switch: no lost webhook or callback, and error rate and response time no worse than before (SC-006 in [spec.md](spec.md)).
- Permissions are decided only by Heimdall and OpenFGA. The ACS CLA roles and the `cla-service` gateway config are removed after one clean release cycle.
- The Lambda and API Gateway stacks are deleted. The DynamoDB tables are read-only and have an archive date.
- Runbooks, on-call notes and the production check are updated.

## Numbers (2026-12-16)

- API today: about 100 routes on `/v1` and `/v2`, 64 paths on `/v3`, 127 on `/v4`. About 65 places check permissions inside a handler.
- About 19 DynamoDB tables. Six Lambdas on DynamoDB streams, four on a schedule, one on SNS.
- Contributor Console: Angular 13, 8 routes, 26 components, about 6,400 lines. 25 backend calls in one file, 4 of them unused.
- Data (production, 2026-12-04): about 65,900 signed ICLAs, 82 CLA Groups, about 4,000 repositories.
- The two rewrites: a Go service on Postgres and a Nuxt 4 frontend in one repo each. Mentorship took about ten weeks from first commit to cutover. EasyCLA is larger, because four outside systems call it and its signatures are legal records.
