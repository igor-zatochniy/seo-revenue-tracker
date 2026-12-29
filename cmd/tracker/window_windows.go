package main

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"

	"github.com/igor-zatochniy/seo-revenue-tracker/internal/desktop"
)

func openWindow(isDemo bool) error { return desktop.Run(isDemo) }

func closeWindows() error { return desktop.Quit() }

func shown(err error) bool { return errors.Is(err, desktop.ErrShown) }

// useTerminal lets a program that was built with a window write into the
// terminal from which it was started. Output into a file or another program
// works by itself.
func useTerminal() {
	if kind, err := windows.GetFileType(windows.Handle(os.Stdout.Fd())); err == nil && kind != windows.FILE_TYPE_UNKNOWN {
		return
	}
	const parent = ^uintptr(0) // ATTACH_PARENT_PROCESS
	if ok, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("AttachConsole").Call(parent); ok == 0 {
		return
	}
	if terminal, err := os.OpenFile("CONOUT$", os.O_RDWR, 0); err == nil {
		os.Stdout, os.Stderr = terminal, terminal
	}
}
