#!/usr/bin/env python3
# Copyright The Linux Foundation and each contributor to CommunityBridge.
# SPDX-License-Identifier: MIT
"""Read ACL matrix (ops#382) for both identities and anonymous.

ID1 (CLA manager of the fixture companies): own-company reads 200, group-wide / other-company / sanctioned
reads 403. ID2: expectations are derived from its current user-service cla-manager scopes (what Self Serve
reads) - 403 everywhere unless a scope on the fixture organization exists (then 200). Anonymous: 401.
Also records the identity reads (my-clas, identities, permissions) and the fixture CCLA shape.
"""
import json
import os
import sys
import urllib.parse

sys.path.insert(0, os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "lib"))
import e2e  # noqa: E402

c = e2e.cfg
ID1, ID2 = c("ID1"), c("ID2")
PROJ, GRP, CO, SFID, CCLA = c("PROJECT_SFID"), c("CLA_GROUP"), c("COMPANY_ID"), c("COMPANY_SFID"), c("COMPANY_CCLA")
CO2, SFID2, CCLA2 = c("COMPANY2_ID"), c("COMPANY2_SFID"), c("COMPANY2_CCLA")
SANCT_ID, SANCT_SFID = c("SANCTIONED_ID"), c("SANCTIONED_SFID")
OTHER_ORG, OTHER_CO, OTHER_PROJ = c("OTHER_ORG_SFID"), c("OTHER_COMPANY_ID"), c("OTHER_PROJECT_SFID")
LENS_PROJ, LENS_GRP = c("LENS_PROJECT_SFID"), c("LENS_CLA_GROUP")
LENS_VIEWER = bool(LENS_PROJ and LENS_PROJ != PROJ)
CONTRIB = f"/v4/company/external/{SFID}/cla-group/{GRP}/corporate-contributors?companyID={CO}&pageSize=50"


def check_lens_page(cid, path, field):
    """Check the three Project Lens page formats without putting rows in the test summary."""
    events = field == "Events"
    key = "NextKey" if events else "lastKeyScanned"
    if LENS_VIEWER:
        for suffix, query in (("", ""), ("-SEARCH", "&searchTerm=LensNoMatch6898%40example.invalid")):
            name = f"R-ID1-LENS-{cid}{suffix}"
            ok, page = e2e.expect(name, ID1, 200, "GET", path + query)
            if not ok:
                continue
            rows = page.get(field) if isinstance(page, dict) else None
            if not events and isinstance(page, dict) and field in page and rows is None:
                rows = []  # Empty signature pages can have a null list.
            valid = (isinstance(rows, list) and all(isinstance(row, dict) for row in rows)
                     and isinstance(page.get(key, ""), str) and (not query or not rows))
            e2e.check(name + "-SHAPE", valid, f"expected {'empty ' if query else ''}{field} list and optional {key}")
    e2e.expect(f"R-ID2-LENS-{cid}-403", ID2, 403, "GET", path)
    e2e.expect(f"R-ANON-LENS-{cid}", "anon", 401, "GET", path)


# ---- identity reads + scopes -------------------------------------------------
# authoritative source = ACS rolescopes (repo helper); the user-service feed only as fallback (it lags ACS by up to ~30 min)
PROJECT_SFIDS = [p for p in (PROJ, c("FOUNDATION_SFID")) if p]
st1 = e2e.identity_state(ID1, SFID, PROJECT_SFIDS)
st2 = e2e.identity_state(ID2, SFID, PROJECT_SFIDS)
_, id1_scopes = e2e.scopes(ID1)
_, id2_scopes = e2e.scopes(ID2)
e2e.info("SCOPES-ID1", f"{ID1} cla-manager scopes ({st1['source']}): {len(st1['pairs'])}; user-service feed: {len(id1_scopes)}", scopes=st1["pairs"][:40])
e2e.info("SCOPES-ID2", f"{ID2} cla-manager scopes ({st2['source']}): {len(st2['pairs'])}; user-service feed: {len(id2_scopes)}; contact orgs={st2['contact_orgs']}; roles={st2['roles']}", scopes=st2["pairs"][:40])
e2e.check("SCOPES-ID1-FIXTURE", st1["project_level"], f"{ID1} holds a cla-manager scope on the fixture organization {SFID} for {PROJECT_SFIDS} ({st1['source']})")
id2_org, id2_proj = st2["org_level"], st2["project_level"]
id2_other = OTHER_ORG in st2["manager_orgs"] or OTHER_ORG in st2["contact_orgs"]
id1_other = OTHER_ORG in st1["manager_orgs"] or OTHER_ORG in st1["contact_orgs"]
e2e.info("SCOPES-ID2-STATE", f"{ID2} on the fixture organization: org-level reads expected {'200' if id2_org else '403'} "
         f"(manager orgs={st2['manager_orgs']}, contact orgs={st2['contact_orgs']}), project-level reads expected {'200' if id2_proj else '403'} "
         f"(pairs={st2['pairs']}) [{st2['source']}]")
if st2["source"] != "acs":
    e2e.info("SCOPES-SOURCE-LAG", "ACS helper unavailable (AWS credentials?) - identity state derived from the user-service feed, which may lag ACS by ~30 min")

for who in (ID1, ID2):
    e2e.expect(f"I-{who}-MY-CLAS", who, 200, "GET", "/v4/my-clas?pageSize=100")
    e2e.expect(f"I-{who}-IDENTITIES", who, 200, "GET", "/v4/my-clas/identities")
e2e.expect("I-ANON-MY-CLAS", "anon", 401, "GET", "/v4/my-clas")
e2e.expect("I-ANON-COMPANY-EXTERNAL", "anon", 401, "GET", f"/v4/company/external/{SFID}")
e2e.expect("I-ANON-CCLA", "anon", 401, "GET", f"/v4/signatures/project/{PROJ}/company/{CO}")
e2e.expect("I-ANON-PROJECT-CLA-GROUPS", "anon", 401, "GET", f"/v4/foundation/{PROJ}/cla-groups")

# ---- ID1: own company reads 200 ------------------------------------------------
own = [
    ("R-ID1-COMPANY-EXT", f"/v4/company/external/{SFID}"),
    ("R-ID1-COMPANY-INT", f"/v4/company/{CO}"),
    ("R-ID1-COMPANY-EXT-GROUPS", f"/v4/company/external/{SFID}/cla-groups"),
    ("R-ID1-CLA-MANAGERS-PROJ", f"/v4/company/{CO}/project/{PROJ}/cla-managers"),
    ("R-ID1-CLA-MANAGERS-GROUP", f"/v4/company/{CO}/cla-group/{GRP}/cla-managers"),
    ("R-ID1-CCLA", f"/v4/signatures/project/{PROJ}/company/{CO}"),
    ("R-ID1-ECLA-LIST", f"/v4/signatures/project/{PROJ}/company/{CO}/employee?pageSize=5"),
    ("R-ID1-ECLA-CSV", f"/v4/signatures/project/{GRP}/company/{CO}/employee/csv"),
    ("R-ID1-SIGNED-DOCUMENT", f"/v4/signatures/{CCLA}/signed-document"),
    ("R-ID1-ACTIVE-CLA-LIST", f"/v4/company/{CO}/project/{PROJ}/active-cla-list"),
    ("R-ID1-COMPANY-PROJECT-CLA", f"/v4/company/{SFID}/project/{PROJ}/cla"),
    ("R-ID1-CONTRIBUTORS", f"/v4/company/{CO}/project/{PROJ}/contributors?pageSize=5"),
    ("R-ID1-CORPORATE-CONTRIBUTORS", CONTRIB),
    ("R-ID1-EVENTS-COMPANY-PROJECT", f"/v4/company/{CO}/project/{PROJ}/events?pageSize=5"),
    ("R-ID1-METRICS-COMPANY", f"/v4/metrics/company/{CO}"),
    ("R-ID1-METRICS-COMPANY-PROJECT", f"/v4/metrics/company/{CO}/project/{PROJ}"),
    ("R-ID1-IS-DESIGNEE", f"/v4/company/{SFID}/user/{ID1}/claGroupID/{GRP}/is-cla-manager-designee"),
    ("R-ID1-CLA-GROUP-SEARCH", f"/v4/cla-group/search?searchTerm={e2e.urllib.parse.quote(c('CLA_GROUP_NAME')[:12])}&limit=3"),
]
for cid, path in own:
    e2e.expect(cid, ID1, 200, "GET", path)
# public /v3 route of the Contributor Console hand-off: the lens page of the CLA Group for a live Account, "" otherwise
lens_ok, lens = e2e.expect("R-ANON-ORG-LENS", "anon", 200, "GET", f"/v3/company/{CO}/cla-group/{GRP}/org-lens", base=c("LEGACY_API"))
if lens_ok:
    e2e.check("R-ANON-ORG-LENS-SHAPE", isinstance(lens, dict), f"the answer is a JSON object: {type(lens).__name__}")
if lens_ok and isinstance(lens, dict):
    lens_url = lens.get("orgLensURL")
    e2e.check("R-ANON-ORG-LENS-IDS", (lens.get("companyID"), lens.get("companySFID"), lens.get("claGroupID")) == (CO, SFID, GRP) and "foundationSFID" in lens,
              f"ids of the answer: {[lens.get(k) for k in ('companyID', 'companySFID', 'claGroupID', 'foundationSFID')]}")
    e2e.check("R-ANON-ORG-LENS-URL", lens_url == "" or (isinstance(lens_url, str) and lens_url.endswith(f"/org/{SFID}/easycla/{GRP}")), f"orgLensURL={lens_url!r}")
e2e.expect("R-ANON-ORG-LENS-UNKNOWN-COMPANY", "anon", 404, "GET", f"/v3/company/00000000-0000-4000-8000-000000000000/cla-group/{GRP}/org-lens", base=c("LEGACY_API"))
# company search and website lookup of the Contributor Console; CATALOGUE_SEARCH=1 where cla-catalogue-search-enabled-<stage> is on
if c("COMPANY_NAME"):
    st, found = e2e.call("anon", "GET", c("LEGACY_API") + "/v3/organization/search?"
                         + urllib.parse.urlencode({"companyName": c("COMPANY_NAME"), "include-signing-entity-name": "false"}))
    rows = [r for r in (found.get("list") or [])] if isinstance(found, dict) else []
    mine = [r for r in rows if isinstance(r, dict) and r.get("organization_id") == SFID]
    e2e.check("R-ANON-COMPANY-SEARCH", st == 200 and len(mine) == 1,
              f"status={st} rows={len(rows)}; the fixture company is listed {len(mine)} time(s), has_b2b_account={[r.get('has_b2b_account') for r in mine]}")
    if c("CATALOGUE_SEARCH") == "1":
        e2e.check("R-ANON-COMPANY-SEARCH-CATALOGUE", st == 200 and bool(rows) and all(isinstance(r, dict) and r.get("has_b2b_account") is True for r in rows),
                  f"every one of the {len(rows)} listed companies is a Salesforce account")
        e2e.expect("R-ANON-COMPANY-LOOKUP-SHARED-DOMAIN", "anon", 404, "GET", "/v4/company/lookup?websiteName=gmail.com")
    else:
        e2e.skip("R-ANON-COMPANY-SEARCH-CATALOGUE", "CATALOGUE_SEARCH is not 1: the search reads the Organization Service")
else:
    e2e.skip("R-ANON-COMPANY-SEARCH", "COMPANY_NAME not configured")
e2e.expect("R-ID1-MANAGER-REQUESTS", ID1, (200, 403), "GET", f"/v4/company/{CO}/project/{PROJ}/cla-manager/requests")
e2e.expect("R-ID1-EVENTS-PROJECT", ID1, (200, 403), "GET", f"/v4/events/project/{PROJ}?pageSize=3")
if c("FOUNDATION_SFID"):
    e2e.expect("R-ID1-EVENTS-FOUNDATION", ID1, (200, 403), "GET", f"/v4/events/foundation/{c('FOUNDATION_SFID')}?pageSize=3")
# the EasyCLA call behind the Project Lens CLA group list: a CLA manager has no v1 project role on the read fixture,
# the lens fixture is a separate project where ID1 holds one (never PROJECT_SFID: it would open the 403 checks below)
e2e.expect("R-ID1-PROJECT-CLA-GROUPS-403", ID1, 403, "GET", f"/v4/foundation/{PROJ}/cla-groups")
if LENS_VIEWER:
    _, lens_groups = e2e.expect("R-ID1-LENS-CLA-GROUPS", ID1, 200, "GET", f"/v4/foundation/{LENS_PROJ}/cla-groups")
    lens_group_ids = [g["cla_group_id"] for g in (lens_groups.get("list") or [] if isinstance(lens_groups, dict) else [])
                      if isinstance(g, dict) and isinstance(g.get("cla_group_id"), str) and g["cla_group_id"]]
    e2e.check("R-ID1-LENS-CLA-GROUPS-IDS", bool(lens_group_ids) and (not LENS_GRP or LENS_GRP in lens_group_ids),
              f"{len(lens_group_ids)} CLA group(s) of {LENS_PROJ}, LENS_CLA_GROUP={LENS_GRP or '(not set)'}")
    # what the Project Lens server accepts: any other shape is its 502
    lens_list = lens_groups.get("list") if isinstance(lens_groups, dict) else None
    lens_shape = isinstance(lens_list, list) and all(
        isinstance(g, dict) and isinstance(g.get("cla_group_id"), str) and g["cla_group_id"]
        and (g.get("project_list") is None or (isinstance(g["project_list"], list) and all(isinstance(p, dict) for p in g["project_list"])))
        for g in lens_list)
    e2e.check("R-ID1-LENS-CLA-GROUPS-SHAPE", lens_shape,
              "every CLA group is an object with a non-empty cla_group_id and a project_list that is absent or a list of objects")
    e2e.expect("R-ID2-LENS-CLA-GROUPS-403", ID2, 403, "GET", f"/v4/foundation/{LENS_PROJ}/cla-groups")
    # the other reads PCC makes today and the Project Lens takes over: 200 with a project role, 403 without, 401 anonymous
    lens_grp = LENS_GRP or (lens_group_ids[0] if lens_group_ids else "")
    lens_row = next((g for g in lens_list or [] if isinstance(g, dict) and g.get("cla_group_id") == lens_grp), {})
    e2e.check("R-ID1-LENS-CLA-GROUP-TEMPLATE", bool(lens_row) and all(isinstance(lens_row.get(k), str) for k in ("icla_pdf_url", "ccla_pdf_url"))
              and (lens_row.get("template_id") is None or isinstance(lens_row["template_id"], str)),
              f"template fields of CLA group {lens_grp[:8]}: " + ", ".join(f"{k}={'set' if lens_row.get(k) else 'empty'}" for k in ("template_id", "icla_pdf_url", "ccla_pdf_url")))
    lens_projects = [p.get("project_sfid") for p in lens_row.get("project_list") or [] if isinstance(p, dict) and p.get("project_sfid")]
    lens_p = LENS_PROJ if LENS_PROJ in lens_projects or not lens_projects else lens_projects[0]
    lens_reads = [
        ("GITHUB-ORGS", f"/v4/project/{LENS_PROJ}/github/organizations", 200),
        ("GITHUB-REPOS", f"/v4/project/{LENS_PROJ}/github/repositories", 200),
        ("GITLAB-ORGS", f"/v4/project/{LENS_PROJ}/gitlab/organizations", 200),
        ("GITLAB-REPOS", f"/v4/project/{LENS_PROJ}/gitlab/repositories", 200),
        ("EVENTS-FOUNDATION-CSV", f"/v4/events/foundation/{LENS_PROJ}/csv", 200),
        ("EVENTS-PROJECT-CSV", f"/v4/events/project/{lens_p}/csv", 200),
    ]
    if lens_grp:
        lens_reads.append(("GERRITS", f"/v4/cla-group/{lens_grp}/project/{lens_p}/gerrits", 200))
        # a disabled agreement type answers before the authorization (200 empty list / CSV, 400 bundle); 404 = no bundle built yet
        if lens_row.get("icla_enabled"):
            lens_reads += [
                ("ICLA-LIST", f"/v4/cla-group/{lens_grp}/icla/signatures?pageSize=5", 200),
                ("ICLA-CSV", f"/v4/signatures/project/{lens_grp}/icla/csv", 200),
                ("ICLA-PDFS", f"/v4/signatures/project/{lens_grp}/icla/pdfs", (200, 404)),
            ]
        if lens_row.get("ccla_enabled"):
            lens_reads += [
                ("CCLA-CSV", f"/v4/signatures/project/{lens_grp}/ccla/csv", 200),
                ("CCLA-PDFS", f"/v4/signatures/project/{lens_grp}/ccla/pdfs", (200, 404)),
                ("CORPORATE-CONTRIBUTORS", f"/v4/cla-group/{lens_grp}/corporate-contributors?companyID={CO}&pageSize=5", 200),
            ]
    for cid, path, want in lens_reads:
        e2e.expect(f"R-ID1-LENS-{cid}", ID1, want, "GET", path)
        e2e.expect(f"R-ID2-LENS-{cid}-403", ID2, 403, "GET", path)
        e2e.expect(f"R-ANON-LENS-{cid}", "anon", 401, "GET", path)
    ok, templates = e2e.expect("R-ID1-TEMPLATES", ID1, 200, "GET", "/v4/template")
    if ok:
        e2e.check("R-ID1-TEMPLATES-SHAPE", isinstance(templates, list) and bool(templates) and all(isinstance(t, dict) and t.get("ID") and t.get("Name") for t in templates),
                  f"{len(templates) if isinstance(templates, list) else 0} template(s), each with ID and Name")
        if isinstance(templates, list) and lens_row.get("template_id"):
            e2e.check("R-ID1-LENS-TEMPLATE-NAME", any(t.get("ID") == lens_row["template_id"] for t in templates if isinstance(t, dict)),
                      f"the template of CLA group {lens_grp[:8]} is in the template list")
    e2e.expect("R-ANON-TEMPLATES", "anon", 401, "GET", "/v4/template")
    e2e.expect("R-ID1-LENS-FOUNDATION-MAPPING", ID1, 200, "GET", f"/v4/foundation-mapping?foundationSFID={LENS_PROJ}")
    e2e.expect("R-ANON-LENS-FOUNDATION-MAPPING", "anon", 401, "GET", f"/v4/foundation-mapping?foundationSFID={LENS_PROJ}")
else:
    e2e.skip("R-ID1-LENS-CLA-GROUPS", "LENS_PROJECT_SFID not configured (or equal to PROJECT_SFID)")
    # ID2 and anonymous still have to be denied on the ordinary read fixture.
    lens_grp, lens_p = GRP, PROJ
    lens_row = {"icla_enabled": bool(c("ID1_ICLA")), "ccla_enabled": bool(CCLA)}
lens_foundation = LENS_PROJ if LENS_VIEWER else c("FOUNDATION_SFID")
if lens_foundation:
    check_lens_page("EVENTS-FOUNDATION", f"/v4/events/foundation/{lens_foundation}?pageSize=5", "Events")
check_lens_page("EVENTS-PROJECT", f"/v4/events/project/{lens_p}?pageSize=5", "Events")
if lens_grp and lens_row.get("icla_enabled"):
    # The Lens also shows invalidated ICLAs. Omitting both flags lists only active ones.
    check_lens_page("ICLA-SIGNED", f"/v4/cla-group/{lens_grp}/icla/signatures?signed=true&pageSize=5", "list")
if lens_grp and lens_row.get("ccla_enabled"):
    check_lens_page("CCLA-LIST", f"/v4/signatures/project/{lens_grp}?signatureType=ccla&claType=ccla&signed=true&approved=true&pageSize=5",
                    "signatures")
if CO2:
    e2e.expect("R-ID1-COMPANY2-EXT", ID1, 200, "GET", f"/v4/company/external/{SFID2}")
    e2e.expect("R-ID1-COMPANY2-CCLA", ID1, 200, "GET", f"/v4/signatures/project/{PROJ}/company/{CO2}")
    e2e.expect("R-ID1-COMPANY2-SIGNED-DOCUMENT", ID1, 200, "GET", f"/v4/signatures/{CCLA2}/signed-document")
    e2e.expect("R-ID1-COMPANY2-CSV", ID1, 200, "GET", f"/v4/signatures/project/{GRP}/company/{CO2}/employee/csv")

# ICLA pdf link: discover ID1's ICLA from my-clas (config ID1_ICLA wins when set)
code, body = e2e.call(ID1, "GET", e2e.v4("/v4/my-clas?pageSize=100"))
clas = (body or {}).get("clas") or [] if isinstance(body, dict) else []
icla = c("ID1_ICLA") or next((r.get("signatureID") for r in clas if r.get("claType") == "icla"), "")
if icla:
    e2e.expect("R-ID1-ICLA-PDF", ID1, 200, "GET", f"/v4/my-clas/{icla}/pdf")
else:
    e2e.skip("R-ID1-ICLA-PDF", f"{ID1} has no ICLA in my-clas on {e2e.ENV}")
e2e.info("R-ID1-MY-CLAS-SHAPE", f"{len(clas)} rows: " + ", ".join(f"{r.get('claType')}/{r.get('status')}" for r in clas[:12]))

# ---- ID1: refused reads 403 -----------------------------------------------------
e2e.expect("R-ID1-GROUP-WIDE-LIST-403", ID1, 403, "GET", f"/v4/signatures/project/{GRP}?pageSize=1")
e2e.expect("R-ID1-CCLA-BY-ID-PROJECT-SCOPE", ID1, (403, 200), "GET", f"/v4/signatures/id/{CCLA}", note="(project-scope route, 403 for company managers)")
if OTHER_CO:
    e2e.expect("R-ID1-OTHER-COMPANY-CCLA-403", ID1, 403, "GET", f"/v4/signatures/project/{PROJ}/company/{OTHER_CO}")
    e2e.expect("R-ID1-OTHER-COMPANY-ECLA-403", ID1, 403, "GET", f"/v4/signatures/project/{PROJ}/company/{OTHER_CO}/employee?pageSize=1")
if OTHER_PROJ:
    e2e.expect("R-ID1-OWN-COMPANY-OTHER-GROUP", ID1, (200, 403), "GET", f"/v4/signatures/project/{OTHER_PROJ}/company/{CO}")
if SANCT_SFID:
    e2e.expect("R-ID1-SANCTIONED-COMPANY-EXT-403", ID1, 403, "GET", f"/v4/company/external/{SANCT_SFID}")
    e2e.expect("R-ID1-SANCTIONED-CCLA-403", ID1, 403, "GET", f"/v4/signatures/project/{PROJ}/company/{SANCT_ID}")
else:
    e2e.skip("R-ID1-SANCTIONED-403", f"SANCTIONED_* not configured for {e2e.ENV}")
if OTHER_ORG:
    if id1_other:
        e2e.skip("R-ID1-OTHER-ORG-403", f"{ID1} holds a cla-manager scope on {OTHER_ORG} on {e2e.ENV} - cannot assert 403")
    else:
        e2e.expect("R-ID1-OTHER-ORG-403", ID1, 403, "GET", f"/v4/company/external/{OTHER_ORG}")
        e2e.expect("R-ID1-OTHER-ORG-GROUPS-403", ID1, 403, "GET", f"/v4/company/external/{OTHER_ORG}/cla-groups")

# ---- ID2: derived from its (authoritative) scopes, per route class ---------------------------------------------------
# org-level class: admitted by the organization half of any cla-manager scope or by the org `contact` role (gateway rule +
# backend IsUserAuthorizedForOrganization / isUserHaveAccessToCLAProjectOrganization's organization-only fallback)
want_org = 200 if id2_org else 403
for cid, path in [
    ("COMPANY-EXT", f"/v4/company/external/{SFID}"),
    ("COMPANY-EXT-GROUPS", f"/v4/company/external/{SFID}/cla-groups"),
    ("CORPORATE-CONTRIBUTORS", f"/v4/company/external/{SFID}/cla-group/{GRP}/corporate-contributors?pageSize=1"),
    ("CCLA", f"/v4/signatures/project/{PROJ}/company/{CO}"),
    ("EVENTS-COMPANY-PROJECT", f"/v4/company/{CO}/project/{PROJ}/events?pageSize=1"),
    ("CLA-MANAGERS", f"/v4/company/{CO}/project/{PROJ}/cla-managers"),
]:
    e2e.expect(f"R-ID2-{cid}-{want_org}", ID2, want_org, "GET", path)
# project-level class: the gateway requires a cla-manager scope pairing the project (or its foundation) with the organization
want_proj = 200 if id2_proj else 403
for cid, path in [
    ("ECLA-LIST", f"/v4/signatures/project/{PROJ}/company/{CO}/employee?pageSize=1"),
    ("ECLA-CSV", f"/v4/signatures/project/{GRP}/company/{CO}/employee/csv"),
    ("SIGNED-DOCUMENT", f"/v4/signatures/{CCLA}/signed-document"),
]:
    e2e.expect(f"R-ID2-{cid}-{want_proj}", ID2, want_proj, "GET", path)
# known (pre-existing): the company metrics route performs no organization check - 200 for any signed-in user today
e2e.expect("R-ID2-METRICS-COMPANY-KNOWN", ID2, None, "GET", f"/v4/metrics/company/{CO}", note="(known: no org check on metrics/company, 200 for any user today)")
id2_fixture = id2_org or id2_proj
e2e.expect("R-ID2-GROUP-WIDE-LIST-403", ID2, 403, "GET", f"/v4/signatures/project/{GRP}?pageSize=1")
e2e.expect("R-ID2-PROJECT-EVENTS-403", ID2, 403, "GET", f"/v4/events/project/{PROJ}?pageSize=1")
e2e.expect("R-ID2-COMPANY-BY-ID", ID2, None, "GET", f"/v4/company/{CO}")
if CO2 and SFID2 not in st2["manager_orgs"] and SFID2 not in st2["contact_orgs"]:
    e2e.expect("R-ID2-COMPANY2-EXT-403", ID2, 403, "GET", f"/v4/company/external/{SFID2}")
    e2e.expect("R-ID2-COMPANY2-SIGNED-DOCUMENT-403", ID2, 403, "GET", f"/v4/signatures/{CCLA2}/signed-document")
if OTHER_ORG and not id2_other:
    e2e.expect("R-ID2-OTHER-ORG-403", ID2, 403, "GET", f"/v4/company/external/{OTHER_ORG}")
# ---- fixture CCLA shape (read as ID1 - also the baseline of the negative writes below) ------------------------------
def fixture_ccla():
    code, body = e2e.call(ID1, "GET", e2e.v4(f"/v4/signatures/project/{PROJ}/company/{CO}"))
    sigs = (body or {}).get("signatures") or [] if isinstance(body, dict) else []
    return code, next((s for s in sigs if s.get("signatureID") == CCLA), sigs[0] if sigs else {})


def acl_of(row):
    return sorted(a.get("lfUsername") or a.get("username") or "" for a in row.get("signatureACL") or [])


def emails_of(row):
    # approval-list items are objects {approval_item: ..., date_added: ...} (swagger/common/corporate-signature.yaml)
    return [x.get("approval_item") if isinstance(x, dict) else x for x in row.get("emailApprovalList") or []]


code, row = fixture_ccla()
baseline_ok = code == 200 and row.get("signatureID") == CCLA
# negative writes with the no-role identity: nothing may change on the fixture. The approval-list and Auto-ECLA routes
# authorize against the CCLA's signatureACL (v2/signatures/handlers.go), so ID2 on that ACL would make them legitimate.
# Without a confirmed baseline the undo below could not tell an acceptance from a failed read, so the probes stay off.
# Like every fixture mutation they also stay off under ALLOW_FIXTURE_WRITES=0: a regressed refusal would change the fixture
# and the undo itself writes to it as ID1.
if not baseline_ok:
    e2e.skip("W-ID2-NEGATIVE-WRITES", f"baseline read of the fixture CCLA failed (http {code}, signatureID={row.get('signatureID')}) - negative writes not sent")
elif c("ALLOW_FIXTURE_WRITES", "0") != "1":
    e2e.skip("W-ID2-NEGATIVE-WRITES", f"ALLOW_FIXTURE_WRITES={c('ALLOW_FIXTURE_WRITES', '0')}: negative writes (and their {ID1} undo) not sent")
elif id2_fixture or ID2 in acl_of(row):
    e2e.skip("W-ID2-NEGATIVE-WRITES", f"{ID2} currently holds the fixture scope or is on the CCLA's ACL - negative writes not applicable")
else:
    neg_email = f"e2e-neg-{ID2}-{e2e.TAG}@example.invalid"
    e2e.expect("W-ID2-APPROVAL-PUT-403", ID2, 403, "PUT", f"/v4/signatures/project/{PROJ}/company/{CO}/clagroup/{GRP}/approval-list",
               {"AddEmailApprovalList": [neg_email]})
    # a valid cla-manager-user body (firstName/lastName/userEmail are required - swagger cla.v2.yaml): an invalid one is
    # refused by the request validation with 422 before the handler's authorization runs; ID2's own e-mail keeps a regressed
    # acceptance exactly what the undo below removes. An acceptance would also e-mail ID2 (and the fixture's managers), so
    # this one probe additionally needs ALLOW_EMAIL (the identity_boundary manager-request probe follows the same rule)
    if c("ALLOW_EMAIL", "0") != "1":
        e2e.skip("W-ID2-CLA-MANAGER-POST-403", f"ALLOW_EMAIL={c('ALLOW_EMAIL', '0')}: a regressed acceptance would e-mail {ID2} and the fixture's CLA managers")
    else:
        e2e.expect("W-ID2-CLA-MANAGER-POST-403", ID2, 403, "POST", f"/v4/company/{CO}/project/{PROJ}/cla-manager",
                   {"firstName": c("ID2_FIRST"), "lastName": c("ID2_LAST"), "userEmail": c("ID2_EMAIL")})
    e2e.expect("W-ID2-AUTO-ECLA-PUT-403", ID2, 403, "PUT", f"/v4/signatures/company/{CO}/clagroup/{GRP}/ecla-auto-create", {"auto_create_ecla": True})
    # an unexpected acceptance is undone right away (as ID1) so the fixture keeps its baseline
    code_after, after = fixture_ccla()
    undo = []
    if code_after != 200 or after.get("signatureID") != CCLA:
        undo.append(("re-read", code_after))
    else:
        if neg_email in emails_of(after):
            undo.append(("approval-list", e2e.call(ID1, "PUT", e2e.v4(f"/v4/signatures/project/{PROJ}/company/{CO}/clagroup/{GRP}/approval-list"), {"RemoveEmailApprovalList": [neg_email]})[0]))
        if bool(after.get("autoCreateECLA")) != bool(row.get("autoCreateECLA")):
            undo.append(("auto-ecla", e2e.call(ID1, "PUT", e2e.v4(f"/v4/signatures/company/{CO}/clagroup/{GRP}/ecla-auto-create"), {"auto_create_ecla": bool(row.get("autoCreateECLA"))})[0]))
        if ID2 in acl_of(after):
            undo.append(("cla-manager", e2e.call(ID1, "DELETE", e2e.v4(f"/v4/company/{CO}/project/{PROJ}/cla-manager/{ID2}"))[0]))
    e2e.check("W-ID2-NEGATIVE-WRITES-NO-CHANGE", not undo, f"fixture CCLA unchanged after the refused writes={not undo}" + (f"; undone as {ID1}: {undo}" if undo else ""))

e2e.check("R-FIXTURE-CCLA-PRESENT", baseline_ok,
          f"fixture CCLA {CCLA[:8]} present: signed={row.get('signatureSigned')} approved={row.get('signatureApproved')} autoCreateECLA={row.get('autoCreateECLA')} "
          f"managers={[a.get('lfUsername') or a.get('username') for a in row.get('signatureACL') or []]} "
          f"lists={ {k: len(row.get(k) or []) for k in ('emailApprovalList', 'domainApprovalList', 'githubUsernameApprovalList', 'githubOrgApprovalList', 'gitlabUsernameApprovalList', 'gitlabOrgApprovalList')} }")
with open(os.path.join(e2e.EVIDENCE_DIR, "fixture-ccla.private.json"), "w") as fh:
    json.dump(row, fh, indent=1)
e2e.summary_line()
sys.exit(0 if e2e.COUNTS["FAIL"] == 0 else 1)
