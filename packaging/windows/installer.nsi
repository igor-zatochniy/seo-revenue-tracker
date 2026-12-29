; The installer: for the current user, without the rights of an administrator.
; build.sh makes it.
Unicode true
ManifestDPIAware true
SetCompressor /SOLID lzma
SetCompressorDictSize 64
RequestExecutionLevel user
Name "SEO Revenue Tracker"
OutFile "${OUTPUT}"
InstallDir "$LOCALAPPDATA\Programs\SEO Revenue Tracker"
InstallDirRegKey HKCU "Software\SEO Revenue Tracker" "InstallDir"
BrandingText "SEO Revenue Tracker ${VERSION}"
SetFont "Segoe UI" 9
VIProductVersion "${VERSION}.0"
VIAddVersionKey "ProductName" "SEO Revenue Tracker"
VIAddVersionKey "FileDescription" "SEO Revenue Tracker"
VIAddVersionKey "CompanyName" "Igor Zatochniy"
VIAddVersionKey "LegalCopyright" "Copyright (c) 2026 Igor Zatochniy. MIT License"
VIAddVersionKey "FileVersion" "${VERSION}"
VIAddVersionKey "ProductVersion" "${VERSION}"

!include "MUI2.nsh"
!include "x64.nsh"
!include "WinVer.nsh"

!define PROGRAM_FILE "SEO Revenue Tracker.exe"
!define UNINSTALL_KEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\SEO Revenue Tracker"
!define MUI_ICON "icon.ico"
!define MUI_UNICON "icon.ico"
!define MUI_WELCOMEFINISHPAGE_BITMAP "welcome.bmp"
!define MUI_UNWELCOMEFINISHPAGE_BITMAP "welcome.bmp"
!define MUI_HEADERIMAGE
!define MUI_HEADERIMAGE_RIGHT
!define MUI_HEADERIMAGE_BITMAP "header.bmp"
!define MUI_HEADERIMAGE_UNBITMAP "header.bmp"

!define MUI_WELCOMEPAGE_TITLE "SEO Revenue Tracker"
!define MUI_WELCOMEPAGE_TEXT "$(WelcomeText)"
!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_INSTFILES
!define MUI_FINISHPAGE_TITLE "$(FinishTitle)"
!define MUI_FINISHPAGE_TEXT "$(FinishText)"
!define MUI_FINISHPAGE_RUN "$INSTDIR\${PROGRAM_FILE}"
!define MUI_FINISHPAGE_RUN_TEXT "$(FinishRun)"
; The second box is meant for a readme. Here it opens the demo.
!define MUI_FINISHPAGE_SHOWREADME ""
!define MUI_FINISHPAGE_SHOWREADME_NOTCHECKED
!define MUI_FINISHPAGE_SHOWREADME_TEXT "$(FinishDemo)"
!define MUI_FINISHPAGE_SHOWREADME_FUNCTION OpenDemo
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES

; The first language is for everybody whose language is not here.
!insertmacro MUI_LANGUAGE "English"
!insertmacro MUI_LANGUAGE "Ukrainian"

LangString WelcomeText ${LANG_ENGLISH} "Shows how much money every page brings from Google and which fix comes first.$\r$\n$\r$\nEverything is included, there is nothing else to install. The data stays on this computer.$\r$\n$\r$\nClick Install to continue."
LangString WelcomeText ${LANG_UKRAINIAN} "Показує, скільки грошей приносить з Google кожна сторінка і яка правка перша.$\r$\n$\r$\nУсе потрібне вже всередині, більше нічого встановлювати не треба. Дані залишаються на цьому комп'ютері.$\r$\n$\r$\nНатисніть «Встановити»."
LangString FinishTitle ${LANG_ENGLISH} "All set"
LangString FinishTitle ${LANG_UKRAINIAN} "Готово"
LangString FinishText ${LANG_ENGLISH} "SEO Revenue Tracker is on the desktop and in the Start menu. The demo with made-up numbers is in the Start menu, too: it needs no Google account."
LangString FinishText ${LANG_UKRAINIAN} "SEO Revenue Tracker є на робочому столі та в меню «Пуск». Там само в «Пуску» є демо з вигаданими числами: для нього не потрібен акаунт Google."
LangString FinishRun ${LANG_ENGLISH} "Open SEO Revenue Tracker"
LangString FinishRun ${LANG_UKRAINIAN} "Відкрити SEO Revenue Tracker"
LangString FinishDemo ${LANG_ENGLISH} "Open the demo"
LangString FinishDemo ${LANG_UKRAINIAN} "Відкрити демо"
LangString DemoName ${LANG_ENGLISH} "SEO Revenue Tracker demo"
LangString DemoName ${LANG_UKRAINIAN} "SEO Revenue Tracker демо"
LangString StillRunning ${LANG_ENGLISH} "SEO Revenue Tracker is still running. Close it and click Retry."
LangString StillRunning ${LANG_UKRAINIAN} "SEO Revenue Tracker ще працює. Закрийте програму й натисніть «Повторити»."
LangString NeedWindows10 ${LANG_ENGLISH} "SEO Revenue Tracker needs 64-bit Windows 10 or newer."
LangString NeedWindows10 ${LANG_UKRAINIAN} "SEO Revenue Tracker працює на 64-розрядній Windows 10 або новішій."
LangString DeleteData ${LANG_ENGLISH} "Also delete the loaded data, the settings, and the sign-in to Google? This cannot be undone."
LangString DeleteData ${LANG_UKRAINIAN} "Видалити також завантажені дані, налаштування і вхід у Google? Відновити їх буде неможливо."

; Before its files are replaced or deleted, the program closes by itself and
; stops its database.
!macro CloseProgram
  IfFileExists "$INSTDIR\${PROGRAM_FILE}" 0 closed
  again:
    ExecWait '"$INSTDIR\${PROGRAM_FILE}" quit' $0
    StrCmp $0 0 closed
    MessageBox MB_RETRYCANCEL|MB_ICONEXCLAMATION "$(StillRunning)" /SD IDCANCEL IDRETRY again
    Abort
  closed:
!macroend

; The name of the shortcut depends on the language of the installer, so both
; are deleted.
!macro DeleteShortcuts
  Delete "$DESKTOP\SEO Revenue Tracker.lnk"
  Delete "$SMPROGRAMS\SEO Revenue Tracker.lnk"
  Delete "$SMPROGRAMS\SEO Revenue Tracker demo.lnk"
  Delete "$SMPROGRAMS\SEO Revenue Tracker демо.lnk"
!macroend

Function OpenDemo
  Exec '"$INSTDIR\${PROGRAM_FILE}" demo'
FunctionEnd

Function .onInit
  ; There is no Russian here, and for a Russian Windows Ukrainian is closer than
  ; English. $LANGUAGE is English by now, so the language comes from Windows.
  System::Call 'kernel32::GetUserDefaultUILanguage() i .r0'
  IntOp $0 $0 & 0x3FF
  ${If} $0 = 0x19
    StrCpy $LANGUAGE ${LANG_UKRAINIAN}
  ${EndIf}
  ${IfNot} ${RunningX64}
  ${OrIfNot} ${AtLeastWin10}
    MessageBox MB_OK|MB_ICONSTOP "$(NeedWindows10)" /SD IDOK
    Abort
  ${EndIf}
FunctionEnd

Section
  !insertmacro CloseProgram
  SetOutPath "$INSTDIR"
  ; Files of the previous version that the new one does not have must not stay.
  RMDir /r "$INSTDIR\pgsql"
  RMDir /r "$INSTDIR\licenses"
  File /r "${PROGRAM}\*"
  WriteUninstaller "$INSTDIR\uninstall.exe"
  !insertmacro DeleteShortcuts
  CreateShortcut "$DESKTOP\SEO Revenue Tracker.lnk" "$INSTDIR\${PROGRAM_FILE}"
  CreateShortcut "$SMPROGRAMS\SEO Revenue Tracker.lnk" "$INSTDIR\${PROGRAM_FILE}"
  CreateShortcut "$SMPROGRAMS\$(DemoName).lnk" "$INSTDIR\${PROGRAM_FILE}" "demo"
  WriteRegStr HKCU "Software\SEO Revenue Tracker" "InstallDir" "$INSTDIR"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "DisplayName" "SEO Revenue Tracker"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "DisplayIcon" "$INSTDIR\${PROGRAM_FILE}"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "Publisher" "Igor Zatochniy"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "URLInfoAbout" "https://github.com/igor-zatochniy/seo-revenue-tracker"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "UninstallString" '"$INSTDIR\uninstall.exe"'
  WriteRegStr HKCU "${UNINSTALL_KEY}" "QuietUninstallString" '"$INSTDIR\uninstall.exe" /S'
  WriteRegDWORD HKCU "${UNINSTALL_KEY}" "EstimatedSize" ${SIZE}
  WriteRegDWORD HKCU "${UNINSTALL_KEY}" "NoModify" 1
  WriteRegDWORD HKCU "${UNINSTALL_KEY}" "NoRepair" 1
SectionEnd

Section "Uninstall"
  !insertmacro CloseProgram
  RMDir /r "$INSTDIR\pgsql"
  RMDir /r "$INSTDIR\licenses"
  Delete "$INSTDIR\${PROGRAM_FILE}"
  Delete "$INSTDIR\uninstall.exe"
  RMDir "$INSTDIR"
  !insertmacro DeleteShortcuts
  DeleteRegKey HKCU "${UNINSTALL_KEY}"
  DeleteRegKey HKCU "Software\SEO Revenue Tracker"
  MessageBox MB_YESNO|MB_ICONQUESTION|MB_DEFBUTTON2 "$(DeleteData)" /SD IDNO IDNO keep
    RMDir /r "$LOCALAPPDATA\SEO Revenue Tracker"
  keep:
SectionEnd
