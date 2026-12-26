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
from marketplace import INDEX, MANIFEST, STABLE, TAGS, git, publish


def archive(tag, extra=None):
    stream = io.BytesIO()
    with tarfile.open(fileobj=stream, mode="w:gz") as tar:
        def add(name, data, mode=0o644):
            item = tarfile.TarInfo(name)
            item.mode = mode
            item.size = len(data)
            tar.addfile(item, io.BytesIO(data))

        add(INDEX, json.dumps({"name": "wranglr-local", "plugins": [
            {"name": "wranglr", "source": {"source": "local", "path": "./wranglr"}}
        ]}).encode())
        add(MANIFEST, json.dumps({"name": "wranglr", "version": tag[1:]}).encode())
        add("wranglr/tool", b"\xff\x00archived", 0o755)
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
        Path("plugins/wranglr/tool").chmod(0o755)
        git("add", "plugins")
        git("commit", "-qm", "source")
        self.source = git("rev-parse", "HEAD")

    def candidate(self, tag):
        data = archive(tag)
        tree = market.delivery_tree(data, self.source, tag)
        return tag, self.source, hashlib.sha256(data).hexdigest(), tree

    def bare(self, *args):
        return git("--git-dir=../fixture.git", *args)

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
        refs = {}

        def observed(*args, **kwargs):
            if args[0] == "ls-remote":
                return "\n".join(f"{oid}\t{ref}" for ref, oid in refs.items())
            if args[0] == "fetch":
                return ""
            if args[0] == "push":
                self.assertEqual(args[1:4], ("--atomic", "--no-follow-tags", "origin"))
                for spec in args[4:]:
                    oid, ref = spec.split(":")
                    refs[ref] = oid
                return ""
            return git(*args, **kwargs)

        with patch.object(market, "git", observed):
            self.assertEqual(publish(*candidate), "published")
            self.assertEqual(publish(*candidate), "already complete")
            root = refs[STABLE]
            self.assertEqual(market.provenance(root), (tag, source, digest))
            git("tag", "-a", "-m", "not lightweight", "fixture", root)
            refs[TAGS + tag] = git("rev-parse", "refs/tags/fixture")
            with self.assertRaisesRegex(ValueError, "stable tag"):
                publish(*candidate)
            refs[STABLE] = refs[TAGS + tag] = git("commit-tree", tree, "-m", "invalid")
            with self.assertRaisesRegex(ValueError, "provenance"):
                publish(*candidate)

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
        second = self.candidate("v1.10.0")
        self.assertEqual(publish(*second), "published")
        self.assertEqual(self.bare("rev-parse", STABLE + "^"), root)
        self.assertEqual(publish(*first), "already complete")
        self.assertTrue(publish(*self.candidate("v1.9.9")).startswith("skipped"))
        self.assertNotIn("v1.9.9", self.bare("show-ref"))
        for pos in [1, 2, 3]:
            changed = list(first)
            changed[pos] = "a" * len(first[pos])
            with self.assertRaisesRegex(ValueError, "conflicting"):
                publish(*changed)
        self.bare("update-ref", TAGS + "v1.0.0", root)
        with self.assertRaisesRegex(ValueError, "conflicting"):
            publish(*self.candidate("v1.0.0"))
        self.bare("update-ref", "-d", TAGS + second[0])
        with self.assertRaisesRegex(ValueError, "stable tag"):
            publish(*second)

    def test_atomic_rejection(self):
        publish(*self.candidate("v1.0.0"))
        before = self.bare("show-ref")
        hook = Path("../fixture.git/hooks/update")
        hook.write_text('#!/bin/sh\ntest "$1" != refs/heads/plugin-stable\n')
        hook.chmod(0o755)
        with self.assertRaisesRegex(RuntimeError, "retry only"):
            publish(*self.candidate("v1.1.0"))
        self.assertEqual(self.bare("show-ref"), before)

    def test_stale_writer(self):
        publish(*self.candidate("v1.0.0"))
        delayed = self.candidate("v1.1.0")
        newer = self.candidate("v1.2.0")

        def race(*args, **kwargs):
            if args[0] == "push":
                with patch.object(market, "git", git):
                    publish(*newer)
            return git(*args, **kwargs)

        with patch.object(market, "git", race):
            self.assertTrue(publish(*delayed).startswith("skipped"))
        self.assertNotIn(delayed[0], self.bare("show-ref"))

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
