"""Compare fresh transfers with native tools using disposable, seeded fixtures.

Python 3.9+. Elapsed time includes process launch. The OS cache stays enabled
and no explicit disk flush is timed. Logical throughput can exceed physical
device speed for buffered writes, clones and same-volume renames.
"""

import argparse
import hashlib
import os
from pathlib import Path
import random
import statistics
import subprocess
from tempfile import TemporaryDirectory
import time


MIB = 1024**2


def positive(value):
    number = int(value)
    if number <= 0:
        raise argparse.ArgumentTypeError("expected a positive integer")
    return number


def parse_args():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--ostc", type=Path, required=True, help="path to ostc CLI")
    parser.add_argument("--qc", type=Path, help="optional QuickCopy qc.exe")
    parser.add_argument("--lovely", type=Path, help="optional lovely_bench executable")
    parser.add_argument("--case", choices=["small", "large", "mixed"], action="append",
                        help="repeat to select cases (default: all)")
    parser.add_argument("--runs", type=positive, default=3)
    parser.add_argument("--small-files", type=positive, default=2000)
    parser.add_argument("--large-mib", type=positive, default=256)
    parser.add_argument("--workers", type=positive, help="override ostc worker count")
    parser.add_argument("--robocopy-mt", type=positive, default=16)
    parser.add_argument("--move", action="store_true", help="move generated data")
    parser.add_argument("--source-dir", type=Path, help="scratch parent (default: system temp)")
    parser.add_argument("--dest-dir", type=Path, help="scratch parent (default: system temp)")
    return parser.parse_args()


def fixture(root, case, args):
    rng = random.Random(42)
    source = root / ("large.bin" if case == "large" else case)
    if case != "large":
        for i in range(args.small_files):
            folder = source / f"sub-{i // 64:04}"
            if i % 64 == 0:
                folder.mkdir(parents=True)
            size = rng.randint(4 * 1024, 64 * 1024)
            (folder / f"{i:06}.bin").write_bytes(rng.randbytes(size))
        (source / "empty").mkdir()
    if case != "small":
        big = source if case == "large" else source / "large.bin"
        with big.open("wb") as out:
            for _ in range(args.large_mib):
                out.write(rng.randbytes(MIB))
    return source


def manifest(root):
    entries = {}
    total = count = 0
    for path in root.rglob("*"):
        key = str(path.relative_to(root))
        if path.is_symlink():
            raise RuntimeError(f"unexpected link: {path}")
        if path.is_dir():
            entries[key] = None
            continue
        digest = hashlib.sha256()
        with path.open("rb") as stream:
            for block in iter(lambda: stream.read(MIB), b""):
                digest.update(block)
                total += len(block)
        entries[key] = digest.digest()
        count += 1
    return entries, total, count


def commands(args, source, dest):
    op = "move" if args.move else "copy"
    workers = ["--workers", str(args.workers)] if args.workers else []
    yield "ostc", [args.ostc.resolve(), op, "--quiet", *workers, source, dest]
    if os.name == "nt":
        mt = f"/MT:{args.robocopy_mt}"
        cmd = ["robocopy", mt, "/R:0", "/W:0", "/NFL", "/NDL", "/NJH", "/NJS", "/NP"]
        if source.is_dir():
            cmd[1:1] = [source, dest / source.name, "/E"]
            if args.move:
                cmd.append("/MOVE")
        else:
            cmd[1:1] = [source.parent, dest, source.name]
            if args.move:
                cmd.append("/MOV")
        yield f"robocopy {mt}", cmd
    elif args.move:
        yield "mv", ["mv", "--", source, dest]
    else:
        yield "cp -a", ["cp", "-a", "--", source, dest]
    if args.qc:
        yield "QuickCopy", [args.qc.resolve(), *(["--move"] if args.move else []), source, dest]
    if args.lovely:
        yield "LovelyCopy core", [args.lovely.resolve(), op, source, dest]


def bench(case, args):
    timings = {}
    with TemporaryDirectory(prefix="ostc-src-", dir=args.source_dir) as folder:
        root = Path(folder).resolve()
        source = fixture(root, case, args)
        expected, size, count = manifest(root)
        names = [name for name, _ in commands(args, source, Path("."))]
        print(f"\n{case}: {count:,} files, {size / MIB:.2f} MiB", flush=True)
        for run in range(args.runs):
            offset = run % len(names)
            for name in names[offset:] + names[:offset]:
                if args.move and not source.exists():
                    source = fixture(root, case, args)
                with TemporaryDirectory(prefix="ostc-dst-", dir=args.dest_dir) as output:
                    dest = Path(output).resolve()
                    cmd = dict(commands(args, source, dest))[name]
                    start = time.perf_counter()
                    result = subprocess.run(cmd, capture_output=True)
                    seconds = time.perf_counter() - start
                    limit = 7 if cmd[0] == "robocopy" else 0
                    if not 0 <= result.returncode <= limit:
                        detail = (result.stdout + result.stderr).decode(errors="replace")
                        raise RuntimeError(f"{name} exited {result.returncode}: {detail}")
                    if manifest(dest)[0] != expected:
                        raise RuntimeError(f"{name}: output tree or SHA-256 mismatch")
                    if args.move and any(root.iterdir()):
                        raise RuntimeError(f"{name}: incomplete move")
                    if not args.move and manifest(root)[0] != expected:
                        raise RuntimeError(f"{name}: source changed")
                    timings.setdefault(name, []).append(seconds)
                    print(f"  run {run + 1}  {name:<17} {seconds:8.4f} s", flush=True)
    for name, samples in timings.items():
        median = statistics.median(samples)
        print(f"  median {name:<17} {median:8.4f} s  {size / MIB / median:10.2f} MiB/s")


if __name__ == "__main__":
    options = parse_args()
    print(f"{'Move' if options.move else 'Copy'} | wall time, warm cache, logical throughput")
    for workload in options.case or ["small", "large", "mixed"]:
        bench(workload, options)
