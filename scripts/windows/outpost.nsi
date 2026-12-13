Unicode true
RequestExecutionLevel user

!include "MUI2.nsh"
!include "LogicLib.nsh"
!include "nsDialogs.nsh"
!include "WordFunc.nsh"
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
Var ShowTray
Var TrayField
Var LaunchField
Var Launch
Var Upgrade
Var PortArgs
Var StartAtLogin
Var OpenAtLogin
Var RestartOnFailure
Var StartField
Var OpenField
Var RestartField
Var KeepField
Var PurgeField
Var DeleteField
Var RemovalArgs
Var DockerStatus
Var DockerOK
Var InstalledVersion
Var DowngradeResult
Var InstallerCore
Var InstalledCore
Var InstallerPre
Var InstalledPre
Var InstallerAlpha
Var InstalledAlpha
Var InstallerNum
Var InstalledNum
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
VIAddVersionKey /LANG=1033 "ProductVersion" "${OUTPOST_VERSION}"
VIAddVersionKey /LANG=1033 "FileVersion" "${OUTPOST_VERSION}"
VIAddVersionKey /LANG=1033 "LegalCopyright" "Copyright 2026 ${COPYRIGHT_HOLDER}"

!define MUI_ABORTWARNING
Page custom WelcomePage WelcomeLeave
!define MUI_PAGE_CUSTOMFUNCTION_PRE DirectoryPre
!define MUI_PAGE_CUSTOMFUNCTION_LEAVE DirectoryLeave
!define MUI_DIRECTORYPAGE_TEXT_TOP "Choose an empty folder for the launcher and application files. Docker Desktop stores server worlds and backups in its own data volume.$\r$\n$\r$\nStart Docker Desktop in Linux containers mode before installing."
!insertmacro MUI_PAGE_DIRECTORY
Page custom OptionsPage OptionsLeave
Page custom StartupPage StartupLeave
Page custom ReviewPage ReviewLeave
!insertmacro MUI_PAGE_INSTFILES
UninstPage custom un.RemovalPage un.RemovalLeave
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"

Function .onInit
  StrCpy $DesktopChoice 1
  StrCpy $MenuChoice 1
  StrCpy $Launch 1
  StrCpy $ShowTray 1
  StrCpy $StartAtLogin 1
  StrCpy $OpenAtLogin 0
  StrCpy $RestartOnFailure 1
  StrCpy $PortArgs ""
  ClearErrors
  ReadRegStr $Upgrade HKCU "${UNINSTALL_KEY}" "UninstallString"
  ${If} $Upgrade != ""
    ReadRegStr $InstalledVersion HKCU "${UNINSTALL_KEY}" "DisplayVersion"
    ${If} $InstalledVersion != ""
      ${WordFind} "${OUTPOST_VERSION}" "-" "+1" $InstallerCore
      ${If} $InstallerCore == "${OUTPOST_VERSION}"
        StrCpy $InstallerPre ""
      ${Else}
        ${WordFind} "${OUTPOST_VERSION}" "-" "+2" $InstallerPre
      ${EndIf}
      ${WordFind} "$InstalledVersion" "-" "+1" $InstalledCore
      ${If} $InstalledCore == "$InstalledVersion"
        StrCpy $InstalledPre ""
      ${Else}
        ${WordFind} "$InstalledVersion" "-" "+2" $InstalledPre
      ${EndIf}
      ${VersionCompare} "$InstallerCore" "$InstalledCore" $DowngradeResult
      ${If} $DowngradeResult == "0"
        ${If} $InstallerPre != ""
        ${AndIf} $InstalledPre == ""
          StrCpy $DowngradeResult "2"
        ${ElseIf} $InstallerPre == ""
        ${AndIf} $InstalledPre != ""
          StrCpy $DowngradeResult "1"
        ${ElseIf} $InstallerPre != ""
        ${AndIf} $InstalledPre != ""
        ${AndIf} $InstallerPre != $InstalledPre
          ${WordFind} "$InstallerPre" "." "+1" $InstallerAlpha
          ${WordFind} "$InstalledPre" "." "+1" $InstalledAlpha
          ${If} $InstallerAlpha != $InstalledAlpha
            ${If} $InstallerPre S< $InstalledPre
              StrCpy $DowngradeResult "2"
            ${Else}
              StrCpy $DowngradeResult "1"
            ${EndIf}
          ${Else}
            ClearErrors
            ${WordFind} "$InstallerPre" "." "+2" $InstallerNum
            ${If} ${Errors}
              StrCpy $InstallerNum ""
            ${EndIf}
            ClearErrors
            ${WordFind} "$InstalledPre" "." "+2" $InstalledNum
            ${If} ${Errors}
              StrCpy $InstalledNum ""
            ${EndIf}
            ClearErrors
            ${If} $InstallerNum == ""
              StrCpy $DowngradeResult "2"
            ${ElseIf} $InstalledNum == ""
              StrCpy $DowngradeResult "1"
            ${ElseIf} $InstallerNum < $InstalledNum
              StrCpy $DowngradeResult "2"
            ${ElseIf} $InstallerNum > $InstalledNum
              StrCpy $DowngradeResult "1"
            ${ElseIf} $InstallerPre S< $InstalledPre
              StrCpy $DowngradeResult "2"
            ${Else}
              StrCpy $DowngradeResult "1"
            ${EndIf}
          ${EndIf}
        ${EndIf}
      ${EndIf}
      ${If} $DowngradeResult == "2"
        MessageBox MB_YESNO|MB_ICONEXCLAMATION "${APP_NAME} $InstalledVersion is already installed. This Setup is version ${OUTPOST_VERSION}, which is older.$\r$\n$\r$\nDowngrading may stop the panel from working. Your worlds and saved data will not be deleted, and Setup restores the current panel if an update fails to start.$\r$\n$\r$\nDowngrade anyway?" /SD IDNO IDYES downgrade_confirmed
        Abort
        downgrade_confirmed:
      ${EndIf}
    ${EndIf}
  ${EndIf}
  ${If} $Upgrade != ""
    ReadRegStr $INSTDIR HKCU "${UNINSTALL_KEY}" "InstallLocation"
    ${If} $INSTDIR == ""
      StrCpy $INSTDIR "$LOCALAPPDATA\Programs\Gaksch Outpost"
    ${EndIf}
    ClearErrors
    ReadRegDWORD $0 HKCU "${UNINSTALL_KEY}" "ShowTray"
    ${IfNot} ${Errors}
      StrCpy $ShowTray $0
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
  ${If} $Upgrade != ""
    ClearErrors
    ReadRegDWORD $0 HKCU "${UNINSTALL_KEY}" "StartAtLogin"
    ${IfNot} ${Errors}
      StrCpy $StartAtLogin $0
    ${EndIf}
    ClearErrors
    ReadRegDWORD $0 HKCU "${UNINSTALL_KEY}" "OpenAtLogin"
    ${IfNot} ${Errors}
      StrCpy $OpenAtLogin $0
    ${EndIf}
    ClearErrors
    ReadRegDWORD $0 HKCU "${UNINSTALL_KEY}" "RestartOnFailure"
    ${IfNot} ${Errors}
      StrCpy $RestartOnFailure $0
    ${EndIf}
    ClearErrors
  ${EndIf}
  ${If} ${Silent}
    StrCpy $Launch 0
  ${EndIf}
  InitPluginsDir
  SetOutPath "$PLUGINSDIR"
  File "${__FILEDIR__}\..\install-windows.ps1"
  File "${__FILEDIR__}\outpost.ico"
  File "${__FILEDIR__}\OutpostTray.exe"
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

Function WelcomePage
  !insertmacro MUI_HEADER_TEXT "Welcome to Gaksch Outpost" "Set up a game server panel for your Windows account."
  nsDialogs::Create 1018
  Pop $0
  ${NSD_CreateGroupBox} 0 0 100% 51u "Install for me"
  Pop $0
  ${NSD_CreateLabel} 10u 14u 93% 33u "No administrator access or Windows service is required. Choose whether to start Outpost at sign-in later in Setup."
  Pop $0
  ${NSD_CreateGroupBox} 0 57u 100% 75u "Docker Desktop"
  Pop $0
  ${NSD_CreateLabel} 10u 71u 93% 39u "Checking the Linux engine and Docker Compose..."
  Pop $DockerStatus
  ${NSD_CreateButton} 10u 110u 65u 14u "Check again"
  Pop $0
  ${NSD_OnClick} $0 CheckAgain
  ${NSD_CreateLink} 86u 112u 128u 12u "Docker Desktop for Windows"
  Pop $0
  ${NSD_OnClick} $0 DockerHelp
  Call CheckDocker
  nsDialogs::Show
FunctionEnd

Function DockerHelp
  Pop $0
  ExecShell "open" "https://docs.docker.com/desktop/setup/install/windows-install/"
FunctionEnd

Function CheckAgain
  Pop $0
  Call CheckDocker
FunctionEnd

Function CheckDocker
  GetDlgItem $0 $HWNDPARENT 1
  EnableWindow $0 0
  ${NSD_SetText} $DockerStatus "Checking the Linux engine and Docker Compose..."
  nsExec::ExecToStack /TIMEOUT=15000 '"${POWERSHELL}" -NoProfile -NonInteractive -ExecutionPolicy RemoteSigned -File "$PLUGINSDIR\install-windows.ps1" -Action CheckDocker'
  Pop $DockerOK
  Pop $2
  ${If} $DockerOK == "timeout"
  ${OrIf} $2 == ""
    StrCpy $2 "Docker Desktop did not respond. Start Docker Desktop in Linux containers mode and click Check again."
  ${EndIf}
  ${NSD_SetText} $DockerStatus "$2"
  ${If} $DockerOK == "0"
    GetDlgItem $0 $HWNDPARENT 1
    EnableWindow $0 1
  ${EndIf}
FunctionEnd

Function WelcomeLeave
  ${If} $DockerOK != "0"
    Abort
  ${EndIf}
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
  ${NSD_CreateCheckbox} 10u 31u 90% 16u "Add the dashboard to Start (Settings is always included)"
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
  StrCpy $PortArgs "-Port $WebPort -SftpPort $SftpPort -PromptPorts"
FunctionEnd

Function StartupPage
  !insertmacro MUI_HEADER_TEXT "Startup and recovery" "Choose what happens when you sign in to Windows."
  nsDialogs::Create 1018
  Pop $0
  ${NSD_CreateCheckbox} 0 3u 100% 14u "Start Outpost when I sign in"
  Pop $StartField
  ${NSD_SetState} $StartField $StartAtLogin
  ${NSD_OnClick} $StartField StartupChanged
  ${NSD_CreateLabel} 12u 20u 94% 27u "Starts Docker Desktop if needed, then starts the panel. This can also start other containers configured to restart with Docker."
  Pop $0
  ${NSD_CreateCheckbox} 12u 52u 94% 14u "Open the dashboard in my browser at sign-in"
  Pop $OpenField
  ${NSD_SetState} $OpenField $OpenAtLogin
  EnableWindow $OpenField $StartAtLogin
  ${NSD_CreateCheckbox} 0 78u 100% 14u "Restart Outpost after an unexpected failure"
  Pop $RestartField
  ${NSD_SetState} $RestartField $RestartOnFailure
  ${NSD_CreateLabel} 12u 94u 94% 22u "Docker restarts the panel if it crashes. Individual game servers keep their own startup settings."
  Pop $0
  ${NSD_CreateCheckbox} 0 120u 100% 14u "Show the Outpost icon in the system tray"
  Pop $TrayField
  ${NSD_SetState} $TrayField $ShowTray
  nsDialogs::Show
FunctionEnd

Function StartupChanged
  Pop $0
  ${NSD_GetState} $StartField $StartAtLogin
  EnableWindow $OpenField $StartAtLogin
  ${If} $StartAtLogin == 0
    ${NSD_SetState} $OpenField 0
  ${EndIf}
FunctionEnd

Function StartupLeave
  ${NSD_GetState} $TrayField $ShowTray
  ${NSD_GetState} $StartField $StartAtLogin
  ${NSD_GetState} $OpenField $OpenAtLogin
  ${NSD_GetState} $RestartField $RestartOnFailure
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
  ${NSD_CreateLabel} 0 46u 100% 50u "Desktop shortcut: $1$\r$\nStart menu: Settings     Dashboard: $2$\r$\nWeb panel: http://127.0.0.1:$WebPort$\r$\nSFTP: 127.0.0.1:$SftpPort"
  Pop $0
  StrCpy $3 "Manual"
  StrCpy $4 "Off"
  ${If} $StartAtLogin == 1
    StrCpy $3 "At sign-in"
    ${If} $OpenAtLogin == 1
      StrCpy $3 "At sign-in with dashboard"
    ${EndIf}
  ${EndIf}
  ${If} $RestartOnFailure == 1
    StrCpy $4 "On"
  ${EndIf}
  StrCpy $5 "Off"
  ${If} $ShowTray == 1
    StrCpy $5 "On"
  ${EndIf}
  ${NSD_CreateLabel} 0 96u 100% 24u "Startup: $3$\r$\nCrash recovery: $4     System tray: $5"
  Pop $0
  ${NSD_CreateCheckbox} 0 124u 100% 15u "Open Outpost when Setup finishes"
  Pop $LaunchField
  ${NSD_SetState} $LaunchField $Launch
  nsDialogs::Show
FunctionEnd

Function ReviewLeave
  ${NSD_GetState} $LaunchField $Launch
FunctionEnd

Function un.RemovalPage
  !insertmacro MUI_HEADER_TEXT "Uninstall Gaksch Outpost" "Choose what to keep. Leave Docker Desktop running."
  nsDialogs::Create 1018
  Pop $0
  ${If} $0 == error
    Abort
  ${EndIf}
  ${NSD_CreateLabel} 0 0 100% 22u "Both options remove this panel, managed game containers, app files and shortcuts. Stop active games first."
  Pop $0
  ${NSD_CreateRadioButton} 0 26u 100% 12u "Keep my data (recommended)"
  Pop $KeepField
  ${NSD_Check} $KeepField
  ${NSD_OnClick} $KeepField un.RemovalChanged
  ${NSD_CreateLabel} 12u 41u 95% 21u "Keep worlds, accounts, local backups, settings and Docker images for a future reinstall."
  Pop $0
  ${NSD_CreateRadioButton} 0 65u 100% 12u "Remove all local data and unused images"
  Pop $PurgeField
  ${NSD_OnClick} $PurgeField un.RemovalChanged
  ${NSD_CreateLabel} 12u 80u 95% 29u "Permanently delete this installation's data volume and settings. Shared Docker images and remote backups stay in place."
  Pop $0
  ${NSD_CreateLabel} 12u 114u 95% 12u "To remove all local data, type DELETE below."
  Pop $0
  ${NSD_CreateText} 12u 129u 60% 13u ""
  Pop $DeleteField
  EnableWindow $DeleteField 0
  nsDialogs::Show
FunctionEnd

Function un.RemovalChanged
  Pop $0
  ${NSD_GetState} $PurgeField $1
  ${NSD_SetText} $DeleteField ""
  EnableWindow $DeleteField $1
  ${If} $1 == ${BST_CHECKED}
    ${NSD_SetFocus} $DeleteField
  ${EndIf}
FunctionEnd

Function un.RemovalLeave
  StrCpy $RemovalArgs "-RemovalMode Keep"
  ${NSD_GetState} $PurgeField $0
  ${If} $0 == ${BST_CHECKED}
    ${NSD_GetText} $DeleteField $1
    ${If} $1 S!= "DELETE"
      MessageBox MB_ICONEXCLAMATION|MB_OK "Type DELETE exactly to remove all local data, or select Keep my data."
      Abort
    ${EndIf}
    StrCpy $RemovalArgs "-RemovalMode RemoveAll -ConfirmRemoval DELETE"
  ${EndIf}
FunctionEnd

Function un.onInit
  StrCpy $RemovalArgs "-RemovalMode Keep"
  ReadRegStr $INSTDIR HKCU "${UNINSTALL_KEY}" "InstallLocation"
  ${If} $INSTDIR == ""
    Abort
  ${EndIf}
FunctionEnd

Section "Install Outpost"
  SetShellVarContext current
  System::Call 'kernel32::SetEnvironmentVariable(t "OUTPOST_SETUP_DIRECTORY", t "$INSTDIR")'
  SetOutPath "$PLUGINSDIR"
!ifdef OUTPOST_BUNDLE
  DetailPrint "Verifying and loading the bundled Outpost image into Docker Desktop."
  File "${OUTPOST_BUNDLE}\preview.txt"
  SetCompress off
  File "/oname=image-amd64.tar.gz" "${OUTPOST_BUNDLE}\outpost-${OUTPOST_BUILD}-amd64.tar.gz"
  File "/oname=image-arm64.tar.gz" "${OUTPOST_BUNDLE}\outpost-${OUTPOST_BUILD}-arm64.tar.gz"
  SetCompress auto
!else
  DetailPrint "Starting Outpost. The first Docker image download may take a few minutes."
!endif
  nsExec::ExecToLog '"${POWERSHELL}" -NoProfile -NonInteractive -ExecutionPolicy RemoteSigned -File "$PLUGINSDIR\install-windows.ps1" -Setup $PortArgs -DesktopShortcut $DesktopChoice -MenuShortcut $MenuChoice -StartAtLogin $StartAtLogin -RestartOnFailure $RestartOnFailure -Image "${OUTPOST_IMAGE}"'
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
  WriteRegDWORD HKCU "${UNINSTALL_KEY}" "ShowTray" $ShowTray
  WriteRegDWORD HKCU "${UNINSTALL_KEY}" "StartAtLogin" $StartAtLogin
  WriteRegDWORD HKCU "${UNINSTALL_KEY}" "OpenAtLogin" $OpenAtLogin
  WriteRegDWORD HKCU "${UNINSTALL_KEY}" "RestartOnFailure" $RestartOnFailure
  WriteRegStr HKCU "${UNINSTALL_KEY}" "DisplayName" "${APP_NAME}"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "DisplayVersion" "${OUTPOST_VERSION}"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "Publisher" "${COPYRIGHT_HOLDER}"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "UninstallString" '"$INSTDIR\Uninstall.exe"'
  WriteRegDWORD HKCU "${UNINSTALL_KEY}" "NoModify" 1
  WriteRegDWORD HKCU "${UNINSTALL_KEY}" "NoRepair" 1
  ${If} $Launch == 1
    Exec '"${POWERSHELL}" -NoProfile -WindowStyle Hidden -ExecutionPolicy RemoteSigned -File "$INSTDIR\outpost.ps1" -Action Open'
  ${ElseIf} $ShowTray == 1
  ${AndIfNot} ${Silent}
    Exec '"${POWERSHELL}" -NoProfile -WindowStyle Hidden -ExecutionPolicy RemoteSigned -File "$INSTDIR\outpost.ps1" -Action Tray'
  ${EndIf}
SectionEnd

Section "Uninstall"
  SetShellVarContext current
  System::Call 'kernel32::SetEnvironmentVariable(t "OUTPOST_SETUP_DIRECTORY", t "$INSTDIR")'
  InitPluginsDir
  SetOutPath "$PLUGINSDIR"
  File "${__FILEDIR__}\..\install-windows.ps1"
  nsExec::ExecToLog '"${POWERSHELL}" -NoProfile -NonInteractive -ExecutionPolicy RemoteSigned -File "$PLUGINSDIR\install-windows.ps1" -Setup -Action Uninstall $RemovalArgs'
  Pop $0
  ${If} $0 != "0"
    MessageBox MB_OK|MB_ICONSTOP "Outpost could not be removed. Keep Docker Desktop running and see the details for the error. You can retry from Installed apps." /SD IDOK
    SetErrorLevel 1
    Abort "Outpost uninstall failed ($0)."
  ${EndIf}
  ClearErrors
  Delete "$INSTDIR\OutpostTray.exe"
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
