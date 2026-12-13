; XPanel Windows 安装包（per-user，装到 %LOCALAPPDATA%\Programs\XPanel，不弹 UAC）
;
; 不要直接调 makensis，用 scripts/package-windows.sh：它负责找 makensis、转换路径、
; 把 VER / ARCH / SRC / OUT / ICON 这些宏传进来。
;
;   makensis -DVER=<版本> -DVER4=<版本.0> -DARCH=<amd64|arm64> \
;            -DSRC=<...>\xpanel-windows-<arch>.exe -DOUT=<...>\xpanel-<版本>-windows-<arch>-setup.exe \
;            -DICON=<...>\xpanel.ico packaging\windows\xpanel.nsi

Unicode true
SetCompressor /SOLID lzma

!include "MUI2.nsh"
!include "LogicLib.nsh"
!include "FileFunc.nsh"

; ---- 构建脚本传进来的宏 ----------------------------------------------------
!ifndef VER
  !define VER "0.0.0"
!endif
!ifndef VER4
  !define VER4 "0.0.0.0"
!endif
!ifndef ARCH
  !define ARCH "amd64"
!endif
!ifndef SRC
  !error "缺少 /DSRC=<可执行文件路径>"
!endif
!ifndef OUT
  !error "缺少 /DOUT=<安装包输出路径>"
!endif
!ifndef ICON
  !error "缺少 /DICON=<图标路径>"
!endif

; ---- 产品信息 --------------------------------------------------------------
!define APP_NAME  "XPanel"
!define APP_ID    "XPanel"
!define APP_EXE   "xpanel.exe"
!define APP_KEY   "Software\Microsoft\Windows\CurrentVersion\Uninstall\${APP_ID}"
; 客户端的数据目录由程序自己决定：新版在 %LOCALAPPDATA%\XPanel，
; 老版可能留在 %USERPROFILE%\.xpanel，卸载时两个都清
!define DATA_DIR     "$LOCALAPPDATA\${APP_NAME}"
!define DATA_DIR_OLD "$PROFILE\.xpanel"

Name "${APP_NAME}"
Caption "${APP_NAME} ${VER} 安装程序"
BrandingText "${APP_NAME} ${VER} · windows-${ARCH}"
OutFile "${OUT}"
InstallDir "$LOCALAPPDATA\Programs\${APP_NAME}"
InstallDirRegKey HKCU "Software\${APP_ID}" "InstallDir"
; 客户端只服务本机，装到当前用户自己的目录就够了，不要管理员权限也就没有 UAC 弹窗
RequestExecutionLevel user
ShowInstDetails show
ShowUninstDetails show

VIProductVersion "${VER4}"
VIAddVersionKey "ProductName"     "${APP_NAME}"
VIAddVersionKey "ProductVersion"  "${VER}"
VIAddVersionKey "FileVersion"     "${VER}"
VIAddVersionKey "CompanyName"     "XPanel"
VIAddVersionKey "FileDescription" "${APP_NAME} 安装程序（windows-${ARCH}）"
VIAddVersionKey "LegalCopyright"  "MIT License"

; ---- 界面 ------------------------------------------------------------------
!define MUI_ICON   "${ICON}"
!define MUI_UNICON "${ICON}"
; 左侧那张竖图换成自己的（默认是 NSIS 的蓝底电脑图，看着像公用安装器）
!define MUI_WELCOMEFINISHPAGE_BITMAP "${__FILEDIR__}\wizard.bmp"
!define MUI_UNWELCOMEFINISHPAGE_BITMAP "${__FILEDIR__}\wizard.bmp"
!define MUI_ABORTWARNING

!define MUI_WELCOMEPAGE_TITLE "安装 ${APP_NAME} ${VER}"
!define MUI_WELCOMEPAGE_TEXT "XPanel 是一个服务器面板客户端：装好之后填上服务器地址与 SSH 账号，$\r$\n就能看到那台机器的 CPU、内存、磁盘、进程与容器。$\r$\n$\r$\n目标服务器上不需要安装任何东西，开着 sshd 就行。"
!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_COMPONENTS
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES

!define MUI_FINISHPAGE_RUN "$INSTDIR\${APP_EXE}"
!define MUI_FINISHPAGE_RUN_TEXT "立即运行 ${APP_NAME}"
!define MUI_FINISHPAGE_LINK "项目主页 / 使用说明"
!define MUI_FINISHPAGE_LINK_LOCATION "https://github.com/HWYWL/XPanel"
!insertmacro MUI_PAGE_FINISH

!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES

!insertmacro MUI_LANGUAGE "SimpChinese"
!insertmacro MUI_LANGUAGE "English"

; ---- 安装 ------------------------------------------------------------------
Section "XPanel 主程序" SecCore
  SectionIn RO
  SetShellVarContext current
  SetOutPath "$INSTDIR"
  File "/oname=${APP_EXE}" "${SRC}"
  File "/oname=xpanel.ico" "${ICON}"
  WriteUninstaller "$INSTDIR\Uninstall.exe"

  CreateDirectory "$SMPROGRAMS"
  CreateShortCut "$SMPROGRAMS\${APP_NAME}.lnk" "$INSTDIR\${APP_EXE}" "" "$INSTDIR\xpanel.ico" 0

  WriteRegStr HKCU "Software\${APP_ID}" "InstallDir" "$INSTDIR"
  WriteRegStr HKCU "Software\${APP_ID}" "Version" "${VER}"

  WriteRegStr   HKCU "${APP_KEY}" "DisplayName"     "${APP_NAME}"
  WriteRegStr   HKCU "${APP_KEY}" "DisplayVersion"  "${VER}"
  WriteRegStr   HKCU "${APP_KEY}" "Publisher"       "XPanel"
  WriteRegStr   HKCU "${APP_KEY}" "DisplayIcon"     "$INSTDIR\xpanel.ico"
  WriteRegStr   HKCU "${APP_KEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr   HKCU "${APP_KEY}" "UninstallString" '"$INSTDIR\Uninstall.exe"'
  WriteRegStr   HKCU "${APP_KEY}" "QuietUninstallString" '"$INSTDIR\Uninstall.exe" /S'
  WriteRegDWORD HKCU "${APP_KEY}" "NoModify" 1
  WriteRegDWORD HKCU "${APP_KEY}" "NoRepair" 1

  ${GetSize} "$INSTDIR" "/S=0K" $0 $1 $2
  WriteRegDWORD HKCU "${APP_KEY}" "EstimatedSize" $0

  ; 静默安装时不要弹框（CI 就靠 /S 验证）
  ${IfNot} ${Silent}
    Call CheckWebView2
  ${EndIf}
SectionEnd

Section "桌面快捷方式" SecDesktop
  SetShellVarContext current
  CreateShortCut "$DESKTOP\${APP_NAME}.lnk" "$INSTDIR\${APP_EXE}" "" "$INSTDIR\xpanel.ico" 0
SectionEnd

!insertmacro MUI_FUNCTION_DESCRIPTION_BEGIN
  !insertmacro MUI_DESCRIPTION_TEXT ${SecCore}    "${APP_NAME} 主程序、开始菜单快捷方式与卸载程序。"
  !insertmacro MUI_DESCRIPTION_TEXT ${SecDesktop} "在桌面放一个 ${APP_NAME} 快捷方式。"
!insertmacro MUI_FUNCTION_DESCRIPTION_END

Function .onInit
  SetShellVarContext current
  ; 已经装过就默认沿用原来的目录（InstallDirRegKey 已处理），这里只提示版本
  ReadRegStr $0 HKCU "Software\${APP_ID}" "Version"
  ${If} $0 != ""
  ${AndIf} $0 != "${VER}"
    MessageBox MB_OKCANCEL|MB_ICONINFORMATION \
      "检测到已安装 ${APP_NAME} $0，将继续安装 ${VER} 并覆盖，配置与已保存的服务器信息不受影响。" \
      IDOK +2
    Abort
  ${EndIf}
FunctionEnd

; WebView2 运行时缺失时给一句提示。Win11 自带；Win10 1803+ 一般随 Edge 装上。
Function CheckWebView2
  ClearErrors
  ReadRegStr $0 HKLM "SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}" "pv"
  ${If} $0 == ""
    ReadRegStr $0 HKCU "Software\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}" "pv"
  ${EndIf}
  ${If} $0 == ""
    MessageBox MB_OK|MB_ICONINFORMATION \
      "没有检测到 Microsoft Edge WebView2 运行时。$\r$\n$\r$\nXPanel 的窗口需要它才能显示界面；缺了也不会崩，会自动改用默认浏览器打开。$\r$\n$\r$\n想用内嵌窗口的话，装一个「Microsoft Edge WebView2 Runtime」（微软官网免费下载）即可。"
  ${EndIf}
FunctionEnd

; ---- 卸载 ------------------------------------------------------------------
Section "Uninstall"
  SetShellVarContext current

  ; 先结束正在运行的实例，否则 xpanel.exe 被占用删不掉
  nsExec::Exec 'taskkill /F /IM ${APP_EXE}'
  Pop $0

  Delete "$DESKTOP\${APP_NAME}.lnk"
  Delete "$SMPROGRAMS\${APP_NAME}.lnk"
  Delete "$INSTDIR\${APP_EXE}"
  Delete "$INSTDIR\xpanel.ico"
  Delete "$INSTDIR\Uninstall.exe"
  RMDir /r "$INSTDIR"

  DeleteRegKey HKCU "${APP_KEY}"
  DeleteRegKey HKCU "Software\${APP_ID}"

  ; 数据默认保留（重装不用重填服务器信息），要删得用户自己点
  ${IfNot} ${Silent}
    MessageBox MB_YESNO|MB_ICONQUESTION \
      "是否同时删除本机保存的配置与服务器登录信息？$\r$\n$\r$\n选「否」会保留这些文件，下次装回来还能直接用。" \
      IDNO +3
    RMDir /r "${DATA_DIR}"
    RMDir /r "${DATA_DIR_OLD}"
  ${EndIf}
SectionEnd

Function un.onInit
  SetShellVarContext current
FunctionEnd
