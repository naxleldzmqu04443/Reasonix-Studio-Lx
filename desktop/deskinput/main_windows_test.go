//go:build windows && amd64

package main

import (
	"testing"
	"unsafe"
)

func TestDesktopControls(t *testing.T) {
	if unsafe.Sizeof(input{}) != 40 {
		t.Fatal("incorrect Windows INPUT size")
	}
	old := inject
	defer func() { inject = old }()
	var events []input
	var target [2]int
	c := controller{area: event{Left: -1920, Width: 1920, Height: 1080}, virtual: event{Left: -1920, Top: -120, Width: 4480, Height: 1560}}
	inject = func(in input) bool {
		if in.Kind == 0 && in.D == 0xc001 {
			target = [2]int{c.virtual.Left + int(in.A)*c.virtual.Width/65536, c.virtual.Top + int(in.B)*c.virtual.Height/65536}
		} else {
			events = append(events, in)
		}
		return true
	}
	for _, e := range []event{{Op: "move", X: .5, Y: 1}, {Op: "key", Key: 17, Down: true}, {Op: "down", X: .5, Y: 1}, {Op: "release"}} {
		if !c.handle(e) {
			t.Fatal(e)
		}
	}
	if target != [2]int{-960, 1079} || len(events) != 4 || events[0].A != 17 || events[1].D != 2 || events[2].D != 4 || events[3].B != 2 {
		t.Fatal(events, target)
	}
	if c.handle(event{Op: "move", X: 2}) || c.handle(event{Op: "wheel", Steps: 21}) {
		t.Fatal("accepted invalid input")
	}
	events = nil
	if !c.handle(event{Op: "text", Text: "测试😀"}) || len(events) != 8 || events[0].B != 4 || events[1].B != 6 {
		t.Fatal(events)
	}
	if !c.handle(event{Op: "right"}) || events[8].D != 8 || events[9].D != 16 {
		t.Fatal(events)
	}
	if !c.handle(event{Op: "wheel", Steps: -1}) || int32(events[10].C) != -120 || events[10].D != 0x800 {
		t.Fatal(events)
	}
	for _, test := range []struct {
		op             string
		data, down, up uint32
	}{{"middle", 0, 0x20, 0x40}, {"back", 1, 0x80, 0x100}, {"forward", 2, 0x80, 0x100}} {
		events = nil
		if !c.handle(event{Op: test.op, X: 1, Y: 0}) || len(events) != 2 || target != [2]int{-1, 0} ||
			events[0] != (input{C: test.data, D: test.down}) || events[1] != (input{C: test.data, D: test.up}) {
			t.Fatal(test.op, events, target)
		}
	}
}

func TestHoverInput(t *testing.T) {
	old := inject
	defer func() { inject = old }()
	c := controller{area: event{Left: -1080, Top: -200, Width: 1080, Height: 1920}, virtual: event{Left: -1080, Top: -200, Width: 3000, Height: 1920}}
	for _, e := range []event{{Op: "move"}, {Op: "move", X: 1, Y: 1}, {Op: "move", X: .5, Y: .99}} {
		var got []input
		inject = func(in input) bool { got = append(got, in); return true }
		if !c.handle(e) || len(got) != 1 || got[0].D != 0xc001 || got[0].Kind != 0 || got[0].C != 0 || int(got[0].A)*3000/65536 != int(e.X*1079+.5) || int(got[0].B)*1920/65536 != int(e.Y*1919+.5) {
			t.Fatal(e, got)
		}
	}
	inject = func(input) bool { return false }
	if c.handle(event{Op: "move"}) {
		t.Fatal("input failure ignored")
	}
}

func TestIconAnchor(t *testing.T) {
	for _, v := range []struct {
		cur, size, lo, hi, want int32
		grab                    float64
	}{
		{400, 46, 0, 1920, 377, .5}, {300, 58, 0, 1920, 271, .5}, {230, 58, 0, 1920, 201, .5},
		{-800, 69, -1920, 0, -817, .25}, {-1919, 69, -1920, 0, -1920, .5}, {1915, 58, 0, 1920, 1862, .5},
		{1079, 58, 0, 1020, 962, .5},
	} {
		if got := anchoredPixel(v.cur, v.size, v.lo, v.hi, v.grab); got != v.want {
			t.Fatal(v, got)
		}
	}
}

func TestTextPaths(t *testing.T) {
	oldInject, oldVM := inject, virtualMachine
	defer func() { inject, virtualMachine = oldInject, oldVM }()
	var events []input
	inject = func(in input) bool { events = append(events, in); return true }
	c := controller{}

	// 普通窗口：整串走 KEYEVENTF_UNICODE
	virtualMachine = func() bool { return false }
	if !c.handle(event{Op: "text", Text: "a"}) || len(events) != 2 ||
		events[0] != (input{Kind: 1, A: 'a' << 16, B: 4}) || events[1] != (input{Kind: 1, A: 'a' << 16, B: 6}) {
		t.Fatal("unicode", events)
	}

	// 虚拟机窗口：ASCII 走真实按键，需要上挡的字母带着 Shift
	virtualMachine = func() bool { return true }
	events = nil
	if !c.handle(event{Op: "text", Text: "Ab"}) || len(events) != 6 {
		t.Fatal("keys", events)
	}
	want := []input{
		{Kind: 1, A: 0x10, B: 0}, {Kind: 1, A: 'A', B: 0}, {Kind: 1, A: 'A', B: 2}, {Kind: 1, A: 0x10, B: 2},
		{Kind: 1, A: 'B', B: 0}, {Kind: 1, A: 'B', B: 2},
	}
	for i := range want {
		if events[i] != want[i] {
			t.Fatal(i, events)
		}
	}

	// 虚拟机窗口里非 ASCII 还是退回 Unicode，别丢字
	events = nil
	if !c.handle(event{Op: "text", Text: "中"}) || len(events) != 2 ||
		events[0] != (input{Kind: 1, A: 0x4e2d << 16, B: 4}) || events[1] != (input{Kind: 1, A: 0x4e2d << 16, B: 6}) {
		t.Fatal("cjk", events)
	}
}
