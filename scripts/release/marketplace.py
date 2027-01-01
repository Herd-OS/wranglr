"""Create a delivery tree without extracting archive paths or touching the checkout index."""

import gzip
import io
import json
import os
import re
import subprocess
import sys
import tarfile
import tempfile
from pathlib import Path, PurePosixPath

INDEX = ".agents/plugins/marketplace.json"
MANIFEST = "wranglr/.codex-plugin/plugin.json"
CONTRACT = "wranglr/wranglr-compatibility.json"
STABLE = "refs/heads/plugin-stable"
TAGS = "refs/tags/plugin-"
VERSION = r"v(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)"
PROVENANCE = re.compile(rf"Wranglr marketplace ({VERSION})\n\nSource: ([a-f0-9]{{40}})\nSHA256: ([a-f0-9]{{64}})\n")


def require(condition, message):
    if not condition:
        raise ValueError(message)


def git(*args, data=None, **env):
    return subprocess.run(["git", *args], input=data, env={**os.environ, **env},
                          stdout=subprocess.PIPE, check=True).stdout.decode().rstrip("\n")


def layout(source, *, delivery=False):
    paths = [] if delivery else ["plugins/" + INDEX, "plugins/wranglr"]
    entries = git("ls-tree", "-rz", source, "--", *paths)
    modes = {}
    for entry in entries.split("\0")[:-1]:
        info, path = entry.split("\t", 1)
        mode, kind, _ = info.split()
        require(kind == "blob" and mode in ("100644", "100755"), f"unsafe tracked mode for {path}")
        modes[path if delivery else path.removeprefix("plugins/")] = mode
    require(INDEX in modes and MANIFEST in modes, "missing tracked marketplace or plugin manifest")
    return modes


def verify_identity(index, manifest, tag):
    market = json.loads(index)
    plugin = json.loads(manifest)
    require(market["name"] == "wranglr-local" and len(market["plugins"]) == 1,
            "unexpected marketplace identity")
    entry = market["plugins"][0]
    require(entry["name"] == plugin["name"] == "wranglr" and
            entry["source"] == {"source": "local", "path": "./wranglr"},
            "unexpected plugin identity or source")
    require(plugin["version"] == tag[1:], f"wrong plugin version for {tag}")


def archive_files(archive, modes, tag):
    # The Linux packager emits plain tar entries. Never materialize archive-supplied paths.
    directories = {str(p) for name in modes for p in PurePosixPath(name).parents if p != PurePosixPath(".")}
    files = {}
    seen = set()
    raw = gzip.decompress(archive)
    with tarfile.open(fileobj=io.BytesIO(raw), mode="r:") as tar:
        offset = 0
        for item in tar:
            name = item.name
            require(name not in seen, f"duplicate archive entry {name}")
            seen.add(name)
            require(item.offset == offset and item.offset_data == offset + tarfile.BLOCKSIZE and not item.linkname,
                    f"unexpected extended header or link for {name}")
            offset = tar.offset
            if item.isdir():
                require(name in directories and item.size == 0 and item.mode in (0o755, 0o775),
                        f"unexpected directory or mode {name}")
                continue
            require(item.type in (tarfile.REGTYPE, tarfile.AREGTYPE) and name in modes,
                    f"unexpected archive entry {name}")
            mode = int(modes[name][-3:], 8)
            require(item.mode in (mode, mode | 0o020), f"unexpected archive mode for {name}")
            files[name] = tar.extractfile(item).read()
        require(len(raw) >= tar.offset + 1024 and not any(raw[tar.offset:]), "invalid tar ending")
    require(files.keys() == modes.keys(), "missing tracked archive files")
    verify_identity(files[INDEX], files[MANIFEST], tag)
    return files


def delivery_tree(archive, source, tag):
    modes = layout(source)
    files = archive_files(archive, modes, tag)
    require(CONTRACT in files, "missing plugin contract")
    data = files[CONTRACT]
    require(len(data) <= 65536, "oversized plugin contract")
    pairs = json.loads(data.decode("utf-8"), object_pairs_hook=tuple)
    require(isinstance(pairs, tuple) and len(pairs) == 1 and pairs[0][0] == "contract" and
            isinstance(pairs[0][1], str) and re.fullmatch(r"wranglr-cli-skills-v[1-9][0-9]{0,8}", pairs[0][1]),
            "invalid plugin contract")
    require(git("hash-object", "--stdin", data=data) == git("rev-parse", f"{source}:plugins/{CONTRACT}"),
            "plugin contract differs from source")
    with tempfile.TemporaryDirectory() as scratch:
        index = str(Path(scratch) / "index")
        rows = []
        for path, data in files.items():
            blob = git("hash-object", "-w", "--stdin", data=data)
            rows.append(f"{modes[path]} {blob}\t{path}\0")
        git("update-index", "-z", "--index-info", data="".join(rows).encode(), GIT_INDEX_FILE=index)
        return git("write-tree", GIT_INDEX_FILE=index)


def provenance(oid):
    require(git("cat-file", "-t", oid) == "commit", "expected a direct delivery commit")
    commit = git("cat-file", "commit", oid)
    headers, message = commit.split("\n\n", 1)
    match = PROVENANCE.fullmatch(message + "\n")
    require(match and headers.count("\nparent ") <= 1, f"invalid delivery provenance at {oid}")
    return match.groups()


def version(tag):
    return tuple(map(int, tag[1:].split(".")))


def inspect_refs(tag, source, digest, tree):
    listing = git("ls-remote", "--refs", "origin", STABLE, TAGS + "v*", "refs/tags/v*")
    refs = {ref: oid for oid, ref in (line.split("\t") for line in listing.splitlines())}
    stable = refs.get(STABLE)
    pin = refs.get(TAGS + tag)
    if not stable:
        require(not pin, f"conflicting {tag} tag without stable history")
        return None, None

    # Fetch the observed object, never resolve stale checkout refs or follow a moving name.
    git("fetch", "--no-tags", "--no-write-fetch-head", "origin", stable)
    current, revision, _ = provenance(stable)
    require(refs.get(TAGS + current) == stable, f"missing or conflicting stable tag for {current}")
    release = refs.get("refs/tags/" + current)
    require(release, f"missing source release tag for {current}")
    git("fetch", "--no-tags", "--no-write-fetch-head", "origin", release)
    require(git("rev-parse", "--verify", f"{release}^{{commit}}") == revision,
            f"source release tag differs from delivery provenance for {current}")
    require(layout(stable, delivery=True) == layout(revision), f"wrong delivery layout for {current}")
    verify_identity(git("show", f"{stable}:{INDEX}"), git("show", f"{stable}:{MANIFEST}"), current)
    if pin:
        history = git("rev-list", "--first-parent", stable).splitlines()
        require(pin in history and provenance(pin) == (tag, source, digest) and
                git("rev-parse", f"{pin}^{{tree}}") == tree, f"conflicting delivery tag for {tag}")
        return "already complete", stable
    if version(current) > version(tag):
        return f"skipped (stable is {current})", stable
    return None, stable


def publish(tag, source, digest, tree):
    result, stable = inspect_refs(tag, source, digest, tree)
    if result:
        return result
    message = f"Wranglr marketplace {tag}\n\nSource: {source}\nSHA256: {digest}\n"
    parents = ["-p", stable] if stable else []
    oid = git("-c", "user.name=github-actions[bot]", "-c",
              "user.email=41898282+github-actions[bot]@users.noreply.github.com",
              "commit-tree", tree, *parents, data=message.encode())
    try:
        git("push", "--atomic", "--no-follow-tags", "origin", f"{oid}:{TAGS}{tag}", f"{oid}:{STABLE}")
        return "published"
    except subprocess.CalledProcessError as error:
        result, _ = inspect_refs(tag, source, digest, tree)
        if result:
            return result
        raise RuntimeError(f"{tag} push unresolved, retry only the marketplace job") from error


if __name__ == "__main__":
    release, revision, sha256 = sys.argv[1:]
    delivery = delivery_tree(sys.stdin.buffer.read(), revision, release)
    print(f"Marketplace {release}: {publish(release, revision, sha256, delivery)}")
