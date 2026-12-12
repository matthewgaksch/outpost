Unicode true
RequestExecutionLevel user

!include "MUI2.nsh"
!include "LogicLib.nsh"

!ifndef OUTPOST_VERSION
  !define OUTPOST_VERSION "0.0.0"
!endif
!ifndef OUTPOST_WINDOWS_VERSION
  !define OUTPOST_WINDOWS_VERSION "0.0.0.0"
!endif
!ifndef OUTPOST_IMAGE
  !define OUTPOST_IMAGE "ghcr.io/matthewgaksch/outpost:latest"
!endif
!ifndef OUTPOST_OUTPUT
  !define OUTPOST_OUTPUT "outpost-windows-setup.exe"
!endif

!define APP_NAME "Gaksch Outpost"
!define COPYRIGHT_HOLDER "Matthew Gaksch"
!define UNINSTALL_KEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\Gaksch Outpost"
!define POWERSHELL "$SYSDIR\WindowsPowerShell\v1.0\powershell.exe"
!define OUTPOST_SCRIPT "$LOCALAPPDATA\Gaksch\Outpost\outpost.ps1"

Name "${APP_NAME}"
OutFile "${OUTPOST_OUTPUT}"
InstallDir "$LOCALAPPDATA\Programs\Gaksch Outpost"
ShowInstDetails show
ShowUninstDetails show
VIProductVersion "${OUTPOST_WINDOWS_VERSION}"
VIAddVersionKey /LANG=1033 "ProductName" "${APP_NAME}"
VIAddVersionKey /LANG=1033 "FileDescription" "${APP_NAME} Setup"
VIAddVersionKey /LANG=1033 "FileVersion" "${OUTPOST_VERSION}"
VIAddVersionKey /LANG=1033 "LegalCopyright" "Copyright 2026 ${COPYRIGHT_HOLDER}"

!define MUI_ABORTWARNING
!define MUI_WELCOMEPAGE_TEXT "Setup starts Outpost using Docker Desktop and adds desktop and Start menu shortcuts.$\r$\n$\r$\nNew installations use web port 8080 and SFTP port 2022. Setup offers alternatives if needed. Updates keep your saved ports.$\r$\n$\r$\nBefore continuing, start Docker Desktop with the WSL 2 backend in Linux containers mode."
!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_INSTFILES
!define MUI_FINISHPAGE_RUN
!define MUI_FINISHPAGE_RUN_TEXT "Open Gaksch Outpost"
!define MUI_FINISHPAGE_RUN_FUNCTION OpenOutpost
!insertmacro MUI_PAGE_FINISH
!define MUI_UNCONFIRMPAGE_TEXT_TOP "This removes the Outpost panel and its application files. Worlds, backups, saved settings, and other Docker containers are kept.$\r$\n$\r$\nKeep Docker Desktop running during removal."
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"

Function .onInit
  StrCpy $INSTDIR "$LOCALAPPDATA\Programs\Gaksch Outpost"
FunctionEnd

Function un.onInit
  StrCpy $INSTDIR "$LOCALAPPDATA\Programs\Gaksch Outpost"
FunctionEnd

Section "Install Outpost"
  SetShellVarContext current
  InitPluginsDir
  SetOutPath "$PLUGINSDIR"
  File "${__FILEDIR__}\..\install-windows.ps1"
  DetailPrint "Starting Outpost. The first Docker image download may take a few minutes."
  StrCpy $1 "-PromptPorts"
  IfSilent 0 +2
    StrCpy $1 ""
  nsExec::ExecToLog '"${POWERSHELL}" -NoProfile -NonInteractive -ExecutionPolicy RemoteSigned -File "$PLUGINSDIR\install-windows.ps1" -Setup $1 -Image "${OUTPOST_IMAGE}"'
  Pop $0
  ${If} $0 == "2"
    SetErrorLevel 2
    Abort "Setup stopped. No ports changed."
  ${EndIf}
  ${If} $0 != "0"
    MessageBox MB_OK|MB_ICONSTOP "Outpost could not start. Check that Docker Desktop is up to date and running Linux containers. See the installer details for the error." /SD IDOK
    SetErrorLevel 1
    Abort "Outpost setup failed ($0)."
  ${EndIf}

  SetOutPath "$INSTDIR"
  File "${__FILEDIR__}\..\..\LICENSE" "${__FILEDIR__}\..\..\NOTICE"
  WriteUninstaller "$INSTDIR\Uninstall.exe"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "DisplayName" "${APP_NAME}"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "DisplayVersion" "${OUTPOST_VERSION}"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "Publisher" "${COPYRIGHT_HOLDER}"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "UninstallString" '"$INSTDIR\Uninstall.exe"'
  WriteRegDWORD HKCU "${UNINSTALL_KEY}" "NoModify" 1
  WriteRegDWORD HKCU "${UNINSTALL_KEY}" "NoRepair" 1
SectionEnd

Function OpenOutpost
  Exec '"${POWERSHELL}" -NoProfile -WindowStyle Hidden -ExecutionPolicy RemoteSigned -File "${OUTPOST_SCRIPT}" -Action Open'
FunctionEnd

Section "Uninstall"
  SetShellVarContext current
  InitPluginsDir
  SetOutPath "$PLUGINSDIR"
  File "${__FILEDIR__}\..\install-windows.ps1"
  nsExec::ExecToLog '"${POWERSHELL}" -NoProfile -NonInteractive -ExecutionPolicy RemoteSigned -File "$PLUGINSDIR\install-windows.ps1" -Setup -Action Uninstall'
  Pop $0
  ${If} $0 != "0"
    MessageBox MB_OK|MB_ICONSTOP "Outpost could not be removed. Keep Docker Desktop running and see the details for the error. You can retry from Installed apps." /SD IDOK
    SetErrorLevel 1
    Abort "Outpost uninstall failed ($0)."
  ${EndIf}
  ClearErrors
  Delete "$INSTDIR\LICENSE"
  Delete "$INSTDIR\NOTICE"
  ${If} ${Errors}
    MessageBox MB_OK|MB_ICONSTOP "Close any Outpost files that are open and retry from Installed apps." /SD IDOK
    SetErrorLevel 1
    Abort "Outpost application files could not be removed."
  ${EndIf}
  DeleteRegKey HKCU "${UNINSTALL_KEY}"
  Delete "$INSTDIR\Uninstall.exe"
  RMDir "$INSTDIR"
SectionEnd
