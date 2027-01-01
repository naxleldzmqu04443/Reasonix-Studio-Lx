//go:build windows && amd64

package main

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

var user = syscall.NewLazyDLL("user32.dll")
var sendInput = user.NewProc("SendInput")
var metrics = user.NewProc("GetSystemMetrics")
var getPoint = user.NewProc("GetCursorPos")
var vkKeyScan = user.NewProc("VkKeyScanW")
var kernel32 = syscall.NewLazyDLL("kernel32.dll")
var getForegroundWindow = user.NewProc("GetForegroundWindow")
var windowThreadProcess = user.NewProc("GetWindowThreadProcessId")
var openProcess = kernel32.NewProc("OpenProcess")
var processImageName = kernel32.NewProc("QueryFullProcessImageNameW")
var closeHandle = kernel32.NewProc("CloseHandle")

// INPUT's union begins at offset 8 on Windows x64.
type input struct{ Kind, Pad, A, B, C, D, E, F, G, H uint32 }
type event struct {
	Op                       string
	Icon                     uintptr
	localIcon                bool
	Key                      int
	Down                     bool
	X, Y                     float64
	Steps                    int
	Text                     string
	Left, Top, Width, Height int
}
type controller struct {
	area    event
	virtual event
	held    [256]bool
	drag    bool
}

var inject = func(in input) bool {
	n, _, _ := sendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
	return n == 1
}

func (c *controller) key(k int, down bool) bool {
	if k < 8 || k > 222 {
		return false
	}
	var flags uint32
	if !down {
		if !c.held[k] {
			return true
		}
		flags = 2
	}
	if (k >= 33 && k <= 46) || k == 91 {
		flags |= 1
	}
	if !inject(input{Kind: 1, A: uint32(k), B: flags}) {
		return false
	}
	c.held[k] = down
	return true
}
func (c *controller) left(down bool) bool {
	flags := uint32(4)
	if down {
		flags = 2
	}
	if !inject(input{D: flags}) {
		return false
	}
	c.drag = down
	return true
}
func (c *controller) release() {
	if c.drag {
		c.left(false)
	}
	for k := range c.held {
		if c.held[k] {
			c.key(k, false)
		}
	}
}

// vmForeground reports whether the foreground window is a virtual machine
// console (VMware Workstation and friends). Their keyboard filter only
// forwards hardware key presses, so KEYEVENTF_UNICODE text lands as garbage.
// virtualMachine is swappable so tests can exercise both text paths.
var virtualMachine = vmForeground

func vmForeground() bool {
	h, _, _ := getForegroundWindow.Call()
	if h == 0 {
		return false
	}
	var pid uint32
	windowThreadProcess.Call(h, uintptr(unsafe.Pointer(&pid)))
	if pid == 0 {
		return false
	}
	const queryLimited = 0x1000
	ph, _, _ := openProcess.Call(queryLimited, 0, uintptr(pid))
	if ph == 0 {
		return false
	}
	defer closeHandle.Call(ph)
	buf := make([]uint16, 260)
	n := uint32(len(buf))
	if ok, _, _ := processImageName.Call(ph, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n))); ok == 0 {
		return false
	}
	name := strings.ToLower(filepath.Base(syscall.UTF16ToString(buf[:n])))
	return strings.HasPrefix(name, "vmware") || name == "vmplayer.exe" || strings.Contains(name, "virtualbox") || name == "vmconnect.exe"
}

func (c *controller) typeTextUnicode(s string) bool {
	for _, u := range utf16.Encode([]rune(s)) {
		if !inject(input{Kind: 1, A: uint32(u) << 16, B: 4}) || !inject(input{Kind: 1, A: uint32(u) << 16, B: 6}) {
			return false
		}
	}
	return true
}

// typeTextKeys types each character through its real key so the VM forwards
// it; characters with no key on the layout (中文等) stay on the Unicode path.
func (c *controller) typeTextKeys(s string) bool {
	for _, r := range s {
		if r < 0x80 && c.typeASCII(byte(r)) {
			continue
		}
		if !c.typeTextUnicode(string(r)) {
			return false
		}
	}
	return true
}

func (c *controller) typeASCII(b byte) bool {
	v, _, _ := vkKeyScan.Call(uintptr(b))
	if int16(v) == -1 {
		return false
	}
	vk, mods := int(v&0xff), int(v>>8)
	if mods&^1 != 0 {
		return false
	}
	const shift = 0x10
	if mods == 1 {
		if !c.key(shift, true) {
			return false
		}
		// VMware 的键盘过滤驱动跟不上同一瞬间的按下：修饰键先落下再按字键。
		time.Sleep(30 * time.Millisecond)
	}
	ok := c.key(vk, true) && c.key(vk, false)
	if mods == 1 {
		time.Sleep(10 * time.Millisecond)
		c.key(shift, false)
		// 松开 Shift 后也要留一点时间，VMware 下一个字才不会顶着上挡键打出来。
		time.Sleep(30 * time.Millisecond)
	}
	return ok
}

func (c *controller) place(e event) bool {
	a := c.area
	if e.X < 0 || e.X > 1 || e.Y < 0 || e.Y > 1 || a.Width <= 0 || a.Height <= 0 {
		return false
	}
	x, y := a.Left+int(e.X*float64(a.Width-1)+.5), a.Top+int(e.Y*float64(a.Height-1)+.5)
	return c.absoluteMove(x, y)
}

// Center the 16-bit absolute coordinate inside the physical pixel. SetCursorPos
// alone can leave the Windows taskbar unaware of pointer activity.
func (c *controller) absoluteMove(x, y int) bool {
	v := c.virtual
	x -= v.Left
	y -= v.Top
	if x < 0 || x >= v.Width || y < 0 || y >= v.Height {
		return false
	}
	pixel := func(p, n int) uint32 { return uint32((p*65536 + 32768) / n) }
	const move, virtualDesk, absolute = 0x0001, 0x4000, 0x8000
	return inject(input{A: pixel(x, v.Width), B: pixel(y, v.Height), D: move | absolute | virtualDesk})
}

func virtualScreen() event {
	metric := func(id uintptr) int { v, _, _ := metrics.Call(id); return int(int32(v)) }
	return event{Left: metric(76), Top: metric(77), Width: metric(78), Height: metric(79)}
}
func (c *controller) handle(e event) bool {
	if e.localIcon {
		moveIcon(c.area.Icon, e.X, e.Y)
		return true
	}
	switch e.Op {
	case "ping":
		return true
	case "release":
		c.release()
		return true
	case "key":
		return c.key(e.Key, e.Down)
	case "text":
		if len(e.Text) > 8192 {
			return false
		}
		if virtualMachine() {
			return c.typeTextKeys(e.Text)
		}
		return c.typeTextUnicode(e.Text)
	case "move":
		return c.place(e)
	case "left":
		return c.place(e) && c.left(true) && c.left(false)
	case "right":
		return c.place(e) && inject(input{D: 8}) && inject(input{D: 16})
	case "middle":
		return c.place(e) && inject(input{D: 0x20}) && inject(input{D: 0x40})
	case "back", "forward":
		button := uint32(1)
		if e.Op == "forward" {
			button = 2
		}
		return c.place(e) && inject(input{C: button, D: 0x80}) && inject(input{C: button, D: 0x100})
	case "down":
		return c.place(e) && c.left(true)
	case "up":
		return c.place(e) && c.left(false)
	case "wheel":
		return e.Steps >= -20 && e.Steps <= 20 && c.place(e) && inject(input{C: uint32(e.Steps * 120), D: 0x800})
	}
	return false
}
func main() {
	runtime.LockOSThread()
	user.NewProc("SetProcessDPIAware").Call()
	user.NewProc("SetThreadDpiAwarenessContext").Call(^uintptr(3))
	c := controller{virtual: virtualScreen()}
	defer c.release()
	lines := bufio.NewScanner(os.Stdin)
	if !lines.Scan() || json.Unmarshal(lines.Bytes(), &c.area) != nil || c.area.Op != "area" || c.area.Width < 1 || c.area.Height < 1 {
		return
	}
	events := make(chan event, 32)
	go func() {
		defer close(events)
		for lines.Scan() {
			var e event
			line := lines.Bytes()
			// Only the local overlay emits @ frames. Remote input is always a JSON object.
			if len(line) > 0 && line[0] == '@' {
				e.localIcon = true
				line = line[1:]
			}
			if json.Unmarshal(line, &e) != nil {
				return
			}
			events <- e
		}
	}()
	enc := json.NewEncoder(os.Stdout)
	type point struct{ X, Y int32 }
	var last point
	tick := time.NewTicker(time.Second / 45)
	defer tick.Stop()
	lastSeen, reported := time.Now(), time.Time{}
	for {
		select {
		case e, ok := <-events:
			if !ok || !c.handle(e) {
				return
			}
			lastSeen = time.Now()
		case now := <-tick.C:
			if now.Sub(lastSeen) > 6*time.Second {
				return
			}
			var pt point
			ok, _, _ := getPoint.Call(uintptr(unsafe.Pointer(&pt)))
			if ok == 0 {
				return
			}
			if pt != last || now.Sub(reported) > time.Second {
				last, reported = pt, now
				p := [2]float64{float64(int(pt.X)-c.area.Left) / float64(c.area.Width-1), float64(int(pt.Y)-c.area.Top) / float64(c.area.Height-1)}
				if enc.Encode(p) != nil {
					return
				}
			}
		}
	}
}
