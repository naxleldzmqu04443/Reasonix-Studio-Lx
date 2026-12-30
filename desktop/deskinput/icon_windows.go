//go:build windows && amd64

package main

import (
	"os"
	"unsafe"
)

var (
	parentPID      = os.Getppid()
	windowRect     = user.NewProc("GetWindowRect")
	windowOwner    = user.NewProc("GetWindowThreadProcessId")
	monitorAt      = user.NewProc("MonitorFromPoint")
	monitorInfo    = user.NewProc("GetMonitorInfoW")
	positionWindow = user.NewProc("SetWindowPos")
)

type rect struct{ left, top, right, bottom int32 }
type monitor struct {
	size         uint32
	bounds, work rect
	flags        uint32
}

func anchoredPixel(cursor, size, lo, hi int32, fraction float64) int32 {
	return max(lo, min(cursor-int32(float64(size)*fraction+.5), hi-size))
}

// Keep the original grab point in the same physical coordinate space as
// the cursor. Only the parent supplies the overlay handle on startup.
func moveIcon(hwnd uintptr, x, y float64) {
	if hwnd == 0 || x < 0 || x > 1 || y < 0 || y > 1 {
		return
	}
	var owner uint32
	windowOwner.Call(hwnd, uintptr(unsafe.Pointer(&owner)))
	if owner == 0 || int(owner) != parentPID {
		return
	}
	var box rect
	if ok, _, _ := windowRect.Call(hwnd, uintptr(unsafe.Pointer(&box))); ok == 0 {
		return
	}
	w, h := box.right-box.left, box.bottom-box.top
	if w <= 0 || h <= 0 || w > 2*h {
		return
	}
	var pt struct{ x, y int32 }
	if ok, _, _ := getPoint.Call(uintptr(unsafe.Pointer(&pt))); ok == 0 {
		return
	}
	packed := uintptr(uint32(pt.x)) | uintptr(uint32(pt.y))<<32
	mon, _, _ := monitorAt.Call(packed, 2)
	var info monitor
	info.size = uint32(unsafe.Sizeof(info))
	if ok, _, _ := monitorInfo.Call(mon, uintptr(unsafe.Pointer(&info))); ok == 0 {
		return
	}
	b := info.work
	left := anchoredPixel(pt.x, w, b.left, b.right, x)
	top := anchoredPixel(pt.y, h, b.top, b.bottom, y)
	if left == box.left && top == box.top {
		return
	}
	const noSizeNoZOrderNoActivate = 0x1 | 0x4 | 0x10
	positionWindow.Call(hwnd, 0, uintptr(left), uintptr(top), 0, 0, noSizeNoZOrderNoActivate)
}
