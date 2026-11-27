#!/usr/bin/env python3
"""Bounded test-only load ladder for Debian/systemd with cgroup v2.

Run as the systemd operator; the actual browser and test run unprivileged.
The model key is read from stdin and forwarded only to each test process.
"""

import argparse
import os
from pathlib import Path
import re
import subprocess
import sys
import time


MIB = 1024 * 1024
MEMORY_LIMIT = 1050 * MIB
MIN_HOST_KIB = 320 * 1024


def available():
    for line in Path("/proc/meminfo").read_text().splitlines():
        if line.startswith("MemAvailable:"):
            return int(line.split()[1])
    raise RuntimeError("MemAvailable not found")


def kv(path):
    return dict(line.split() for line in path.read_text().splitlines())


def host_oom():
    return int(kv(Path("/proc/vmstat"))["oom_kill"])


def run_tier(args, key, mode, jobs):
    unit = f"botora-capacity-{os.getpid()}-{mode}-{jobs}"
    home = str(args.work / "home")
    env = dict(HOME=home, TMPDIR=home, BOTORA_CAPACITY_CONFIG=str(args.work / "config.json"),
               BOTORA_BROWSER_EXECUTABLE=str(args.work / "chromium"),
               BOTORA_CAPACITY_MODE=mode, BOTORA_CAPACITY_JOBS=str(jobs))
    if mode == "public":
        env["BOTORA_CAPACITY_URL"] = args.url
    cmd = ["systemd-run", f"--unit={unit}", "--wait", "--pipe", "--collect", "--quiet",
           "-p", f"User={args.user}", "-p", "MemoryAccounting=yes", "-p", "CPUAccounting=yes",
           "-p", "TasksAccounting=yes", "-p", f"MemoryMax={MEMORY_LIMIT}", "-p", "MemorySwapMax=0",
           "-p", "TasksMax=620", "-p", "RuntimeMaxSec=135s", "-p", "TimeoutStopSec=6s"]
    for k, v in env.items():
        cmd += ["-E", f"{k}={v}"]
    # The wrapper writes final cgroup metrics before the transient unit disappears.
    cmd += ["/bin/sh", "-c", r'''
IFS= read -r RAINCPA_API_KEY || exit 2
export RAINCPA_API_KEY
"$1" -test.run '^TestLiveAutomationCapacity$' -test.v -test.timeout=120s
status=$?
unset RAINCPA_API_KEY
cg=/sys/fs/cgroup$(sed -n 's/^0:://p' /proc/self/cgroup)
read -r peak < "$cg/memory.peak"
oom=$(awk '$1=="oom_kill" {print $2}' "$cg/memory.events")
hits=$(awk '$1=="max" {print $2}' "$cg/memory.events")
cpu=$(awk '$1=="usage_usec" {print $2}' "$cg/cpu.stat")
tasks=$(cat "$cg/pids.peak" 2>/dev/null || printf '0')
printf 'CGROUP peak_bytes=%s oom_kill=%s cap_hits=%s cpu_usec=%s pids_peak=%s\n' "$peak" "$oom" "$hits" "$cpu" "$tasks"
exit "$status"
''', "sh", str(args.work / "browser.test")]
    lowest = available()
    oom0 = host_oom()
    memory_peak = 0
    stopped = False
    cg = Path("/sys/fs/cgroup/system.slice") / (unit + ".service")
    log = args.work / f"{mode}-{jobs}.log"
    tick = time.monotonic()
    print(f"START {mode} {jobs}", flush=True)
    with log.open("wb") as out:
        proc = subprocess.Popen(cmd, stdin=subprocess.PIPE, stdout=out, stderr=subprocess.STDOUT)
        try:
            with proc.stdin as secret_in:
                secret_in.write(key + b"\n")
            while proc.poll() is None:
                lowest = min(lowest, available())
                try:
                    memory_peak = max(memory_peak, int((cg / "memory.peak").read_text()))
                except FileNotFoundError:
                    pass
                if lowest < MIN_HOST_KIB or host_oom() > oom0:
                    stopped = True
                    subprocess.run(["systemctl", "stop", unit + ".service"], check=False, timeout=12)
                    break
                time.sleep(0.35)
            proc.wait(timeout=15)
        finally:
            if proc.poll() is None:
                subprocess.run(["systemctl", "stop", unit + ".service"], check=False, timeout=12)
                proc.wait(timeout=15)
    contents = log.read_text(errors="replace")
    print(contents.rstrip(), flush=True)
    match = re.search(r"^CGROUP peak_bytes=(\d+) oom_kill=(\d+) cap_hits=(\d+) cpu_usec=(\d+) pids_peak=(\d+)$", contents, re.M)
    if match:
        end_peak, oom, hits, cpu, _ = map(int, match.groups())
        memory_peak = max(end_peak, memory_peak)
        avg = cpu / (time.monotonic() - tick) / 1e6 / (os.cpu_count() or 1) * 100
    else:
        oom, hits, avg = -1, -1, 0
    print(f"HOST mode={mode} jobs={jobs} available_min_mib={lowest/1024:.1f} "
          f"cgroup_peak_mib={memory_peak/MIB:.1f} avg_cpu_pct={avg:.1f} "
          f"oom_delta={host_oom()-oom0} guard_stop={int(stopped)} exit={proc.returncode}", flush=True)
    ok = bool(match and not proc.returncode and not stopped and not oom and not hits)
    margin = lowest >= (MIN_HOST_KIB + 64 * 1024) and memory_peak <= MEMORY_LIMIT - 96 * MIB
    return ok, margin


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("work", type=lambda p: Path(p).resolve(), help="temp directory with browser.test, chromium, config.json and writable home/")
    p.add_argument("--user", default="nobody", help="unprivileged systemd user")
    p.add_argument("--mode", choices=("public", "mock-post", "both"), default="both")
    p.add_argument("--url", help="authorized public HTTPS page for the public tier")
    p.add_argument("--tiers", default="3,6,9,12,15,18,21,24")
    args = p.parse_args()
    if args.mode != "mock-post" and not args.url:
        p.error("--url is required for public browsing")
    if args.user in ("root", "0"):
        p.error("the browser must run as an unprivileged user")
    try:
        tiers = [int(x) for x in args.tiers.split(",")]
    except ValueError:
        p.error("tiers must be comma-separated integers")
    if not tiers or tiers != sorted(set(tiers)) or not all(1 <= n <= 24 for n in tiers):
        p.error("tiers must be strictly increasing in the range 1–24")
    key = sys.stdin.buffer.readline(4096).rstrip(b"\r\n")
    if not key:
        p.error("provide the model key on stdin")
    modes = ("mock-post", "public") if args.mode == "both" else (args.mode,)
    initial_oom = host_oom()
    for mode in modes:
        highest = 0
        for jobs in tiers:
            if available() < MIN_HOST_KIB + 64 * 1024 or host_oom() > initial_oom:
                print("Host memory guard active; stopping all tests", flush=True)
                return 1
            ok, margin = run_tier(args, key, mode, jobs)
            if ok:
                highest = jobs
            if not ok or not margin:
                print(f"STOP {mode} jobs={jobs} passed={int(ok)} resource_margin={int(margin)}", flush=True)
                break
        print(f"RESULT {mode} highest_passed={highest}", flush=True)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
