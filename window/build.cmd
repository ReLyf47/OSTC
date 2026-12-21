@echo off
setlocal
rem Build from a scratch directory. Pass the extracted, verified WebView2 SDK.
set "sdk=%~f1\build\native"
if not exist "%sdk%\x64\WebView2LoaderStatic.lib" (
    echo Missing WebView2 SDK. Run packaging\windows.ps1 to fetch the pinned SDK.
    exit /b 1
)
for /f "usebackq delims=" %%i in (`"%ProgramFiles(x86)%\Microsoft Visual Studio\Installer\vswhere.exe" -latest -products * -requires Microsoft.VisualStudio.Component.VC.Tools.x86.x64 -property installationPath`) do set "vsroot=%%i"
if not defined vsroot (
    echo Install Visual Studio Build Tools with the Desktop development with C++ workload.
    exit /b 1
)
call "%vsroot%\Common7\Tools\VsDevCmd.bat" -arch=x64 -host_arch=x64 -no_logo
if errorlevel 1 exit /b 1
set "opts=/nologo /std:c++17 /O2 /W4 /utf-8 /MT /EHsc /guard:cf /DUNICODE /D_UNICODE /DNOMINMAX"
set "libs=user32.lib ole32.lib shlwapi.lib shell32.lib gdi32.lib advapi32.lib version.lib dwmapi.lib uuid.lib"
cl %opts% /LD /I"%sdk%\include" "%~dp0OSTCWindow.cpp" "%sdk%\x64\WebView2LoaderStatic.lib" %libs% ^
    /link /DEF:"%~dp0OSTCWindow.def" /GUARD:CF /DYNAMICBASE /NXCOMPAT /OUT:OSTCWindow.dll
exit /b %errorlevel%
