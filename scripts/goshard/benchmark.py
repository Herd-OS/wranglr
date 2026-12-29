"""Run from the repository root on Linux. Keep logs in a new external directory."""

import concurrent.futures
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import time


def output(*args):
    return subprocess.check_output(args, text=True).strip()


def prepare(directory, archive, modules):
    directory.mkdir()
    src = directory / "src"
    src.mkdir()
    subprocess.run(["tar", "-xf", archive, "-C", src], check=True)
    shutil.copytree(modules, directory / "modules", symlinks=True)
    env = dict(PATH=os.environ["PATH"], GIT_CONFIG_NOSYSTEM="1",
               GOPROXY="off", GOTOOLCHAIN="local")
    # Allow a common compiler parallelism limit on process-constrained hosts.
    if "GOMAXPROCS" in os.environ:
        env["GOMAXPROCS"] = os.environ["GOMAXPROCS"]
    for key in ("HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME",
                "XDG_DATA_HOME", "CODEX_HOME", "GOCACHE", "GOPATH", "TMPDIR"):
        path = directory / key
        path.mkdir(mode=0o700)
        env[key] = str(path)
    env["GOMODCACHE"] = str(directory / "modules")
    env["GIT_CONFIG_GLOBAL"] = str(directory / "gitconfig")
    for args in (["init", "-q"], ["add", "."],
                 ["-c", "user.name=bench", "-c", "user.email=bench@example.org",
                  "commit", "-qm", "snapshot"]):
        subprocess.run(["git", *args], cwd=src, env=env, check=True)
    return src, env


def measure(worker, command):
    src, env = worker
    with (src.parent / "stdout").open("w") as out, (src.parent / "stderr").open("w") as err:
        start = time.monotonic()
        result = subprocess.run(command, cwd=src, env=env, stdout=out, stderr=err)
        end = time.monotonic()
    return start, end, result.returncode


def profile(log, costs):
    times = {}
    for line in log.open():
        event = json.loads(line)
        name = event.get("Test")
        if name and "/" not in name and event["Action"] in ("pass", "skip"):
            ms = round(event["Elapsed"] * 1000)
            if ms > 10:
                times[event["Package"] + ":" + name] = ms
    costs.write_text(json.dumps(times, indent=2, sort_keys=True) + "\n")


def main(revision, destination):
    base = Path(destination).resolve()
    if base.is_relative_to(Path.cwd()):
        raise SystemExit("Choose a scratch directory outside the checkout")
    base.mkdir(mode=0o700)
    revision = output("git", "rev-parse", "--verify", revision + "^{commit}")
    print(revision, output("go", "version"), "GOMAXPROCS", os.getenv("GOMAXPROCS", "auto"), flush=True)
    archive = base / "source.tar"
    subprocess.run(["git", "archive", "-o", archive, revision], check=True)
    binary = base / "goshard"
    subprocess.run(["go", "build", "-o", binary, "./scripts/goshard"], check=True)
    modules = Path(output("go", "env", "GOMODCACHE"))
    costs = base / "costs.json"
    failed = False
    for n in (1, 2, 4):
        workers = [prepare(base / f"{n}-{i}", archive, modules) for i in range(n)]
        commands = [["go", "test", "-json", "-count=1", "-timeout", "20m", "./..."]]
        if n > 1:
            commands = [[binary, "-costs", costs, "-shards", str(n), "-index", str(i)]
                        for i in range(n)]
        with concurrent.futures.ThreadPoolExecutor(n) as pool:
            runs = list(pool.map(measure, workers, commands))
        span = max(end for _, end, _ in runs) - min(start for start, _, _ in runs)
        print(f"{n} processes: {span:.3f}s", [(round(b-a, 3), rc) for a, b, rc in runs],
              flush=True)
        failed |= any(rc != 0 for _, _, rc in runs)
        logs = [src.parent / "stdout" for src, _ in workers]
        if n == 1:
            profile(logs[0], costs)
        else:
            plans = [log.open().readline().strip() for log in logs]
            if len(set(plans)) != 1 or not plans[0].startswith("plan="):
                print(f"inconsistent or missing plans: {plans}", file=sys.stderr)
                failed = True
    if failed:
        raise SystemExit("Invalid comparison. Inspect worker logs.")


if __name__ == "__main__":
    main(*sys.argv[1:])
