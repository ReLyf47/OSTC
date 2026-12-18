#pragma once

#include <windows.h>
#include <string>
#include <string_view>

// File system paths cannot contain quotes. Double the final backslashes so
// the closing quote is not escaped, including for C:\ and UNC roots.
inline HRESULT AppendPath(std::wstring& command, std::wstring_view path) {
    if (path.empty() || path.find(L'"') != path.npos) return E_INVALIDARG;
    auto end = path.find_last_not_of(L'\\');
    if (end == path.npos) return E_INVALIDARG;
    auto trailing = path.size() - end - 1;
    // CreateProcessW allows 32767 UTF-16 units including the terminator.
    if (command.size() + 3 + path.size() + trailing > 32766)
        return HRESULT_FROM_WIN32(ERROR_FILENAME_EXCED_RANGE);
    command.append(L" \"").append(path).append(trailing, L'\\').append(L"\"");
    return S_OK;
}
