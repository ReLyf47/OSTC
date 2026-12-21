#Requires -Version 7.4
param(
    [ValidatePattern('^(0|[1-9]\d{0,2})\.(0|[1-9]\d{0,2})\.(0|[1-9]\d{0,4})$')]
    [string] $Version = '0.0.0'
)

$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
$product = [version] $Version
if ($product.Major -gt 255 -or $product.Minor -gt 255 -or $product.Build -gt 65535) {
    throw 'An MSI version cannot exceed 255.255.65535'
}

$name = "OSTC-$Version-windows-amd64"
$scratch = [IO.Directory]::CreateTempSubdirectory('ostc-build-')
$settings = @{
    GOOS = 'windows'
    GOARCH = 'amd64'
    CGO_ENABLED = '0'
    DOTNET_CLI_HOME = $scratch.FullName
    DOTNET_GENERATE_ASPNET_CERTIFICATE = 'false'
    DOTNET_CLI_TELEMETRY_OPTOUT = '1'
    DOTNET_NOLOGO = '1'
}
$previous = @{}
Push-Location (Split-Path $PSScriptRoot)
try {
    foreach ($key in $settings.Keys) {
        $previous[$key] = [Environment]::GetEnvironmentVariable($key)
        [Environment]::SetEnvironmentVariable($key, $settings[$key])
    }
    $bundle = $scratch.CreateSubdirectory('bundle').FullName
    $tools = $scratch.CreateSubdirectory('tools').FullName
    $flags = "-s -w -X main.version=$Version"
    go build -mod=readonly -trimpath -buildvcs=false -ldflags $flags -o "$bundle\ostc-cli.exe" ./cmd/ostc-cli
    go build -mod=readonly -trimpath -buildvcs=false -ldflags "$flags -H=windowsgui" -o "$bundle\OSTC.exe" ./cmd/ostc
    Copy-Item -LiteralPath 'README.md','packaging\THIRD_PARTY_NOTICES.txt' -Destination $bundle

    # The MSI and portable ZIP share the fixed-size WebView2 window. Only
    # trust the pinned SDK archive, even when a local download is available.
    $sdkVersion = '1.0.4402.50'
    $sdkHash = 'CE932A5FC2E49A050839434EEC3D31F8FF0B7CB8E2FFCC79CB541B256F4B1F2B'
    $package = "microsoft.web.webview2.$sdkVersion.nupkg"
    $archive = Join-Path $PSScriptRoot "..\dist\webview2\$package"
    if (-not (Test-Path -LiteralPath $archive -PathType Leaf)) {
        $archive = Join-Path $scratch.FullName $package
        $url = "https://api.nuget.org/v3-flatcontainer/microsoft.web.webview2/$sdkVersion/$package"
        Invoke-WebRequest -Uri $url -OutFile $archive -MaximumRetryCount 3 -RetryIntervalSec 2
    }
    if ((Get-FileHash -LiteralPath $archive -Algorithm SHA256).Hash -ne $sdkHash) {
        throw 'WebView2 SDK archive failed SHA-256 verification'
    }
    $sdk = $scratch.CreateSubdirectory('WebView2').FullName
    [IO.Compression.ZipFile]::ExtractToDirectory($archive, $sdk)
    $window = $scratch.CreateSubdirectory('window').FullName
    Push-Location $window
    try {
        & "$PSScriptRoot\..\window\build.cmd" $sdk
        if ($LASTEXITCODE -ne 0) { throw 'Desktop window build failed' }
        Copy-Item -LiteralPath "$window\OSTCWindow.dll" -Destination $bundle
    } finally {
        Pop-Location
    }
    Add-Content -LiteralPath "$bundle\THIRD_PARTY_NOTICES.txt" -Encoding utf8 -Value @(
        ''
        "Microsoft.Web.WebView2 $sdkVersion (Windows)"
        ''
        (Get-Content -LiteralPath "$sdk\LICENSE.txt" -Raw)
        (Get-Content -LiteralPath "$sdk\NOTICE.txt" -Raw)
    )

    # Explorer integration needs registration, so ship the DLL in the MSI only.
    # Isolate the test launcher from the actual application and its portable ZIP.
    $shell = $scratch.CreateSubdirectory('shell test').FullName
    Push-Location $shell
    try {
        & "$PSScriptRoot\..\shell\build.cmd"
        if ($LASTEXITCODE -ne 0) { throw 'Shell extension build or tests failed' }
    } finally {
        Pop-Location
    }

    dotnet tool install wix --version 5.0.2 --tool-path $tools
    $msi = Join-Path $scratch.FullName "$name.msi"
    # Keep the WiX UI extension cache local to this build.
    Push-Location $scratch.FullName
    try {
        & "$tools\wix.exe" extension add WixToolset.UI.wixext/5.0.2
        & "$tools\wix.exe" build "$PSScriptRoot\OSTC.wxs" -arch x64 -d "Version=$Version" `
            -d "ShellDll=$shell\OSTCShell.dll" -b $bundle -pdbtype none -o $msi -ext WixToolset.UI.wixext -culture en-US
    } finally {
        Pop-Location
    }
    & "$tools\wix.exe" msi validate $msi
    $zip = Join-Path $scratch.FullName "$name.zip"
    [IO.Compression.ZipFile]::CreateFromDirectory($bundle, $zip)
    $out = New-Item -ItemType Directory -Force -Path 'dist'
    Copy-Item -LiteralPath $msi,$zip -Destination $out.FullName -Force -PassThru
} finally {
    Pop-Location
    foreach ($key in $previous.Keys) {
        [Environment]::SetEnvironmentVariable($key, $previous[$key])
    }
    if ($scratch.Parent.FullName -eq [IO.Path]::TrimEndingDirectorySeparator([IO.Path]::GetTempPath()) -and
        $scratch.Name -like 'ostc-build-*') {
        Remove-Item -LiteralPath $scratch.FullName -Recurse -Force
    }
}
