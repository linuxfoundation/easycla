# Milestone 4 — EasyCLA in the Project Lens; PCC module retired after a parallel period

**Status**: Planned (2026-12-04) | **Epic**: [lfx-self-serve#6700](https://github.com/linuxfoundation/lfx-self-serve/issues/6700) | **Depends on**: M1–M3 plumbing | **Retires**: PCC EasyCLA module, after a parallel period | **Effort**: L for parity, plus M to L for the CLA Maintainer role
**Spec**: [spec.md](spec.md) | **Overview**: [00-overview-fable.md](00-overview-fable.md)

> This replaces the 2026-07 "Not planned" version. The facts below were checked on 2026-12-04 in `lfx-pcc`, `lfx-self-serve`, `acs-cli`, `cla-backend-go` and the production data mirror.

## Goal

Project teams do in the Self Serve Project Lens everything they do with EasyCLA in PCC today: CLA Groups, templates, GitHub, GitLab and Gerrit repositories, signatures and the activity log. PCC keeps its EasyCLA module for a limited period as a fallback, with a banner pointing to the lens, and the module is removed after that period.

The target is **feature parity**. A new product rule is added only when it costs no more than the PCC behaviour.

The one new feature is the **CLA Maintainer role**. The product owner asked on 2026-12-08 for it to ship with M4. It is planned in its own story, [lfx-self-serve#6812](https://github.com/linuxfoundation/lfx-self-serve/issues/6812), because it needs its own design.

Screens: [prototype](https://github.com/linuxfoundation/easyclav2-migration-planning/blob/main/Mockups/M4/EasyCLA_M4_prototype.html) and [use-case checklist](https://github.com/linuxfoundation/easyclav2-migration-planning/blob/main/Mockups/M4/EasyCLA_M4_use_cases.html).

## How it works

```mermaid
flowchart LR
    UI["Project Lens<br/>EasyCLA pages"] --> BFF["Self Serve server<br/>v2 project ID to Salesforce ID"]
    BFF -->|"user's own token"| GW["lfx-gateway + ACS<br/>v1 roles decide"]
    GW --> V4["EasyCLA v4 API<br/>unchanged"]
    V4 --> PS["v1 Project Service"]
```

1. **Same API.** Self Serve calls the existing EasyCLA `/v4` endpoints with the signed-in user's own token, as in M1–M3. PCC calls the same endpoints the same way.
2. **Same people, same powers.** EasyCLA keeps deciding from the user's v1 (ACS) project roles. The lens asks the permission checks PCC asks (`user-service /me/permissions/checks`) to show or hide actions. EasyCLA authorization does not change for today's roles and no OpenFGA model is added. The CLA Maintainer role is the one addition; its design task decides where the role lives.
3. **IDs.** The lens knows v2 project IDs; EasyCLA needs Salesforce project IDs. The Self Serve server converts them with the lookup it already has (`lfx.lookup_v1_mapping`). EasyCLA keeps reading the v1 Project Service.
4. **Roll-out.** Everything stays behind a feature flag until QA signs off parity. Then the lens and PCC run in parallel for a limited period: PCC shows a banner pointing to the lens and stays as the fallback. Both use the same API, data and roles, so nothing needs syncing.

### Who can do what (unchanged from PCC)

| v1 role on the project | EasyCLA rights |
|---|---|
| Program roles: `project-manager`, `community-program-manager`, `lf-program-manager`, `cla-program-manager`, `formation-team` | Everything |
| `lf-executive`, `lf-admin`, `lf-operations` | Everything except invalidating an ICLA |
| `admin` | Create and edit CLA Groups; read repositories, signatures and activity |
| `viewer` | Read |

Source: `acs-cli/services/11-cla-service.yaml`.

The program roles are not LF staff only: ACS lists `project-manager` and `community-program-manager` as external roles, and people outside LF have managed repositories on some projects.

Self Serve's Manage and View roles are a separate system and grant no EasyCLA rights in M4. A project admin added only in Self Serve sees no EasyCLA until they hold a v1 role.

## Scope

| # | Area | What the lens does |
|---|---|---|
| 1 | Access | Menu entry for Active projects, feature flag, permission checks, project ID lookup |
| 2 | CLA Groups | List for the project; detail with enrolled projects; template view and PDF download |
| 3 | Repositories | GitHub: add an org, install the app, enforce per repository or on all, auto-enable, branch protection. GitLab: connect a group, enforce, disconnect. Gerrit: list and unlink |
| 4 | Signatures | ICLAs: search, invalidate with a reason. CCLAs: CLA Managers, approval criteria, approved contributors. PDF downloads and CSV exports |
| 5 | Activity | Search the log, export to CSV |
| 6 | Create and edit | Wizard (name, CLA types, template, preview, projects); edit; enroll and unenroll projects |
| 7 | Finish | QA against the PCC feature list, product docs, banner in PCC pointing to the lens |
| 8 | CLA Maintainers | A new role per CLA Group, with its tab and notification switches. Own story: [lfx-self-serve#6812](https://github.com/linuxfoundation/lfx-self-serve/issues/6812) |

Order: areas 1–5 first, because they are the daily work. Area 6 follows, because only 6 to 8 CLA Groups are created per year. Area 7 closes the milestone. Area 8 starts now with its design task and is built alongside the others once the design is decided.

All calls are `/v4` endpoints PCC already uses; the full list is in `lfx-pcc/apps/v1-backend/src/modules/cla-services/model/index.ts`.

Two things that are simpler than they look:

- **GitHub app install needs no callback.** PCC opens GitHub in a new tab, the user clicks "I'm Done Installing", and the list reloads. The lens does the same.
- **The wizard's project picker.** PCC reads the project hierarchy from the v1 Project Service. The lens reads it from v2 and converts the IDs. A project that is already in a CLA Group cannot be picked, as today.

## Rules

| Rule | In M4 | Why |
|---|---|---|
| Only LF staff can create a CLA Group | Yes, built last as its own task | Stakeholder decision. A planned difference from PCC, which also lets the `admin` role and program role holders outside LF staff create. LF staff means the ACS `lf-staff` role, the check PCC uses for exports. A rule in the lens screens only: EasyCLA's access rules do not change, and PCC keeps its own rule while it runs in parallel |
| Each CLA Manager has an e-mail link | Yes | It is a `mailto:` link |
| PDF downloads and CSV exports | LF staff only | PCC already limits almost all of them to LF staff; the lens limits all of them |
| Invalidation e-mail to the contributor | Already there | EasyCLA sends it today |
| Re-signing after an invalidation | Stays blocked | Current behaviour since M2; under discussion in [lfx-self-serve#6668](https://github.com/linuxfoundation/lfx-self-serve/issues/6668) |
| Project status | Active only | Stakeholder decision. In PCC only an Active project can create a CLA Group, and no Formation - Engaged project uses EasyCLA today |
| CLA Maintainer role and its notification switches | Yes, own story [lfx-self-serve#6812](https://github.com/linuxfoundation/lfx-self-serve/issues/6812) | Product owner, 2026-12-08. A new role, not PCC parity: it needs storage, a way into the lens and an architecture decision, so its design task comes first |
| Permissions from Self Serve's Manage and View roles | After M4 | Needs a design with the architect |
| Delete a CLA Group, add a Gerrit instance | No | PCC also answers "contact support" |
| "CCLA requires ICLA" option | No | No CLA Group uses it |
| PCC EasyCLA module | Stays for a limited period, with a banner | Fallback if the lens has a problem. PCC keeps its own rules during that period. Removal is a follow-up with an end date |

## Risks

| Risk | Handling |
|---|---|
| A Self Serve project admin without a v1 role sees no EasyCLA | Clear message in the lens; the support doc explains how to get the v1 role |
| ACS answers are cached for about 30 minutes | A new role can take that long to show; say so in the support doc |
| A project has no v1 to v2 ID mapping | The lens shows "EasyCLA is not available" instead of failing; list such projects during QA |
| Company Lens CLA components are tied to a company | Build project components; reuse the small pieces (PDF download, activity table) |
| The prototype's sub-project rules are stricter than PCC | Decide per story; parity wins in M4 |
| The CLA Maintainer design is not decided | It is the first task. The backend cannot start before the architect confirms where the role lives, so this sets the M4 date |
| The parallel period never ends | Set the end date when the lens goes live; no changes to the PCC module meanwhile |

## Exit criteria

- A project can be set up end to end in the Project Lens: CLA Group, template, GitHub org, repositories, and the EasyCLA check passes on a test pull request.
- Every "Covered" use case in the checklist passes in the lens for the same users who can do it in PCC, apart from the two LF-staff-only rules above.
- Product docs describe EasyCLA in the Project Lens.
- PCC shows a banner pointing to the lens, and the removal of its EasyCLA module has a ticket with an end date.
- The CLA Maintainer story meets its own exit criteria.

## Numbers (production, 2026-12-04)

- 82 CLA Groups; 6 to 8 created per year since 2024.
- About 4,000 repositories, about 370 added per year. 39 are GitLab, none added since 2024.
- 61 invalidated ICLAs out of about 65,900 signed.
- 10 projects are Formation - Engaged; none has a CLA Group or a repository in EasyCLA.
