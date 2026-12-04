[CmdletBinding()]
param(
  [string] $Binary = 'bin/botora.exe',
  [string] $OutputDirectory = 'bin',
  [ValidateSet('amd64', 'arm64')]
  [string] $Arch = 'amd64',
  [string] $Version,
  [string] $Compiler,
  [string] $AcceptanceRoot
)

$ErrorActionPreference = 'Stop'
$binaryPath = (Resolve-Path -LiteralPath $Binary).Path
$outputPath = [IO.Directory]::CreateDirectory([IO.Path]::GetFullPath($OutputDirectory)).FullName
if ($Version) {
  if ($Version -cnotmatch '^[0-9]+\.[0-9]+\.[0-9]+(?:-[A-Za-z0-9.-]+)?$') {
    throw '指定的版本号格式无效。'
  }
  $version = $Version
} else {
  $versionText = & $binaryPath version
  if ($LASTEXITCODE -ne 0 -or $versionText -cnotmatch '^Botora ([0-9]+\.[0-9]+\.[0-9]+(?:-[A-Za-z0-9.-]+)?)$') {
    throw '无法从 botora.exe 读取有效版本号。'
  }
  $version = $Matches[1]
}

function Get-InstallerCompiler {
  $compilerVersion = '7.1.1'
  $compilerHash = '8a5a6711c3766a6e5fb74f280ba0e3551e719ce94538d901fdbd1f8f9920b3f0'
  $compilerCache = Join-Path ([IO.Path]::GetTempPath()) "botora-inno-$compilerVersion"
  $compilerPath = Join-Path $compilerCache 'ISCC.exe'
  if (Test-Path -LiteralPath $compilerPath -PathType Leaf) {
    return $compilerPath
  }

  $download = Join-Path ([IO.Path]::GetTempPath()) "botora-inno-$([guid]::NewGuid().ToString('N')).exe"
  $url = "https://github.com/jrsoftware/issrc/releases/download/is-7_1_1/innosetup-$compilerVersion-x64.exe"
  try {
    Invoke-WebRequest -Uri $url -OutFile $download -TimeoutSec 120
    if ((Get-FileHash -LiteralPath $download -Algorithm SHA256).Hash -ne $compilerHash) {
      throw 'Inno Setup 编译器校验失败。'
    }
    $arguments = '/PORTABLE=1 /CURRENTUSER /VERYSILENT /SUPPRESSMSGBOXES /NORESTART /DIR="{0}"' -f $compilerCache
    $process = Start-Process -FilePath $download -ArgumentList $arguments -WindowStyle Hidden -Wait -PassThru
    if ($process.ExitCode -ne 0 -or -not (Test-Path -LiteralPath $compilerPath -PathType Leaf)) {
      throw "Inno Setup 便携编译器初始化失败（退出码 $($process.ExitCode)）。"
    }
    return $compilerPath
  } finally {
    if (Test-Path -LiteralPath $download -PathType Leaf) {
      Remove-Item -LiteralPath $download
    }
  }
}

function Write-AppIcon([string] $Logo, [string] $Destination) {
  $png = [IO.File]::ReadAllBytes($Logo)
  $size = 192
  $stream = [IO.File]::Open($Destination, [IO.FileMode]::CreateNew)
  try {
    $writer = [IO.BinaryWriter]::new($stream)
    $writer.Write([uint16]0)
    $writer.Write([uint16]1)
    $writer.Write([uint16]1)
    $writer.Write([byte]$size)
    $writer.Write([byte]$size)
    $writer.Write([uint16]0)
    $writer.Write([uint16]1)
    $writer.Write([uint16]32)
    $writer.Write([uint32]$png.Length)
    $writer.Write([uint32]22)
    $writer.Write($png)
  } finally {
    $stream.Dispose()
  }
}

if ($Compiler) {
  $compilerPath = (Resolve-Path -LiteralPath $Compiler).Path
} else {
  $compilerPath = Get-InstallerCompiler
}

$logo = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '../../web/src/assets/botora-logo.png')).Path
$icon = Join-Path ([IO.Path]::GetTempPath()) "botora-icon-$([guid]::NewGuid().ToString('N')).ico"
$tray = Join-Path ([IO.Path]::GetTempPath()) "botora-tray-$([guid]::NewGuid().ToString('N')).exe"
try {
  Push-Location (Join-Path $PSScriptRoot '../..')
  try {
    $prevGoArch = $env:GOARCH
    try {
      $env:GOARCH = $Arch
      go build -trimpath -ldflags '-s -w -H=windowsgui' -o $tray ./cmd/botora-tray
      if ($LASTEXITCODE -ne 0) {
        throw "Windows 托盘启动器构建失败（退出码 $LASTEXITCODE）。"
      }
    } finally {
      if ($null -eq $prevGoArch) {
        Remove-Item Env:GOARCH -ErrorAction SilentlyContinue
      } else {
        $env:GOARCH = $prevGoArch
      }
    }
    $notices = Join-Path $outputPath 'THIRD_PARTY_NOTICES.txt'
    python deploy/third-party-notices.py --output $notices $binaryPath $tray
    if ($LASTEXITCODE -ne 0) {
      throw '生成第三方许可证声明失败。'
    }
  } finally {
    Pop-Location
  }
  Write-AppIcon $logo $icon
  $arguments = @(
    "/O$outputPath"
    "/DBotoraArch=$Arch"
    "/DBotoraBinary=$binaryPath"
    "/DBotoraTray=$tray"
    "/DBotoraNotices=$notices"
    "/DBotoraVersion=$version"
    "/DBotoraLogo=$logo"
    "/DBotoraIcon=$icon"
  )
  if ($AcceptanceRoot) {
    $testRoot = (Resolve-Path -LiteralPath $AcceptanceRoot).Path
    $arguments += "/DBotoraAcceptanceRoot=$testRoot"
  }
  & $compilerPath @arguments (Join-Path $PSScriptRoot 'setup.iss')
  if ($LASTEXITCODE -ne 0) {
    throw "Windows 安装包构建失败（退出码 $LASTEXITCODE）。"
  }
} finally {
  if (Test-Path -LiteralPath $icon -PathType Leaf) {
    Remove-Item -LiteralPath $icon
  }
  if (Test-Path -LiteralPath $tray -PathType Leaf) {
    Remove-Item -LiteralPath $tray
  }
}
