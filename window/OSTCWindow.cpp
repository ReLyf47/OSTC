// OSTC's WebView2 window. The app can change between two preset sizes.
// No resizing border, maximize button, or arbitrary sizing messages.
#include <windows.h>
#include <dwmapi.h>
#include <shlobj.h>
#include <wrl.h>
#include <WebView2.h>
#include <algorithm>
#include <memory>
#include <string>

using Microsoft::WRL::ComPtr;
using Microsoft::WRL::Callback;

namespace {
constexpr wchar_t className[] = L"OSTC.TransferWindow";
constexpr DWORD style = WS_OVERLAPPED | WS_CAPTION | WS_SYSMENU | WS_MINIMIZEBOX;
constexpr UINT changeView = WM_APP + 1;

struct Window {
    HWND hwnd = nullptr;
    bool compact = false;
    bool navigated = false;
    std::wstring url;
    ComPtr<ICoreWebView2Controller> controller;

    void fit(const RECT* suggested = nullptr, bool center = false) const {
        const auto monitor = MonitorFromWindow(hwnd, MONITOR_DEFAULTTONEAREST);
        MONITORINFO info{};
        info.cbSize = sizeof(info);
        if (!GetMonitorInfoW(monitor, &info)) return;
        const RECT& area = info.rcWork;
        const UINT dpi = GetDpiForWindow(hwnd);
        RECT frame{0, 0, MulDiv(compact ? 724 : 974, dpi, 96),
                         MulDiv(compact ? 256 : 650, dpi, 96)};
        AdjustWindowRectExForDpi(&frame, style, FALSE, 0, dpi);
        const LONG width = std::min(frame.right - frame.left, area.right - area.left);
        const LONG height = std::min(frame.bottom - frame.top, area.bottom - area.top);
        RECT old{};
        GetWindowRect(hwnd, &old);
        if (suggested) old = *suggested;
        if (center) old = area;
        const LONG x = std::clamp((old.left + old.right - width) / 2, area.left, area.right - width);
        const LONG y = std::clamp((old.top + old.bottom - height) / 2, area.top, area.bottom - height);
        SetWindowPos(hwnd, nullptr, x, y, width, height, SWP_NOZORDER | SWP_NOACTIVATE);
    }

    void fill() const {
        RECT bounds{};
        if (controller && GetClientRect(hwnd, &bounds)) controller->put_Bounds(bounds);
    }

    bool allowed(PCWSTR source) const {
        if (!source) return false;
        const auto end = url.find(L'#');
        return url == source || (end != std::wstring::npos && end == wcslen(source) &&
                                 url.compare(0, end, source) == 0);
    }

    void close() const { if (hwnd) PostMessageW(hwnd, WM_CLOSE, 0, 0); }

    HRESULT attach(ICoreWebView2Controller* created) {
        controller = created;
        ComPtr<ICoreWebView2> view;
        if (FAILED(controller->get_CoreWebView2(&view)) || !view) return E_FAIL;
        ComPtr<ICoreWebView2Settings> settings;
        if (SUCCEEDED(view->get_Settings(&settings))) {
            settings->put_IsZoomControlEnabled(FALSE);
            settings->put_AreDefaultContextMenusEnabled(FALSE);
            settings->put_IsStatusBarEnabled(FALSE);
            settings->put_AreDevToolsEnabled(FALSE);
            ComPtr<ICoreWebView2Settings5> pinch;
            if (SUCCEEDED(settings.As(&pinch))) pinch->put_IsPinchZoomEnabled(FALSE);
        }
        controller->put_ZoomFactor(1);
        ComPtr<ICoreWebView2Controller4> drops;
        if (SUCCEEDED(controller.As(&drops))) drops->put_AllowExternalDrop(FALSE);
        fill();
        EventRegistrationToken token{};
        auto nav = Callback<ICoreWebView2NavigationStartingEventHandler>(
            [this](ICoreWebView2*, ICoreWebView2NavigationStartingEventArgs* args) {
                LPWSTR uri = nullptr;
                args->get_Uri(&uri);
                if (!allowed(uri)) args->put_Cancel(TRUE);
                CoTaskMemFree(uri);
                return S_OK;
            });
        if (FAILED(view->add_NavigationStarting(nav.Get(), &token))) return E_FAIL;

        auto receive = Callback<ICoreWebView2WebMessageReceivedEventHandler>(
            [this](ICoreWebView2*, ICoreWebView2WebMessageReceivedEventArgs* args) {
                LPWSTR source = nullptr, message = nullptr;
                args->get_Source(&source);
                if (hwnd && allowed(source) && SUCCEEDED(args->TryGetWebMessageAsString(&message)) && message) {
                    if (!wcscmp(message, L"close")) close();
                    if (!wcscmp(message, L"compact")) PostMessageW(hwnd, changeView, TRUE, 0);
                    if (!wcscmp(message, L"details")) PostMessageW(hwnd, changeView, FALSE, 0);
                }
                CoTaskMemFree(source);
                CoTaskMemFree(message);
                return S_OK;
            });
        if (FAILED(view->add_WebMessageReceived(receive.Get(), &token))) return E_FAIL;

        view->add_NewWindowRequested(Callback<ICoreWebView2NewWindowRequestedEventHandler>(
            [](ICoreWebView2*, ICoreWebView2NewWindowRequestedEventArgs* args) {
                return args->put_Handled(TRUE);
            }).Get(), &token);
        view->add_DocumentTitleChanged(Callback<ICoreWebView2DocumentTitleChangedEventHandler>(
            [this](ICoreWebView2* sender, IUnknown*) {
                LPWSTR title = nullptr;
                if (hwnd && SUCCEEDED(sender->get_DocumentTitle(&title)) && title)
                    SetWindowTextW(hwnd, title);
                CoTaskMemFree(title);
                return S_OK;
            }).Get(), &token);
        view->add_WindowCloseRequested(Callback<ICoreWebView2WindowCloseRequestedEventHandler>(
            [this](ICoreWebView2*, IUnknown*) { close(); return S_OK; }).Get(), &token);
        view->add_ProcessFailed(Callback<ICoreWebView2ProcessFailedEventHandler>(
            [this](ICoreWebView2*, ICoreWebView2ProcessFailedEventArgs* args) {
                COREWEBVIEW2_PROCESS_FAILED_KIND kind{};
                args->get_ProcessFailedKind(&kind);
                if (kind == COREWEBVIEW2_PROCESS_FAILED_KIND_BROWSER_PROCESS_EXITED ||
                    kind == COREWEBVIEW2_PROCESS_FAILED_KIND_RENDER_PROCESS_EXITED) close();
                return S_OK;
            }).Get(), &token);
        if (FAILED(view->Navigate(url.c_str()))) return E_FAIL;
        // Never retry a navigation that could already have started a transfer.
        navigated = true;
        KillTimer(hwnd, 1);
        controller->put_IsVisible(TRUE);
        ShowWindow(hwnd, SW_SHOWNORMAL);
        controller->MoveFocus(COREWEBVIEW2_MOVE_FOCUS_REASON_PROGRAMMATIC);
        return S_OK;
    }
};

LRESULT CALLBACK procedure(HWND hwnd, UINT msg, WPARAM wp, LPARAM lp) {
    if (msg == WM_NCCREATE) {
        auto* w = static_cast<Window*>(reinterpret_cast<CREATESTRUCTW*>(lp)->lpCreateParams);
        w->hwnd = hwnd;
        SetWindowLongPtrW(hwnd, GWLP_USERDATA, reinterpret_cast<LONG_PTR>(w));
    }
    auto* w = reinterpret_cast<Window*>(GetWindowLongPtrW(hwnd, GWLP_USERDATA));
    if (w) switch (msg) {
    case changeView:
        if (w->compact != (wp != 0)) {
            w->compact = wp != 0;
            w->fit();
        }
        return 0;
    case WM_DPICHANGED:
        w->fit(reinterpret_cast<RECT*>(lp));
        return 0;
    case WM_SIZE:
        if (wp != SIZE_MINIMIZED) w->fill();
        return 0;
    case WM_MOVE:
        if (w->controller) w->controller->NotifyParentWindowPositionChanged();
        break;
    case WM_SYSCOMMAND:
        if ((wp & 0xfff0) == SC_MAXIMIZE || (wp & 0xfff0) == SC_SIZE) return 0;
        break;
    case WM_TIMER:
        if (wp == 1 && !w->navigated) w->close();
        return 0;
    case WM_DESTROY:
        w->hwnd = nullptr;
        if (w->controller) {
            w->controller->Close();
            w->controller.Reset();
        }
        return 0;
    }
    return DefWindowProcW(hwnd, msg, wp, lp);
}

bool run(PCWSTR url, bool compact) {
    auto w = std::make_shared<Window>();
    w->url = url;
    w->compact = compact;
    LPWSTR local = nullptr;
    if (FAILED(SHGetKnownFolderPath(FOLDERID_LocalAppData, 0, nullptr, &local))) return false;
    std::wstring profile(local);
    profile += L"\\OSTC\\WebView2";
    CoTaskMemFree(local);

    WNDCLASSEXW wc{};
    wc.cbSize = sizeof(wc);
    wc.lpfnWndProc = procedure;
    wc.hInstance = GetModuleHandleW(nullptr);
    wc.hCursor = LoadCursorW(nullptr, IDC_ARROW);
    wc.lpszClassName = className;
    if (!RegisterClassExW(&wc)) return false;
    if (CreateWindowExW(0, className, L"OSTC", style, CW_USEDEFAULT, 0, 1, 1,
                        nullptr, nullptr, wc.hInstance, w.get())) {
        DWORD light = 1, size = sizeof(light);
        RegGetValueW(HKEY_CURRENT_USER, L"Software\\Microsoft\\Windows\\CurrentVersion\\Themes\\Personalize",
                     L"AppsUseLightTheme", RRF_RT_REG_DWORD, nullptr, &light, &size);
        BOOL dark = !light;
        DwmSetWindowAttribute(w->hwnd, DWMWA_USE_IMMERSIVE_DARK_MODE, &dark, sizeof(dark));
        w->fit(nullptr, true);
        SetTimer(w->hwnd, 1, 20000, nullptr);
        auto ready = Callback<ICoreWebView2CreateCoreWebView2EnvironmentCompletedHandler>(
            [w](HRESULT result, ICoreWebView2Environment* env) {
                if (!w->hwnd) return S_OK;
                auto created = Callback<ICoreWebView2CreateCoreWebView2ControllerCompletedHandler>(
                    [w](HRESULT status, ICoreWebView2Controller* controller) {
                        if (w->hwnd && (FAILED(status) || !controller || FAILED(w->attach(controller)))) w->close();
                        return S_OK;
                    });
                if (FAILED(result) || !env || FAILED(env->CreateCoreWebView2Controller(w->hwnd, created.Get())))
                    w->close();
                return S_OK;
            });
        if (SUCCEEDED(CreateCoreWebView2EnvironmentWithOptions(nullptr, profile.c_str(), nullptr, ready.Get()))) {
            MSG message{};
            while (w->hwnd && GetMessageW(&message, nullptr, 0, 0) > 0) {
                TranslateMessage(&message);
                DispatchMessageW(&message);
            }
        }
        if (w->hwnd) DestroyWindow(w->hwnd);
    }
    UnregisterClassW(className, wc.hInstance);
    return w->navigated;
}
} // namespace

extern "C" BOOL WINAPI ShowOSTC(PCWSTR url, BOOL compact) {
    if (!url || FAILED(CoInitializeEx(nullptr, COINIT_APARTMENTTHREADED))) return FALSE;
    const auto previous = SetThreadDpiAwarenessContext(DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2);
    const bool shown = run(url, compact != FALSE);
    if (previous) SetThreadDpiAwarenessContext(previous);
    CoUninitialize();
    return shown;
}
