#!/usr/bin/env python3
# Copyright The Linux Foundation and each contributor to CommunityBridge.
# SPDX-License-Identifier: MIT
"""Project Lens Create CLA Group wizard. These endpoints use POST even for the previews."""
import os
import sys

sys.path.insert(0, os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "lib"))
import e2e  # noqa: E402

if e2e.ENV != "dev" or e2e.NO_WRITES:
    e2e.skip("W-LENS-WIZARD", "dev only, requires POST")
    sys.exit(0)

c = e2e.cfg
viewer, other = c("ID1"), c("ID2")
project, group_name = c("LENS_PROJECT_SFID"), c("CLA_GROUP_NAME")
if not project or project == c("PROJECT_SFID") or not group_name:
    e2e.skip("W-LENS-WIZARD", "requires a separate LENS_PROJECT_SFID and an existing CLA_GROUP_NAME")
    sys.exit(0)

# A project viewer can read templates. The gateway checks separate create permissions for the wizard.
view, create, validate, preview = [f"{resource}:project:{project}" for resource in
                                    ("cla_group:view", "cla_group_create:create", "cla_group_validate:create", "template_preview:create")]
checks = [view, create, validate, preview]
ok, grants = e2e.expect("W-LENS-PERMISSIONS", viewer, 200, "POST", "/me/permissions/checks", checks, base=c("USER_SERVICE"))
if not ok:
    sys.exit(1)
if not isinstance(grants, dict) or not all(isinstance(grants.get(key), bool) for key in checks):
    e2e.check("W-LENS-PERMISSIONS-SHAPE", False, "expected one boolean per permission")
    sys.exit(1)
e2e.check("W-LENS-VIEW", grants[view], "ID1 can view the CLA Group")
e2e.check("W-LENS-CREATE-GRANTS", not grants[create] or (grants[validate] and grants[preview]),
          "the wizard requires both name validation and preview for a creator")

if not grants[validate]:
    e2e.expect("W-LENS-NAME-FORBIDDEN", viewer, 403, "POST", "/v4/cla-group/validate", {"cla_group_name": group_name})
else:
    for case, name, available in (("AVAILABLE", "EasyCLA Lens QA " + e2e.TAG, True), ("TAKEN", group_name, False)):
        ok, result = e2e.expect(f"W-LENS-NAME-{case}", viewer, 200, "POST", "/v4/cla-group/validate", {"cla_group_name": name})
        if ok:
            errors = result.get("validation_errors") if isinstance(result, dict) else None
            # A failed lookup also answers valid=false. The wizard needs the duplicate-name reason.
            taken = isinstance(errors, list) and bool(errors) and isinstance(errors[0], str) and "already exist" in errors[0].lower()
            e2e.check(f"W-LENS-NAME-{case}-RESULT", isinstance(result, dict) and result.get("valid") is available
                      and (available or taken), f"expected {case.lower()} name")

# Even if the permission check regresses, a missing template ID fails before any group is written.
e2e.expect("W-LENS-CREATE-FORBIDDEN", other, 403, "POST", "/v4/cla-group", {
    "cla_group_name": group_name, "foundation_sfid": project, "project_sfid_list": [project],
    "icla_enabled": True, "ccla_enabled": True, "ccla_requires_icla": False, "template_fields": {"TemplateID": ""},
})

values = {"PROJECT_NAME": "EasyCLA QA", "PROJECT_ENTITY_NAME": "Example Foundation", "CONTACT_EMAIL": "qa@example.invalid"}
ok, templates = e2e.expect("W-LENS-TEMPLATES", viewer, 200, "GET", "/v4/template")
if ok:
    candidates = templates if isinstance(templates, list) else []
    template = next((t for t in candidates if isinstance(t, dict) and t.get("ID") and t.get("Name")
                     and isinstance(t.get("metaFields"), list) and t["metaFields"]
                     and all(isinstance(f, dict) and f.get("templateVariable") in values for f in t["metaFields"])), None)
    e2e.check("W-LENS-TEMPLATE-FIELDS", bool(template), "a template can be filled from the three wizard fields")
    if template:
        fields = [dict(f, value=values[f["templateVariable"]]) for f in template["metaFields"]]
        for kind in ("icla", "ccla"):
            status, pdf = e2e.call(viewer, "POST", e2e.v4(f"/v4/template/preview?template_for={kind}"),
                                   {"TemplateID": template["ID"], "MetaFields": fields}, headers={"Accept": "application/pdf"})
            if grants[preview]:
                e2e.check(f"W-LENS-PREVIEW-{kind.upper()}", status == 200 and isinstance(pdf, str) and pdf.startswith("%PDF-"),
                          f"{kind} preview HTTP {status}, expected a PDF", http=status)
            else:
                e2e.check(f"W-LENS-PREVIEW-{kind.upper()}-FORBIDDEN", status == 403,
                          f"{kind} preview HTTP {status}, expected 403", http=status)
