package desktop

import (
	"crypto/sha256"
	_ "embed"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/edge"
	"github.com/wailsapp/go-webview2/webviewloader"
	"golang.org/x/sys/windows"

	"github.com/igor-zatochniy/seo-revenue-tracker/internal/local"
)

var (
	user32                   = windows.NewLazySystemDLL("user32.dll")
	allowSetForegroundWindow = user32.NewProc("AllowSetForegroundWindow")
	createWindowEx           = user32.NewProc("CreateWindowExW")
	defWindowProc            = user32.NewProc("DefWindowProcW")
	destroyWindow            = user32.NewProc("DestroyWindow")
	dispatchMessage          = user32.NewProc("DispatchMessageW")
	findWindow               = user32.NewProc("FindWindowW")
	getDpiForWindow          = user32.NewProc("GetDpiForWindow")
	getMessage               = user32.NewProc("GetMessageW")
	getSystemMetrics         = user32.NewProc("GetSystemMetrics")
	getWindowPlacement       = user32.NewProc("GetWindowPlacement")
	isIconic                 = user32.NewProc("IsIconic")
	loadCursor               = user32.NewProc("LoadCursorW")
	loadImage                = user32.NewProc("LoadImageW")
	postMessage              = user32.NewProc("PostMessageW")
	postQuitMessage          = user32.NewProc("PostQuitMessage")
	registerClassEx          = user32.NewProc("RegisterClassExW")
	setForegroundWindow      = user32.NewProc("SetForegroundWindow")
	setTimer                 = user32.NewProc("SetTimer")
	setWindowPlacement       = user32.NewProc("SetWindowPlacement")
	setWindowPos             = user32.NewProc("SetWindowPos")
	showWindow               = user32.NewProc("ShowWindow")
	systemParametersInfo     = user32.NewProc("SystemParametersInfoW")
	translateMessage         = user32.NewProc("TranslateMessage")
)

const (
	wmDestroy       = 0x0002
	wmMove          = 0x0003
	wmSize          = 0x0005
	wmSetFocus      = 0x0007
	wmClose         = 0x0010
	wmEndSession    = 0x0016
	wmSettingChange = 0x001A
	wmGetMinMaxInfo = 0x0024
	wmTimer         = 0x0113
	wmDPIChanged    = 0x02E0
	wmShowAgain     = 0x8001 // our own: a second start asks to show the window

	wsOverlappedWindow = 0x00CF0000
	cwUseDefault       = 0x80000000
	swShowMaximized    = 3
	swShow             = 5
	swRestore          = 9

	minWidth, minHeight         = 420, 560
	defaultWidth, defaultHeight = 1440, 940
	tickMilliseconds            = 250
)

type rectangle struct{ Left, Top, Right, Bottom int32 }

type windowPlacement struct {
	Length, Flags, Show uint32
	Minimized           [2]int32
	Maximized           [2]int32
	Normal              rectangle
}

type windowClassEx struct {
	Size, Style             uint32
	Procedure               uintptr
	ClassExtra, WindowExtra int32
	Instance, Icon, Cursor  uintptr
	Background              uintptr
	MenuName, ClassName     *uint16
	SmallIcon               uintptr
}

type windowMessage struct {
	Window         uintptr
	Message        uint32
	WParam, LParam uintptr
	Time           uint32
	Point          [2]int32
}

//go:embed window.js
var pageScript string

// window is a frame of Windows in which WebView2 shows the pages. All methods
// run in the thread that made the window.
type window struct {
	program  *program
	handle   uintptr
	view     *edge.Chromium
	embedded bool // WebView2 is in the window already
	closing  bool // the person closed the window while it was being made
	failure  error
	tasks    chan func() // what waits for the thread of the window
	look     theme
}

// theWindow is for the window procedure: Windows calls it without a context.
var theWindow *window

func (p *program) showWindow() error {
	if version, err := webviewloader.GetAvailableCoreWebView2BrowserVersionString(""); err != nil || version == "" {
		slog.Warn("There is no WebView2, so the program opens in the browser", "error", err)
		return p.showInBrowser()
	}
	w := &window{program: p, tasks: make(chan func(), 16)}
	theWindow = w
	if err := w.create(); err != nil {
		slog.Error("There is no window, so the program opens in the browser", "error", err)
		return p.showInBrowser()
	}
	w.embed()
	for {
		var m windowMessage
		if more, _, _ := getMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0); int32(more) <= 0 {
			return w.failure
		}
		_, _, _ = translateMessage.Call(uintptr(unsafe.Pointer(&m)))
		_, _, _ = dispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func (w *window) create() error {
	var instance windows.Handle
	if err := windows.GetModuleHandleEx(0, nil, &instance); err != nil {
		return err
	}
	name, err := windows.UTF16PtrFromString(windowClass(w.program.home.Dir))
	if err != nil {
		return err
	}
	title, _ := windows.UTF16PtrFromString(w.program.title())
	icon := func(metric uintptr) uintptr {
		size, _, _ := getSystemMetrics.Call(metric)
		handle, _, _ := loadImage.Call(uintptr(instance), 1, 1, size, size, 0) // the first icon of the program, IMAGE_ICON
		return handle
	}
	cursor, _, _ := loadCursor.Call(0, 32512) // IDC_ARROW
	class := windowClassEx{Procedure: windows.NewCallback(windowProcedure), Instance: uintptr(instance), Icon: icon(11), SmallIcon: icon(49),
		Cursor: cursor, ClassName: name}
	class.Size = uint32(unsafe.Sizeof(class))
	if atom, _, err := registerClassEx.Call(uintptr(unsafe.Pointer(&class))); atom == 0 {
		return err
	}
	handle, _, err := createWindowEx.Call(0, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(title)), wsOverlappedWindow,
		cwUseDefault, cwUseDefault, cwUseDefault, cwUseDefault, 0, 0, uintptr(instance), 0)
	if handle == 0 {
		return err
	}
	w.handle = handle
	w.dress(systemTheme())
	w.place()
	_, _, _ = setForegroundWindow.Call(handle)
	_, _, _ = setTimer.Call(handle, 1, tickMilliseconds, 0)
	return nil
}

func (w *window) scale(pixels int32) int32 {
	dpi, _, _ := getDpiForWindow.Call(w.handle)
	return pixels * int32(max(dpi, 96)) / 96
}

// place puts the window where it was left. If it is off the screen now, for
// example without the second monitor, Windows brings it back.
func (w *window) place() {
	placement := windowPlacement{Show: windows.SW_SHOWNORMAL}
	if saved := w.program.home.Settings().Window; saved != nil {
		placement.Normal = rectangle{saved.Left, saved.Top, saved.Right, saved.Bottom}
		if saved.Maximized {
			placement.Show = swShowMaximized
		}
	} else {
		var area rectangle
		_, _, _ = systemParametersInfo.Call(0x30, 0, uintptr(unsafe.Pointer(&area)), 0) // SPI_GETWORKAREA
		width, height := min(w.scale(defaultWidth), (area.Right-area.Left)*95/100), min(w.scale(defaultHeight), (area.Bottom-area.Top)*95/100)
		left, top := (area.Right-area.Left-width)/2, (area.Bottom-area.Top-height)/2
		placement.Normal = rectangle{left, top, left + width, top + height}
	}
	placement.Length = uint32(unsafe.Sizeof(placement))
	_, _, _ = setWindowPlacement.Call(w.handle, uintptr(unsafe.Pointer(&placement)))
}

func (w *window) remember() {
	placement := windowPlacement{}
	placement.Length = uint32(unsafe.Sizeof(placement))
	if ok, _, _ := getWindowPlacement.Call(w.handle, uintptr(unsafe.Pointer(&placement))); ok == 0 {
		return
	}
	at := placement.Normal
	if err := w.program.home.Change(func(s *local.Settings) {
		s.Window = &local.Placement{Left: at.Left, Top: at.Top, Right: at.Right, Bottom: at.Bottom, Maximized: placement.Show == swShowMaximized}
	}); err != nil {
		slog.Warn("Remember the window", "error", err)
	}
}

func (w *window) embed() {
	w.view = edge.NewChromium()
	w.view.DataPath = w.program.home.Path("window")
	w.view.SetErrorCallback(w.trouble)
	w.view.MessageCallback = func(text string, _ *edge.ICoreWebView2, _ *edge.ICoreWebView2WebMessageReceivedEventArgs) {
		w.hear(text)
	}
	w.view.ProcessFailedCallback = func(_ *edge.ICoreWebView2, args *edge.ICoreWebView2ProcessFailedEventArgs) {
		kind, _ := args.GetProcessFailedKind()
		slog.Warn("A process of WebView2 has ended", "kind", kind)
		switch kind {
		case edge.COREWEBVIEW2_PROCESS_FAILED_KIND_RENDER_PROCESS_EXITED:
			w.view.Navigate(w.program.address)
		case edge.COREWEBVIEW2_PROCESS_FAILED_KIND_BROWSER_PROCESS_EXITED:
			w.failure = errors.New(say("The window has closed by itself.", "Вікно програми закрилося саме."))
			_, _, _ = destroyWindow.Call(w.handle)
		}
	}
	w.view.Embed(w.handle)
	w.embedded = true
	w.dress(w.look)
	if controller := w.view.GetController().GetICoreWebView2Controller3(); controller != nil {
		// Otherwise the page would stay small on a monitor with another scale.
		_ = controller.PutShouldDetectMonitorScaleChanges(true)
	}
	if settings, err := w.view.GetSettings(); err == nil {
		_ = settings.PutAreDevToolsEnabled(false)
		_ = settings.PutIsStatusBarEnabled(false)
	}
	w.view.Init(pageScript)
	w.view.Resize()
	w.view.Navigate(w.program.address)
	w.view.Focus()
	slog.Info("The window is open")
	if w.closing {
		w.close()
	}
}

// trouble is called by the library of WebView2, which ends the process after
// that. So the database stops here. If there was no window yet, the person can
// still work in the browser.
func (w *window) trouble(err error) {
	slog.Error("WebView2", "error", err)
	code := 1
	if !w.embedded {
		_, _, _ = showWindow.Call(w.handle, windows.SW_HIDE)
		if w.failure = w.program.showInBrowser(); w.failure == nil {
			code = 0
		}
	}
	w.program.finish()
	if w.failure != nil {
		showError(w.program.explain(w.failure))
	}
	os.Exit(code)
}

func windowProcedure(handle, kind, wParam, lParam uintptr) uintptr {
	if w := theWindow; w != nil && w.handle == handle && w.receive(kind, wParam, lParam) {
		return 0
	}
	result, _, _ := defWindowProc.Call(handle, kind, wParam, lParam)
	return result
}

// receive says whether Windows has nothing more to do with the message.
func (w *window) receive(kind, wParam, lParam uintptr) bool {
	switch kind {
	case wmSize:
		if w.embedded {
			w.view.Resize()
		}
	case wmMove:
		if w.embedded {
			_ = w.view.NotifyParentWindowPositionChanged()
		}
	case wmSetFocus:
		if w.embedded {
			w.view.Focus()
		}
	case wmSettingChange:
		if look := systemTheme(); look != w.look {
			w.dress(look)
		}
		return false
	case wmGetMinMaxInfo:
		// The fourth point of MINMAXINFO is the smallest size of the window.
		limits := *(**[5][2]int32)(unsafe.Pointer(&lParam))
		limits[3] = [2]int32{w.scale(minWidth), w.scale(minHeight)}
	case wmDPIChanged:
		area := *(**rectangle)(unsafe.Pointer(&lParam))
		_, _, _ = setWindowPos.Call(w.handle, 0, uintptr(area.Left), uintptr(area.Top), uintptr(area.Right-area.Left), uintptr(area.Bottom-area.Top), 0x14) // keep the order, do not activate
	case wmTimer:
		w.tick()
	case wmShowAgain:
		w.showAgain()
	case wmClose:
		w.close()
	case wmEndSession:
		if wParam != 0 {
			w.program.finish()
		}
	case wmDestroy:
		_, _, _ = postQuitMessage.Call(0)
	default:
		return false
	}
	return true
}

// tick closes the window if the program has stopped, and does what waits.
func (w *window) tick() {
	select {
	case w.failure = <-w.program.failed:
		_, _, _ = destroyWindow.Call(w.handle)
	case task := <-w.tasks:
		task()
	default:
	}
}

// hear does what window.js asks for. WebView2 must not wait for other windows,
// so the browser opens a moment later.
func (w *window) hear(text string) {
	address, ok := strings.CutPrefix(text, "open ")
	if !ok || !strings.HasPrefix(address, "https://") && !strings.HasPrefix(address, "http://") {
		return
	}
	select {
	case w.tasks <- func() { openFile(address) }:
	default:
	}
}

func (w *window) close() {
	if !w.embedded {
		w.closing = true
		return
	}
	w.remember()
	_, _, _ = destroyWindow.Call(w.handle)
}

func (w *window) showAgain() {
	how := uintptr(swShow)
	if minimized, _, _ := isIconic.Call(w.handle); minimized != 0 {
		how = swRestore
	}
	_, _, _ = showWindow.Call(w.handle, how)
	_, _, _ = setForegroundWindow.Call(w.handle)
}

// showInBrowser is for Windows without WebView2: a message stands for the window.
func (p *program) showInBrowser() error {
	openFile(p.address)
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		message(0, say("SEO Revenue Tracker is open in your browser.\n\nWhen you have finished, press OK, and the program will close.",
			"SEO Revenue Tracker відкрито у вашому браузері.\n\nКоли закінчите роботу, натисніть OK, і програма закриється."), windows.MB_ICONINFORMATION)
	}()
	select {
	case <-closed:
		return nil
	case err := <-p.failed:
		return err
	}
}

// windowClass is the name by which a second start finds the window of the
// program with the same data folder.
func windowClass(dir string) string {
	return fmt.Sprintf("SEORevenueTracker-%x", sha256.Sum256([]byte(strings.ToLower(filepath.Clean(dir)))))[:34]
}

func send(dir string, kind uintptr) bool {
	class, _ := windows.UTF16PtrFromString(windowClass(dir))
	handle, _, _ := findWindow.Call(uintptr(unsafe.Pointer(class)), 0)
	if handle == 0 {
		return false
	}
	// Only a process that the person has just started may bring a window to the
	// front, so it shares this right.
	var owner uint32
	if _, err := windows.GetWindowThreadProcessId(windows.HWND(handle), &owner); err == nil {
		_, _, _ = allowSetForegroundWindow.Call(uintptr(owner))
	}
	posted, _, _ := postMessage.Call(handle, kind, 0, 0)
	return posted != 0
}
