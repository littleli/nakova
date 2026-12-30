import contextlib
import copy
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location("release_manager", Path(__file__).with_name("release-manager.py"))
manager = importlib.util.module_from_spec(spec)
spec.loader.exec_module(manager)
WORKFLOW = Path(__file__).resolve().parents[1] / ".github/workflows/release.yml"


class WorkflowGates(unittest.TestCase):
    def test_publication_requires_all_validation_stages(self):
        text = WORKFLOW.read_text()
        def job(name):
            match = re.search(r"(?ms)^  " + name + r":\n(.*?)(?=^  [A-Za-z0-9_-]+:\n|\Z)", text)
            self.assertIsNotNone(match, name)
            return match[1]
        for name, required in [("tags", {"plan", "candidate"}),
                               ("publish", {"plan", "candidate", "tags", "packages", "install"})]:
            block = job(name)
            needs = re.search(r"needs: \[([^\]]+)\]", block)
            self.assertIsNotNone(needs, name)
            self.assertTrue(required <= {v.strip() for v in needs[1].split(",")})
            self.assertIsNone(re.search(r"(?m)^    if:.*always\(", block))
        self.assertIn("!inputs.validate_only", job("publish"))
        for name in ["candidate", "install"]:
            block = job(name)
            self.assertIn("arch: amd64", block)
            self.assertIn("arch: arm64", block)
            self.assertIn("shell: bash", block)
            self.assertNotIn("continue-on-error:", block)


class Releases(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        base = Path(self.temp.name)
        self.remote, self.source = base / "remote.git", base / "source"
        self.assets = base / "assets"
        self.assets.mkdir()
        self.environment = patch.dict(os.environ, GIT_CONFIG_GLOBAL="/dev/null", GIT_CONFIG_NOSYSTEM="1")
        self.environment.start()
        self.addCleanup(self.environment.stop)
        subprocess.run(["git", "init", "-q", "--bare", "--initial-branch=main", "--template=", str(self.remote)], check=True)
        self.source.mkdir()
        self.previous_dir = Path.cwd()
        os.chdir(self.source)
        self.addCleanup(os.chdir, self.previous_dir)
        manager.git("init", "-q", "--initial-branch=main", "--template=")
        manager.git("config", "user.name", "Release test")
        manager.git("config", "user.email", "test@example.invalid")
        Path("go.mod").write_text("module " + manager.MODULE + "\n\ngo 1.25.0\n")
        Path("caddy").mkdir()
        Path("caddy/go.mod").write_text("module " + manager.MODULE + "/caddy\n\nrequire (\n\t" + manager.MODULE + " v0.1.0\n)\n")
        Path("caddy/go.sum").write_text("old sum\n")
        self.commit("Initial source")
        manager.git("remote", "add", "origin", str(self.remote))
        manager.git("push", "-q", "origin", "main")
        self.original_run = manager.run

    def commit(self, message):
        manager.git("add", ".")
        manager.git("-c", "commit.gpgsign=false", "commit", "-qm", message)
        return manager.git("rev-parse", "HEAD")

    def plan(self, validate_only=False):
        with patch.object(manager, "release_info", return_value=None):
            return manager.plan("v0.2.0", "littleli/nakova", "main", validate_only)

    def fake_go(self, *args, **kwargs):
        if args[0] != "go":
            return self.original_run(*args, **kwargs)
        if args[1:3] == ("mod", "edit"):
            version = args[3].split("@", 1)[1]
            p = Path("caddy/go.mod")
            p.write_text(p.read_text().replace("v0.1.0", version))
            Path("caddy/go.sum").write_text("checksum " + version + "\n")
        return ""

    def tagged(self):
        state = self.plan()
        with patch.object(manager, "run", side_effect=self.fake_go):
            return manager.tag_and_pin(state)

    def test_new_release_pins_core_and_fast_forwards_main(self):
        root = manager.git("rev-parse", "HEAD")
        state = self.tagged()
        self.assertEqual(root, state["root_sha"])
        self.assertNotEqual(root, state["caddy_sha"])
        self.assertEqual(manager.remote_main("main"), state["caddy_sha"])
        self.assertEqual(manager.core_requirement(Path("caddy/go.mod").read_text()), "v0.2.0")
        manager.verify_tags(state)
        before = manager.git("ls-remote", "origin")
        with patch.object(manager, "run", side_effect=self.fake_go):
            manager.tag_and_pin(state)
        self.assertEqual(before, manager.git("ls-remote", "origin"))

    def test_partial_root_tag_resumes_without_retagging(self):
        state = self.plan()
        def fail_tidy(*args, **kwargs):
            if args[:3] == ("go", "mod", "tidy"):
                raise subprocess.CalledProcessError(1, args)
            return self.fake_go(*args, **kwargs)
        with patch.object(manager, "run", side_effect=fail_tidy), patch.object(manager.time, "sleep"):
            with self.assertRaises(subprocess.CalledProcessError):
                manager.tag_and_pin(state)
        root_object = manager.git("rev-parse", "refs/tags/v0.2.0")
        self.assertEqual(manager.tag_commit("v0.2.0"), state["root_sha"])
        self.assertEqual(manager.tag_commit("caddy/v0.2.0"), "")
        manager.git("reset", "--hard", state["root_sha"])
        resumed = self.plan()
        with patch.object(manager, "run", side_effect=self.fake_go):
            manager.tag_and_pin(resumed)
        self.assertEqual(root_object, manager.git("rev-parse", "refs/tags/v0.2.0"))

    def test_advanced_main_is_never_overwritten(self):
        state = self.plan()
        Path("human.txt").write_text("new work")
        human = self.commit("Human change")
        manager.git("push", "-q", "origin", "main")
        with self.assertRaises(ValueError):
            manager.tag_and_pin(state)
        self.assertEqual(manager.tag_commit("v0.2.0"), "")
        self.assertEqual(manager.remote_main("main"), human)

    def test_main_advancing_after_root_tag_keeps_its_work(self):
        state = self.plan()
        human = None
        def concurrent_go(*args, **kwargs):
            nonlocal human
            result = self.fake_go(*args, **kwargs)
            if args[:3] == ("go", "mod", "tidy"):
                tree = manager.git("rev-parse", state["root_sha"] + "^{tree}")
                human = manager.git("-c", "commit.gpgsign=false", "commit-tree", tree, "-p", state["root_sha"], "-m", "Concurrent human commit")
                manager.git("push", "-q", "origin", human + ":refs/heads/main")
            return result
        with patch.object(manager, "run", side_effect=concurrent_go):
            tagged = manager.tag_and_pin(state)
        manager.verify_tags(tagged)
        self.assertEqual(manager.remote_main("main"), human)

    def test_validation_only_changes_no_refs_or_release(self):
        self.tagged()
        state = json.loads(json.dumps(self.plan(True)))
        before = manager.git("ls-remote", "origin")
        with patch.object(manager, "run", side_effect=self.fake_go) as commands:
            manager.tag_and_pin(state)
        self.assertFalse(any(c.args[0] == "go" for c in commands.call_args_list))
        self.assertEqual(before, manager.git("ls-remote", "origin"))
        with self.assertRaises(ValueError):
            manager.publish(state, self.assets)
        release = {"id": 1, "draft": False, "tag_name": "v0.2.0", "assets": [{"name": "asset", "size": 1, "digest": "sha256:test"}]}
        snapshot = manager.release_snapshot(release)
        self.assertEqual(snapshot, json.loads(json.dumps(snapshot)))

    def test_invalid_versions_and_companion_content_fail(self):
        for value in ["v2.0.0", "v0.02.0", "v0.1.0-01", "v0.1.0;echo bad", "../v0.1.0"]:
            with self.assertRaises(ValueError):
                manager.version_key(value)
        self.assertLess(manager.version_key("v0.2.0-rc.2"), manager.version_key("v0.2.0-rc.10"))
        self.assertLess(manager.version_key("v0.2.0-rc.10"), manager.version_key("v0.2.0"))
        state = self.tagged()
        Path("app.go").write_text("package changed")
        other = self.commit("Different application")
        state["caddy_sha"] = other
        with self.assertRaises(ValueError):
            manager.verify_tags(state)
        with self.assertRaises(ValueError):
            manager.ensure_tag("v0.2.0", other)

    def test_published_release_requires_validation_only(self):
        self.tagged()
        release = {"id": 1, "draft": False, "tag_name": "v0.2.0", "assets": []}
        with patch.object(manager, "release_info", return_value=release):
            with self.assertRaises(ValueError):
                manager.plan("v0.2.0", "littleli/nakova", "main", False)
            self.assertTrue(manager.plan("v0.2.0", "littleli/nakova", "main", True)["validate_only"])

    def test_same_commit_retagging_is_detected(self):
        state = self.tagged()
        manager.git("-c", "tag.gpgsign=false", "tag", "-f", "-a", "v0.2.0", state["root_sha"], "-m", "Different annotation")
        with self.assertRaises(ValueError):
            manager.verify_tags(state)

    def test_companion_cannot_contain_different_application_code(self):
        state = self.plan()
        manager.ensure_tag("v0.2.0", state["root_sha"])
        self.fake_go("go", "mod", "edit", "-require=" + manager.MODULE + "@v0.2.0")
        Path("app.go").write_text("package changed")
        other = self.commit("Wrong companion application")
        manager.ensure_tag("caddy/v0.2.0", other)
        with self.assertRaises(ValueError):
            self.plan(True)

    def make_assets(self):
        for suffix in ["", "-highlight"]:
            prefix = "nakova_v0.2.0" + suffix
            lines = []
            for target in ["linux_amd64", "linux_arm64", "darwin_amd64", "darwin_arm64"]:
                name = prefix + "_" + target + ".tar.gz"
                data = name.encode()
                (self.assets / name).write_bytes(data)
                lines.append(hashlib.sha256(data).hexdigest() + "  " + name)
            (self.assets / (prefix + "_checksums.txt")).write_text("\n".join(lines) + "\n")

    def test_checksum_failures_stop_publication_before_api_calls(self):
        state = self.tagged()
        self.make_assets()
        (self.assets / "nakova_v0.2.0_linux_amd64.tar.gz").write_bytes(b"corrupt")
        with patch.object(manager, "release_info") as api:
            with self.assertRaises(ValueError):
                manager.publish(state, self.assets)
        api.assert_not_called()

    def test_release_visibility_wait_is_bounded(self):
        release = {"draft": True}
        with patch.object(manager, "release_info", side_effect=[None, None, release]) as api, patch.object(manager.time, "sleep") as sleep:
            self.assertEqual(manager.await_release("littleli/nakova", "v0.2.0"), release)
            self.assertEqual(api.call_count, 3)
            self.assertEqual([c.args[0] for c in sleep.call_args_list], [1, 2])
        with patch.object(manager, "release_info", return_value=None) as api, patch.object(manager.time, "sleep"):
            with self.assertRaises(ValueError):
                manager.await_release("littleli/nakova", "v0.2.0")
            self.assertEqual(api.call_count, 6)
        with patch.object(manager, "release_info", side_effect=[release, {"draft": False}]), patch.object(manager.time, "sleep"):
            self.assertFalse(manager.await_release("littleli/nakova", "v0.2.0", published=True)["draft"])

    def test_upload_failure_never_publishes_and_retry_resumes(self):
        state = self.tagged()
        self.make_assets()
        release = None
        calls = []
        fail_once = True
        invisible_reads = 0
        def github(*args, **kwargs):
            nonlocal release, fail_once, invisible_reads
            if args[0] != "gh":
                return self.original_run(*args, **kwargs)
            calls.append(args)
            if args[1:3] == ("release", "create"):
                release = {"id": 1, "draft": True, "tag_name": "v0.2.0", "assets": []}
                invisible_reads = 2
            elif args[1:3] == ("release", "upload"):
                if release["assets"] and fail_once:
                    fail_once = False
                    raise subprocess.CalledProcessError(1, args)
                path = Path(args[4])
                release["assets"].append({"name": path.name, "size": path.stat().st_size, "digest": "sha256:" + hashlib.sha256(path.read_bytes()).hexdigest(), "state": "uploaded"})
            elif args[1:3] == ("release", "edit"):
                self.assertEqual(len(release["assets"]), 10)
                release["draft"] = False
            return ""
        def observe(*args):
            nonlocal invisible_reads
            if invisible_reads:
                invisible_reads -= 1
                return None
            return copy.deepcopy(release)
        with patch.object(manager, "run", side_effect=github), patch.object(manager, "release_info", side_effect=observe), patch.object(manager.time, "sleep"):
            with self.assertRaises(subprocess.CalledProcessError):
                manager.publish(state, self.assets)
            self.assertTrue(release["draft"])
            self.assertFalse(any(c[1:3] == ("release", "edit") for c in calls))
            manager.publish(state, self.assets)
            self.assertFalse(release["draft"])
            self.assertEqual(sum(c[1:3] == ("release", "create") for c in calls), 1)
            count = len(calls)
            manager.publish(state, self.assets)
            self.assertEqual(len(calls), count)
            release["assets"][0]["digest"] = "sha256:wrong"
            with self.assertRaises(ValueError):
                manager.publish(state, self.assets)
            self.assertEqual(len(calls), count)


if __name__ == "__main__":
    unittest.main()
