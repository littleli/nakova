#!/usr/bin/env python3
"""Coordinate immutable Go module tags and gated GitHub release publication."""

import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import time

MODULE = "github.com/littleli/nakova"
MOD_FILES = {"caddy/go.mod", "caddy/go.sum"}


def run(*args, cwd=None, env=None):
    return subprocess.check_output(args, cwd=cwd, env=env, text=True).strip()


def git(*args):
    return run("git", *args)


def version_key(version):
    match = re.fullmatch(r"v(0|1)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?", version)
    if not match:
        raise ValueError("Use a canonical v0.x.y or v1.x.y version, optionally with a prerelease; v2+ requires new Go module paths")
    major, minor, patch, pre = match.groups()
    identifiers = []
    for token in pre.split(".") if pre else []:
        if token.isdigit() and len(token) > 1 and token.startswith("0"):
            raise ValueError("Numeric prerelease identifiers cannot have leading zeros")
        identifiers.append((0, int(token)) if token.isdigit() else (1, token))
    return int(major), int(minor), int(patch), pre is None, tuple(identifiers)


def tag_commit(tag):
    result = subprocess.run(["git", "show-ref", "--verify", "--quiet", "refs/tags/" + tag])
    if result.returncode == 1:
        return ""
    result.check_returncode()
    return git("rev-parse", "refs/tags/" + tag + "^{commit}")


def remote_main(branch):
    rows = git("ls-remote", "--exit-code", "origin", "refs/heads/" + branch).splitlines()
    if len(rows) != 1:
        raise ValueError("Cannot resolve the default branch")
    return rows[0].split()[0]


def core_requirement(text):
    versions = re.findall(r"(?m)^\s*(?:require\s+)?github\.com/littleli/nakova\s+(v\S+)(?:\s*//.*)?$", text)
    if len(versions) != 1 or re.search(r"(?m)^\s*replace\b", text):
        raise ValueError("Caddy must have one versioned core requirement and no replacements")
    return versions[0]


def verify_tags(state):
    version = state["version"]
    if tag_commit(version) != state["root_sha"] or tag_commit("caddy/" + version) != state["caddy_sha"]:
        raise ValueError("Release tag target changed or is missing; tags will never be rewritten")
    for key, tag in [("root_tag_object", version), ("caddy_tag_object", "caddy/" + version)]:
        if state.get(key) and git("rev-parse", "refs/tags/" + tag) != state[key]:
            raise ValueError("Release tag object changed after planning")
    root, caddy = state["root_sha"], state["caddy_sha"]
    subprocess.run(["git", "merge-base", "--is-ancestor", root, caddy], check=True)
    changed = set(filter(None, git("diff", "--name-only", root, caddy).splitlines()))
    if not changed <= MOD_FILES:
        raise ValueError("Caddy release differs from the root release outside its dependency files")
    if core_requirement(git("show", caddy + ":caddy/go.mod")) != version:
        raise ValueError("Caddy tag does not require the exact released core version")


def release_info(repository, version):
    query = ".[] | select(.tag_name == " + json.dumps(version) + ")"
    data = run("gh", "api", "--paginate", "repos/" + repository + "/releases?per_page=100", "--jq", query)
    return json.loads(data) if data else None


def await_release(repository, version, published=False):
    # GitHub's release listing can briefly lag a successful create/edit.
    # Retry only visibility, never checksum, tag or upload failures.
    for attempt in range(6):
        release = release_info(repository, version)
        if release is not None and (not published or not release["draft"]):
            return release
        if attempt < 5:
            time.sleep(min(2 ** attempt, 8))
    raise ValueError("GitHub release is not visible yet; retry failed jobs with the original artifacts")


def release_snapshot(release):
    if release is None:
        return None
    return {"id": release["id"], "draft": release["draft"], "tag_name": release["tag_name"],
            "body": release.get("body"), "name": release.get("name"), "prerelease": release.get("prerelease"),
            "target_commitish": release.get("target_commitish"), "published_at": release.get("published_at"),
            "assets": sorted([a["name"], a["size"], a.get("digest")] for a in release["assets"])}


def plan(version, repository, branch, validate_only):
    requested = version_key(version)
    if repository != "littleli/nakova":
        raise ValueError("This workflow releases the canonical littleli/nakova modules")
    root, caddy = tag_commit(version), tag_commit("caddy/" + version)
    if caddy and not root:
        raise ValueError("Companion tag exists without its root tag")
    if validate_only and (not root or not caddy):
        raise ValueError("Validation-only mode requires both existing module tags")
    release = release_info(repository, version)
    if release and not release["draft"] and not validate_only:
        raise ValueError("Version is already published; use validation-only mode")
    source = git("rev-parse", "HEAD")
    if not root:
        if remote_main(branch) != source:
            raise ValueError("Default branch advanced; rerun from its current head")
        for existing in git("tag", "--list", "v*").splitlines():
            try:
                previous = version_key(existing)
            except ValueError:
                continue
            if requested <= previous:
                raise ValueError("New versions must advance existing root tags; resume a partial release by reusing its version")
    root = root or source
    root_mod = git("show", root + ":go.mod")
    if root_mod.splitlines()[0] != "module " + MODULE or re.search(r"(?m)^\s*replace\b", root_mod):
        raise ValueError("Unexpected root Go module path")
    caddy_mod = git("show", root + ":caddy/go.mod")
    if caddy_mod.splitlines()[0] != "module " + MODULE + "/caddy":
        raise ValueError("Unexpected Caddy Go module path")
    core_requirement(caddy_mod)
    state = {"version": version, "repository": repository, "branch": branch,
             "root_sha": root, "caddy_sha": caddy, "validate_only": validate_only,
             "root_tag_object": git("rev-parse", "refs/tags/" + version) if tag_commit(version) else "",
             "caddy_tag_object": git("rev-parse", "refs/tags/caddy/" + version) if caddy else "",
             "release_before": release_snapshot(release)}
    if caddy:
        verify_tags(state)
    return state


def ensure_tag(tag, commit):
    existing = tag_commit(tag)
    if existing:
        if existing != commit:
            raise ValueError("Refusing to move existing tag " + tag)
    else:
        git("-c", "tag.gpgsign=false", "tag", "-a", tag, commit, "-m", "Nakova " + tag)
    git("push", "origin", "refs/tags/" + tag)


def tag_and_pin(state):
    state = dict(state)
    version, root = state["version"], state["root_sha"]
    if state["validate_only"]:
        verify_tags(state)
        state["main_update"] = "validation-only; no writes"
        return state
    if git("status", "--porcelain"):
        raise ValueError("Tagging requires a clean source checkout")
    git("config", "user.name", "github-actions[bot]")
    git("config", "user.email", "41898282+github-actions[bot]@users.noreply.github.com")
    if not tag_commit(version) and remote_main(state["branch"]) != root:
        raise ValueError("Default branch advanced during validation; no tags created")
    ensure_tag(version, root)
    existing = tag_commit("caddy/" + version)
    if state["caddy_sha"] and existing != state["caddy_sha"]:
        raise ValueError("Companion tag changed after planning")
    if not existing:
        git("checkout", "--detach", root)
        env = dict(os.environ, GOWORK="off")
        run("go", "mod", "edit", "-require=" + MODULE + "@" + version, cwd="caddy", env=env)
        for attempt in range(3):
            try:
                run("go", "mod", "tidy", cwd="caddy", env=env)
                break
            except subprocess.CalledProcessError:
                if attempt == 2:
                    raise
                time.sleep(5 * (attempt + 1))
        changed = set(filter(None, git("diff", "--name-only").splitlines()))
        if not changed <= MOD_FILES or core_requirement(Path("caddy/go.mod").read_text()) != version:
            raise ValueError("Dependency update changed unexpected files")
        if changed:
            git("add", "caddy/go.mod", "caddy/go.sum")
            git("-c", "commit.gpgsign=false", "commit", "-m", "Pin Caddy " + version + " to the released core")
        existing = git("rev-parse", "HEAD")
        # Tag creation is non-forcing. Updating main is a separate fast-forward
        # operation, so a concurrent human push can never be overwritten.
        ensure_tag("caddy/" + version, existing)
    state["caddy_sha"] = existing
    verify_tags(state)
    state["root_tag_object"] = git("rev-parse", "refs/tags/" + version)
    state["caddy_tag_object"] = git("rev-parse", "refs/tags/caddy/" + version)
    if remote_main(state["branch"]) == root:
        try:
            git("push", "origin", existing + ":refs/heads/" + state["branch"])
            state["main_update"] = "fast-forwarded to the Caddy dependency commit"
        except subprocess.CalledProcessError:
            if remote_main(state["branch"]) == root:
                raise
            print("::warning::Default branch advanced; the release tags are complete and main was not overwritten", file=sys.stderr)
            state["main_update"] = "preserved concurrent work; dependency commit is in the Caddy tag"
    else:
        print("::notice::Default branch already advanced; preserved its current head", file=sys.stderr)
        state["main_update"] = "preserved existing branch head"
    return state


def verified_assets(directory, version):
    files = {}
    for suffix in ["", "-highlight"]:
        prefix = "nakova_" + version + suffix
        expected = {prefix + "_" + target + ".tar.gz" for target in ["linux_amd64", "linux_arm64", "darwin_amd64", "darwin_arm64"]}
        manifest = directory / (prefix + "_checksums.txt")
        found = set()
        for line in manifest.read_text().splitlines():
            match = re.fullmatch(r"([0-9a-f]{64})  (\S+)", line)
            if not match or match[2] not in expected or match[2] in found:
                raise ValueError("Invalid or unexpected checksum entry")
            path = directory / match[2]
            if path.is_symlink() or hashlib.sha256(path.read_bytes()).hexdigest() != match[1]:
                raise ValueError("Archive checksum mismatch: " + path.name)
            found.add(path.name)
            files[path.name] = path
        if found != expected:
            raise ValueError("Checksum manifest is incomplete")
        files[manifest.name] = manifest
    if {p.name for p in directory.iterdir()} != set(files) or any(p.is_symlink() for p in files.values()):
        raise ValueError("Unexpected release asset set")
    return files


def verify_uploaded(release, files, complete):
    assets = {asset["name"]: asset for asset in release["assets"]}
    if len(assets) != len(release["assets"]) or not set(assets) <= set(files):
        raise ValueError("Release contains unexpected assets")
    for name, asset in assets.items():
        path = files[name]
        digest = "sha256:" + hashlib.sha256(path.read_bytes()).hexdigest()
        if asset["size"] != path.stat().st_size or asset.get("digest") != digest or asset["state"] != "uploaded":
            raise ValueError("Refusing to overwrite a different release asset: " + name)
    if complete and set(assets) != set(files):
        raise ValueError("Release asset upload is incomplete")
    return set(assets)


def publish(state, directory):
    if state["validate_only"]:
        raise ValueError("Validation-only runs cannot publish")
    verify_tags(state)
    version, repo = state["version"], state["repository"]
    files = verified_assets(directory, version)
    release = release_info(repo, version)
    if release and not release["draft"]:
        verify_uploaded(release, files, True)
        return  # A previous publish succeeded but its response was lost.
    url = os.environ.get("GITHUB_SERVER_URL", "https://github.com") + "/" + repo
    run_url = url + "/actions/runs/" + os.environ.get("GITHUB_RUN_ID", "unknown")
    notes = f"""Go module tags: `{version}` and `caddy/{version}`. Caddy requires the released core `{version}`.

```sh
go install {MODULE}/cmd/nakova@{version}
go install github.com/caddyserver/xcaddy/cmd/xcaddy@v0.4.7
xcaddy build v2.11.9 --with {MODULE}/caddy@{version}
```

Eight Linux/macOS amd64/arm64 archives include minimal and highlighting profiles, with two SHA256 manifests. Enable highlighting with `-highlight`. Install libgit2 1.9.x separately; Linux requires glibc. macOS binaries are unsigned and not notarized.

[Release validation]({run_url}) passed source checks, cache/Caddy race tests and Git audits, then exact tagged installs and released Linux archive checks on native amd64 and arm64. Tagged installs use fresh module caches and no replacements. Checks include versions, source provenance, HTTP, highlighting, themes, ref updates and Caddy reloads.

Root source: `{state['root_sha']}`. Caddy source: `{state['caddy_sha']}`.
"""
    with tempfile.TemporaryDirectory() as scratch:
        note_file = Path(scratch) / "notes.md"
        note_file.write_text(notes)
        if release is None:
            run("gh", "release", "create", version, "--repo", repo, "--verify-tag", "--draft", "--target", state["root_sha"], "--title", "Nakova " + version, "--notes-file", str(note_file))
            release = await_release(repo, version)
        existing = verify_uploaded(release, files, False)
        for name in sorted(set(files) - existing):
            run("gh", "release", "upload", version, str(files[name]), "--repo", repo)
        verify_uploaded(await_release(repo, version), files, True)
        verify_tags(state)
        prerelease = "-" in version
        run("gh", "release", "edit", version, "--repo", repo, "--notes-file", str(note_file), "--draft=false", "--prerelease=" + str(prerelease).lower(), "--latest=" + str(not prerelease).lower())
        published = await_release(repo, version, published=True)
        verify_uploaded(published, files, True)


def save(state, output, github_output):
    data = json.dumps(state, separators=(",", ":"))
    Path(output).write_text(data + "\n")
    if github_output:
        with open(os.environ["GITHUB_OUTPUT"], "a") as stream:
            print("plan=" + data, file=stream)
            print("root_sha=" + state["root_sha"], file=stream)
            print("caddy_sha=" + state["caddy_sha"], file=stream)
    if os.environ.get("GITHUB_STEP_SUMMARY"):
        with open(os.environ["GITHUB_STEP_SUMMARY"], "a") as stream:
            print("### " + state["version"] + (" validation only" if state["validate_only"] else " release"), file=stream)
            print("\n| Source | Commit |\n| --- | --- |", file=stream)
            print("| Core | `" + state["root_sha"] + "` |", file=stream)
            print("| Caddy | `" + (state["caddy_sha"] or "pending dependency update") + "` |", file=stream)
            if state.get("main_update"):
                print("\nDefault branch: " + state["main_update"], file=stream)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("command", choices=["plan", "tags", "publish", "verify"])
    parser.add_argument("--version")
    parser.add_argument("--repository", default="littleli/nakova")
    parser.add_argument("--branch", default="main")
    parser.add_argument("--validate-only", choices=["true", "false"], default="false")
    parser.add_argument("--output")
    parser.add_argument("--github-output", action="store_true")
    parser.add_argument("--assets", type=Path)
    args = parser.parse_args()
    if args.command == "plan":
        state = plan(args.version, args.repository, args.branch, args.validate_only == "true")
    else:
        state = json.loads(os.environ["RELEASE_PLAN"])
        version_key(state["version"])
        if args.command == "tags":
            state = tag_and_pin(state)
        elif args.command == "publish":
            publish(state, args.assets)
        else:
            verify_tags(state)
            if state["validate_only"] and release_snapshot(release_info(state["repository"], state["version"])) != state["release_before"]:
                raise ValueError("Existing release changed during validation-only rehearsal")
    if args.output:
        save(state, args.output, args.github_output)


if __name__ == "__main__":
    try:
        main()
    except (ValueError, subprocess.CalledProcessError) as error:
        print("Release stopped: " + str(error), file=sys.stderr)
        sys.exit(1)
