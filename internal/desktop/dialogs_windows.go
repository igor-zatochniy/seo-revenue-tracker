package desktop

import (
	"strings"

	"golang.org/x/sys/windows"
)

const programTitle = "SEO Revenue Tracker"

func message(owner uintptr, text string, flags uint32) {
	body, err := windows.UTF16PtrFromString(strings.ReplaceAll(text, "\x00", ""))
	if err != nil {
		return
	}
	title, _ := windows.UTF16PtrFromString(programTitle)
	_, _ = windows.MessageBox(windows.HWND(owner), body, title, flags|windows.MB_SETFOREGROUND)
}

func showError(text string) { message(0, text, windows.MB_ICONERROR) }

// openFile opens an address or a file with the program that the person has
// chosen for it.
func openFile(target string) {
	file, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return
	}
	verb, _ := windows.UTF16PtrFromString("open")
	_ = windows.ShellExecute(0, verb, file, nil, nil, windows.SW_SHOWNORMAL)
}
