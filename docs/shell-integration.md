# File Explorer integration

The x64 MSI registers two COM classes from `OSTCShell.dll`. Explorer loads the extension to collect filesystem paths and invoke the adjacent `OSTC.exe`. The transfer runs outside Explorer.

| User action | Integration point | Result |
| --- | --- | --- |
| Open in OSTC | `IExplorerCommand` under `AllFilesystemObjects` | Open the selection in the file list and choose Copy or Move and a target. |
| Right-drag onto a folder | `IShellExtInit` and `IContextMenu` via `DragDropHandlers` | Offer Copy here and Move here commands. The chosen transfer starts immediately. |
| Paste with OSTC | Directory background verb | Read the clipboard file list and preferred drop effect, then start the transfer. |
| Ctrl+V with the optional listener | `OSTC.exe` starts at every sign-in for the user who enabled it | Offer OSTC, File Explorer or Cancel. The OSTC choice starts the job and can be remembered. |

The native selection and drop commands use the Windows process command line. For selections beyond the length limit, the extension reports an error to avoid a partial job. Ctrl+V passes the selection over standard input. The [isolated shell test host](../shell/test.cpp) checks the arguments without registering anything on the build machine.

## Paste routing

The MSI finish checkbox starts the listener immediately and registers it for the current user's future sign-ins. OSTC filters Ctrl+V when a filesystem selection is on the clipboard and the Explorer file list or desktop has focus. Windows handles ordinary text paste, left-button drops and the built-in Paste command. Before handing a paste back to Explorer, OSTC checks the original target and clipboard. After a successful cut transfer with no skips, it clears the cut selection only if that clipboard sequence is still current.

The [Windows Run key](https://learn.microsoft.com/en-us/windows/win32/setupapi/run-and-runonce-registry-keys) under `HKCU\Software\Microsoft\Windows\CurrentVersion\Run` contains the value **OSTC Explorer Paste** pointing to the quoted executable with `--listen`. The chooser preference lives separately in `HKCU\Software\OSTC\SkipChooser`. The portable edition offers the same opt-in and leaves menu registration to the MSI.

Disabling paste stops the live handler and removes the user's startup entry. A full uninstall removes the uninstalling user's matching entry, leaving entries for other accounts and portable locations alone. On shared machines, other users can turn off their own preferences before uninstall. Silent installs leave the listener off by default. Upgrades keep existing startup preferences.

## Reference observations

The reference was the Code Sector TeraCopy 4.0.5 installer with SHA-256 `22f050b51c80a344cbdaf368c7f6a9266efca4d95b5109d606466906a421ff7e`. The review used REA static inspection and read-only inspection of the extracted x64 MSI registry table and AppX manifest. The reference was never installed or run for this review.

| Artifact | Observed evidence |
| --- | --- |
| x64 MSI | Drag-drop handlers for `*`, `Folder` and `Directory`. Shell verbs for filesystem objects and drives use a multi-selection Explorer command handler. |
| AppX manifest | Explorer context menu declarations for file items, directories and directory backgrounds. |
| `TeraCopy.dll` | REA string offsets 179032, 179056 and 179808 refer to copy handling, drag confirmation and drag-drop handlers. Offsets 206408 and 206448 identify `IShellExtInit` and `IContextMenu`. Its imports include `DragQueryFileW`, `ShellExecuteW` and default menu item functions. |
| `Context.dll` | REA string offsets 163640 and 182968 identify `ExplorerCommandHandler` and `IExplorerCommand`. |

The registrations establish which shell extension points the reference installs. The strings and imports suggest how it offers choices and forwards operations. They do not establish the exact runtime path for a normal paste or a left-button drop. OSTC uses its own listener, registration IDs, code and interface. It does not bundle the reference or install a packaged Windows 11 context menu.

Code Sector describes the [copy and move flow](https://support.codesector.com/en/articles/8789942-copying-and-verifying-files), [main screen](https://support.codesector.com/en/articles/8789947-main-screen), [progress panel](https://support.codesector.com/en/articles/9902730-progress-panel) and [file comparison dialog](https://support.codesector.com/en/articles/8789948-file-replace-dialog). These guided the task list, chooser, compact progress window and conflict options.
