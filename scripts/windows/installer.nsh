; Included by the MyGo installer (mygo.json windows.installerInclude).
!include "LogicLib.nsh"

!define JEAN1_UNINSTALL "Software\Microsoft\Windows\CurrentVersion\Uninstall"

; Removes Jean 1.0 (Tauri) so that one Jean stays installed. This installer
; installs per user in %LOCALAPPDATA%\Programs\Jean with the uninstall key
; "com.jean.desktop". Jean 1.0 came in two kinds:
;
; - NSIS: per user in %LOCALAPPDATA%\Jean, uninstall key "Jean". Its
;   uninstaller runs silently.
; - MSI: for all users in Program Files, under its product code. Removing it
;   needs administrator rights, so Windows asks (UAC). A silent install skips
;   it, so that it never waits on a prompt nobody sees.
;
; Neither removes user data: Jean 1.0's NSIS uninstaller deletes data only
; when the user ticks a box on its confirm page, which /S does not show, and
; its MSI has no step that deletes data.
!macro customInstall
  Call RemoveJean1Nsis
  ${IfNot} ${Silent}
    Call RemoveJean1Msi
  ${EndIf}
!macroend

Function RemoveJean1Nsis
  Push $0
  Push $1
  ReadRegStr $0 HKCU "${JEAN1_UNINSTALL}\Jean" "InstallLocation"
  ; Jean 1.0 wrote the path in quotes.
  StrCpy $1 $0 1
  ${If} $1 == '"'
    StrCpy $0 $0 -1 1
  ${EndIf}
  ${If} $0 != ""
  ${AndIf} $0 != $INSTDIR
  ${AndIf} ${FileExists} "$0\uninstall.exe"
    DetailPrint "Removing Jean 1.0 from $0"
    ; _?= runs the uninstaller in place, so ExecWait waits for it.
    ExecWait '"$0\uninstall.exe" /S _?=$0'
    Delete "$0\uninstall.exe"
    RMDir "$0"
  ${EndIf}
  Pop $1
  Pop $0
FunctionEnd

Function RemoveJean1Msi
  Push $0
  Push $1
  Push $2
  Push $3
  ; Jean 1.0 was x64 only, so its MSI is in the 64-bit view.
  SetRegView 64
  StrCpy $0 0
  ${Do}
    EnumRegKey $1 HKLM "${JEAN1_UNINSTALL}" $0
    ${IfThen} $1 == "" ${|} ${ExitDo} ${|}
    IntOp $0 $0 + 1
    ReadRegStr $2 HKLM "${JEAN1_UNINSTALL}\$1" "DisplayName"
    ${IfThen} $2 != "Jean" ${|} ${Continue} ${|}
    ReadRegStr $2 HKLM "${JEAN1_UNINSTALL}\$1" "Publisher"
    ${IfThen} $2 != "Andras Bacsai" ${|} ${Continue} ${|}
    ReadRegDWORD $2 HKLM "${JEAN1_UNINSTALL}\$1" "WindowsInstaller"
    ${IfThen} $2 != 1 ${|} ${Continue} ${|}
    ; $1 is the product code, e.g. {8A1C...}.
    DetailPrint "Removing Jean 1.0 (MSI $1)"
    ExecWait '"msiexec.exe" /x $1 /passive /norestart' $3
    ${If} $3 != 0
      DetailPrint "msiexec exited with $3"
      MessageBox MB_OK|MB_ICONINFORMATION "Jean 1.0 is still installed for all users of this PC. Remove it in Settings > Apps > Installed apps: it is the entry named Jean from Andras Bacsai with version 1.0." /SD IDOK
    ${EndIf}
    ${ExitDo}
  ${Loop}
  SetRegView lastused
  Pop $3
  Pop $2
  Pop $1
  Pop $0
FunctionEnd
