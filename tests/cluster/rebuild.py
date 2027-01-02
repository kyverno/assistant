"""Sample resident memory inside a dedicated Linux sandbox during a forced Kyverno rebuild."""

import subprocess
import sys
import time
from pathlib import Path


def rss_kib(pid):
    # OpenShell allows /proc reads but can deny access to /sys/fs/cgroup.
    try:
        for line in (pid / "status").read_bytes().splitlines():
            if line.startswith(b"VmRSS:"):
                return int(line.split()[1])
    except (FileNotFoundError, ProcessLookupError, PermissionError):
        pass  # A compiler process may exit between listing /proc and reading its status.
    return 0


def main():
    output, *servers = sys.argv[1:]
    proc = Path("/proc")
    idle = sum(rss_kib(proc / pid) for pid in servers)
    print(f"API server + etcd + Kyverno before build: {idle / 1024:.0f} MiB RSS", flush=True)
    peak = 0
    command = ["go", "build", "-mod=readonly", "-a", "-p=2", "-o", output, "./cmd/kyverno"]
    with subprocess.Popen(command) as build:
        while build.poll() is None:
            peak = max(peak, sum(rss_kib(pid) for pid in proc.glob("[0-9]*")))
            time.sleep(0.1)
    print(f"Peak sampled sandbox RSS during rebuild: {peak / 1024:.0f} MiB (includes shared pages)")
    sys.exit(build.returncode)


if __name__ == "__main__":
    main()
