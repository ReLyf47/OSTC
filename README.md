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

The Windows MSI and ZIP include `OSTCWindow.dll`. Keep it beside `OSTC.exe` for the fixed-size desktop window. It uses the [Microsoft Edge WebView2 Runtime](https://developer.microsoft.com/en-us/microsoft-edge/webview2/). Without the DLL or runtime, OSTC falls back to Edge or your browser, where the browser controls the frame size.

The Linux executables are statically linked. The Linux desktop launcher opens your browser via `xdg-open`. File pickers use Zenity or KDialog. You can also enter absolute paths. The CLI works without a desktop.

## Desktop transfers

1. Add files and folders to the **File list**. Choose **Copy** or **Move**, then browse to a target.
2. Under **Options**, choose a worker count, verification and conflict behavior. Click **Copy here** or **Move here** in the **Target** tab.
3. The compact progress panel shows speed, current file, totals and time remaining. It shortens long paths in the middle, for example `D:\Games\…\Paks\chunk.zip`. Hover for the full path. Choose **Details** to inspect the latest 1,000 results, status and log. Recent tasks live only in the current window.

The Windows frame uses two fixed sizes, 724 × 256 for compact progress and 974 × 650 for the full interface, scaled for the display. The file list and log can scroll independently. The compact view keeps the transfer controls in place.

When a file already exists, compare its size and timestamp with the incoming file. **Keep both** adds a numbered suffix. **Skip** leaves the destination alone. **Replace** overwrites it. You can apply the choice to the remaining conflicts. Copying back into the same folder automatically keeps both.

**The window closes five seconds after a successful transfer.** Choose **Keep open**, click or press a key during the countdown to stay. Errors, skips and cancelled transfers stay visible. If your browser blocks automatic tab closing, the panel says **Safe to close**.

The interface binds only to loopback on a random port. File operations require the session token and a matching origin. Closing the window lets active work finish. Use **Stop** to cancel. After two minutes without a connected window, paused transfers and unanswered prompts are cancelled and idle sessions expire.

## Use Explorer paste

1. Select **Enable Explorer paste at every sign-in** on the last screen of the MSI installer. The box starts unchecked. You can also open OSTC, choose **Explorer paste**, check **Handle Ctrl+V in Explorer at every sign-in** and click **Apply**.
2. Copy or cut files with **Ctrl+C** or **Ctrl+X** in File Explorer.
3. Focus the file list in the destination folder or the desktop and press **Ctrl+V**. Choose **OSTC** to start immediately, **File Explorer** to use Windows, or **Cancel**. Check **Always use OSTC** to skip this choice. You can change it in **Explorer paste**.

This is a one-time opt-in for your Windows account. OSTC starts the handler now and registers **OSTC Explorer Paste** to start at every sign-in, including after a reboot. The handler runs outside Explorer and filters file pastes without recording typing. Closing a transfer window leaves it enabled. Uncheck the option and click **Apply** to stop it and remove its startup entry. Windows Startup Apps settings and administrator policies can also affect startup.

You can run `OSTC.exe --enable-paste` or `OSTC.exe --stop` from the application folder to enable or disable the same setting. With the portable ZIP, disable it before moving or deleting the folder. Before upgrading from 0.2.1 or earlier, finish active transfers and stop the old session-only listener. Check the new installer option once. Later upgrades preserve the preference.

The MSI registers a native Explorer extension for **Open in OSTC** on selected files and folders and **Copy here with OSTC** or **Move here with OSTC** on right-button drag and drop. Right-click a folder background for **Paste with OSTC**. On Windows 11, look under **Show more options**. These commands work even when the shortcut handler is off. The portable ZIP leaves Explorer menus unchanged.

Normal left-button drops, the built-in Paste menu, virtual locations and operations initiated by other programs stay with Windows. Explorer's Ctrl+Z cannot undo OSTC transfers. See the [shell integration notes](https://github.com/ReLyf47/OSTC/blob/main/docs/shell-integration.md) for implementation details.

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
| `--conflict skip` | CLI default. Merge directories and leave existing files untouched. Skipped move sources stay in place. |
| `--conflict keep` | Add a numbered suffix to conflicting files or folders. |
| `--conflict replace` | Overwrite existing regular files. Staged copies replace the old file only after success. **No undo.** |
| `--conflict fail` | Report a conflicting file as an error and continue with other items. |
| `--verify` | Read back the destination and compare the main data stream byte for byte. Cross-volume moves always do this. |
| `--quiet` / `--json` | Suppress normal output or return the final statistics as JSON. |

Press Ctrl+C to cancel. Exit codes are 0 for completion including requested skips, 1 for transfer errors, 2 for usage errors and 130 for interruption. Errors are counted in full and the first 32 messages are retained. Cancellation and failures leave completed items in place. Partial moves can leave files in both locations.

## Performance and safeguards

- Bounded concurrent directory readers feed a worker pool while scanning. Two large transfers can run at once. Already completed work counts toward progress while the remaining tree is discovered.
- Same-filesystem moves try a native rename first, even for a full directory. A renamed tree counts as one rename and zero copied bytes.
- On Windows, ordinary NTFS files up to 256 KiB use a reusable per-worker buffer. More complex files use the Windows copy APIs. Transfers of 8 MiB or more use [CopyFile2](https://learn.microsoft.com/en-us/windows/win32/api/winbase/nf-winbase-copyfile2) with progress and cancellation. [CopyFileExW](https://learn.microsoft.com/en-us/windows/win32/api/winbase/nf-winbase-copyfileexw) provides the fallback. Files of 1–4 GiB use buffered I/O if the file fits within one quarter of available physical memory. Files of 4 GiB or more request unbuffered I/O.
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

- Run `node --test internal/desktop/countdown.test.js internal/desktop/path.test.js` to check the countdown and path shortening. The Windows workflow also checks the layout with Playwright and a real transfer in the installed app.
- Run `./packaging/windows.ps1 -Version 0.3.1` in PowerShell 7.4+ with a .NET SDK and Visual Studio Build Tools with **Desktop development with C++**. It verifies the WebView2 SDK, builds the native frame and shell extension, installs WiX into a temporary build folder and produces a validated MSI and portable ZIP.
- Run `bash packaging/linux.sh 0.3.0` with GNU tar and gzip to build both Linux architectures. Packages land in `dist/`.
- GitHub Actions tests pushes and pull requests, and supports manual builds. Push a tag such as `v0.3.0` to publish all four assets and `SHA256SUMS` in a GitHub Release. The release job downloads the published files and checks their hashes. Windows packages are unsigned.

See the [Windows copy performance notes](https://github.com/ReLyf47/OSTC/blob/main/docs/windows-copy.md) for the Robocopy comparison and the experiments behind the transfer settings.

The design draws on QuickCopy's Windows copy and Explorer workflow and LovelyCopy's controls and verification. The engine and interface are implemented in Go and embedded web assets. See the [benchmark guide](bench/README.md) for a reproducible comparison with both Rust projects.
