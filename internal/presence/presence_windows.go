package presence

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

type windowsSource struct{}

func New() Source { return windowsSource{} }

type lastInputInfo struct {
	cbSize uint32
	dwTime uint32
}

var (
	user32              = windows.NewLazySystemDLL("user32.dll")
	procGetLastInputInfo = user32.NewProc("GetLastInputInfo")
	kernel32            = windows.NewLazySystemDLL("kernel32.dll")
	procGetTickCount    = kernel32.NewProc("GetTickCount")
)

func (windowsSource) IdleSeconds() (int, error) {
	var info lastInputInfo
	info.cbSize = uint32(unsafe.Sizeof(info))
	r, _, err := procGetLastInputInfo.Call(uintptr(unsafe.Pointer(&info)))
	if r == 0 {
		return 0, fmt.Errorf("GetLastInputInfo: %w", err)
	}
	tickR, _, _ := procGetTickCount.Call()
	tick := uint32(tickR)
	if tick < info.dwTime {
		// Tick wraps every 49.7 days; close enough on either side of wrap.
		return 0, nil
	}
	return int((tick - info.dwTime) / 1000), nil
}
