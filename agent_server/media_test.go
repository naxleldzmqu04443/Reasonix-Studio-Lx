package main

import (
	"bytes"
	"net"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/pion/turn/v5"
)

func TestSavedPortsAndProxy(t *testing.T) {
	db, _, _, err := initDB(filepath.Join(t.TempDir(), "agent.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	load := func(args ...string) options {
		t.Helper()
		o, flags, e := parseOptions(args)
		if e != nil {
			t.Fatal(e)
		}
		if e = o.load(db, flags); e != nil {
			t.Fatal(e)
		}
		return o
	}
	a := load("-public", "203.0.113.21:7488")
	if a.RelayBind != "0.0.0.0" || load("-bind", "127.0.0.1").RelayBind != "127.0.0.1" {
		t.Fatal("relay must follow bind for old configurations")
	}
	if a.Port != 7488 || a.Bind != "0.0.0.0" || a.TurnPort != 3478 {
		t.Fatal(a)
	}
	if _, err = db.Exec("UPDATE network SET config=? WHERE id=1", `{"Bind":"127.0.0.1","Port":7488,"Public":"203.0.113.21:7488","TurnPort":3478,"Range":"49160-49259"}`); err != nil {
		t.Fatal(err)
	}
	if b := load(); b.TurnBind != "127.0.0.1" || b.RelayBind != "127.0.0.1" {
		t.Fatal("legacy settings changed local listeners", b)
	}
	if b := load("-bind", "127.0.0.2", "-port", "7432", "-turn-port", "3479", "-relay-range", "43000-43009"); b.Bind != b.TurnBind || b.Bind != b.RelayBind || b.Port != 7432 || b.TurnPort != 3479 {
		t.Fatal("legacy flags", b)
	}
	a = load("-public", "waf.example.com:443", "-port", "127.0.0.1:7458", "-turn-port", "127.0.0.1:4532", "-turn-public", "203.0.113.21:6000", "-relay-range", "0.0.0.0:45000-45100")
	if o := load(); o.settings != a.settings || o.RelayBind != "0.0.0.0" || o.Bind != "127.0.0.1" || o.TurnBind != o.Bind || o.Port != 7458 || o.TurnPort != 4532 || o.Range != "45000-45100" {
		t.Fatalf("restart %+v", o)
	}
	if b := load("-relay-range", "127.0.0.2:44000-45000"); b.RelayBind != "127.0.0.2" || load().RelayBind != "0.0.0.0" {
		t.Fatal("temporary relay override affected stored settings")
	}
	if b := load("-turn-port", "127.0.0.2:3479"); b.Bind != a.Bind || b.RelayBind != a.RelayBind || b.TurnBind != "127.0.0.2" {
		t.Fatal("independent TURN listener", b)
	}
	if b := load("-public", "waf.example.com:27388"); b.Port != a.Port || b.TurnPort != a.TurnPort {
		t.Fatal("changing the advertised address changed local ports", b)
	}
	a = load()
	ip, port, e := a.mediaAddress()
	if e != nil || ip.String() != "203.0.113.21" || port != 6000 {
		t.Fatal(ip, port, e)
	}
	if b := load("-listen", ":8800"); b.Bind != "0.0.0.0" || b.Port != 8800 || b.Public != a.Public {
		t.Fatal(b)
	}
	if b := load("-turn-port", "0"); b.TurnPort != 0 {
		t.Fatal(b)
	}
	for _, args := range [][]string{
		{"-port", "8100"}, {"-turn-port", "3479"}, {"-relay-range", "45000-45100"},
		{"-port", "127.0.0.1:4532"}, {"-port", "127.0.0.1:65536"},
		{"-relay-range", "0.0.0.0:5555-2"}, {"-relay-range", "0.0.0.0:4532-4600"},
		{"-turn-public", "http://bad"}, {"-public", "0.0.0.0"}, {"-bind", "example.com"},
		{"-relay-range", "example.org:2000-4567"}, {"-port", ":7488"}, {"-turn-port", "127.0.0.1:"},
		{"-turn-port", "example.com:23478"}, {"-listen", ":7458", "-port", "7544"},
	} {
		b, flags, e := parseOptions(args)
		if e == nil && b.load(db, flags) == nil {
			t.Fatalf("accepted %q", args)
		}
	}
}

func TestTURNListenerBinding(t *testing.T) {
	// A wildcard UDP listener would conflict with the other loopback address.
	other, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 2)})
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	port := other.LocalAddr().(*net.UDPAddr).Port
	o := options{settings: settings{
		TurnBind: "127.0.0.1", TurnPort: port, TurnPublic: "203.0.113.21:23478",
		RelayBind: "0.0.0.0", Range: "20000-20099",
	}}
	m, err := startMedia(o)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	addr := net.JoinHostPort(o.TurnBind, strconv.Itoa(port))
	if l, e := net.Listen("tcp4", addr); e == nil {
		l.Close()
		t.Fatalf("missing TCP listener on %s", addr)
	}
	if l, e := net.ListenPacket("udp4", addr); e == nil {
		l.Close()
		t.Fatalf("missing UDP listener on %s", addr)
	}
	ice, revoke := m.issue()
	defer revoke()
	c, _, err := m.AllocatePacketConn(turn.AllocateListenerConfig{Network: "udp4", UserID: ice[1].Username})
	if err != nil {
		t.Fatal(err)
	}
	if !c.LocalAddr().(*net.UDPAddr).IP.IsUnspecified() {
		t.Fatalf("relay unexpectedly bound to %v", c.LocalAddr())
	}
}

func TestMediaIsolationAndNAT(t *testing.T) {
	m := &mediaServer{lo: 45000, hi: 45100, bind: net.IPv4(127, 0, 0, 1), public: net.IPv4(203, 0, 113, 9), local: net.IPv4(127, 0, 0, 1),
		endpoint: "203.0.113.9:3478", users: map[string][]byte{}, sockets: map[int]*relaySocket{}}
	list, revoke := m.issue()
	other, drop := m.issue()
	defer drop()
	user := list[1].Username
	a := &turn.RequestAttributes{Username: user, Realm: realm}
	_, key, ok := m.auth(a)
	if !ok || !bytes.Equal(key, turn.GenerateAuthKey(user, realm, list[1].Credential)) {
		t.Fatal("auth")
	}
	if len(list) != 2 || len(list[1].URLs) != 2 || list[0].URLs[0] != "stun:203.0.113.9:3478" {
		t.Fatal("ICE endpoints")
	}
	if _, _, ok = m.auth(&turn.RequestAttributes{Username: user, Realm: "bad"}); ok {
		t.Fatal("bad realm")
	}
	for _, ip := range []string{"127.0.0.1", "10.2.3.4", "192.168.1.1", "169.254.169.254", "100.64.0.1", "0.0.0.0", "224.0.0.1", "::1"} {
		if m.allow(nil, net.ParseIP(ip)) {
			t.Fatalf("private peer %s", ip)
		}
	}
	allocate := func(id string) (net.PacketConn, net.Addr) {
		conn, addr, e := m.AllocatePacketConn(turn.AllocateListenerConfig{Network: "udp4", UserID: id})
		if e != nil {
			t.Fatal(e)
		}
		return conn, addr
	}
	x, xa := allocate(user)
	y, ya := allocate(user)
	z, za := allocate(other[1].Username)
	if _, e := x.WriteTo([]byte("hello"), ya); e != nil {
		t.Fatal(e)
	}
	buf := make([]byte, 16)
	y.SetReadDeadline(time.Now().Add(time.Second))
	n, from, e := y.ReadFrom(buf)
	if e != nil || from.String() != xa.String() || string(buf[:n]) != "hello" {
		t.Fatal(from, e)
	}
	_, _ = x.WriteTo([]byte("wrong room"), za)
	z.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
	if _, _, e = z.ReadFrom(buf); e == nil {
		t.Fatal("cross-room packet")
	}
	revoke()
	if _, _, ok = m.auth(a); ok || len(m.sockets) != 1 {
		t.Fatal("stale session")
	}
	if _, _, e = m.AllocatePacketConn(turn.AllocateListenerConfig{Network: "udp4", UserID: user}); e == nil {
		t.Fatal("expired session allocated")
	}
}
