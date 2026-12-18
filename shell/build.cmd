@echo off
setlocal
rem Run in the packaging scratch directory. No COM registration is needed.
for /f "usebackq delims=" %%i in (`"%ProgramFiles(x86)%\Microsoft Visual Studio\Installer\vswhere.exe" -latest -products * -requires Microsoft.VisualStudio.Component.VC.Tools.x86.x64 -property installationPath`) do set "vsroot=%%i"
if not defined vsroot (
    echo Install Visual Studio Build Tools with the Desktop development with C++ workload.
    exit /b 1
)
call "%vsroot%\Common7\Tools\VsDevCmd.bat" -arch=x64 -host_arch=x64 -no_logo
if errorlevel 1 exit /b 1
set "opts=/nologo /std:c++17 /O2 /W4 /utf-8 /MT /EHsc /guard:cf /DUNICODE /D_UNICODE /DNOMINMAX"
set "libs=ole32.lib shell32.lib shlwapi.lib user32.lib uuid.lib runtimeobject.lib"
cl %opts% /LD "%~dp0OSTCShell.cpp" %libs% /link /DEF:"%~dp0OSTCShell.def" /GUARD:CF /DYNAMICBASE /NXCOMPAT /OUT:OSTCShell.dll
if errorlevel 1 exit /b 1
rem A stand-in executable validates the actual arguments received from the DLL.
cl %opts% "%~dp0test.cpp" %libs% /Fe:OSTC.exe
if errorlevel 1 exit /b 1
.\OSTC.exe
exit /b %errorlevel%
