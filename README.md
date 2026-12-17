# OSTC

A parallel file copier and mover for Windows and Linux. Start a transfer from the desktop, File Explorer or the `ostc-cli` command line.

[Download the latest release](https://github.com/ReLyf47/OSTC/releases/latest) · [Builds and tests](https://github.com/ReLyf47/OSTC/actions) · [Run the benchmarks](bench/README.md)

## Install

| System | Release file | How to run |
| --- | --- | --- |
| Windows x64 | `*-windows-amd64.msi` | Run the installer. Open **OSTC** in Start or run `ostc-cli` in a new terminal. |
| Windows x64 portable | `*-windows-amd64.zip` | Extract and run `OSTC.exe` or `ostc-cli.exe`. |
| Linux x86-64 | `*-linux-amd64.tar.gz` | Extract with `tar -xzf <archive>`, then run `./ostc-cli` or `./ostc`. |
| Linux ARM64 | `*-linux-arm64.tar.gz` | Same commands as x86-64. |

The Linux executables are statically linked. The desktop launcher opens an embedded local interface in an Edge app window on Windows or your browser via `xdg-open` on Linux. Linux file pickers use Zenity or KDialog. You can also enter absolute paths. The CLI works without a desktop.

The interface binds only to loopback on a random port. Its file operations require the session token and a matching origin. Closing the window lets an active transfer finish. Use **Cancel** to stop it. The local server exits after about two minutes without a connected window once idle. A paused transfer is cancelled if disconnected for that long.

## Use Explorer paste

1. Select **Enable Explorer paste for this session** on the last screen of the MSI installer. The box starts unchecked. You can also open OSTC, select **Explorer paste**, then **Turn on**.
2. Copy or cut files with **Ctrl+C** or **Ctrl+X** in File Explorer.
3. Focus the file list of the destination folder or the desktop and press **Ctrl+V**. Review the source, destination and conflict policy in OSTC. Choose **Start copy** or **Start move**.

The opt-in handler runs in your Windows session until you turn it off or sign out. It filters the paste shortcut when Explorer has a file list on the clipboard. It does not record typing, inject into Explorer, install a service or start at login. To stop it from the command line, run `OSTC.exe --stop` from the application folder.

The MSI also adds **Open in OSTC** for files and folders and **Paste with OSTC** on a folder background. On Windows 11, look under **Show more options**. These menu items work without turning on the shortcut handler. Drag and drop, the built-in Paste menu, virtual locations and file operations initiated by other programs stay with Windows. Explorer's Ctrl+Z cannot undo transfers made here.

## Command line

```powershell
ostc-cli copy "C:\Work\Photos" "D:\Archive"
ostc-cli copy --verify --conflict keep "C:\Work\a.txt" "C:\Work\b.txt" "D:\Archive"
ostc-cli move --workers 8 "D:\Footage" "E:\Projects"
```

```sh
./ostc-cli copy --workers 4 ./src ./assets /mnt/backup
./ostc-cli move --json ./renders /mnt/ssd
```

The last argument is always a **destination directory**. Each source keeps its basename, so the first example creates `D:\Archive\Photos`. Missing destination directories are created. Put options before paths. Use `--` to end options.

| Option | Behavior |
| --- | --- |
| `--workers N` | Set 1–128 file workers. Zero selects 4–16 based on CPU count. Try fewer workers on spinning disks. |
| `--conflict skip` | Default for manual transfers. Merge directories and leave existing files untouched. Skipped move sources stay in place. |
| `--conflict keep` | Add a numbered suffix to conflicting files or folders. Default for Explorer copy pastes. |
| `--conflict replace` | Overwrite existing regular files. Staged copies replace the old file only after success. **No undo.** |
| `--conflict fail` | Report a conflicting file as an error and continue with other items. |
| `--verify` | Read back the destination and compare the main data stream byte for byte. Cross-volume moves always do this. |
| `--quiet` / `--json` | Suppress normal output or return the final statistics as JSON. |

Press Ctrl+C to cancel. Exit codes are 0 for completion including requested skips, 1 for transfer errors, 2 for usage errors and 130 for interruption. Errors are counted in full and the first 32 messages are retained. Cancellation and failures leave completed items in place. Partial moves can leave files in both locations.

## Performance and safeguards

- Bounded concurrent directory readers feed a worker pool while scanning. Two large transfers can run at once. Already completed work counts toward progress while the remaining tree is discovered.
- Same-filesystem moves try a native rename first, even for a full directory. A renamed tree counts as one rename and zero copied bytes.
- On Windows, ordinary NTFS files up to 256 KiB use a reusable per-worker buffer. Stream and extended-attribute checks route more complex files to [CopyFileExW](https://learn.microsoft.com/en-us/windows/win32/api/winbase/nf-winbase-copyfileexw). Files of at least 1 GiB request unbuffered I/O.
- Linux tries copy-on-write extent cloning on supported filesystems, skips sparse holes where possible, and uses `copy_file_range` with a buffered fallback. Atomic no-replace moves and staged publication require filesystem support for `renameat2(RENAME_NOREPLACE)`.
- New, unverified small copies use exclusive creation. Replacements, verified copies, cross-volume moves and files of at least 64 MiB use a sibling staging file. A cross-volume move checks source identity, size and modification time, compares content, publishes the destination, then removes that source. Source directory cleanup only removes empty directories.
- Use stable, trusted source and destination trees. Avoid concurrent changes during a transfer. Traversal rejects symbolic links, Windows reparse points and special files. A whole-directory rename preserves its contents without traversing them.
- Verification covers regular file contents. ACLs, extended attributes, ownership, alternate streams, hard-link relationships and crash durability are outside the verification guarantee. Linux copies preserve ordinary permission bits and file modification times. For archival work, retain an independent backup.

## Build and release

Use Go 1.24 or newer. Both commands build with CGO disabled.

```sh
go test ./...
go vet ./...
go build -o ostc-cli ./cmd/ostc-cli
go build -o ostc ./cmd/ostc
```

On Windows, use a 64-bit Go toolchain or set `$env:GOARCH = "amd64"`. For real cross-filesystem move tests, set `OSTC_CROSS_VOLUME` to a writable directory on another volume. On Windows an optional `OSTC_TEST_LISTENER=1` test briefly starts and stops the Explorer handler without generating input.

- Run `./packaging/windows.ps1 -Version 0.1.0` in PowerShell 7.4+ with a .NET SDK on Windows. It installs WiX into a temporary build folder and produces a validated MSI and portable ZIP.
- Run `bash packaging/linux.sh 0.1.0` with GNU tar and gzip to build both Linux architectures. Packages land in `dist/`.
- GitHub Actions tests pushes and pull requests, and supports manual builds. Push a tag such as `v0.1.0` to publish all four assets and `SHA256SUMS` in a GitHub Release. Windows packages are unsigned.

The design draws on QuickCopy's Windows copy and Explorer workflow and LovelyCopy's controls and verification. The engine and interface are implemented in Go and embedded web assets. See the [benchmark guide](bench/README.md) for a reproducible comparison with both Rust projects.
