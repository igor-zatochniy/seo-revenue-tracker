//go:build !windows

package local

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"syscall"
)

func hideConsole(*exec.Cmd) {}

func systemPath(path string) string { return path }

func readablePath(...string) error { return nil }

func plainFolders() []string { return []string{os.TempDir()} }

func protect(dir string) error { return os.Chmod(dir, 0o700) }

func lockFile(name string) (func(), error) {
	file, err := os.OpenFile(name, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = file.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrRunning
		}
		return nil, err
	}
	return func() { _ = file.Close() }, nil
}

// Browse opens an address in the browser.
func Browse(address string) error {
	opener := "xdg-open"
	if runtime.GOOS == "darwin" {
		opener = "open"
	}
	return exec.Command(opener, address).Start()
}
