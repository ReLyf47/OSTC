# Reproduce the transfer benchmark

Use Python 3.9+ and a release build of the CLI. Both source and destination use
unique subdirectories under the system temp directory by default.

```powershell
python bench/bench.py --ntc .\dist\ntc.exe
python bench/bench.py --ntc .\dist\ntc.exe --case small --small-files 20000 --workers 12
python bench/bench.py --ntc .\dist\ntc.exe --move --source-dir C:\Temp --dest-dir D:\Temp
```

On Linux, pass the Linux CLI path to `--ntc`. Scratch parents must already
exist. The script only transfers its own seeded, disposable data. Leave space
for one source and one destination. The default mixed case takes roughly
650 MiB in total.

Each case runs three times per tool, rotating the order. The small case uses
2,000 random binary files of 4–64 KiB across multiple directories plus an
empty directory. The large case uses one 256 MiB random file. Mixed combines
both. Adjust these with `--runs`, `--small-files` and `--large-mib`.

The baseline is Robocopy `/MT:16 /R:0 /W:0` on Windows (adjust with
`--robocopy-mt`), or `cp -a` / `mv` on Linux. To include the Rust references,
build them in disposable copies of their original checkouts.

1. In QuickCopy on Windows, run
   `cargo build --locked --release -p qc-engine --bin qc`.
2. In LovelyCopy, place [lovely_bench.rs](lovely_bench.rs) at
   `core/src/bin/lovely_bench.rs` and run
   `cargo build --locked --release -p lovelycopy-core --bin lovely_bench`.
   This small driver calls the core with default options and consumes its
   events. No GUI or scheduled task is involved.
3. Supply either or both resulting executables.

```powershell
python bench/bench.py --ntc .\dist\ntc.exe --qc ..\QuickCopy\target\release\qc.exe --lovely ..\LovelyCopy\target\release\lovely_bench.exe --runs 4
```

Timings include process launch and end at process exit. Generation, cleanup
and SHA-256 checks of the complete output tree are outside the timed section.
Copies also check that source content is unchanged. Moves check for an empty
source parent. Metadata such as ACLs is outside the scope of this comparison.

Results use warm OS caches and each tool's default buffering. No common
durability barrier is imposed. Report medians with the machine, filesystem,
drives, worker counts, and case sizes. Logical MiB/s can exceed physical disk
speed with deferred writes, copy-on-write clones or same-volume renames.
