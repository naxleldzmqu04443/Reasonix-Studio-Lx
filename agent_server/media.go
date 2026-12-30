package main

import (
	"errors"
	"fmt"
	"log"
	"math/rand/v2"
	"net"
	"net/netip"
	"strconv"
	"sync"
	"time"

	"github.com/pion/turn/v5"
)

const realm = "reasonix"

type mediaServer struct {
	*turn.Server
	bind, public, local net.IP
	endpoint            string
	lo, hi              int
	mu                  sync.RWMutex
	users               map[string][]byte
	sockets             map[int]*relaySocket
}
type relaySocket struct {
	*net.UDPConn
	owner *mediaServer
	user  string
	port  int
}
type iceServer struct {
	URLs       []string `json:"urls"`
	Username   string   `json:"username,omitempty"`
	Credential string   `json:"credential,omitempty"`
}

func (m *mediaServer) issue() ([]iceServer, func()) {
	user, password := token(), token()
	m.mu.Lock()
	m.users[user] = turn.GenerateAuthKey(user, realm, password)
	m.mu.Unlock()
	return []iceServer{
			{URLs: []string{"stun:" + m.endpoint}},
			{URLs: []string{"turn:" + m.endpoint + "?transport=udp", "turn:" + m.endpoint + "?transport=tcp"}, Username: user, Credential: password},
		}, func() {
			m.mu.Lock()
			delete(m.users, user)
			var owned []*relaySocket
			for _, s := range m.sockets {
				if s.user == user {
					owned = append(owned, s)
				}
			}
			m.mu.Unlock()
			for _, s := range owned {
				_ = s.Close()
			}
		}
}
func (m *mediaServer) auth(r *turn.RequestAttributes) (string, []byte, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	key, ok := m.users[r.Username]
	return r.Username, key, ok && r.Realm == realm
}

var blocked = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("240.0.0.0/4"),
}

func publicPeer(ip net.IP) bool {
	if ip.To4() == nil || !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}
	addr, _ := netip.AddrFromSlice(ip.To4())
	for _, p := range blocked {
		if p.Contains(addr) {
			return false
		}
	}
	return true
}
func (m *mediaServer) allow(_ net.Addr, ip net.IP) bool { return ip.Equal(m.public) || publicPeer(ip) }
func (m *mediaServer) Validate() error {
	if m.lo < 1024 || m.hi < m.lo || m.hi > 65535 || m.public.To4() == nil || m.bind.To4() == nil {
		return errors.New("invalid TURN relay configuration")
	}
	return nil
}
func (m *mediaServer) AllocateListener(turn.AllocateListenerConfig) (net.Listener, net.Addr, error) {
	return nil, nil, errors.New("TCP destination relays disabled")
}
func (m *mediaServer) AllocateConn(turn.AllocateConnConfig) (net.Conn, error) {
	return nil, errors.New("TCP destination relays disabled")
}
func (m *mediaServer) AllocatePacketConn(c turn.AllocateListenerConfig) (net.PacketConn, net.Addr, error) {
	if c.Network != "udp4" || c.RequestedPort != 0 && (c.RequestedPort < m.lo || c.RequestedPort > m.hi) {
		return nil, nil, errors.New("unsupported relay endpoint")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.users[c.UserID]; !ok {
		return nil, nil, errors.New("expired relay session")
	}
	count := 0
	for _, s := range m.sockets {
		if s.user == c.UserID {
			count++
		}
	}
	if count >= 64 {
		return nil, nil, errors.New("relay session quota reached")
	}
	size := m.hi - m.lo + 1
	start := rand.IntN(size)
	for i := 0; i < min(size, 512); i++ {
		port := m.lo + (start+i)%size
		if c.RequestedPort != 0 {
			if i > 0 {
				break
			}
			port = c.RequestedPort
		}
		if m.sockets[port] != nil {
			continue
		}
		conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: m.bind, Port: port})
		if err != nil {
			continue
		}
		s := &relaySocket{UDPConn: conn, owner: m, user: c.UserID, port: port}
		m.sockets[port] = s
		return s, &net.UDPAddr{IP: m.public, Port: port}, nil
	}
	return nil, nil, errors.New("no available relay ports")
}
func (s *relaySocket) Close() error {
	m := s.owner
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sockets[s.port] != s {
		return nil
	}
	delete(m.sockets, s.port)
	return s.UDPConn.Close()
}
func (s *relaySocket) sameRoom(port int) bool {
	m := s.owner
	m.mu.RLock()
	defer m.mu.RUnlock()
	dst := m.sockets[port]
	return dst != nil && dst != s && s.user == dst.user
}

// When both peers use TURN, avoid a public NAT hairpin. Translate back to
// the advertised address on receive so ICE sees the expected source tuple.
func (s *relaySocket) WriteTo(b []byte, to net.Addr) (int, error) {
	d, ok := to.(*net.UDPAddr)
	if !ok || d.Port < 1024 {
		return len(b), nil
	}
	m := s.owner
	if d.IP.Equal(m.public) {
		if !s.sameRoom(d.Port) {
			return len(b), nil
		}
		d = &net.UDPAddr{IP: m.local, Port: d.Port}
	} else if !publicPeer(d.IP) || d.IP.Equal(m.bind) {
		return len(b), nil
	}
	return s.WriteToUDP(b, d)
}
func (s *relaySocket) ReadFrom(b []byte) (int, net.Addr, error) {
	for {
		n, addr, err := s.ReadFromUDP(b)
		if err != nil {
			return n, nil, err
		}
		if addr.IP.Equal(s.owner.local) {
			if !s.sameRoom(addr.Port) {
				continue
			}
			addr.IP = s.owner.public
		}
		return n, addr, nil
	}
}

type idleListener struct{ net.Listener }
type idleConn struct{ net.Conn }

func (l idleListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return idleConn{c}, nil
}
func (c idleConn) Read(p []byte) (int, error) {
	_ = c.SetReadDeadline(time.Now().Add(3 * time.Minute))
	return c.Conn.Read(p)
}

func startMedia(o options) (*mediaServer, error) {
	ip, port, err := o.mediaAddress()
	if err != nil {
		return nil, err
	}
	lo, hi, err := o.ports()
	if err != nil {
		return nil, err
	}
	m := &mediaServer{lo: lo, hi: hi, public: ip, bind: net.ParseIP(o.RelayBind).To4(),
		endpoint: net.JoinHostPort(ip.String(), strconv.Itoa(port)),
		users:    make(map[string][]byte), sockets: make(map[int]*relaySocket)}
	m.local = m.bind
	if m.local.IsUnspecified() {
		m.local = net.IPv4(127, 0, 0, 1)
	}
	addr := net.JoinHostPort(o.TurnBind, strconv.Itoa(o.TurnPort))
	tcp, err := net.Listen("tcp4", addr)
	if err != nil {
		return nil, fmt.Errorf("TURN TCP: %w", err)
	}
	listener := tcp.Addr().(*net.TCPAddr)
	udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: listener.IP, Port: listener.Port})
	if err != nil {
		tcp.Close()
		return nil, fmt.Errorf("TURN UDP: %w", err)
	}
	_ = udp.SetReadBuffer(4 << 20)
	_ = udp.SetWriteBuffer(4 << 20)
	m.Server, err = turn.NewServer(turn.ServerConfig{
		Realm: realm, AuthHandler: m.auth,
		PacketConnConfigs: []turn.PacketConnConfig{{PacketConn: udp, RelayAddressGenerator: m, PermissionHandler: m.allow}},
		ListenerConfigs:   []turn.ListenerConfig{{Listener: idleListener{tcp}, RelayAddressGenerator: m, PermissionHandler: m.allow}},
	})
	if err != nil {
		udp.Close()
		tcp.Close()
		return nil, err
	}
	log.Printf("STUN/TURN TCP %s, UDP %s, advertised %s, UDP relay %s:%d-%d", listener, udp.LocalAddr(), m.endpoint, m.bind, m.lo, m.hi)
	return m, nil
}
