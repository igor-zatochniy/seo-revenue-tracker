package local

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func hideConsole(command *exec.Cmd) {
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
}

// systemPath gives a path that PostgreSQL can read: it knows only the letters
// of the language of Windows. So "C:\Users\Ігор" turns into the short name that
// Windows keeps for it, such as C:\Users\1F2A~1.
func systemPath(path string) string {
	if isPlain(path) {
		return path
	}
	long, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return path
	}
	short := make([]uint16, windows.MAX_LONG_PATH)
	if _, err = windows.GetShortPathName(long, &short[0], uint32(len(short))); err == nil {
		return windows.UTF16ToString(short)
	}
	// A file that does not exist yet has no short name, but its folder has.
	if dir := filepath.Dir(path); dir != path {
		return filepath.Join(systemPath(dir), filepath.Base(path))
	}
	return path
}

// readablePath says what to do when the path has letters of another language than
// that of Windows and no short name: PostgreSQL would get "?" instead of them.
func readablePath(paths ...string) error {
	for _, path := range paths {
		if text, err := windows.UTF16FromString(systemPath(path)); err != nil || !fitsSystemLanguage(text) {
			return fmt.Errorf(`the database cannot read the path "%s". Unpack the program into a folder with a name of Latin letters, for example C:\SEO, and make an empty folder "data" beside it`, path)
		}
	}
	return nil
}

var wideCharToMultiByte = windows.NewLazySystemDLL("kernel32.dll").NewProc("WideCharToMultiByte")

func fitsSystemLanguage(text []uint16) bool {
	const systemLanguage, noBestFit = 0, 0x400 // CP_ACP, WC_NO_BEST_FIT_CHARS
	var replaced int32
	size, _, _ := wideCharToMultiByte.Call(systemLanguage, noBestFit, uintptr(unsafe.Pointer(&text[0])), uintptr(len(text)), 0, 0, 0, uintptr(unsafe.Pointer(&replaced)))
	// When the language of Windows is UTF-8, the check does not work and is not needed.
	return size == 0 || replaced == 0
}

// plainFolders are folders whose path does not depend on the name of the user.
func plainFolders() []string {
	return []string{os.Getenv("ProgramData"), os.Getenv("PUBLIC"), os.TempDir()}
}

// protect leaves the folder to the user, the system, and administrators.
func protect(dir string) error {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	system, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		return err
	}
	administrators, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return err
	}
	var entries []windows.EXPLICIT_ACCESS
	for _, sid := range []*windows.SID{user.User.Sid, system, administrators} {
		entries = append(entries, windows.EXPLICIT_ACCESS{AccessPermissions: windows.GENERIC_ALL, AccessMode: windows.GRANT_ACCESS,
			Inheritance: windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT, Trustee: windows.TRUSTEE{TrusteeForm: windows.TRUSTEE_IS_SID, TrusteeValue: windows.TrusteeValueFromSID(sid)}})
	}
	acl, err := windows.ACLFromEntries(entries, nil)
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil)
}

// lockFile holds a file that nobody else can open. Windows lets it go together
// with the program, however it ends.
func lockFile(name string) (func(), error) {
	path, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateFile(path, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		return nil, ErrRunning
	}
	if err != nil {
		return nil, err
	}
	return func() { _ = windows.CloseHandle(handle) }, nil
}

// Browse opens an address in the browser.
func Browse(address string) error {
	text, err := windows.UTF16PtrFromString(address)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, nil, text, nil, nil, windows.SW_SHOWNORMAL)
}
