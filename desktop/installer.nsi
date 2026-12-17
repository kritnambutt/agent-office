; The Windows installer for the desktop app (scripts/desktop-release.sh builds it with makensis).
; It installs for the current user only, into %LOCALAPPDATA%\Programs\Hive Deck, so no admin
; rights are needed and the app can swap itself for an update in place. Start menu and desktop
; shortcuts, and an uninstaller in Settings > Apps.
;
;   makensis -DVERSION=0.0.1 -DEXE=path\to\hive-deck-desktop.exe -DOUT=Setup.exe installer.nsi

Unicode true
!include "MUI2.nsh"

!define APP "Hive Deck"
!define UNINSTALL_KEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\HiveDeck"

Name "${APP}"
OutFile "${OUT}"
InstallDir "$LOCALAPPDATA\Programs\${APP}"
RequestExecutionLevel user
SetCompressor /SOLID lzma

!define MUI_ICON "icons\HiveDeck.ico"
!define MUI_UNICON "icons\HiveDeck.ico"
!define MUI_FINISHPAGE_RUN "$INSTDIR\hive-deck-desktop.exe"
!define MUI_FINISHPAGE_RUN_TEXT "Open ${APP}"
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"

Section "Install"
  SetOutPath "$INSTDIR"
  File "/oname=hive-deck-desktop.exe" "${EXE}"
  WriteUninstaller "$INSTDIR\uninstall.exe"
  CreateShortcut "$SMPROGRAMS\${APP}.lnk" "$INSTDIR\hive-deck-desktop.exe"
  CreateShortcut "$DESKTOP\${APP}.lnk" "$INSTDIR\hive-deck-desktop.exe"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "DisplayName" "${APP}"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "Publisher" "Hive Deck"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "DisplayIcon" "$INSTDIR\hive-deck-desktop.exe"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "UninstallString" '"$INSTDIR\uninstall.exe"'
  WriteRegDWORD HKCU "${UNINSTALL_KEY}" "NoModify" 1
  WriteRegDWORD HKCU "${UNINSTALL_KEY}" "NoRepair" 1
SectionEnd

Section "Uninstall"
  Delete "$INSTDIR\hive-deck-desktop.exe"
  Delete "$INSTDIR\uninstall.exe"
  RMDir "$INSTDIR"
  Delete "$SMPROGRAMS\${APP}.lnk"
  Delete "$DESKTOP\${APP}.lnk"
  DeleteRegKey HKCU "${UNINSTALL_KEY}"
SectionEnd
