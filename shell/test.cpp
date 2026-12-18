// Load the real COM server directly, without registering it or opening Explorer.
#include "command.h"
#include <shlobj.h>
#include <wrl.h>
#include <cstdio>
#include <cstdlib>
#include <filesystem>

using Microsoft::WRL::ComPtr;
namespace fs = std::filesystem;

#define CHECK(expr) do { if (!(expr)) { \
    fprintf(stderr, "OSTC shell test failed at %d: %s\n", __LINE__, #expr); exit(1); \
} } while (0)

void CheckArgs(int argc, wchar_t** argv) {
    auto cwd = fs::current_path();
    CHECK(argc == 3 || argc == 5);
    if (argc == 5) {
        CHECK(fs::equivalent(argv[2], cwd));
    }
    CHECK(fs::equivalent(argv[argc - 2], cwd / L"OSTC.exe"));
    CHECK(fs::equivalent(argv[argc - 1], cwd / L"OSTCShell.dll"));
    wchar_t eventName[128]{};
    CHECK(GetEnvironmentVariableW(L"OSTC_TEST_EVENT", eventName, 128));
    std::wstring event = eventName;
    event += argc == 5 ? argv[1] : L"--open";
    HANDLE done = OpenEventW(EVENT_MODIFY_STATE, FALSE, event.c_str());
    CHECK(done && SetEvent(done));
    CloseHandle(done);
}

void TestMenus(HMODULE dll) {
    auto createClass = reinterpret_cast<decltype(&DllGetClassObject)>(GetProcAddress(dll, "DllGetClassObject"));
    auto canUnload = reinterpret_cast<decltype(&DllCanUnloadNow)>(GetProcAddress(dll, "DllCanUnloadNow"));
    CHECK(createClass && canUnload);
    CLSID open{}, drag{};
    CHECK(SUCCEEDED(CLSIDFromString(L"{01A28347-79D1-754A-9E36-B2C2916B209D}", &open)));
    CHECK(SUCCEEDED(CLSIDFromString(L"{01A28347-79DF-75DF-99A1-639B6B8593A3}", &drag)));
    ComPtr<IClassFactory> factory;
    CHECK(SUCCEEDED(createClass(open, IID_PPV_ARGS(&factory))));
    ComPtr<IExplorerCommand> command;
    CHECK(SUCCEEDED(factory->CreateInstance(nullptr, IID_PPV_ARGS(&command))));
    CHECK(SUCCEEDED(createClass(drag, IID_PPV_ARGS(&factory))));
    ComPtr<IShellExtInit> init;
    CHECK(SUCCEEDED(factory->CreateInstance(nullptr, IID_PPV_ARGS(&init))));
    ComPtr<IContextMenu> menu;
    CHECK(SUCCEEDED(init.As(&menu)));
    CHECK(canUnload() == S_FALSE);

    auto cwd = fs::current_path();
    PIDLIST_ABSOLUTE dest{}, exe{}, library{};
    CHECK(SUCCEEDED(SHParseDisplayName(cwd.c_str(), nullptr, &dest, 0, nullptr)));
    CHECK(SUCCEEDED(SHParseDisplayName((cwd / L"OSTC.exe").c_str(), nullptr, &exe, 0, nullptr)));
    CHECK(SUCCEEDED(SHParseDisplayName((cwd / L"OSTCShell.dll").c_str(), nullptr, &library, 0, nullptr)));
    PCIDLIST_ABSOLUTE sources[]{exe, library};
    ComPtr<IShellItemArray> items;
    CHECK(SUCCEEDED(SHCreateShellItemArrayFromIDLists(2, sources, &items)));
    ComPtr<IDataObject> selection;
    CHECK(SUCCEEDED(items->BindToHandler(nullptr, BHID_DataObject, IID_PPV_ARGS(&selection))));
    CHECK(SUCCEEDED(init->Initialize(dest, selection.Get(), nullptr)));
    CoTaskMemFree(dest);
    CoTaskMemFree(exe);
    CoTaskMemFree(library);

    HMENU popup = CreatePopupMenu();
    CHECK(popup);
    CHECK(menu->QueryContextMenu(popup, 0, 100, 110, CMF_DEFAULTONLY) == S_OK);
    CHECK(GetMenuItemCount(popup) == 0);
    CHECK(menu->QueryContextMenu(popup, 0, 100, 110, CMF_NORMAL) == 2);
    CHECK(GetMenuItemID(popup, 0) == 100 && GetMenuItemID(popup, 1) == 101);
    CHECK(GetMenuDefaultItem(popup, FALSE, 0) == UINT(-1));
    DestroyMenu(popup);

    std::wstring prefix = L"Local\\OSTCShellTest-" + std::to_wstring(GetCurrentProcessId());
    CHECK(SetEnvironmentVariableW(L"OSTC_TEST_EVENT", prefix.c_str()));
    for (int op = 0; op < 3; ++op) {
        auto event = prefix + (op == 0 ? L"--drop-copy" : op == 1 ? L"--drop-move" : L"--open");
        HANDLE done = CreateEventW(nullptr, FALSE, FALSE, event.c_str());
        CHECK(done);
        if (op == 2) {
            CHECK(SUCCEEDED(command->Invoke(items.Get(), nullptr)));
        } else {
            CMINVOKECOMMANDINFO info{};
            info.cbSize = sizeof(info);
            info.fMask = CMIC_MASK_FLAG_NO_UI;
            info.lpVerb = MAKEINTRESOURCEA(op);
            CHECK(SUCCEEDED(menu->InvokeCommand(&info)));
        }
        CHECK(WaitForSingleObject(done, 10000) == WAIT_OBJECT_0);
        CloseHandle(done);
    }
}

int wmain(int argc, wchar_t** argv) {
    if (argc > 1) {
        CheckArgs(argc, argv);
        return 0;
    }
    std::wstring cmd = L"OSTC.exe";
    CHECK(SUCCEEDED(AppendPath(cmd, L"D:\\")));
    CHECK(SUCCEEDED(AppendPath(cmd, L"D:\\文 件\\a & b")));
    int count = 0;
    auto args = CommandLineToArgvW(cmd.c_str(), &count);
    CHECK(args && count == 3 && !wcscmp(args[1], L"D:\\") && !wcscmp(args[2], L"D:\\文 件\\a & b"));
    LocalFree(args);
    CHECK(FAILED(AppendPath(cmd, L"not\"a path")));
    CHECK(FAILED(AppendPath(cmd, std::wstring(32768, L'a'))));
    CHECK(SUCCEEDED(CoInitializeEx(nullptr, COINIT_APARTMENTTHREADED)));
    HMODULE dll = LoadLibraryW((fs::current_path() / L"OSTCShell.dll").c_str());
    CHECK(dll);
    TestMenus(dll);
    auto canUnload = reinterpret_cast<decltype(&DllCanUnloadNow)>(GetProcAddress(dll, "DllCanUnloadNow"));
    CHECK(canUnload && canUnload() == S_OK);
    FreeLibrary(dll);
    CoUninitialize();
    puts("OSTC shell tests passed");
}
