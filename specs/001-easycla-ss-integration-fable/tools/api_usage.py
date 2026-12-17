#!/usr/bin/env python3

# Copyright The Linux Foundation and each contributor to CommunityBridge.
# SPDX-License-Identifier: MIT

"""Build the EasyCLA API usage snapshot.

It joins three things:
  1. the routes the API defines: swagger for /v3 and /v4, the legacy router for /v1 and /v2;
  2. production request counts per route, exported from Datadog;
  3. the API paths found in the code of each caller.

Usage:
  python3 api_usage.py --counts counts.tsv --from 2026-10-09 --to 2026-12-16 \\
      --out ../05-api-usage-2026-12-16.md

--counts is a file with one line per Datadog resource name, "<calls><TAB><method>_<path>",
or the JSON the Datadog query returned with those lines in a "rows" list. The query is:
  sum:trace.http.server.request.hits{service:easycla-backend,env:prod} by {resource_name}.as_count()
Do not commit the counts file: raw resource names can hold user names.

The API definitions are read with git from --api-ref, and the callers' code from the default
branch of each caller repo (origin/HEAD).
Nothing is checked out or changed. A caller repo that is not cloned is skipped.
"""

import argparse
import json
import pathlib
import re
import subprocess

RETIRING = ("Corporate CLA Console (retires in M3.3)", "PCC EasyCLA module (replaced by M4)",
            "Org Dashboard (retiring)", "v1 Corporate Console (old, still deployed)",
            "v1 Project Console (old, still deployed)", "v1 Contributor Console (old, still deployed)")
TESTS = "EasyCLA tests and scripts (this repo)"
# The v1 consoles were removed from this repo in 2022 but are still deployed. This is the last commit that had them.
OLD_CONSOLES_REF = "9568cf0c8^"
OLD_CONSOLES = {RETIRING[3]: "cla-frontend-corporate-console", RETIRING[4]: "cla-frontend-project-console",
                RETIRING[5]: "cla-frontend-contributor-console"}
UI_CALLERS = ("Self Serve server", "Contributor Console") + RETIRING
EXCLUDE = [":(exclude)*.spec.ts", ":(exclude)*.spec.js", ":(exclude)*.md", ":(exclude)*e2e*",
           ":(exclude)*test*", ":(exclude)*mock*"]

# Callers that are not code we can scan: the routes they use are known from the backend.
MANUAL = {
    "GitHub (webhook, PR link, login)": {
        "/v2/github/activity", "/v4/github/activity", "/v2/github/installation",
        "/v2/repository-provider/github/sign/{}/{}/{}", "/v2/user-from-session"},
    "GitLab (webhook, MR link, login)": {
        "/v4/gitlab/activity", "/v4/repository-provider/gitlab/sign/{}/{}/{}",
        "/v4/gitlab/oauth/callback", "/v4/gitlab/user/oauth/callback"},
    "DocuSign (callbacks, return to the PR)": {
        "/v4/signed/individual/{}/{}/{}", "/v4/signed/corporate/{}/{}",
        "/v4/signed/gitlab/individual/{}/{}/{}/{}", "/v4/signed/gerrit/individual/{}",
        "/v4/signed/self-serve/individual/{}", "/v2/return-url/{}"},
    "Gerrit (agreement link)": {"/v2/gerrit/{}/{}/agreementurl.html"},
    "Links in EasyCLA e-mails": {"/v3/signatures/{}/{}/icla/pdf"},
    "Health checks and API docs": {
        "/v2/health", "/v3/ops/health", "/v4/ops/health", "/v3/ops/version", "/v4/ops/version",
        "/v3/api-docs", "/v4/api-docs", "/v3/swagger.json", "/v4/swagger.json"},
}
# Paths the scan misses because the caller builds them in two steps. Checked by hand in the code.
EXTRA = {
    "Self Serve server": {"/v4/company/external/{}/cla-group/{}/corporate-contributors"},
    "PCC EasyCLA module (replaced by M4)": {"/v4/events/project/{}", "/v4/events/foundation/{}"},
}
ORDER = ["Self Serve server", "Contributor Console", "GitHub (webhook, PR link, login)",
         "GitLab (webhook, MR link, login)", "DocuSign (callbacks, return to the PR)",
         "Links in EasyCLA e-mails", "Gerrit login check (Auth0 action)", "Gerrit (agreement link)",
         "Health checks and API docs", *RETIRING, TESTS]


def git(repo, *args):
    done = subprocess.run(["git", "-C", str(repo), *args], capture_output=True, text=True)
    # git grep ends with 1 when it finds nothing. Anything else is an error: a missing ref or file.
    if done.returncode and not (args[0] == "grep" and done.returncode == 1):
        raise SystemExit(f"git {' '.join(args)} failed in {repo}: {done.stderr.strip()}")
    return done.stdout


def segments(path):
    """Path as a list of segments, with every parameter written as {}."""
    out = []
    for seg in path.split("?")[0].strip("/").split("/"):
        if seg == "":
            continue
        out.append("{}" if ("{" in seg or seg.startswith(":")) else seg.lower())
    return out


# ---- 1. routes the API defines -------------------------------------------------------------

def swagger_routes(text, base):
    routes, path = [], None
    for line in text.splitlines():
        m = re.match(r"^  (/[^ ]*):\s*$", line)
        if m:
            path = m.group(1)
            continue
        m = re.match(r"^    (get|post|put|delete|patch):", line)
        if m and path:
            routes.append((m.group(1).upper(), base + path))
    return routes


def router_routes(text):
    routes, prefix = [], ""
    for line in text.splitlines():
        m = re.search(r'\.Route\("([^"]+)"', line)
        if m:
            prefix = m.group(1)
            continue
        m = re.search(r'\.(Get|Post|Put|Delete|Patch|HandleFunc)\("([^"]+)"', line)
        if m:
            method = "ANY" if m.group(1) == "HandleFunc" else m.group(1).upper()
            routes.append((method, prefix + m.group(2)))
    return routes


def defined_routes(easycla, ref):
    found = []
    found += router_routes(git(easycla, "show", f"{ref}:cla-backend-legacy/internal/api/router.go"))
    found += swagger_routes(git(easycla, "show", f"{ref}:cla-backend-go/swagger/cla.v1.yaml"), "/v3")
    found += swagger_routes(git(easycla, "show", f"{ref}:cla-backend-go/swagger/cla.v2.yaml"), "/v4")
    seen, routes = set(), []
    for method, template in found:
        if (method, template) in seen:
            continue
        seen.add((method, template))
        routes.append({"method": method, "template": template, "segs": segments(template),
                       "gen": template.split("/")[1], "calls": 0, "callers": []})
    return routes


def same(have, want):
    """A literal segment fits. Datadog writes a file extension as "._asset" and swagger.json as "swagger"."""
    return (have == want or (have.endswith("._asset") and want.startswith(have[:-len("_asset")]))
            or (have == "swagger" and want == "swagger.json"))


def best(routes, segs, method=None, observed=False):
    """Defined routes that fit a path.

    In a path from a caller's code, {} fits anything. In an observed path, {} is a masked value
    and fits a parameter; it may fit one literal when nothing else fits, because Datadog also
    masks some fixed words. A literal may fit one parameter: an ID that was not masked."""
    for masked_literals in ((0, 1) if observed else (99,)):
        hits = []
        for r in routes:
            if len(r["segs"]) != len(segs):
                continue
            if method and r["method"] not in (method, "ANY"):
                continue
            exact = loose = masked = 0
            for have, want in zip(segs, r["segs"]):
                if have == "{}":
                    masked += want != "{}"
                elif same(have, want):
                    exact += 1
                elif want == "{}":
                    loose += 1
                else:
                    break
            else:
                if loose <= 1 and masked <= masked_literals:
                    hits.append((loose + masked, -exact, r))
        if hits:
            top = min(h[:2] for h in hits)
            return [h[2] for h in hits if h[:2] == top]
    return []


# ---- 2. traffic ----------------------------------------------------------------------------

def load_counts(path):
    text = pathlib.Path(path).read_text()
    if text.lstrip().startswith("{"):
        data = json.loads(text)
        data = data.get("value", data)
        lines = data["rows"]
    else:
        lines = text.splitlines()
    rows = []
    for line in lines:
        if "\t" not in line:
            continue
        calls, name = line.split("\t", 1)
        m = re.match(r"^([a-z]+)_(/.*)$", name.strip())
        if m:
            rows.append((int(float(calls)), m.group(1).upper(), m.group(2)))
    return rows


def observed_segments(path):
    out = []
    for seg in path.strip("/").split("/"):
        if seg == "":
            continue
        masked = re.fullmatch(r"_[a-z0-9\-]+_?", seg) or re.fullmatch(r"\d+", seg)
        out.append("{}" if masked else seg.lower())
    return out


# ---- 3. paths in the callers' code ---------------------------------------------------------

def paths_in_lines(lines):
    out = set()
    for line in lines:
        s = line.strip()
        if s.startswith(("//", "*", "/*")):
            continue
        s = re.sub(r"\$\{[^}]*\}", "{}", s)
        s = re.sub(r"\$[A-Za-z_]\w*", "{}", s)
        s = re.sub(r"['\"`]\s*\+\s*[\w.()\[\]?!]+\s*\+\s*['\"`]", "{}", s)
        s = re.sub(r"['\"`]\s*\+\s*[\w.()\[\]?!]+", "{}'", s)
        for m in re.finditer(r"/v[1-4]/[A-Za-z0-9_\-/{}.:]*", s):
            segs = segments(m.group(0).rstrip("."))
            if len(segs) > 1:
                out.add("/" + "/".join(segs))
    return out


def scan(repo, pathspecs):
    return paths_in_lines(git(repo, "grep", "-h", "-E", "v[1-4]/", "origin/HEAD", "--", *pathspecs).splitlines())


def pcc_paths(repo):
    """PCC builds every URL from a base that already ends in /v4."""
    text = git(repo, "show", "origin/HEAD:apps/v1-backend/src/modules/cla-services/model/index.ts")
    urls, out = {}, set()
    for m in re.finditer(r"(\w+):\s*`\$\{this\.service\}/([^`]*)`", text):
        urls[m.group(1)] = "/v4/" + m.group(2)
    for m in re.finditer(r"`\$\{this\.urls\.(\w+)\}([^`]*)`", text):
        if m.group(1) in urls:
            out.add("/" + "/".join(segments(urls[m.group(1)] + re.sub(r"\$\{[^}]*\}", "{}", m.group(2)))))
    return out


def corp_paths(repo):
    """The Corporate Console backend does the same."""
    text = git(repo, "show", "origin/HEAD:backend/src/data/cla-api.ts")
    first = "company|events|metrics|project|signatures|foundation-mapping|user|cla-group|request-"
    out = set()
    for m in re.finditer(r"['\"`]/?((?:" + first + r")[^'\"`]*)['\"`]", text):
        s = re.sub(r"\$\{formatQueryString\}", "", m.group(1))
        out.add("/" + "/".join(segments("/v4/" + re.sub(r"\$\{[^}]*\}", "{}", s))))
    return out


def caller_paths(repos, easycla, api_ref):
    sources = {
        "Self Serve server": ("lfx-self-serve", lambda r: scan(r, ["apps/lfx-one/src/server/*cla*", "packages/shared/src/*cla*"] + EXCLUDE)),
        "Contributor Console": ("easycla-contributor-console", lambda r: scan(r, ["src/app"] + EXCLUDE)),
        "Gerrit login check (Auth0 action)": ("auth0-terraform", lambda r: scan(r, ["src/actions/fetch_groups.js"])),
        RETIRING[0]: ("lfx-corp-cla-console", corp_paths),
        RETIRING[1]: ("lfx-pcc", lambda r: scan(r, ["apps/*cla*"] + EXCLUDE) | pcc_paths(r)),
        RETIRING[2]: ("org-dashboard", corp_paths),
    }
    paths, scanned, skipped = {}, [], []
    for name, (repo_name, extract) in sources.items():
        repo = repos / repo_name
        if not (repo / ".git").exists():
            skipped.append(repo_name)
            continue
        paths[name] = extract(repo) | EXTRA.get(name, set())
        scanned.append(f"`{repo_name}` at `{git(repo, 'rev-parse', '--short', 'origin/HEAD').strip()}`")
    for name, folder in OLD_CONSOLES.items():
        paths[name] = paths_in_lines(git(easycla, "grep", "-h", "-E", "v[1-4]/", OLD_CONSOLES_REF, "--",
                                         f"{folder}/src/ionic/services").splitlines())
    paths[TESTS] = paths_in_lines(git(easycla, "grep", "-h", "-E", "v[1-4]/", api_ref, "--", "tests/e2e", "tests/rest",
                                      "utils", ":(exclude)*.md").splitlines())
    scanned.append(f"the v1 consoles in this repo at `{OLD_CONSOLES_REF}`, and `tests/e2e`, `tests/rest` and `utils` at `{api_ref}`")
    paths.update(MANUAL)
    return paths, scanned, skipped


# ---- report --------------------------------------------------------------------------------

def table(rows, head):
    out = ["| " + " | ".join(head) + " |", "|" + "|".join("---:" if h == "Calls" else "---" for h in head) + "|"]
    out += ["| " + " | ".join(str(c) for c in row) + " |" for row in rows]
    return out


def main():
    here = pathlib.Path(__file__).resolve()
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--counts", required=True)
    ap.add_argument("--from", dest="start", required=True, help="first day of the window, YYYY-MM-DD")
    ap.add_argument("--to", dest="end", required=True, help="last day of the window, YYYY-MM-DD")
    ap.add_argument("--out", required=True)
    ap.add_argument("--easycla", default=str(here.parents[3]), help="checkout of this repo")
    ap.add_argument("--api-ref", default="origin/dev", help="git ref the API definitions are read from")
    ap.add_argument("--repos", default=None, help="folder that holds the caller repos (default: next to this repo)")
    ap.add_argument("--min-calls", type=int, default=10)
    ap.add_argument("--coverage-note", default="", help="text for the section on how complete the counts are")
    a = ap.parse_args()
    easycla = pathlib.Path(a.easycla)
    repos = pathlib.Path(a.repos) if a.repos else easycla.parent
    low = a.min_calls

    routes = defined_routes(easycla, a.api_ref)

    stray_names = stray_calls = preflight = 0
    unclear = {}
    for calls, method, path in load_counts(a.counts):
        if method in ("OPTIONS", "HEAD"):
            preflight += calls
            continue
        hit = best(routes, observed_segments(path), method, observed=True)
        if hit:
            hit[0]["calls"] += calls
            if len(hit) > 1:
                key = (method, tuple(r["template"] for r in hit))
                unclear[key] = unclear.get(key, 0) + calls
        else:
            stray_names += 1
            stray_calls += calls

    paths, scanned, skipped = caller_paths(repos, easycla, a.api_ref)
    for name, plist in paths.items():
        for p in plist:
            for r in best(routes, segments(p)):
                if name not in r["callers"]:
                    r["callers"].append(name)

    used = sorted((r for r in routes if r["calls"] >= low), key=lambda r: -r["calls"])
    quiet = [r for r in routes if r["calls"] < low]
    never = [r for r in routes if r["calls"] == 0]
    fmt = "{:,}".format
    row = lambda r: (r["method"], f"`{r['template']}`", fmt(r["calls"]))
    product = lambda r: set(r["callers"]) - set(RETIRING) - {TESTS}
    stays = [r for r in used if product(r)]
    retiring_only = [r for r in used if not product(r) and set(r["callers"]) & set(RETIRING)]
    tests_only = [r for r in used if r["callers"] == [TESTS]]
    orphan = [r for r in used if not r["callers"]]
    mine_of = lambda name: tests_only if name == TESTS else [r for r in used if name in r["callers"]]

    L = [f"# EasyCLA API usage, snapshot of {a.end}", ""]
    L += ["**Belongs to**: [Milestone 5 plan](05-milestone-k8s-v2-api-fable.md), section \"Which routes are rebuilt\" | **Next capture**: when the build of the new service starts", ""]
    L += ["## What this is", "",
          "Which routes of today's EasyCLA API were called in production, by which caller, and which were not called at all. It is the baseline for deciding which routes the new service needs.", "",
          f"- **Routes** are the ones the API defines: the legacy router for `/v1` and `/v2`, and the swagger files for `/v3` and `/v4`, read from `{a.api_ref}`.",
          f"- **Counts** come from Datadog: requests per route for `service:easycla-backend env:prod`, from {a.start} to {a.end}.",
          f"- **Callers** are taken from each caller's code. Where no code calls a route, the user agent in Datadog traces showed who does. A count is the total for the route. When two callers use the same route, the count is not split and the route appears under both.",
          f"- **Used** means {low} or more calls in the window. Preflight calls (`OPTIONS`, `HEAD`) are not counted.",
          "- **Limits**: a rare action can have no call in the window and still be needed. A caller is matched to a route by its path, not by the HTTP method, so where a path has several methods, each of them names the caller. Stream and scheduled Lambdas are not routes and do not show here.", ""]

    L += ["## Summary", ""]
    gens = [("`/v1` and `/v2`", ("v1", "v2")), ("`/v3`", ("v3",)), ("`/v4`", ("v4",))]
    rows = []
    for label, keys in gens:
        g = [r for r in routes if r["gen"] in keys]
        rows.append((label, len(g), sum(r["calls"] >= low for r in g), sum(0 < r["calls"] < low for r in g), sum(r["calls"] == 0 for r in g)))
    rows.append(("**All**", len(routes), len(used), len(quiet) - len(never), len(never)))
    L += table(rows, ["API", "Routes defined", f"{low} or more calls", f"1 to {low - 1} calls", "No call"]) + [""]
    L += [f"Of the {len(used)} used routes, {len(stays)} have a caller that stays, {len(retiring_only)} serve only UIs that retire, {len(tests_only)} are called only by our own tests and scripts, and {len(orphan)} have no caller identified.", ""]
    rows = []
    for name in ORDER:
        if name not in paths:
            continue
        mine = mine_of(name)
        idle = sum(1 for r in quiet if name in r["callers"])
        rows.append((name, len(mine), fmt(sum(r["calls"] for r in mine)), idle if name in UI_CALLERS else ""))
    rows.append(("No caller identified", len(orphan), fmt(sum(r["calls"] for r in orphan)), ""))
    L += table(rows, ["Caller", "Used routes", "Calls", f"Routes in its code with fewer than {low} calls"]) + [""]

    L += ["## How complete the counts are", ""]
    L += [a.coverage_note or "Not checked for this capture.", ""]
    L += [f"Traffic that matches no defined route: {fmt(stray_calls)} calls on {fmt(stray_names)} different paths. These are scanner probes and malformed links, and they are left out.", ""]
    if unclear:
        L += [f"{fmt(sum(unclear.values()))} calls fit more than one route, because Datadog masks the segment that tells the routes apart. They are counted for the first route named.", ""]
        L += table([(fmt(calls), method, ", ".join(f"`{t}`" for t in templates))
                    for (method, templates), calls in sorted(unclear.items(), key=lambda u: -u[1])],
                   ["Calls", "Method", "Routes that fit"]) + [""]

    L += ["## Used routes per caller", ""]
    for name in ORDER:
        mine = mine_of(name)
        if mine:
            note = ["Only the routes that nothing else calls.", ""] if name == TESTS else []
            L += [f"### {name}", ""] + note + table([row(r) for r in mine], ["Method", "Route", "Calls"]) + [""]
    L += ["### No caller identified", "",
          "Each of these needs its caller found before the route list is final.", ""]
    L += (table([row(r) for r in orphan], ["Method", "Route", "Calls"]) if orphan else ["None."]) + [""]

    L += [f"## Routes with fewer than {low} calls", "",
          "These are the candidates that are not rebuilt. The last column names a caller whose code can still call the route.", ""]
    for label, keys in gens:
        g = sorted((r for r in quiet if r["gen"] in keys), key=lambda r: (r["template"], r["method"]))
        L += [f"### {label}", ""]
        L += table([(r["method"], f"`{r['template']}`", fmt(r["calls"]), ", ".join(r["callers"])) for r in g],
                   ["Method", "Route", "Calls", "In the code of"]) + [""]

    L += ["## How to repeat", "",
          "1. Export the request counts per route from Datadog for the new window: `sum:trace.http.server.request.hits{service:easycla-backend,env:prod} by {resource_name}.as_count()`. Save them as lines of `calls<TAB>resource name`. Do not commit that file: raw names can hold user names.",
          "2. Run `python3 tools/api_usage.py --counts <file> --from <day> --to <day> --out 05-api-usage-<day>.md` from this folder. It reads the API definitions and the callers' code with git and changes nothing.",
          "3. Compare with this file. A route that lost its traffic after a UI retired does not need to be rebuilt.", ""]
    L += ["Callers' code scanned at the default branch of each repo: " + ", ".join(scanned) + "."
          + (" Not cloned, so not scanned: " + ", ".join(skipped) + "." if skipped else "")]
    pathlib.Path(a.out).write_text("\n".join(L) + "\n")
    print(f"defined {len(routes)} | used {len(used)} (stays {len(stays)}, retiring only {len(retiring_only)}, tests only {len(tests_only)}, no caller {len(orphan)})"
          f" | 1-{low - 1} calls {len(quiet) - len(never)} | no call {len(never)} | stray {stray_names} paths, {stray_calls} calls | preflight {preflight}")


if __name__ == "__main__":
    main()
