import hashlib
import io
import json
import os
import tarfile
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import marketplace as market
from marketplace import CONTRACT, INDEX, MANIFEST, STABLE, TAGS, git, publish


CONTRACT_BYTES = (Path(__file__).resolve().parents[2] / "plugins" / CONTRACT).read_bytes()


def archive(tag, extra=None, *, contract=CONTRACT_BYTES, identity="wranglr-local", link=None, tool="wranglr/tool"):
    stream = io.BytesIO()
    with tarfile.open(fileobj=stream, mode="w:gz") as tar:
        def add(name, data, mode=0o644):
            item = tarfile.TarInfo(name)
            item.mode = mode
            item.size = len(data)
            tar.addfile(item, io.BytesIO(data))

        add(INDEX, json.dumps({"name": identity, "plugins": [
            {"name": "wranglr", "source": {"source": "local", "path": "./wranglr"}}
        ]}).encode())
        add(MANIFEST, json.dumps({"name": "wranglr", "version": tag[1:]}).encode())
        if contract is not None:
            add(CONTRACT, contract)
        if link:
            item = tarfile.TarInfo(tool)
            item.type = link
            item.linkname = MANIFEST
            item.mode = 0o755
            tar.addfile(item)
        else:
            add(tool, b"\xff\x00archived", 0o755)
        if extra:
            tar.addfile(extra)
    return stream.getvalue()


class Marketplace(unittest.TestCase):
    def setUp(self):
        root = tempfile.TemporaryDirectory()
        self.addCleanup(root.cleanup)
        self.addCleanup(os.chdir, os.getcwd())
        os.chdir(root.name)
        environment = patch.dict(os.environ, {
            "GIT_CONFIG_GLOBAL": os.devnull, "GIT_CONFIG_NOSYSTEM": "1",
            "GIT_AUTHOR_NAME": "Fixture", "GIT_AUTHOR_EMAIL": "fixture@example.invalid",
            "GIT_COMMITTER_NAME": "Fixture", "GIT_COMMITTER_EMAIL": "fixture@example.invalid",
        })
        environment.start()
        self.addCleanup(environment.stop)
        git("init", "-q", "--bare", "fixture.git")
        git("init", "-q", "-b", "main", "checkout")
        os.chdir("checkout")
        git("remote", "add", "origin", str(Path("../fixture.git").resolve()))
        for name in [INDEX, MANIFEST, "wranglr/tool"]:
            path = Path("plugins", name)
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text("source")
        Path("plugins", CONTRACT).write_bytes(CONTRACT_BYTES)
        Path("plugins/wranglr/tool").chmod(0o755)
        git("add", "plugins")
        git("commit", "-qm", "source")
        self.source = git("rev-parse", "HEAD")

    def candidate(self, tag, *, source=None, tool="wranglr/tool"):
        source = source or self.source
        git("push", "-q", "origin", f"{source}:refs/tags/{tag}")
        data = archive(tag, tool=tool)
        tree = market.delivery_tree(data, source, tag)
        return tag, source, hashlib.sha256(data).hexdigest(), tree

    def bare(self, *args, **kwargs):
        return git("--git-dir=../fixture.git", *args, **kwargs)

    def test_contract(self):
        with self.assertRaisesRegex(ValueError, "missing tracked archive files"):
            market.delivery_tree(archive("v1.2.3", contract=None), self.source, "v1.2.3")
        with self.assertRaisesRegex(ValueError, "plugin contract differs from source"):
            mismatch = b'{"contract":"wranglr-cli-skills-v999999991"}'
            market.delivery_tree(archive("v1.2.3", contract=mismatch), self.source, "v1.2.3")

        # Match the archive bytes in the tracked tree so only parsing can reject them.
        for value in [b"{}", b'{"contract":"wranglr-cli-skills-v01"}',
                      b'{"contract":"wranglr-cli-skills-v1","contract":"wranglr-cli-skills-v2"}']:
            with self.subTest(value=value):
                Path("plugins", CONTRACT).write_bytes(value)
                git("commit", "-qam", "malformed contract")
                with self.assertRaisesRegex(ValueError, "invalid plugin contract"):
                    market.delivery_tree(archive("v1.2.3", contract=value), git("rev-parse", "HEAD"), "v1.2.3")

    def test_archive(self):
        tag = "v1.2.3"
        with self.assertRaisesRegex(ValueError, "wrong plugin version"):
            market.delivery_tree(archive("v1.2.4"), self.source, tag)
        for path, kind in [(INDEX, tarfile.REGTYPE), ("../escape", tarfile.REGTYPE),
                           ("wranglr/untracked", tarfile.REGTYPE), ("wranglr/link", tarfile.SYMTYPE),
                           ("wranglr/hard", tarfile.LNKTYPE)]:
            item = tarfile.TarInfo(path)
            item.type = kind
            with self.subTest(path=path), self.assertRaises(ValueError):
                market.delivery_tree(archive(tag, item), self.source, tag)
        for link in [tarfile.SYMTYPE, tarfile.LNKTYPE]:
            with self.subTest(link=link), self.assertRaisesRegex(ValueError, "link"):
                market.delivery_tree(archive(tag, link=link), self.source, tag)
        with self.assertRaisesRegex(ValueError, "duplicate"):
            market.delivery_tree(archive(tag, tarfile.TarInfo(MANIFEST)), self.source, tag)
        with self.assertRaisesRegex(ValueError, "identity"):
            market.delivery_tree(archive(tag, identity="other"), self.source, tag)
        modes = market.layout(self.source)
        modes["wranglr/tool"] = "100644"
        with self.assertRaisesRegex(ValueError, "mode"):
            market.archive_files(archive(tag), modes, tag)
        modes["wranglr/tool"] = "100755"
        modes["wranglr/missing"] = "100644"
        with self.assertRaisesRegex(ValueError, "missing tracked"):
            market.archive_files(archive(tag), modes, tag)

    def test_observed_refs_require_direct_tags_and_valid_stable_provenance(self):
        candidate = self.candidate("v1.2.3")
        tag, source, digest, tree = candidate
        self.assertEqual(publish(*candidate), "published")
        self.assertEqual(publish(*candidate), "already complete")
        root = self.bare("rev-parse", STABLE)
        self.assertEqual(market.provenance(root), (tag, source, digest))
        self.bare("tag", "-fa", "-m", "not lightweight", "plugin-" + tag, root)
        with self.assertRaisesRegex(ValueError, "stable tag"):
            publish(*candidate)

        def replace_tip(tree, message):
            tip = self.bare("commit-tree", tree, "-m", message)
            for ref in [STABLE, TAGS + tag]:
                self.bare("update-ref", ref, tip)

        replace_tip(tree, "invalid")
        with self.assertRaisesRegex(ValueError, "provenance"):
            publish(*candidate)
        message = git("show", "-s", "--format=%B", root)
        later = self.candidate("v1.3.0")
        replace_tip(tree, message.replace(source, "a" * 40))
        with self.assertRaisesRegex(ValueError, "source release tag differs"):
            publish(*later)
        tool = self.bare("rev-parse", tree + ":wranglr/tool")
        for mode in ["0", "100644"]:
            self.bare("read-tree", tree)
            self.bare("update-index", "--index-info", data=f"{mode} {tool}\twranglr/tool\n".encode())
            invalid = self.bare("write-tree")
            replace_tip(invalid, message)
            with self.assertRaisesRegex(ValueError, "delivery layout"):
                publish(*later)
        replace_tip(tree, message)
        self.bare("update-ref", "-d", "refs/tags/" + tag)
        with self.assertRaisesRegex(ValueError, "missing source release tag"):
            publish(*later)

    def test_linear_replay_and_conflicts(self):
        first = self.candidate("v1.9.0")
        self.assertEqual(publish(*first), "published")
        root = self.bare("rev-parse", STABLE)
        self.assertEqual(self.bare("rev-list", "--parents", STABLE), root)
        self.assertEqual(self.bare("rev-parse", TAGS + first[0]), root)
        self.assertEqual(market.provenance(root), first[:3])
        self.assertEqual(git("ls-tree", root, "wranglr/tool").split()[:3],
                         ["100755", "blob", git("hash-object", "--stdin", data=b"\xff\x00archived")])
        self.assertEqual(git("rev-parse", "main"), self.source)
        self.assertEqual(git("status", "--porcelain"), "")
        self.assertEqual(publish(*first), "already complete")
        # Stable must still be checked against the layout before the rename.
        git("mv", "plugins/wranglr/tool", "plugins/wranglr/renamed")
        git("commit", "-qm", "rename plugin tool")
        second = self.candidate("v1.10.0", source=git("rev-parse", "HEAD"), tool="wranglr/renamed")
        self.assertNotEqual(first[1], second[1])
        self.assertEqual(publish(*second), "published")
        tip = self.bare("rev-parse", STABLE)
        self.assertEqual(self.bare("rev-list", "--parents", STABLE), f"{tip} {root}\n{root}")
        self.assertEqual(self.bare("rev-parse", TAGS + second[0]), tip)
        self.assertEqual(market.provenance(tip), second[:3])
        for revision, tool in [(root, "wranglr/tool"), (tip, "wranglr/renamed")]:
            self.assertEqual(self.bare("ls-tree", "-r", "--name-only", revision).splitlines(),
                             sorted([INDEX, MANIFEST, CONTRACT, tool]))
        self.assertEqual(publish(*first), "already complete")
        self.assertTrue(publish(*self.candidate("v1.9.9")).startswith("skipped"))
        self.assertNotIn(TAGS + "v1.9.9", self.bare("show-ref"))
        for pos in [1, 2, 3]:
            changed = list(first)
            changed[pos] = "a" * len(first[pos])
            with self.assertRaisesRegex(ValueError, "conflicting"):
                publish(*changed)
        # Even identical provenance and tree cannot authorize a pin outside stable history.
        detached = self.bare("commit-tree", first[3], "-p", root, "-m", git("show", "-s", "--format=%B", root))
        self.bare("update-ref", TAGS + first[0], detached)
        with self.assertRaisesRegex(ValueError, "conflicting"):
            publish(*first)
        self.bare("update-ref", TAGS + "v1.0.0", root)
        with self.assertRaisesRegex(ValueError, "conflicting"):
            publish(*self.candidate("v1.0.0"))
        self.bare("update-ref", "-d", TAGS + second[0])
        with self.assertRaisesRegex(ValueError, "stable tag"):
            publish(*second)

    def test_atomic_rejection(self):
        publish(*self.candidate("v1.0.0"))
        next_release = self.candidate("v1.1.0")
        before = self.bare("show-ref")
        hook = Path("../fixture.git/hooks/update")
        hook.write_text('#!/bin/sh\ntest "$1" != refs/heads/plugin-stable\n')
        hook.chmod(0o755)
        with self.assertRaisesRegex(RuntimeError, "retry only"):
            publish(*next_release)
        self.assertEqual(self.bare("show-ref"), before)

    def test_stale_writer(self):
        publish(*self.candidate("v1.0.0"))
        delayed = self.candidate("v1.1.0")
        git("clone", "-q", "--no-local", ".", "../writer")
        git("-C", "../writer", "remote", "set-url", "origin", str(Path("../fixture.git").resolve()))
        git("-C", "../writer", "commit", "--allow-empty", "-qm", "new source")
        revision = git("-C", "../writer", "rev-parse", "HEAD")
        calls = []

        def race(*args, **kwargs):
            calls.append(args[0])
            if args[0] == "push":
                self.assertEqual(args[1:4], ("--atomic", "--no-follow-tags", "origin"))
                self.assertEqual(len(args), 6)
                oid = args[4].split(":")[0]
                self.assertRegex(oid, r"^[0-9a-f]{40}$")
                self.assertEqual(args[4:], (f"{oid}:{TAGS}{delayed[0]}", f"{oid}:{STABLE}"))
                with patch.object(market, "git", git):
                    os.chdir("../writer")
                    try:
                        tag = "v1.2.0"
                        git("tag", "-a", "-m", "new release", tag)
                        git("push", "-q", "origin", "refs/tags/" + tag)
                        data = archive(tag)
                        tree = market.delivery_tree(data, revision, tag)
                        self.assertEqual(publish(tag, revision, hashlib.sha256(data).hexdigest(), tree), "published")
                    finally:
                        os.chdir("../checkout")
                for oid in [revision, self.bare("rev-parse", STABLE)]:
                    with self.assertRaises(market.subprocess.CalledProcessError):
                        git("cat-file", "-e", oid)
            return git(*args, **kwargs)

        with patch.object(market, "git", race):
            self.assertTrue(publish(*delayed).startswith("skipped"))
        self.assertEqual(calls.count("ls-remote"), 2)
        self.assertEqual(calls.count("push"), 1)
        self.assertNotIn(TAGS + delayed[0], self.bare("show-ref"))

    def test_uncertain_success(self):
        calls = []

        def uncertain(*args, **kwargs):
            calls.append(args[0])
            result = git(*args, **kwargs)
            if args[0] == "push":
                raise market.subprocess.CalledProcessError(1, "push")
            return result

        with patch.object(market, "git", uncertain):
            self.assertEqual(publish(*self.candidate("v1.0.0")), "already complete")
        self.assertEqual(calls.count("ls-remote"), 2)
        self.assertEqual(calls.count("push"), 1)


if __name__ == "__main__":
    unittest.main()
