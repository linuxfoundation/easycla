# Milestone 5 — EasyCLA as an LFX v2 service: Kubernetes, Heimdall and OpenFGA, Postgres

**Status**: Proposal. Phase 0 (plan and architecture) starts now, next to M4. The build is not approved yet | **Depends on**: nothing to start; the switch needs the Corporate CLA Console and the PCC EasyCLA module switched off | **Retires**: the Lambda and API Gateway stacks, the `/v1` to `/v4` API, the DynamoDB tables, the ACS CLA roles | **Effort**: XL
**Spec**: [spec.md](spec.md) | **Overview**: [00-overview-fable.md](00-overview-fable.md)

> This replaces the 2026-07 "Not planned" design option. The facts below were checked on 2026-12-16 in `easycla`, `easycla-contributor-console`, `lfx-self-serve`, `lfx-gateway`, `lfx-v2-helm`, `lfx-v2-argocd`, `auth0-terraform`, and in the two finished rewrites, [lfx-mentorship](https://github.com/linuxfoundation/lfx-mentorship) and [lfx-crowdfunding](https://github.com/linuxfoundation/lfx-crowdfunding).

## Goal

EasyCLA runs like every other LFX v2 service: on the Kubernetes cluster, behind the `lfx-api` gateway, with Heimdall and OpenFGA deciding who may do what, and with its data in Postgres. The old stacks and DynamoDB are switched off.

The target is **the same behaviour**. Contributors, companies and project teams see the same screens and the same rules. M5 adds two things on purpose: the CLA Maintainer role ([lfx-self-serve#6812](https://github.com/linuxfoundation/lfx-self-serve/issues/6812)) and fewer DocuSign envelopes ([lfx-self-serve#7296](https://github.com/linuxfoundation/lfx-self-serve/issues/7296)). Nothing else is new.

## Decided

- **Postgres replaces DynamoDB.** The new service never reads or writes DynamoDB. DynamoDB is only the source of the import.
- **A new repo, `lfx-easycla`**, laid out like the two rewrites: `backend/` (Go service, chart, database migrations, import scripts) and `docs/rewrite/` for the detailed design. A `frontend/` is added only if a separate Contributor Console is kept (see Contributor flow). This repo keeps running today's system until the switch.
- **Built next to today's system, then switched.** Until the switch, today's system stays live and is the only place where data changes.
- **Phase 0 starts now, next to M4.** The authorization model is designed after this plan and the architecture are agreed.
- **The CLA Maintainer role is built in M5, not in M4** ([lfx-self-serve#6812](https://github.com/linuxfoundation/lfx-self-serve/issues/6812)). It is built once, on the new service and the new permission model, and released with M5. In M4 it would be built on the old architecture and thrown away soon after. M4 closes without the role. The product owner confirmed this on 2026-12-22.
- **Fewer DocuSign envelopes, starting on today's system** ([lfx-self-serve#7296](https://github.com/linuxfoundation/lfx-self-serve/issues/7296)). Today about a quarter of the ICLA envelopes are repeats for the same contributor, the same CLA Group and the same version of the document. In that case the new service uses the open envelope again, and creates none when the contributor has already signed. A different CLA Group or a new major version of the document still gets a new envelope, as today. Using the open envelope again is also built on today's system first, by mid January 2027 ([lfx-self-serve#7913](https://github.com/linuxfoundation/lfx-self-serve/issues/7913)): leadership asked for it on 2026-12-29, because usage keeps growing and the M5 date can move. Creating none for a contributor who has already signed comes with M5. This replaces the decision of 2026-12-22 to change nothing on today's system.

## How it is built and switched

Both rewrites went this way, and it fits EasyCLA. One difference between them: Crowdfunding went behind Heimdall and OpenFGA in a second step after its switch, while Mentorship did both at once, as this plan does.

1. **Build the new system complete in dev.** A new Go service, structured like the two rewrites. The contributor screens move into Self Serve (see Contributor flow). The PR check, the signing flow and the approval rules are copied from `cla-backend-go` with their tests, not written again. So is the GitHub webhook handling in front of the PR check, which lives in `cla-backend-legacy`: pull requests, `/easycla` comments and the merge queue. The service offers only the routes today's callers use, not the 315 routes of the three API generations.
2. **Copy the data one way.** An import from DynamoDB to Postgres that is safe to run again. Nothing is synced back and nothing is written twice.
3. **Run it in production before anyone depends on it.** The new system is deployed to production and filled by a test import. It is tested end to end through a second GitHub App that is installed only on a test organization. Every environment already has its own GitHub App, so this is one more of the same. Its answers are compared with today's system: who is covered for which CLA Group, and what each list shows. Until the switch it posts nothing to real pull requests and sends no e-mail to real users.
4. **Switch everything in one window.** Pause, last import, verify, switch the callers, test. Today's system and its data are not touched, so the way back stays open until the first real change in Postgres.

Why one switch and not one caller at a time: all callers share the same data. Moving them one by one would need two databases kept in sync in both directions.

```mermaid
flowchart LR
    SS["Self Serve server<br/>lenses and contributor signing"] --> GW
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
| Self Serve server (Me, Company and Project Lens, contributor signing) | The user's own v2 token. Heimdall checks the user's relation to the object | A flag moves the CLA module to the new API | Flip the flag back |
| GitHub App | Public route. The service checks the webhook signature, as today | The App's webhook address is changed. It is one setting and can be changed through GitHub's API | Change it back |
| GitHub or GitLab login of a contributor | Self Serve sends the browser through the login. The service exchanges the one-time code with GitHub or GitLab itself | The Self Serve address is added to the login's callback addresses beforehand | Not needed |
| GitLab | Public route. The service checks the secret that every hook carries | A job changes the address of the existing hook of every enabled project (16 today), and does not add a second hook. The address is fixed per project when the hook is created | Run the job with the old address |
| DocuSign | Public route. The service confirms the envelope with DocuSign | New envelopes carry the new address. The address is stored per envelope, so the old `/v4` route forwards the callbacks of envelopes that are still open | Stop forwarding |
| Gerrit login check ([Auth0 action](https://github.com/linuxfoundation/auth0-terraform/blob/main/src/actions/fetch_groups.js)) | Machine token that is a member of an OpenFGA team | The action is released with the new address | Release the old one |
| Links in open pull requests and old e-mails | Public | The old API host redirects them. An open pull request keeps its old "Details" link until its check runs again | Remove the redirect |
| EasyCLA to GitHub, GitLab, DocuSign | Unchanged | Only where the keys are stored | Not needed |

Every change in the "At the switch" column is prepared and reviewed before the switch day.

Forwarding and redirecting need no outside help. The old `/v1` to `/v3` host is the API Gateway stack of this repo, and `/v4` is a route in the v1 LFX gateway. Only moving the old host names themselves is a DNS change by LF IT, and that waits for the clean-up.

A public route means the gateway lets the call through without a token and the service verifies it itself, the way Crowdfunding does for Stripe ([rule](https://github.com/linuxfoundation/lfx-crowdfunding/blob/main/backend/charts/lfx-crowdfunding-backend/templates/ruleset.yaml#L42-L52)).

Four details that are easy to miss:

- **Redirects are for browsers.** Old links are redirected. Webhooks and callbacks are re-pointed or forwarded, never redirected: GitHub's documentation does not say that it follows a redirect.
- **GitHub's limits.** An event can be up to 25 MB and must be answered within 10 seconds. So the gateway's body limit (Crowdfunding uses 1 MiB) is set on purpose for the webhook route, and the route stores the event, answers, and works afterwards.
- **Missed webhooks.** GitHub does not retry a failed delivery, and it redelivers only events of the last 3 days. The switch keeps PR checks running and redelivers the events of that window right away.
- **The check keeps its name.** The App, its `EasyCLA` commit status and the name of its check stay exactly as they are. Branch protection in many repositories requires them, so a new name would block merges.

## Contributor flow

Recommendation: **move the Contributor Console's screens into Self Serve, and do not build a new Console.** It is the easier of the two.

- **A new Console needs everything around the screens too**: login, deployment, pipeline, design, tests, and a hand-off to and from Self Serve. Self Serve has all of it.
- **Self Serve already has most of the pieces**: the "Sign a CLA" entry with CLA Group search and account picker, GitHub account linking, DocuSign signing with its return page (Company Lens), "ask my CLA Managers", and the whole company side for a company that has no CCLA yet.
- **What is left to build**: a landing page for the link on the PR check, the individual or company choice, ICLA signing, the employee acknowledgement with the company picker, and the Gerrit and GitLab variants.
- **It can go live before the switch**, on today's API, behind a flag, with today's Console as the fallback. The switch then has one caller fewer, and today's Console (Angular 13, out of support since 2023) can retire early.
- **Before the switch it calls the routes today's Console calls**, from one module of the Self Serve server: 11 on `/v4`, 3 on `/v3` and 7 on `/v1` and `/v2` (see the [usage snapshot](05-api-usage-2026-12-16.md)). The ten older ones are new for Self Serve, which calls only `/v4` today. They are a temporary dependency that ends at the switch. No route is added to today's API for this.

### Signing from a pull request

It stays as today for the contributor: one click on the PR check, and EasyCLA knows which GitHub account is signed in in that browser.

1. The link on the PR check opens the signing page in Self Serve. The contributor logs in with the LF account, as today.
2. Self Serve sends the browser through GitHub's login. It is silent when the contributor has approved it before.
3. GitHub answers with a one-time code. The CLA service exchanges it with GitHub, and so learns the account and its e-mail addresses itself. It does not take them from Self Serve.
4. The page shows what is missing for this pull request. The contributor signs and returns to the pull request.

Only a GitHub login can tell which account is signed in. The GitHub accounts linked to the LF login cannot, and relying on them would add a linking step and the cases where an account is linked to another LF login. GitLab works the same way, so the PR flow does not wait for GitLab account linking in Self Serve.

One rule covers both ways into the signing page: a signature binds a GitHub or GitLab account only when that account is proven by a login with GitHub or GitLab, either at signing (the PR flow) or when the account was linked to the LF login (the "Sign a CLA" entry in the Me Lens). Gerrit is not affected: there a signature binds to the LF login, as today.

Before the switch, the page works on today's API with today's login step.

### Open points

- **Product owner.** This is suggested to the product owner. On 2026-08-06 sending the PR flow into Self Serve was dropped as too disruptive for contributors who only want to pass a PR ([lfx-self-serve#1229](https://github.com/linuxfoundation/lfx-self-serve/issues/1229)). Two things are different now: the Console has to be replaced anyway, and the page is for signing only, without the lens navigation and with the same steps as today. The closed stories of that flow ([lfx-self-serve#1230](https://github.com/linuxfoundation/lfx-self-serve/issues/1230), [lfx-self-serve#1241](https://github.com/linuxfoundation/lfx-self-serve/issues/1241), [lfx-self-serve#1245](https://github.com/linuxfoundation/lfx-self-serve/issues/1245)) can be reopened.
- **Way back.** The address that the PR check links to is one setting (P5 in the [architecture proposal](../../docs/easycla-ss-migration/architecture-proposal.md)). Setting it back sends contributors to today's Console again.
- **Self Serve becomes part of every signature from a pull request**, about 11,400 ICLAs a year. Signing then depends on Self Serve being up.
- **GitLab and Gerrit are small.** In the last 12 months 3 ICLAs were signed through GitLab and 15 through Gerrit, against about 11,400 from GitHub pull requests. They are built after the GitHub flow.

If a separate Console is kept, it is rebuilt like for like in `lfx-easycla/frontend`, as both rewrites did with their UI. Today's Console cannot stay as it is: the new API needs another token and another login hand-off, and all 21 of its calls change.

## Which routes are rebuilt

Not all of today's API is used. It defines 315 routes, counting each path and method. In Datadog's request counts from 2026-10-09 to 2026-12-16, 175 of them had no call at all, 37 had fewer than 10, and 103 had 10 or more. Of the 103, 71 have a caller that stays, 21 serve only UIs that retire, and 11 are called only by our own tests and scripts.

The first capture is in [API usage, 2026-12-16](05-api-usage-2026-12-16.md): the used routes of each caller, and every route without traffic. It is built by [tools/api_usage.py](tools/api_usage.py) and repeated when the build starts, to see which routes lost their traffic after the old UIs retired.

The route list is built in three steps:

1. **Start from the callers, not from the old API.** After M3.3 and M4 the callers are the Self Serve server, the contributor flow, GitHub, GitLab, DocuSign and the Gerrit check. Their calls are listed from their code.
2. **Check against traffic.** A route with traffic that no listed caller explains gets its caller found first. A route with no traffic and no remaining caller in code is not rebuilt.
3. **Consolidate by what the caller needs to do**, not route by route. Each need becomes a v2 route on its object: single-object reads and writes on the service, lists from the query service, one route per action. The old-to-new table lives in the new repo, as Mentorship's [route matrix](https://github.com/linuxfoundation/lfx-mentorship/blob/main/docs/rewrite/06-route-matrix.md) does.

Rare actions, such as a new CLA Group or a template change, do not show in ten weeks of traffic. So the callers' code is the source, and traffic is only the check.

## Authorization

Designed in phase 0, after this plan and the architecture are agreed. Starting points, not decisions:

| Today | Starting point |
|---|---|
| CLA Manager of a company for a CLA Group (ACS role) | `manager` on a new `ccla` object, linked to its company (`b2b_org`) and its CLA Group. This is the architect's direction from 2026-10-29 |
| Project roles in ACS: program roles, LF staff roles, `admin`, `viewer` | Relations on a new `cla_group` object, derived from the project's existing `writer_guard` and `auditor_guard`, which are the Self Serve Manage and View roles |
| CLA Maintainer (a new role, built in M5: [lfx-self-serve#6812](https://github.com/linuxfoundation/lfx-self-serve/issues/6812)) | `maintainer` on `cla_group` |
| Contributor | Routes that act only for the signed-in user; the identity comes from the token, never from the request. Whether each signature also carries a relation for its signer is part of the design (see My CLAs below) |
| Gerrit login check | `member` of a team |

The design also covers four ACS roles that the code uses today and that have no row above: `cla-manager-designee`, `cla-signatory`, `company-admin` and `contact`. And it settles one difference in scope: an ACS grant is per company and project, while a `ccla` is per CLA Group.

Three platform rules shape the architecture already ([service chart patterns](https://github.com/linuxfoundation/lfx-v2-helm/blob/main/docs/service-chart-patterns.md), [entity design](https://github.com/linuxfoundation/lfx-v2-helm/blob/main/docs/entity-design.md), and the architect's review of the Mentorship authorization guide in [lfx-mentorship#157](https://github.com/linuxfoundation/lfx-mentorship/pull/157)):

- **The gateway decides.** The service makes no permission decisions, so every guarded route names its object, normally in the URL.
- **Lists and search come from the platform query service**, which filters by permission. The CLA service publishes its records to the search index and itself offers single-object reads and writes. Which EasyCLA lists move there is part of the design, because signature lists hold personal data. My CLAs follows the same rule and is not an exception. Every signer has an LF username: today's Console sends each contributor through the LF login, and Self Serve requires it. So a new signature can carry a relation for its signer. Today's records mostly do not store that username: of the 11,502 ICLAs signed in 2026 (counted 2026-12-21), 649 are on a user record that has one, and My CLAs finds the rest by GitHub account and e-mail. How the imported records are tied to an LF username is part of the design.
- **Signed PDFs are downloaded through the service**, not through storage links.

Moving project rights from ACS roles to Self Serve roles changes who has access. Both lists are compared per project and per company before the switch, and the product owner signs off the differences. The comparison also shows the CLA Managers who cannot be imported, and the cases where the CLA Manager list and the ACS roles disagree. A one-off import writes the OpenFGA permissions from today's CLA Manager lists and roles, and a reconcile job keeps them correct, as in Crowdfunding.

## Scope

| # | Area | What is built |
|---|---|---|
| 1 | Service and deployment | The `lfx-easycla` repo, Go service, Helm charts, ArgoCD app per environment, secrets from AWS Secrets Manager |
| 2 | Authorization | CLA types in the platform model; a gateway rule with a real check for every guarded route; permissions published on every change |
| 3 | Data | Postgres schema; import from the about 19 DynamoDB tables that is safe to run again; copy of the signed PDFs; verify scripts |
| 4 | Contributor flow | PR check for GitHub and GitLab, Gerrit check, ICLA signing without repeat DocuSign envelopes, employee acknowledgement |
| 5 | Company flow | CCLA signing, CLA Managers, approval lists |
| 6 | Project flow | CLA Groups, templates, repositories, signatures, activity log, and the CLA Maintainer role |
| 7 | Background work | An outbox and NATS replace the six stream Lambdas; CronJobs replace the four scheduled Lambdas; e-mail goes through the platform e-mail service |
| 8 | Callers | Self Serve server module with the contributor signing pages, Auth0 action, GitHub App and GitLab hook addresses |
| 9 | Platform services | Projects come from the v2 Project Service, users from the auth service and organizations from member-service, so no v1 service is called: not the Project Service, the User Service or the Organization Service ([lfx-self-serve#4993](https://github.com/linuxfoundation/lfx-self-serve/issues/4993)). This also ends the temporary trust rule P10 in the [architecture proposal](../../docs/easycla-ss-migration/architecture-proposal.md). New routes use v2 ids (project, `b2b_org`); Salesforce ids and EasyCLA's own company id are kept only to map the import |
| 10 | Switch and clean-up | Rehearsals, production run, switch, forwarding from the old addresses, removal of the old stacks |

Not in M5:

- New features or changed rules, except the two named in the goal, and where a role cannot be mapped one to one.
- A redesign of the signing steps.
- Changes to other Self Serve screens.
- Removing the v1 Organization Service calls from today's backend. That clean-up is on hold ([lfx-self-serve#6695](https://github.com/linuxfoundation/lfx-self-serve/issues/6695)): the new service never calls the Organization Service, so the dependency ends with the switch. What member-service cannot do yet is listed in phase 0 ([lfx-self-serve#7648](https://github.com/linuxfoundation/lfx-self-serve/issues/7648)).

## Phases

| # | Phase | What happens | Done when |
|---|---|---|---|
| 0 | Plan | First this plan is reviewed with the team. The architecture then goes to the architecture review: it is written as `docs/architecture.md` in the new repo, to the [review baseline](https://github.com/linuxfoundation/lfx-arch-review-agent/blob/main/decisions/architecture-artifact.md), and labelled `architecture-review`. The baseline asks for the expected relations in that document, so a first draft of the authorization model is written with it and the full model follows. Alongside: the new repo, the route list (see "Which routes are rebuilt"), and the checks below | Architecture and model are reviewed, the route list is agreed |
| 1 | Build | The service in dev. The contributor flow goes first, because it does not wait for the model. In Self Serve, the contributor signing pages are built on today's API and released behind a flag. The E2E suite is tied to today's `/v3` and `/v4` routes, so it is ported to the new routes as part of the build | The ported E2E suite passes against the new system in dev |
| 2 | Dev switch | The full switch in dev, as the first rehearsal | Dev runs only on the new system |
| 3 | Production run | Step 3 above: deployed to production, test import, end-to-end tests through the test App, answers compared. The import is repeated and timed | An agreed number of days with no unexplained difference |
| 4 | Switch | See below | The exit criteria start counting |
| 5 | Clean-up | The old host names are pointed at the gateway, so forwarding no longer needs the old stacks. Then the old stacks, gateway config, ACS roles and today's Console are removed. The landing page becomes a redirect, because the badge in old pull request comments keeps linking to it ([lfx-self-serve#7687](https://github.com/linuxfoundation/lfx-self-serve/issues/7687)). DynamoDB is kept read-only, then archived | Nothing of the old deployment is left |

Phase 0 also checks what could not be read from the code: the private settings of the GitHub App and of its login (the webhook and callback addresses, which only an organization admin can open), and every part of today's system that still writes data while signing is paused (the PR check, GitLab token refresh, the user subscriber). It also matches every use of the v1 Project Service and the v1 User Service in today's code to its v2 counterpart.

### Switch

1. **Pause** signing and management in today's system, with a maintenance message. PR checks keep running there.
2. **Import** one last time into empty tables and **verify**: counts and content per table, every signature row by row, the copied PDFs.
3. **Go or no-go.** Everything up to here is undone by lifting the pause.
4. **Switch.** First everything in today's system that still writes (found in phase 0) is stopped, and its tables are imported once more and verified the same way as in step 2. Only when that check passes do the callers switch, as in the table above.
5. **Test** with test accounts on a test CLA Group: a pull request, an ICLA, a CCLA and a Gerrit login. These records are not real changes.
6. **Open and catch up**: GitHub events from the window are redelivered within GitHub's 3 days, open GitLab merge requests are checked again, and DocuSign is asked for the state of every open envelope.

The point of no return is the first real change recorded in Postgres: a signature, an approval list entry, a CLA Manager. Before it, switching back is the "Way back" column. After it, problems are fixed forward, as in both rewrites.

## Decisions still open

| # | Decision | Recommendation | Who |
|---|---|---|---|
| 1 | Contributor flow: in Self Serve, or a separate Console | Self Serve, as a signing-only page that goes live before the switch. Suggested to the product owner; it reverses the decision of 2026-08-06 | Product owner, EasyCLA tech lead |
| 2 | Authorization model | Start from the table above. The design includes the CLA Maintainer role | Architect |
| 3 | Who gains or loses access | Compare, then sign off the differences | Product owner |
| 4 | After the point of no return | Fix forward. Today's data stays untouched as the record up to the switch | Product owner, engineering lead |
| 5 | Pause of signing and management | Accept a short planned pause. Crowdfunding planned 45 to 60 minutes; the length here comes from the rehearsals | Product owner |
| 6 | Approval to build | Decide when phase 0 is done | Engineering leadership |
| 7 | ICLA signing without DocuSign, by click-to-agree ([lfx-self-serve#7653](https://github.com/linuxfoundation/lfx-self-serve/issues/7653)) | Decide before the contributor flow is built, because it decides whether that flow needs DocuSign for ICLAs at all. ICLAs are about 96% of EasyCLA's envelopes. If Legal approves, it is built once, in M5; Legal's answer is expected in January 2027 | Product owner, legal |

The CLA Maintainer role is no longer an open decision (see Decided). Nobody holds the role on the day of the switch, so the comparison of who has access still compares like with like.

## Risks

| Risk | Handling |
|---|---|
| The authorization model takes longer than the build | It starts as soon as the architecture is agreed. The contributor flow is built meanwhile |
| The PR check decides differently | Logic and tests are copied, not rewritten. In phase 3 both systems answer the same questions and the answers are compared |
| A signature is lost or imported wrongly | The import can be repeated, every signature is verified, and DynamoDB is not touched. The old bucket and DocuSign keep the signed documents; an employee acknowledgement exists only as a database row |
| Today's system keeps changing while the new one is built (M4, fixes) | The route list is fixed in phase 0. After that, every change to today's API is also made in the new one |
| Contributors meet a new signing page | Signing only, with the same steps. It goes live behind a flag before the switch, with today's Console as the fallback. Browser tests cover the three flows (ICLA, company, Gerrit) |
| An outside address breaks: open pull requests, unsigned envelopes, webhooks | The old addresses keep forwarding. Redelivery and the DocuSign check close the gap |
| A caller nobody knows about | Route usage is measured in phase 0. After the switch the old addresses log every call they cannot forward |
| A UI that retires is still live: the Corporate CLA Console, the PCC module or an old v1 console | The switch waits for [lfx-self-serve#6264](https://github.com/linuxfoundation/lfx-self-serve/issues/6264) and for the end of M4's parallel period. The old v1 console hosts become redirects before the switch: the corporate one with [lfx-self-serve#6264](https://github.com/linuxfoundation/lfx-self-serve/issues/6264), the other two in [lfx-self-serve#7687](https://github.com/linuxfoundation/lfx-self-serve/issues/7687). The Org Dashboard already redirects to Self Serve |
| "While we are rewriting…" | The same behaviour is the spec, with the two additions named in the goal. Anything else is its own ticket |
| The two additions move the release date | Both are sized with the build. The CLA Maintainer role has five build tasks of its own |

## Exit criteria

- Every caller in the table uses the new service in production, and the old addresses only forward.
- Every signature that was in DynamoDB at the switch is in Postgres, verified row by row.
- For 30 days after the switch: no lost webhook or callback, and error rate and response time no worse than before (SC-006 in [spec.md](spec.md)).
- Permissions are decided only by Heimdall and OpenFGA. The ACS CLA roles and the `cla-service` gateway config are removed after one clean release cycle.
- The Lambda and API Gateway stacks are deleted. The DynamoDB tables are read-only and have an archive date.
- Runbooks, on-call notes and the production check are updated.

## Numbers (2026-12-16)

- API today: 315 routes, counting each path and method: 100 on `/v1` and `/v2`, 76 on `/v3`, 139 on `/v4`. About 65 places check permissions inside a handler.
- About 19 DynamoDB tables. Six Lambdas on DynamoDB streams, four on a schedule, one on SNS.
- Contributor Console: Angular 13, 8 routes, 26 components, about 6,400 lines. 25 backend calls in one file, 4 of them unused.
- Data (production, 2026-12-04): about 65,900 signed ICLAs, 82 CLA Groups, about 4,000 repositories.
- Last 12 months (2026-12-16): about 11,400 ICLAs signed from GitHub pull requests, 15 through Gerrit, 3 through GitLab, and 362 CCLAs. 3,605 enabled GitHub repositories and 16 enabled GitLab projects.
- DocuSign, week to 2026-12-21: 413 new ICLAs and 156 repeat envelopes, so about 600 repeats a month.
- Traffic in about ten weeks to 2026-12-16: about 7.2 million GitHub events, about 48,000 opens of the link on the PR check, about 5,000 ICLA signing requests.
- The two rewrites: a Go service on Postgres and a Nuxt 4 frontend in one repo each. Mentorship took about ten weeks from first commit to cutover. EasyCLA is larger, because four outside systems call it and its signatures are legal records.
