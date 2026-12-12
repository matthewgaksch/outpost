Unicode true
RequestExecutionLevel user

!include "MUI2.nsh"
!include "LogicLib.nsh"
!include "nsDialogs.nsh"
!define MUI_ICON "${__FILEDIR__}\setup.ico"
!define MUI_UNICON "${__FILEDIR__}\outpost.ico"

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
Var DesktopChoice
Var MenuChoice
Var WebPort
Var SftpPort
Var WebField
Var SftpField
Var DesktopField
Var MenuField
Var LaunchField
Var Launch
Var Upgrade
Var PortArgs
BrandingText "Gaksch Outpost"
AutoCloseWindow true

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
!define MUI_PAGE_CUSTOMFUNCTION_PRE DirectoryPre
!define MUI_PAGE_CUSTOMFUNCTION_LEAVE DirectoryLeave
!define MUI_DIRECTORYPAGE_TEXT_TOP "Choose an empty folder for the launcher and application files. Docker Desktop stores server worlds and backups in its own data volume.$\r$\n$\r$\nStart Docker Desktop in Linux containers mode before installing."
!insertmacro MUI_PAGE_DIRECTORY
Page custom OptionsPage OptionsLeave
Page custom ReviewPage ReviewLeave
!insertmacro MUI_PAGE_INSTFILES
!define MUI_UNCONFIRMPAGE_TEXT_TOP "This removes the Outpost panel and its application files. Worlds, backups, saved settings, and other Docker containers are kept.$\r$\n$\r$\nKeep Docker Desktop running during removal."
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"

Function .onInit
  StrCpy $DesktopChoice 1
  StrCpy $MenuChoice 1
  StrCpy $Launch 0
  StrCpy $PortArgs ""
  ClearErrors
  ReadRegStr $Upgrade HKCU "${UNINSTALL_KEY}" "UninstallString"
  ${If} $Upgrade != ""
    ReadRegStr $INSTDIR HKCU "${UNINSTALL_KEY}" "InstallLocation"
    ${If} $INSTDIR == ""
      StrCpy $INSTDIR "$LOCALAPPDATA\Programs\Gaksch Outpost"
    ${EndIf}
    ClearErrors
    ReadRegDWORD $0 HKCU "${UNINSTALL_KEY}" "DesktopShortcut"
    ${IfNot} ${Errors}
      StrCpy $DesktopChoice $0
    ${EndIf}
    ClearErrors
    ReadRegDWORD $0 HKCU "${UNINSTALL_KEY}" "MenuShortcut"
    ${IfNot} ${Errors}
      StrCpy $MenuChoice $0
    ${EndIf}
    ClearErrors
  ${EndIf}
  InitPluginsDir
  SetOutPath "$PLUGINSDIR"
  File "${__FILEDIR__}\..\install-windows.ps1"
  File "${__FILEDIR__}\outpost.ico"
  IfSilent ready
  nsExec::ExecToLog '"${POWERSHELL}" -NoProfile -NonInteractive -ExecutionPolicy RemoteSigned -File "$PLUGINSDIR\install-windows.ps1" -Setup -Action SetupInfo'
  Pop $0
  ${If} $0 != 0
    MessageBox MB_ICONSTOP "Setup cannot read the saved Outpost settings. Check your .env file and Windows PowerShell policy."
    Abort
  ${EndIf}
  ReadINIStr $WebPort "$PLUGINSDIR\ports.ini" "Ports" "Web"
  ReadINIStr $SftpPort "$PLUGINSDIR\ports.ini" "Ports" "Sftp"
  ready:
FunctionEnd

Function DirectoryPre
  ${If} $Upgrade != ""
    Abort
  ${EndIf}
FunctionEnd

Function DirectoryLeave
  IfFileExists "$INSTDIR\*.*" 0 empty
  FindFirst $0 $1 "$INSTDIR\*.*"
  loop:
    StrCmp $1 "" done
    StrCmp $1 "." next
    StrCmp $1 ".." next
    FindClose $0
    MessageBox MB_ICONEXCLAMATION "Choose a new or empty folder so Setup won't overwrite your files."
    Abort
  next:
    FindNext $0 $1
    Goto loop
  done:
    FindClose $0
  empty:
FunctionEnd

Function OptionsPage
  !insertmacro MUI_HEADER_TEXT "Customize Outpost" "Choose your shortcuts and local TCP ports."
  nsDialogs::Create 1018
  Pop $0
  ${NSD_CreateGroupBox} 0 0 100% 54u "Shortcuts"
  Pop $0
  ${NSD_CreateCheckbox} 10u 13u 90% 16u "Create a desktop shortcut"
  Pop $DesktopField
  ${NSD_SetState} $DesktopField $DesktopChoice
  ${NSD_CreateCheckbox} 10u 31u 90% 16u "Add Outpost to the Start menu"
  Pop $MenuField
  ${NSD_SetState} $MenuField $MenuChoice
  ${NSD_CreateGroupBox} 0 62u 100% 72u "Local connections"
  Pop $0
  ${NSD_CreateLabel} 10u 78u 90u 10u "Web panel"
  Pop $0
  ${NSD_CreateLabel} 151u 78u 90u 10u "SFTP"
  Pop $0
  ${NSD_CreateNumber} 10u 90u 110u 14u "$WebPort"
  Pop $WebField
  ${NSD_CreateNumber} 151u 90u 110u 14u "$SftpPort"
  Pop $SftpField
  ${NSD_CreateLabel} 10u 111u 94% 20u "Setup checks for conflicts before starting Outpost."
  Pop $0
  nsDialogs::Show
FunctionEnd

Function OptionsLeave
  ${NSD_GetState} $DesktopField $DesktopChoice
  ${NSD_GetState} $MenuField $MenuChoice
  ${NSD_GetText} $WebField $WebPort
  ${NSD_GetText} $SftpField $SftpPort
  IntFmt $0 "%d" $WebPort
  IntFmt $1 "%d" $SftpPort
  ${If} $WebPort != $0
  ${OrIf} $SftpPort != $1
  ${OrIf} $WebPort < 1024
  ${OrIf} $WebPort > 65535
  ${OrIf} $SftpPort < 1024
  ${OrIf} $SftpPort > 65535
  ${OrIf} $SftpPort == $WebPort
  ${OrIf} $SftpPort == 8080
    MessageBox MB_ICONEXCLAMATION "Choose two different ports from 1024 to 65535. Port 8080 is reserved for the panel."
    Abort
  ${EndIf}
  checkDocker:
    GetDlgItem $0 $HWNDPARENT 1
    EnableWindow $0 0
    DetailPrint "Checking Docker Desktop..."
    nsExec::ExecToStack /TIMEOUT=15000 '"${POWERSHELL}" -NoProfile -NonInteractive -ExecutionPolicy RemoteSigned -File "$PLUGINSDIR\install-windows.ps1" -Action CheckDocker'
    Pop $1
    Pop $2
    GetDlgItem $0 $HWNDPARENT 1
    EnableWindow $0 1
    ${If} $1 != "0"
      ${If} $1 == "timeout"
      ${OrIf} $2 == ""
        StrCpy $2 "Docker Desktop did not respond. Start Docker Desktop in Linux containers mode and wait for the engine."
      ${EndIf}
      MessageBox MB_RETRYCANCEL|MB_ICONEXCLAMATION "$2$\r$\nCancel returns to setup options. No changes have been made." IDRETRY checkDocker
      Abort
    ${EndIf}
  StrCpy $PortArgs "-Port $WebPort -SftpPort $SftpPort -PromptPorts"
FunctionEnd

Function ReviewPage
  !insertmacro MUI_HEADER_TEXT "Ready to install Gaksch Outpost" "Review these settings. Click Back to change them or Install to continue."
  nsDialogs::Create 1018
  Pop $0
  ${NSD_CreateLabel} 0 2u 100% 12u "Application folder"
  Pop $0
  ${NSD_CreateLabel} 0 16u 100% 28u "$INSTDIR"
  Pop $0
  StrCpy $1 "No"
  StrCpy $2 "No"
  ${If} $DesktopChoice == 1
    StrCpy $1 "Yes"
  ${EndIf}
  ${If} $MenuChoice == 1
    StrCpy $2 "Yes"
  ${EndIf}
  ${NSD_CreateLabel} 0 46u 100% 50u "Desktop shortcut: $1$\r$\nStart menu shortcut: $2$\r$\nWeb panel: http://127.0.0.1:$WebPort$\r$\nSFTP: 127.0.0.1:$SftpPort"
  Pop $0
  ${NSD_CreateLabel} 0 98u 100% 22u "Docker Desktop is ready. Existing worlds and backups are kept."
  Pop $0
  ${NSD_CreateCheckbox} 0 124u 100% 15u "Open Outpost when Setup finishes"
  Pop $LaunchField
  ${NSD_SetState} $LaunchField $Launch
  nsDialogs::Show
FunctionEnd

Function ReviewLeave
  ${NSD_GetState} $LaunchField $Launch
FunctionEnd

Function un.onInit
  ReadRegStr $INSTDIR HKCU "${UNINSTALL_KEY}" "InstallLocation"
  ${If} $INSTDIR == ""
    Abort
  ${EndIf}
FunctionEnd

Section "Install Outpost"
  SetShellVarContext current
  System::Call 'kernel32::SetEnvironmentVariable(t "OUTPOST_SETUP_DIRECTORY", t "$INSTDIR")'
  SetOutPath "$PLUGINSDIR"
  DetailPrint "Starting Outpost. The first Docker image download may take a few minutes."
  nsExec::ExecToLog '"${POWERSHELL}" -NoProfile -NonInteractive -ExecutionPolicy RemoteSigned -File "$PLUGINSDIR\install-windows.ps1" -Setup $PortArgs -DesktopShortcut $DesktopChoice -MenuShortcut $MenuChoice -Image "${OUTPOST_IMAGE}"'
  Pop $0
  ${If} $0 == "2"
    SetErrorLevel 2
    Abort "Setup stopped. No ports changed."
  ${EndIf}
  ${If} $0 != "0"
    MessageBox MB_OK|MB_ICONSTOP "Outpost could not start. Check the application folder and make sure Docker Desktop is running Linux containers. See the installer details for the error." /SD IDOK
    SetErrorLevel 1
    Abort "Outpost setup failed ($0)."
  ${EndIf}

  SetOutPath "$INSTDIR"
  File "${__FILEDIR__}\..\..\LICENSE" "${__FILEDIR__}\..\..\NOTICE"
  WriteUninstaller "$INSTDIR\Uninstall.exe"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "DisplayIcon" "$INSTDIR\outpost.ico"
  WriteRegDWORD HKCU "${UNINSTALL_KEY}" "DesktopShortcut" $DesktopChoice
  WriteRegDWORD HKCU "${UNINSTALL_KEY}" "MenuShortcut" $MenuChoice
  WriteRegStr HKCU "${UNINSTALL_KEY}" "DisplayName" "${APP_NAME}"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "DisplayVersion" "${OUTPOST_VERSION}"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "Publisher" "${COPYRIGHT_HOLDER}"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "UninstallString" '"$INSTDIR\Uninstall.exe"'
  WriteRegDWORD HKCU "${UNINSTALL_KEY}" "NoModify" 1
  WriteRegDWORD HKCU "${UNINSTALL_KEY}" "NoRepair" 1
  ${If} $Launch == 1
    Exec '"${POWERSHELL}" -NoProfile -WindowStyle Hidden -ExecutionPolicy RemoteSigned -File "$INSTDIR\outpost.ps1" -Action Open'
  ${EndIf}
SectionEnd

Section "Uninstall"
  SetShellVarContext current
  System::Call 'kernel32::SetEnvironmentVariable(t "OUTPOST_SETUP_DIRECTORY", t "$INSTDIR")'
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
  Delete "$INSTDIR\outpost.ico"
  Delete "$INSTDIR\outpost.ps1"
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
