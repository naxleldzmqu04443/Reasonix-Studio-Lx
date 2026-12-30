// agent_server routes only paired MobileReasonix streams to an online desktop.
// No destination is supplied by a phone. Inner TLS terminates at the desktop.
package main

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"math/big"
	_ "modernc.org/sqlite"
	"net"
	"os"
	"strings"
	"sync"
	"time"
)

func token() string          { var b [24]byte; rand.Read(b[:]); return hex.EncodeToString(b[:]) }
func digest(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
func same(a, b string) bool  { return a != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }
func initDB(path string) (*sql.DB, tls.Certificate, string, error) {
	var cert tls.Certificate
	f, e := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return nil, cert, "", e
	}
	f.Close()
	db, e := sql.Open("sqlite", path)
	if e != nil {
		return nil, cert, "", e
	}
	db.SetMaxOpenConns(1)
	_, e = db.Exec("PRAGMA journal_mode=WAL; PRAGMA busy_timeout=3000; CREATE TABLE IF NOT EXISTS identity (id INTEGER PRIMARY KEY, cert BLOB, priv BLOB, admin TEXT); CREATE TABLE IF NOT EXISTS accounts (id TEXT PRIMARY KEY, verifier TEXT NOT NULL, last_seen INTEGER NOT NULL)")
	if e != nil {
		return nil, cert, "", e
	}
	var der, private []byte
	var admin string
	e = db.QueryRow("SELECT cert,priv,admin FROM identity WHERE id=1").Scan(&der, &private, &admin)
	if e == sql.ErrNoRows {
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return nil, cert, "", err
		}
		t := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(10, 0, 0), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
		der, e = x509.CreateCertificate(rand.Reader, t, t, &k.PublicKey, k)
		if e != nil {
			return nil, cert, "", e
		}
		private, e = x509.MarshalECPrivateKey(k)
		if e != nil {
			return nil, cert, "", e
		}
		admin = token()
		_, e = db.Exec("INSERT INTO identity VALUES(1,?,?,?)", der, private, admin)
	}
	if e != nil {
		return nil, cert, "", e
	}
	key, e := x509.ParseECPrivateKey(private)
	return db, tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, admin, e
}

type server struct {
	db                   *sql.DB
	config               *tls.Config
	admin, turn, turnKey string
	media                *mediaServer
	mu                   sync.Mutex
	rooms                map[string]*room
	accounts             map[string]*room
}
type room struct {
	done    chan struct{}
	need    chan string
	pending map[string]chan net.Conn
	slots   chan struct{}
}
type hello struct{ Op, Key, Account, Proof, Route, ID string }
type buffered struct {
	net.Conn
	r *bufio.Reader
}

func (c buffered) Read(b []byte) (int, error) { return c.r.Read(b) }
func (s *server) ice() any {
	if s.turn == "" {
		return nil
	}
	user := fmt.Sprintf("%d:rx", time.Now().Add(12*time.Hour).Unix())
	mac := hmac.New(sha1.New, []byte(s.turnKey))
	mac.Write([]byte(user))
	return []any{map[string]any{"urls": strings.Split(s.turn, ","), "username": user, "credential": base64.StdEncoding.EncodeToString(mac.Sum(nil))}}
}
func (s *server) handle(raw net.Conn) {
	defer raw.Close()
	raw.SetDeadline(time.Now().Add(10 * time.Second))
	r := bufio.NewReader(raw)
	first, e := r.Peek(1)
	if e != nil {
		return
	}
	if first[0] == 'R' {
		line, e := r.ReadSlice('\n')
		if e != nil || len(line) != 53 || string(line[:4]) != "RX2 " {
			return
		}
		s.phone(buffered{raw, r}, string(line[4:52]))
		return
	}
	c := tls.Server(buffered{raw, r}, s.config)
	defer c.Close()
	in := bufio.NewReader(c)
	data, e := in.ReadSlice('\n')
	var h hello
	if e != nil || json.Unmarshal(data, &h) != nil || !same(s.admin, h.Key) {
		return
	}
	switch h.Op {
	case "health":
		io.WriteString(c, "{\"protocol\":\"reasonix/2\"}\n")
	case "host":
		s.host(c, in, h)
	case "accept":
		s.mu.Lock()
		var ch chan net.Conn
		if a := s.rooms[h.Route]; a != nil {
			ch = a.pending[h.ID]
			delete(a.pending, h.ID)
		}
		s.mu.Unlock()
		if ch != nil {
			// The handler keeps the slot until both ends release the stream.
			done := make(chan struct{})
			select {
			case ch <- &handoff{Conn: c, done: done}:
				<-done
			case <-time.After(5 * time.Second):
			}
		}
	}
}

type handoff struct {
	net.Conn
	done chan struct{}
}

func (s *server) phone(c net.Conn, route string) {
	s.mu.Lock()
	a := s.rooms[route]
	s.mu.Unlock()
	if a == nil {
		return
	}
	select {
	case a.slots <- struct{}{}:
		defer func() { <-a.slots }()
	default:
		return
	}
	id := token()
	ch := make(chan net.Conn)
	s.mu.Lock()
	a.pending[id] = ch
	s.mu.Unlock()
	defer func() { s.mu.Lock(); delete(a.pending, id); s.mu.Unlock() }()
	select {
	case a.need <- id:
	default:
		return
	}
	select {
	case client := <-ch:
		defer close(client.(*handoff).done)
		c.SetDeadline(time.Time{})
		client.SetDeadline(time.Time{})
		stopped := make(chan struct{}, 2)
		forward := func(dst, src net.Conn) { io.Copy(dst, src); stopped <- struct{}{} }
		go forward(client, c)
		go forward(c, client)
		select {
		case <-stopped:
		case <-a.done:
		}
		c.Close()
		client.Close()
	case <-a.done:
	case <-time.After(7 * time.Second):
	}
}
func (s *server) host(c net.Conn, in *bufio.Reader, h hello) {
	if len(h.Account) != 64 || len(h.Proof) != 64 || len(h.Route) != 48 {
		return
	}
	v := digest(h.Proof)
	res, e := s.db.Exec("INSERT INTO accounts VALUES(?,?,unixepoch()) ON CONFLICT(id) DO UPDATE SET last_seen=unixepoch() WHERE verifier=excluded.verifier", h.Account, v)
	if e != nil {
		return
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		io.WriteString(c, "{\"error\":\"credentials\"}\n")
		return
	}
	a := &room{make(chan struct{}), make(chan string, 64), map[string]chan net.Conn{}, make(chan struct{}, 80)}
	s.mu.Lock()
	if s.rooms[h.Route] != nil || s.accounts[h.Account] != nil {
		s.mu.Unlock()
		io.WriteString(c, "{\"error\":\"online\"}\n")
		return
	}
	s.rooms[h.Route] = a
	s.accounts[h.Account] = a
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.rooms, h.Route)
		delete(s.accounts, h.Account)
		close(a.done)
		s.mu.Unlock()
	}()
	c.SetDeadline(time.Time{})
	out := json.NewEncoder(c)
	ice := s.ice()
	if s.media != nil {
		servers, revoke := s.media.issue()
		defer revoke()
		ice = servers
	}
	if out.Encode(map[string]any{"ready": true, "ice": ice}) != nil {
		return
	}
	dead := make(chan struct{})
	go func() {
		defer close(dead)
		for {
			c.SetReadDeadline(time.Now().Add(45 * time.Second))
			line, err := in.ReadSlice('\n')
			if err != nil || string(line) != "ping\n" {
				return
			}
		}
	}()
	tick := time.NewTicker(12 * time.Second)
	defer tick.Stop()
	for {
		var msg any
		select {
		case <-dead:
			return
		case id := <-a.need:
			msg = map[string]string{"accept": id}
		case <-tick.C:
			msg = map[string]bool{"ping": true}
		}
		c.SetWriteDeadline(time.Now().Add(8 * time.Second))
		if out.Encode(msg) != nil {
			return
		}
	}
}
func main() {
	o, set, e := parseOptions(os.Args[1:])
	if e != nil {
		if errors.Is(e, flag.ErrHelp) {
			return
		}
		log.Fatal(e)
	}
	db, cert, admin, e := initDB(o.db)
	if e != nil {
		log.Fatal(e)
	}
	defer db.Close()
	if e = o.load(db, set); e != nil {
		log.Fatal(e)
	}
	if set["public"] {
		fmt.Printf("rxs://%s/%x/%s\n", o.Public, sha256.Sum256(cert.Certificate[0]), admin)
		if !o.serve {
			return
		}
	}
	s := &server{db: db, config: &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13}, admin: admin,
		turn: o.external, turnKey: os.Getenv("TURN_SECRET"), rooms: map[string]*room{}, accounts: map[string]*room{}}
	if s.turn != "" && s.turnKey == "" {
		log.Fatal("set TURN_SECRET")
	}
	l, e := net.Listen("tcp4", fmt.Sprintf("%s:%d", o.Bind, o.Port))
	if e != nil {
		log.Fatal(e)
	}
	defer l.Close()
	if s.turn == "" && o.TurnPort != 0 {
		s.media, e = startMedia(o)
		if e != nil {
			log.Fatal(e)
		}
		defer s.media.Close()
	}
	log.Printf("agent_server ready on %s", l.Addr())
	limit := make(chan struct{}, 2048)
	for {
		c, err := l.Accept()
		if err != nil {
			log.Fatal(err)
		}
		select {
		case limit <- struct{}{}:
			go func() { defer func() { <-limit }(); s.handle(c) }()
		default:
			c.Close()
		}
	}
}
