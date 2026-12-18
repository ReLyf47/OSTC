# Windows copy performance

## What Robocopy uses

REA inspected the x64 Robocopy 10.0.19041.1 binary with SHA-256
`42b03b12bd26d23bce6192991e37abe55e5b12e38aa95b2cf1cd46f33eb58716`.
Its PE import inventory covered all 229 imports in seven DLLs. I matched the
import addresses to call sites in the executable using the Visual Studio
disassembler. Addresses below are relative to the image base.

| Imported function | Import slot | Selected call or jump sites |
| --- | --- | --- |
| CopyFile2 | 0x21340 | 0x17A60, 0x1C258 |
| CreateThreadpoolWork | 0x213E0 | 0x101C2, 0x10D12 |
| SubmitThreadpoolWork | 0x21668 | 0x1022A, 0x10D7A |
| SetThreadpoolThreadMaximum | 0x21620 | 0x102EE, 0x10A95 |

Both copy sites pass a 32-byte extended parameter structure. The second can
select a progress callback. This is consistent with the Windows
[CopyFile2 API](https://learn.microsoft.com/en-us/windows/win32/api/winbase/nf-winbase-copyfile2).
The worker pool supports concurrent work, consistent with Robocopy's
[multi-threaded copy option](https://learn.microsoft.com/en-us/windows-server/administration/windows-commands/robocopy).
Static inspection cannot tell us which flags a specific run selected or how
much time each stage took. It gives no evidence that Robocopy splits one file
into 16 independent pieces when invoked with `/MT:16`.

## What changed in OSTC

The Windows engine gives files of 8 MiB or larger to CopyFile2 where available.
It uses [chunk notifications](https://learn.microsoft.com/en-us/windows/win32/api/winbase/ns-winbase-copyfile2_message)
for byte counts and checks for pause or cancellation during the copy. Windows
reports failed calls as HRESULTs. OSTC maps file conflicts back to the same
decision path as small files. Verification, staging and source removal still
run in OSTC. The app does not invoke Robocopy.

The previous build forced unbuffered I/O at 1 GiB. Now a file from 1 GiB up
to 4 GiB can use the system cache when it fits in a quarter of currently
available physical memory. Two large files can be in flight. Larger files,
low memory and an unavailable memory estimate cause OSTC to request
[unbuffered I/O](https://learn.microsoft.com/en-us/windows/win32/api/winbase/ns-winbase-copyfile2_extended_parameters).
The Windows API and storage device still control actual buffering.

## How the implementation was selected

In a four-pass, 256 MiB local test, CopyFile2 with no callback took about
110 ms per file at the median. A synchronous 1 MiB read/write loop took
165 ms, a two-buffer pipeline 218 ms and writing from a mapped source
about 240 ms. Further trials included mapped destinations, different chunk
sizes, disabling copy offload, and progress-free cancellation. These did
not yield a consistent end-to-end advantage. OSTC keeps its progress
callbacks and lets Windows use storage offload where supported.

These in-process experiments exclude command startup and vary with cache
state and other activity. See the [end-to-end benchmarks](../bench/README.md)
for the separate timings with real executables and content checks.
