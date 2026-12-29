package desktop

import (
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	gdi32                 = windows.NewLazySystemDLL("gdi32.dll")
	createSolidBrush      = gdi32.NewProc("CreateSolidBrush")
	deleteObject          = gdi32.NewProc("DeleteObject")
	setClassLongPtr       = user32.NewProc("SetClassLongPtrW")
	dwmSetWindowAttribute = windows.NewLazySystemDLL("dwmapi.dll").NewProc("DwmSetWindowAttribute")
)

const (
	dwmDarkMode     = 20
	dwmCaptionColor = 35 // since Windows 11; Windows 10 keeps its usual frame
	dwmTextColor    = 36
)

type color struct{ R, G, B uint8 }

// ref writes a color as Windows reads it: 0x00BBGGRR.
func (c color) ref() uint32 { return uint32(c.R) | uint32(c.G)<<8 | uint32(c.B)<<16 }

// theme is the color of the frame and of the window under the page. They are
// the ones of tracker.css, so the frame continues the page and nothing flashes
// at the start.
type theme struct {
	dark             bool
	background, text color
}

var (
	darkTheme  = theme{true, color{0x0A, 0x12, 0x14}, color{0x9D, 0xB0, 0xAC}}
	lightTheme = theme{false, color{0xF1, 0xF5, 0xF2}, color{0x4C, 0x62, 0x5E}}
)

// systemTheme is the choice in the settings of Windows. WebView2 follows it, too.
func systemTheme() theme {
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return lightTheme
	}
	defer key.Close()
	if light, _, err := key.GetIntegerValue("AppsUseLightTheme"); err == nil && light == 0 {
		return darkTheme
	}
	return lightTheme
}

// dress paints the frame and the window under the page. It runs again when the
// person changes the theme.
func (w *window) dress(look theme) {
	w.look = look
	set := func(attribute uintptr, value uint32) {
		_, _, _ = dwmSetWindowAttribute.Call(w.handle, attribute, uintptr(unsafe.Pointer(&value)), unsafe.Sizeof(value))
	}
	dark := uint32(0)
	if look.dark {
		dark = 1
	}
	set(dwmDarkMode, dark)
	set(dwmCaptionColor, look.background.ref())
	set(dwmTextColor, look.text.ref())
	brush, _, _ := createSolidBrush.Call(uintptr(look.background.ref()))
	const classBackground = ^uintptr(9) // GCLP_HBRBACKGROUND = -10
	if old, _, _ := setClassLongPtr.Call(w.handle, classBackground, brush); old != 0 {
		_, _, _ = deleteObject.Call(old)
	}
	if w.embedded {
		w.view.SetBackgroundColour(look.background.R, look.background.G, look.background.B, 0xFF)
	}
}
