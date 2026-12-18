# Reproduce the transfer benchmark

## Windows measurements

Median elapsed seconds per tool and dataset on Windows 10 x64,
i7-3770, 8 logical CPUs, Samsung 870 EVO SATA SSD, same NTFS volume.
OSTC used 8 workers. All timed runs below passed the source and destination
tree and SHA-256 checks. Lower times are better.

### 0.3 Windows engine vs Robocopy

The first two rows use a local x64 release build with CopyFile2 and adaptive
buffering. The 1 GiB test includes the final stream-start cancellation check.
Each run uses a fresh destination. The two programs alternate who goes first.

| Data | Runs per tool | OSTC | Robocopy /MT:16 |
| --- | ---: | ---: | ---: |
| One 256 MiB file | 6 | 0.1359 | **0.1319** |
| 2,000 small files and one 256 MiB file, 323.88 MiB | 6 | **0.4260** | 0.5154 |
| One 1 GiB file | 4 | **0.4442** | 0.4630 |

The mixed-workload median fell 17% below Robocopy's. The 1 GiB median
was 4% lower, with considerable variation. OSTC took 0.4160–0.6819 s
and Robocopy took 0.3816–0.6172 s. Robocopy won three of the four individual
1 GiB pairs. A median lead on this machine does not predict the winner on
another run. The 256 MiB median favored Robocopy by 4 ms.

A separate six-run check of the [published 0.3.0 Windows
ZIP](https://github.com/ReLyf47/OSTC/releases/tag/v0.3.0) on the same
256 MiB case came within a millisecond. The medians were **119.0 ms**
for OSTC and **118.1 ms** for Robocopy. See the [individual
timings](windows-0.3.0.txt) for all four comparisons.

These warm-cache tests measure time to process exit. They do not include
a forced flush to physical storage. For implementation details see the
[Robocopy inspection and engine experiments](../docs/windows-copy.md).

```powershell
python bench/bench.py --ostc .\ostc-cli.exe --case large --case mixed --runs 6
python bench/bench.py --ostc .\ostc-cli.exe --case large --large-mib 1024 --runs 4
```

### Packaged 0.2 engine

These two earlier test sessions used four runs per tool and dataset. Both
Rust references used release builds and default options. The first session
below used the locally packaged 0.2.0 Windows CLI. The [0.2.1
change](https://github.com/ReLyf47/OSTC/compare/v0.2.0...v0.2.1) only
adjusted test paths on Windows. Lower times are better.

| Data | OSTC | QuickCopy | LovelyCopy core | Robocopy /MT:16 |
| --- | ---: | ---: | ---: | ---: |
| 2,000 files, 67.88 MiB | 0.3193 | **0.3117** | 0.6266 | 0.4564 |
| One 256 MiB file | 0.1302 | 2.0472 | 0.1732 | **0.1231** |
| Both, 323.88 MiB | 0.6247 | 2.1502 | 0.7274 | **0.5919** |

### Earlier pre-release engine

| Data | OSTC | QuickCopy | LovelyCopy core | Robocopy /MT:16 |
| --- | ---: | ---: | ---: | ---: |
| 2,000 files, 67.88 MiB | **0.2734** | 0.2999 | 0.5349 | 0.4072 |
| One 256 MiB file | 0.1218 | 2.0660 | 0.1429 | **0.1082** |
| Both, 323.88 MiB | **0.3701** | 2.1923 | 0.7201 | 0.4545 |

These measure time until process exit with warm caches. QuickCopy requests
unbuffered I/O for the large file, while OSTC buffers at that size. Deferred
writes can make this gap especially large. These figures do not measure time
to durable storage. Other processes were active on the machine, and some
runs varied considerably. Repeat on your own drives before choosing settings.

## Run it locally

Use Python 3.9+ and a release build of the CLI. Both source and destination use
unique subdirectories under the system temp directory by default.

```powershell
python bench/bench.py --ostc .\dist\ostc-cli.exe
python bench/bench.py --ostc .\dist\ostc-cli.exe --case small --small-files 20000 --workers 12
python bench/bench.py --ostc .\dist\ostc-cli.exe --move --source-dir C:\Temp --dest-dir D:\Temp
```

On Linux, pass the Linux CLI path to `--ostc`. Scratch parents must already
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
python bench/bench.py --ostc .\dist\ostc-cli.exe --qc ..\QuickCopy\target\release\qc.exe --lovely ..\LovelyCopy\target\release\lovely_bench.exe --runs 4
```

Timings include process launch and end at process exit. Generation, cleanup
and SHA-256 checks of the complete output tree are outside the timed section.
Copies also check that source content is unchanged. Moves check for an empty
source parent. Metadata such as ACLs is outside the scope of this comparison.

Results use warm OS caches and each tool's default buffering. No common
durability barrier is imposed. Report medians with the machine, filesystem,
drives, worker counts, and case sizes. Logical MiB/s can exceed physical disk
speed with deferred writes, copy-on-write clones or same-volume renames.
