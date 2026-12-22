<!-- Copyright The Linux Foundation and each contributor to CommunityBridge.
SPDX-License-Identifier: CC-BY-4.0 -->

# EasyCLA as built — LFX Self Serve Migration (M1–M3)

**As-built note, not the reviewed architecture document.** It describes the legacy EasyCLA backend as it runs
after M3. M5 ([lfx-self-serve#7354](https://github.com/linuxfoundation/lfx-self-serve/issues/7354)) replaces
that backend with a new LFX v2 service, whose architecture document will be `docs/architecture.md` in
[linuxfoundation/lfx-easycla](https://github.com/linuxfoundation/lfx-easycla).

**Scope**: the architecture **as built** of the EasyCLA → LFX Self Serve migration through **M3** — cross-component
contracts, authorization, and external dependencies. Not EasyCLA's internal design: for that see
[CLAUDE.md](../../CLAUDE.md) (layout, build) and [docs/MY_CLAS_API.md](../MY_CLAS_API.md) (endpoint reference).

**This is a roll-up.** The reviewed decision record is
[architecture-proposal.md](architecture-proposal.md) (P1–P10, reviewed 2026-07-20;
P10 approved 2026-07-28) and
[role-mapping-feasibility.md](role-mapping-feasibility.md) (code-cited authorization
analysis). Where they disagree with this document on a design decision (P1–P10), **they are the record and this
is stale**. For implementation status, rollout and flag state, this document is newer and wins.

**Milestone status (2026-12-22).** M1–M3 serve production traffic. Each launched behind a LaunchDarkly flag; all
three flags were removed on 2026-11-06 ([lfx-self-serve#5231](https://github.com/linuxfoundation/lfx-self-serve/issues/5231)).
M3 continues in two follow-on releases, M3.2 and M3.3. **M4 is in build and M5 is planned**
([below](#after-m3)).

| # | Milestone | Status | Retires |
|---|---|---|---|
| [M1](../../specs/001-easycla-ss-integration-fable/01-milestone-read-only-me-lens-fable.md) | Read-only "My CLAs" (Me lens) | **Live in production** | — |
| [M2](../../specs/001-easycla-ss-integration-fable/02-milestone-sign-cla-fable.md) | Sign-CLA entry + My CLAs actions; hands off to the Contributor Console | **Live in production** | — |
| [M3](../../specs/001-easycla-ss-integration-fable/03-milestone-ccla-org-lens-fable.md) | CCLA management (Organization lens, being renamed Company lens) | **Live in production** since 2026-10-19. M3.2 (create a company from the lens, [lfx-self-serve#3797](https://github.com/linuxfoundation/lfx-self-serve/issues/3797)) is live since 2026-11-18; M3.3 (import the remaining companies and stop linking to the Console, [lfx-self-serve#5633](https://github.com/linuxfoundation/lfx-self-serve/issues/5633)) is in progress | Corporate CLA Console **+ its GraphQL BFF**, after M3.3 ([lfx-self-serve#6264](https://github.com/linuxfoundation/lfx-self-serve/issues/6264)) |

---

## 1. Shape of the system

**Strangler pattern (P1)**: Self Serve becomes a *new client* of the existing EasyCLA APIs. No business logic
is reimplemented in SS, and **enforcement — roles, Approved Lists, sanctions, PR gating — stays in EasyCLA**
through M1–M3. SS holds no CLA storage and caches no agreement data beyond request scope.

```mermaid
flowchart TB
    subgraph clients["Clients"]
        SS["LFX Self Serve<br/>Me lens: M1–M2 · Org lens: M3"]
        CTC["Contributor Console<br/>(runs the signing ceremony)"]
        CCC["Corporate CLA Console + GraphQL BFF<br/>(retires after M3.3)"]
        PCC["PCC EasyCLA module<br/>(unchanged until M4)"]
    end
    GW["lfx-gateway (Traefik)<br/>JWT signature + issuer · ACS authorization (OPA) · injects X-ACL"]
    subgraph backend["EasyCLA backend (system of record; not re-platformed before M5)"]
        V4["cla-backend-go — /v3 + /v4 Lambdas"]
        LEG["cla-backend-legacy — /v1 + /v2"]
    end
    DDB[("DynamoDB — 19 tables<br/>+ S3 signed PDFs")]
    DS["DocuSign<br/>(server-side, v2/sign)"]
    ACS["ACS — CLA roles<br/>(LFX v1 service, own DB)"]
    US["user-service / org-service<br/>(LFX v1)"]
    AUTH["Auth0<br/>(+ Management API)"]

    SS --> GW
    CTC --> GW
    CCC --> GW
    PCC --> GW
    CTC --> LEG
    GW --> V4
    V4 --> DDB
    V4 --> DS
    V4 --> ACS
    V4 --> US
    V4 --> AUTH
    SS -.->|"M2 hand-off: signUrl"| CTC
```

Two facts shape everything else:

- **Two API surfaces are in the blast radius.** `cla-backend-go` serves `/v3` (us-east-1) and `/v4`
  (us-east-2, LFX-Platform-integrated); `cla-backend-legacy` serves `/v1`+`/v2`, which contributor flows still
  call and which **stays until M5** (P7). Even a "UI-only" milestone touches two backends.
- **The Contributor Console stays load-bearing.** M2 shipped as a hand-off *to* the Console, which keeps
  running the signing ceremony; the PR-check remediation link is unchanged. Console and `easycla-landing-page`
  retirement is **deferred to a future product decision**, not attached to any milestone.

---

## 2. Authorization

**Layer 1 — lfx-gateway.** Validates the JWT's **signature and issuer only** (the **audience check is
explicitly disabled**), authorizes username/path/method against ACS permissions (an OPA authorizer
reading an ACS bundle from S3, not a request-time warden call), 403s on denial, and injects a
base64-encoded `X-ACL` plus `X-Username`/`X-Email`.

**Layer 2 — v4 handlers.** As a general rule v4 does **no JWT validation of its own**: `SwaggerAuth`
base64-decodes `X-ACL` into an `authUser`, and handlers match the scope **type + ID** against the request's
project/company SFIDs — the part the gateway cannot do, since ACS only sees the URL. The scope's `Role` field
is never consulted.

Consequences for every client:

- **Authorization keys on the user's identity (LF username)**, not on which Auth0 client or audience minted
  the token — which is why SS needed no gateway, auth, or token-infrastructure change to call v4 (P3).
- **Handlers trust `X-ACL`**, so the gateway is the authorization boundary and v4's invoke permissions are what
  must keep it the only path. **This has not been audited** — the spike scoping those permissions was never
  run. Treat it as a requirement to verify, not an established property.
- **One exception** (P10): the My CLAs and `prepare-sign` handlers re-verify the bearer against Auth0 JWKS in-handler, because an
  `azp` claim is only trustworthy on a signature the handler checked itself
  (`cla-backend-go/auth/trusted_caller.go`). That path is **inactive in any stage whose allow-list SSM
  parameter is unset**; there the general rule describes every request.

### Roles: bridge, don't migrate (P2)

CLA authority is **ACS role+scope tuples** (`cla-manager`, `cla-signatory`, `cla-manager-designee`) held in
ACS, an LFX v1 service with its own database. **No CLA object types exist in the OpenFGA model**, so V2 ReBAC
cannot express CLA authority; modeling it is deferred to M5.

SS therefore **bridges rather than copies**: it gates UI on the user's **self permission check**
(`POST user-service/v1/me/permissions/checks`) — the same ACS permission data the gateway enforces, so UI gating and
gateway enforcement normally agree — and handles 403s gracefully instead of out-predicting enforcement. SS
builds no permission-string evaluator. The endpoint has no decommission timeline (ARCH-406, 2026-07-31).

Three ACS properties leak into UX and cannot be designed away here: assignment is **asynchronous**, authorize
responses are cached **~30 minutes** (so revocations linger), and grants are **one-company-at-a-time**.
Separately, whether a **staff-admin scope** satisfies a check is **per endpoint, not a blanket rule** —
handlers pass `utils.ALLOW_ADMIN_SCOPE` or `utils.DISALLOW_ADMIN_SCOPE`, and ALLOW dominates (~79 call sites
vs ~10). Approved List writes disallow it; most CLA writes do not. Clients must not assume it is excluded.

Rejected, for the record: copying CLA into OpenFGA now (non-enforcing, and a third eventually-consistent truth
on an async pipeline), and mapping org-admin to CLA-manager (`b2b_org#writer` has no project dimension).

### Tokens (P3)

SS calls EasyCLA with **user-scoped access tokens, never ID tokens**, via its existing api-gw-audience
refresh-token exchange. No M2M by default. The load-bearing claim is `http://lfx.dev/claims/username`, which
Auth0 stamps **only** on tokens whose audience matches `https://api-gw.(env.)platform.linuxfoundation.org/` —
a token minted for another audience reaches v4 without the username the whole chain keys on.

### Identity resolution for My CLAs

The contributors this serves are frequently **GitHub-only historical signers with no `lf_username`**, so
record-based verification alone wrongly returns empty. Resolution therefore lives **inside EasyCLA**: SS
forwards session-derived identity keys (LF username, verified emails, GitHub IDs/usernames) and EasyCLA
resolves, aggregates, deduplicates, and enforces ownership.

| Caller | Identity keys | Signature ownership |
|---|---|---|
| Untrusted (default) | every key verified against the caller's LF account via EasyCLA records, platform user-service, and the Auth0 Management API; unverifiable keys returned in `skippedIdentities` | enforced server-side; PDF route returns **404, never 403** |
| Admin / allow-listed `azp` | supplied directly, no per-key verification | enforced against the **supplied** set — such a caller can read another user's signatures and PDFs |

**The trusted-caller path (P10)** is active only in a stage whose allow-list SSM parameter
(`cla-ss-trusted-client-ids-{stage}`) names the SS client, and the verifier also requires the API Gateway
audience on the token. The earlier blocker is gone: SS no longer exposes its `apiGatewayToken` to users
([lfx-self-serve#2379](https://github.com/linuxfoundation/lfx-self-serve/pull/2379)). The `azp` mechanism is
sound only while the client is confidential and its tokens never reach a browser; at M5 it is meant to be
dropped in favour of EasyCLA calling the auth-service NATS RPC directly.

---

## 3. Cross-component contracts

### SS → EasyCLA (`/cla-service/v4` through lfx-gateway)

All integration goes through **one SS server-side `cla` module**, so an M5 re-platform has a single adapter
to rework. Through **M1–M2** the only raw EasyCLA user ID reaching the browser is in `prepare-sign`'s
`signUrl`, which embeds the user's UUID in the hand-off route. **M3 carries more**: its organization-list,
manager-request and ECLA-invalidation responses expose `userID`/`user_id`
([docs/M3_ORG_LENS_API.md](../M3_ORG_LENS_API.md)), which are internal EasyCLA user IDs, not LFX v1 IDs.
The v1 ID is the separate `userExternalID`; only that one falls under
[§v1-ID dependency](#v1-id-dependency-p9).

| Endpoint | Milestone | Contract |
|---|---|---|
| `GET /v4/my-clas` | M1 | identity-parameterized list; aggregation, dedup by `signatureID`, computed validity/status, ownership enforcement |
| `GET /v4/my-clas/{signatureID}/pdf` | M1 | 15-minute presigned S3 URL, **ICLA only**; fetch on click, never on page load |
| `GET /v4/my-clas/identities` | M1 | resolved-identity introspection; not consumed by the shipped UI |
| `GET /v4/my-clas/{signatureID}/cla-managers` | M2 | managers of the CCLA covering an owned ECLA |
| `POST /v4/my-clas/{signatureID}/cla-manager-requests` | M2 | emails an approval/removal/contact request and returns a generated request ID; logs a best-effort audit event, persists **no request record**, and **never** signature state |
| `GET /v4/cla-group/search` | M2 | CLA group / project / linked-org name and repo-URL resolution (in-process cache, ~30 min) |
| `POST /v4/self-serve/prepare-sign` | M2 | verifies identity, creates the EasyCLA user record if missing, writes a one-day `active_signature:{userID}` session record, returns the Console hand-off `signUrl` |
| `POST /v4/self-serve/request-corporate-signature` | M3 | initiates CCLA signing. Self-signing: 400 unless both `authority_acked` and `embargo_acked` are set. With `send_as_email` the named signatory signs by email instead: the acks are not required, but `cla_group_id`, `authority_name` and `authority_email` are |

**M3's other routes are documented in [docs/M3_ORG_LENS_API.md](../M3_ORG_LENS_API.md):** the company
`cla-groups` read, `corporate-contributors`, the manager and acknowledgement write operations, and
sanctioned-company write gating. The org lens also reuses the Corporate Console's existing v4 operations
(Approved List CRUD, employee acknowledgements, CLA-manager add/remove/designee, signed-CLA and activity views).

### SS → Contributor Console (M2 hand-off)

SS resolves a CLA group, then hands off; the Console's decision screen owns the ICLA-vs-ECLA choice. GitHub
goes through `prepare-sign` (the server verifies the returned `githubId` matches the chosen linked account);
**Gerrit** redirects directly, signing under LF SSO; **GitLab-only CLA groups are blocked by design** — SS
cannot yet verify a GitLab identity. The return URL is host-validated.

### Guardrails

The first two are **M2 scope**, not program-wide: M3 moves the Corporate Console's manager-facing operations
into SS, which includes both server-side CCLA signing initiation
(`POST /v4/self-serve/request-corporate-signature`, above) and manager-initiated ECLA invalidation. The rest
hold through M3.

- **M2 only** — SS runs **no signing ceremony** and makes **no signing-initiation calls**; `prepare-sign` only
  prepares the hand-off.
- **M2 only** — SS makes **no invalidation writes** from the My CLAs surface (legal decision, 2026-08):
  a contributor cannot invalidate their own agreement. Invalidation is a CLA-manager action
  (`signature_approved = false`), in the Corporate Console today and in the M3 org lens after.
  **Sanctions screening is separate**: it sets the company's `is_sanctioned` flag, surfacing as **Revoked**,
  not Invalidated — the two must never share wording.
- **DocuSign never moves** (P4): envelope state, webhooks, and PDF storage stay in `v2/sign`; clients only
  fetch a `sign_url` and redirect. **Email-based CCLA signatory signing is preserved** (P8) — the signatory is
  never forced into SS or LF SSO.
- **Cutover was flag-gated** (P5): each lens launched dark behind a LaunchDarkly flag. All three flags
  (`my-clas-enabled`, `my-clas-m2-enabled`, `org-lens-cla-m3-enabled`) were removed on 2026-11-06
  ([lfx-self-serve#5231](https://github.com/linuxfoundation/lfx-self-serve/issues/5231)), so **no flag rollback remains**: reverting a lens now means a Self Serve release. No
  milestone through M3 writes data a rollback would strand. The SSM PR-check redirect base was never used as
  a lever (**M2 deliberately left it unchanged**). **Taking the Corporate Console out of the flows (M3.3) is not
  flag-reversible**: it changes routing and entry points (email, designee links). Email links and the
  Contributor Console hand-off switch per company: to the lens when the company sits on a live Salesforce
  Account, to the Console otherwise.

### v1-ID dependency (P9)

v4 payloads still carry LFX **v1** user-service and org-service IDs. user-service deprecation is
anticipated (users collapse to email/username references); org-service has **no announced deprecation** —
the v2 model keeps true B2B orgs. Either way, SS must not
hard-depend on v1 IDs it cannot resolve later: users resolve via the `lfx.lookup_v1_user_sfid.by_username` /
`.by_email` NATS RPCs, orgs via the v1 org service on the api-gw secondary token.

---

## 4. External dependencies

| Dependency | Used for | Contract note |
|---|---|---|
| **lfx-gateway** (Traefik) | routing + layer-1 authorization | The gateway route needs no change — `cla-service.yaml` sends anything off its unauthenticated path allow-list to the `secured` router (jwks + ACS). Each new operation also needs a companion ACS resource + permission declared in `acs-cli/services/11-cla-service.yaml`, but the acs-cli sync's create path (`sync/resources.go: buildResourcePayload`) never sends `object_type_id` on `POST /v1/api/resources` — every new resource lands as the server's default type regardless of the YAML, so registering the YAML alone is not sufficient. Dev required a manual `PUT /resources/{id}` per resource plus a refresh of the OPA bundle data the gateway authorizer reads from S3 (a warden/resource cache flush alone does not reach it) before scope checks worked (see `docs/M3_ORG_LENS_API.md`); the same manual step applies to every new operation in every environment |
| **ACS** (LFX v1) | CLA role+scope truth | async assignment; ~30-min authorize cache; one-company-at-a-time grants. With the SSM flag `cla-acs-direct-roles-enabled-{stage}` on, EasyCLA grants CLA roles directly in ACS instead of through the Org Service |
| **user-service / org-service** (LFX v1) | self permission checks; identity and org resolution | v1 IDs may not remain resolvable — see P9 |
| **lfx-v2-member-service** (LFX v2) | finding or creating the Salesforce Account when a company is created from the lens (M3.2) | the v1 org-service learns of a new Account only after its own sync, so role grants for a new company must not wait on it |
| **Auth0** (+ Management API) | authentication; identity linking; JWKS | the `http://lfx.dev/claims/username` claim is audience-conditional |
| **DocuSign** | e-signature | server-side only, in `v2/sign` |
| **DynamoDB + S3** | 19 tables; signed PDFs | unchanged through M3; PDFs served as presigned URLs |
| **Sanctions Screening Service** | OFAC/embargo screening | sets **Revoked**; system-owned, never set by SS |
| **GitHub** (public org membership) | evaluating whether an ECLA is still covered by an Approved List | a lookup failure makes a row **unevaluable**, not invalid (`EvaluateUserApproval`) |
| **LaunchDarkly** | dark launch of each lens (historical) | the three lens flags (`my-clas-enabled`, `my-clas-m2-enabled`, `org-lens-cla-m3-enabled`) were removed on 2026-11-06 |
| **Salesforce**, via LFX Platform APIs | project/company records | reached through the platform services, not directly |
| **Elasticsearch / Snowflake** | CLA metrics/analytics the Corporate Console's BFF aggregates | **M3 only** — inherited when the BFF is retired; audit usage before porting |
| **Email / notification services** | CLA-manager requests, designee and signatory invitations | **M3 only** for the Console's flows; M2's requests already send mail from v4 |

---

## 5. Known architectural tensions

Recorded because they constrain M3 design, not as a defect list:

- **Two stores of CLA-manager truth.** ACS scopes gate Approved List edits; the DynamoDB signature ACL
  (`CurrentUserInACL`) governs other paths. Written at different times by different code, they can disagree.
- **Enforcement is uneven across v4 write paths**, so SS must mirror v4's actual behavior rather than present a
  uniform permission model over it.
- **UI/enforcement drift is structural.** The ACS cache and async assignment mean a correct UI gate can still
  be followed by a 403. Handle the 403; do not predict it.
- **M3 is not "migrate a console."** It is an Angular 13/NgRx frontend (~161 components) *plus* a GraphQL BFF
  (~648 files, 20+ queries / 8 mutations) aggregating v4 REST, Salesforce, and analytics stores. The BFF's
  logic must be absorbed or replaced, not just its screens.

---

## After M3

**M4 — EasyCLA administration in the Project lens.** In build since 2026-12
([lfx-self-serve#6700](https://github.com/linuxfoundation/lfx-self-serve/issues/6700)): PCC's EasyCLA module moves
into the Self Serve Project lens on the same ACS roles. Until it ships PCC's EasyCLA module remains the only place
project admins configure EasyCLA.
[Design option](../../specs/001-easycla-ss-integration-fable/04-milestone-project-lens-pcc-fable.md).

**M5 — EasyCLA API as an LFX V2 Kubernetes service** (DynamoDB → Postgres). Where Heimdall,
NATS-native integration, OpenFGA modeling of CLA objects, and retirement of the Lambda/API-GW stack (including
the legacy `/v1`+`/v2` surface) land.
[Design option](../../specs/001-easycla-ss-integration-fable/05-milestone-k8s-v2-api-fable.md).

M5 is planned ([lfx-self-serve#7354](https://github.com/linuxfoundation/lfx-self-serve/issues/7354), target end of
March 2027). Its architecture is documented in the new service's repository, not here.
