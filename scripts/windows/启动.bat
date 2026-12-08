@echo off
chcp 65001 >nul
setlocal enabledelayedexpansion
title 洛克助手 - 启动器

set "NPCAP_VER=1.90"
set "NPCAP_URL=https://npcap.com/dist/npcap-%NPCAP_VER%.exe"
set "NPCAP_DIR=%TEMP%\rocom-npcap"

cd /d "%~dp0"

echo ============================================
echo   洛克助手 (rocom-capture) Windows 版
echo ============================================
echo.

if not exist "rocom-capture.exe" (
    echo [错误] 找不到 rocom-capture.exe
    echo        请把本批处理与 rocom-capture.exe 放在同一目录。
    echo.
    pause
    exit /b 1
)

REM ================= 1. 检测 Npcap =================
echo [1/3] 检查抓包驱动 (Npcap) ...
call :CheckNpcap
if "!NPCAP_OK!"=="1" (
    echo   [OK] Npcap 已安装
    goto :ListIfaces
)

echo.
echo   [未检测到 Npcap]
echo.
echo   本程序实时抓包需要 Npcap(免费, 官方提供)。
echo   是否现在自动下载官方安装包并引导安装?
echo.
echo     来源: !NPCAP_URL!
echo     说明: 从官网实时下载, 不是随包分发的副本
echo.
choice /c YN /n /m "   下载并安装? [Y=是 / N=否]: "
if errorlevel 2 goto :SkipInstall

REM ================= 2. 下载 =================
echo.
echo [2/3] 下载 Npcap !NPCAP_VER! ...
if not exist "!NPCAP_DIR!" mkdir "!NPCAP_DIR!" >nul 2>&1
set "NPCAP_EXE=!NPCAP_DIR!\npcap-!NPCAP_VER!.exe"

powershell -NoProfile -ExecutionPolicy Bypass -Command ^
  "$ProgressPreference='SilentlyContinue';" ^
  "try {" ^
  "  [Net.ServicePointManager]::SecurityProtocol=[Net.SecurityProtocolType]::Tls12;" ^
  "  Invoke-WebRequest -Uri '!NPCAP_URL!' -OutFile '!NPCAP_EXE!' -UseBasicParsing -TimeoutSec 180;" ^
  "  Write-Host '  [OK] 下载完成';" ^
  "  exit 0" ^
  "} catch { Write-Host ('  [失败] ' + $_.Exception.Message); exit 1 }"

if errorlevel 1 (
    echo.
    echo   [下载失败] 请手动到官网下载安装:
    echo     !NPCAP_URL!
    echo.
    pause
    goto :SkipInstall
)

if not exist "!NPCAP_EXE!" (
    echo   [错误] 文件未生成, 请手动下载安装。
    pause
    goto :SkipInstall
)

REM ================= 3. 引导安装 =================
echo.
echo [3/3] 启动 Npcap 安装程序 ...
echo.
echo   安装时请勾选:
echo     [x] Install Npcap in WinPcap API-compatible Mode
echo     [x] Support loopback traffic
echo.
echo   ^(会弹出 UAC 授权窗口, 请点「是」^)
echo.
pause

REM 启动官方安装程序(会自己请求 UAC), 等待其结束
start /wait "" "!NPCAP_EXE!"

echo.
echo   安装程序已退出, 重新检测 ...
call :CheckNpcap
if "!NPCAP_OK!"=="1" (
    echo   [OK] Npcap 已就绪
) else (
    echo   [提示] 仍未检测到 Npcap。
    echo          若你取消了安装, 可以稍后重跑本启动器。
    echo          实时抓包会失败, 但离线回放(-pcap)不受影响。
    echo.
    pause
)

goto :ListIfaces

:SkipInstall
echo.
echo   已跳过安装。实时抓包将不可用(离线回放不受影响)。
echo.

REM ================= 4. 列网卡 =================
:ListIfaces
echo.
echo 可用网卡:
echo.
"rocom-capture.exe" -list-ifaces
echo.
echo 选择网卡:
echo   直接回车 = 自动选择(第一个有 IPv4 的网卡)
echo   或输入上面列出的网卡名
echo.
set /p IFACE=网卡: 
if "!IFACE!"=="" (
    set IFACE=auto
    echo   使用自动选择
)

echo.
echo ============================================
echo   启动中... 浏览器打开 http://localhost:4939
echo   关闭本窗口即停止程序
echo ============================================
echo.

"rocom-capture.exe" -iface "!IFACE!" -addr :4939 -tls

echo.
echo 程序已退出。
pause
exit /b 0

REM ================= 子程序 =================
:CheckNpcap
set "NPCAP_OK=0"
if exist "%SystemRoot%\System32\Npcap\wpcap.dll" set "NPCAP_OK=1"
if exist "%SystemRoot%\System32\wpcap.dll" set "NPCAP_OK=1"
exit /b 0
