// x64 in-process COM server for explicit Explorer commands. Only OSTC.exe
// performs transfers. The shell does not change the default drop action.
#include "command.h"
#include <shlobj.h>
#include <shlwapi.h>
#include <strsafe.h>
#include <wrl.h>
#include <memory>

using namespace Microsoft::WRL;
using TaskString = std::unique_ptr<wchar_t, decltype(&CoTaskMemFree)>;
using Classic = RuntimeClassFlags<ClassicCom>;
extern "C" IMAGE_DOS_HEADER __ImageBase;

namespace {

HRESULT Launch(IShellItemArray* items, PCWSTR destination, bool move) {
    if (!items) return E_INVALIDARG;
    DWORD count = 0;
    HRESULT hr = items->GetCount(&count);
    if (FAILED(hr) || !count) return E_INVALIDARG;
    std::wstring exe(32768, L'\0');
    DWORD size = GetModuleFileNameW(reinterpret_cast<HMODULE>(&__ImageBase),
                                    exe.data(), static_cast<DWORD>(exe.size()));
    if (!size || size >= exe.size()) return HRESULT_FROM_WIN32(GetLastError());
    exe.resize(size);
    auto slash = exe.find_last_of(L'\\');
    if (slash == std::wstring::npos) return E_FAIL;
    auto folder = exe.substr(0, slash + 1);
    exe = folder + L"OSTC.exe";
    std::wstring command = L"\"" + exe + L"\"";
    if (destination) {
        command += move ? L" --drop-move" : L" --drop-copy";
        hr = AppendPath(command, destination);
        if (FAILED(hr)) return hr;
    }
    for (DWORD i = 0; i < count; ++i) {
        ComPtr<IShellItem> item;
        hr = items->GetItemAt(i, &item);
        if (FAILED(hr)) return hr;
        PWSTR name = nullptr;
        hr = item->GetDisplayName(SIGDN_FILESYSPATH, &name);
        TaskString path(name, CoTaskMemFree);
        if (FAILED(hr) || !path) return E_INVALIDARG;
        hr = AppendPath(command, path.get());
        if (FAILED(hr)) return hr;
    }
    STARTUPINFOW startup{};
    startup.cb = sizeof(startup);
    PROCESS_INFORMATION process{};
    if (!CreateProcessW(exe.c_str(), command.data(), nullptr, nullptr, FALSE, 0, nullptr,
                        folder.c_str(), &startup, &process))
        return HRESULT_FROM_WIN32(GetLastError());
    CloseHandle(process.hThread);
    CloseHandle(process.hProcess);
    return S_OK;
}

HRESULT Open(IShellItemArray* items, PCWSTR dest, bool move, HWND owner, bool showError) noexcept {
    HRESULT result;
    try {
        result = Launch(items, dest, move);
    } catch (...) {
        result = E_OUTOFMEMORY;
    }
    if (FAILED(result) && showError) {
        PCWSTR message = result == HRESULT_FROM_WIN32(ERROR_FILENAME_EXCED_RANGE)
            ? L"The selected paths exceed the Windows command line limit. Select fewer items and try again."
            : L"OSTC could not open this selection. Choose files or folders with filesystem paths.";
        MessageBoxW(owner, message, L"OSTC", MB_OK | MB_ICONERROR);
    }
    return result;
}

}  // namespace

class __declspec(uuid("01A28347-79D1-754A-9E36-B2C2916B209D")) OpenCommand final
    : public RuntimeClass<Classic, IExplorerCommand> {
public:
    IFACEMETHODIMP GetTitle(IShellItemArray*, PWSTR* text) override {
        return SHStrDupW(L"Open in OSTC", text);
    }
    IFACEMETHODIMP GetToolTip(IShellItemArray*, PWSTR* text) override {
        return SHStrDupW(L"Copy or move selected files and folders with OSTC", text);
    }
    IFACEMETHODIMP GetIcon(IShellItemArray*, PWSTR* icon) override {
        *icon = nullptr;
        return E_NOTIMPL;
    }
    IFACEMETHODIMP GetCanonicalName(GUID* id) override {
        *id = __uuidof(OpenCommand);
        return S_OK;
    }
    IFACEMETHODIMP GetState(IShellItemArray* items, BOOL, EXPCMDSTATE* state) override {
        DWORD count = 0;
        *state = items && SUCCEEDED(items->GetCount(&count)) && count ? ECS_ENABLED : ECS_HIDDEN;
        return S_OK;
    }
    IFACEMETHODIMP Invoke(IShellItemArray* items, IBindCtx*) override {
        return Open(items, nullptr, false, nullptr, true);
    }
    IFACEMETHODIMP GetFlags(EXPCMDFLAGS* flags) override {
        *flags = ECF_DEFAULT;
        return S_OK;
    }
    IFACEMETHODIMP EnumSubCommands(IEnumExplorerCommand** commands) override {
        *commands = nullptr;
        return E_NOTIMPL;
    }
};

class __declspec(uuid("01A28347-79DF-75DF-99A1-639B6B8593A3")) DropMenu final
    : public RuntimeClass<Classic, IShellExtInit, IContextMenu> {
    ComPtr<IDataObject> data;
    TaskString folder{nullptr, CoTaskMemFree};

public:
    IFACEMETHODIMP Initialize(PCIDLIST_ABSOLUTE target, IDataObject* selection, HKEY) override {
        folder.reset();
        data.Reset();
        if (!target || !selection) return E_INVALIDARG;
        FORMATETC format{CF_HDROP, nullptr, DVASPECT_CONTENT, -1, TYMED_HGLOBAL};
        if (selection->QueryGetData(&format) != S_OK) return E_INVALIDARG;
        PWSTR path = nullptr;
        HRESULT hr = SHGetNameFromIDList(target, SIGDN_FILESYSPATH, &path);
        folder.reset(path);
        if (FAILED(hr) || !folder) return E_INVALIDARG;
        data = selection;
        return S_OK;
    }
    IFACEMETHODIMP QueryContextMenu(HMENU menu, UINT index, UINT first, UINT last, UINT flags) override {
        if (!data || !folder || first >= last || (flags & CMF_DEFAULTONLY)) return S_OK;
        if (!InsertMenuW(menu, index, MF_BYPOSITION | MF_STRING, first, L"Copy here with OSTC"))
            return E_FAIL;
        if (!InsertMenuW(menu, index + 1, MF_BYPOSITION | MF_STRING, first + 1, L"Move here with OSTC")) {
            RemoveMenu(menu, index, MF_BYPOSITION);
            return E_FAIL;
        }
        return MAKE_HRESULT(SEVERITY_SUCCESS, FACILITY_NULL, 2);
    }
    IFACEMETHODIMP GetCommandString(UINT_PTR id, UINT flags, UINT*, LPSTR text, UINT size) override {
        if (id > 1) return E_INVALIDARG;
        switch (flags) {
        case GCS_VALIDATEA:
        case GCS_VALIDATEW:
            return S_OK;
        case GCS_VERBA:
            return StringCchCopyA(text, size, id ? "OSTC.MoveHere" : "OSTC.CopyHere");
        case GCS_VERBW:
            return StringCchCopyW(reinterpret_cast<PWSTR>(text), size, id ? L"OSTC.MoveHere" : L"OSTC.CopyHere");
        default:
            return E_NOTIMPL;
        }
    }
    IFACEMETHODIMP InvokeCommand(CMINVOKECOMMANDINFO* info) override {
        if (!info || !data || !folder || info->cbSize < sizeof(*info)) return E_INVALIDARG;
        UINT id;
        if (IS_INTRESOURCE(info->lpVerb)) {
            id = LOWORD(info->lpVerb);
        } else if ((info->fMask & CMIC_MASK_UNICODE) && info->cbSize >= sizeof(CMINVOKECOMMANDINFOEX)) {
            auto verb = reinterpret_cast<CMINVOKECOMMANDINFOEX*>(info)->lpVerbW;
            if (IS_INTRESOURCE(verb)) return E_INVALIDARG;
            id = !_wcsicmp(verb, L"OSTC.CopyHere") ? 0 : !_wcsicmp(verb, L"OSTC.MoveHere") ? 1 : 2;
        } else {
            id = !_stricmp(info->lpVerb, "OSTC.CopyHere") ? 0 : !_stricmp(info->lpVerb, "OSTC.MoveHere") ? 1 : 2;
        }
        if (id > 1) return E_INVALIDARG;
        ComPtr<IShellItemArray> items;
        HRESULT hr = SHCreateShellItemArrayFromDataObject(data.Get(), IID_PPV_ARGS(&items));
        if (FAILED(hr)) return hr;
        return Open(items.Get(), folder.get(), id == 1, info->hwnd, !(info->fMask & CMIC_MASK_FLAG_NO_UI));
    }
};

CoCreatableClass(OpenCommand);
CoCreatableClass(DropMenu);

STDAPI DllGetClassObject(REFCLSID clsid, REFIID iid, void** object) {
    return Module<InProc>::GetModule().GetClassObject(clsid, iid, object);
}

STDAPI DllCanUnloadNow() {
    return Module<InProc>::GetModule().Terminate() ? S_OK : S_FALSE;
}
