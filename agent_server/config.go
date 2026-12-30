package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
)

type settings struct {
	Bind       string
	TurnBind   string
	RelayBind  string
	Port       int
	Public     string
	TurnPort   int
	TurnPublic string
	Range      string
}
type options struct {
	settings
	db, listen, external string
	signal, turn, relay  string
	serve                bool
}

func parseOptions(args []string) (options, map[string]bool, error) {
	var o options
	f := flag.NewFlagSet("agent_server", flag.ContinueOnError)
	f.StringVar(&o.db, "db", "agent.db", "SQLite file, contains identity and saved network settings")
	f.StringVar(&o.listen, "listen", "", "legacy TCP bind IPv4:port, e.g. :7458")
	f.StringVar(&o.Bind, "bind", "", "legacy shared IPv4 for port-only arguments")
	f.StringVar(&o.signal, "port", "", "signaling TCP IPv4:port (default 0.0.0.0:7458)")
	f.StringVar(&o.Public, "public", "", "save settings and print private setup URL for IPv4/domain[:external-port]")
	f.BoolVar(&o.serve, "serve", false, "keep serving after -public (setup URL is printed to stdout)")
	f.StringVar(&o.turn, "turn-port", "", "STUN/TURN TCP+UDP IPv4:port (default 0.0.0.0:3478, 0 disables)")
	f.StringVar(&o.TurnPublic, "turn-public", "", "advertised media IPv4/domain[:external-port], defaults to -public host")
	f.StringVar(&o.relay, "relay-range", "", "UDP relay IPv4:first-last (default 0.0.0.0:49160-49259)")
	f.StringVar(&o.external, "turn", "", "use external TURN URLs instead (requires TURN_SECRET)")
	err := f.Parse(args)
	set := map[string]bool{}
	f.Visit(func(v *flag.Flag) { set[v.Name] = true })
	if err == nil && f.NArg() != 0 {
		err = errors.New("unexpected argument: " + f.Arg(0))
	}
	return o, set, err
}
func listenPart(value string, ip *string) (string, error) {
	host, part, hasIP := strings.Cut(value, ":")
	if !hasIP {
		return value, nil
	}
	if net.ParseIP(host).To4() == nil || strings.Contains(part, ":") {
		return "", errors.New("expected IPv4:port or IPv4:first-last")
	}
	*ip = host
	return part, nil
}

func listenPort(value string, ip *string) (int, error) {
	part, err := listenPart(value, ip)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(part)
}

func (o *options) load(db *sql.DB, set map[string]bool) error {
	if _, err := db.Exec("CREATE TABLE IF NOT EXISTS network (id INTEGER PRIMARY KEY, config TEXT NOT NULL)"); err != nil {
		return err
	}
	cfg := settings{Bind: "0.0.0.0", Port: 7458, TurnPort: 3478, Range: "49160-49259"}
	var raw string
	err := db.QueryRow("SELECT config FROM network WHERE id=1").Scan(&raw)
	if err == nil {
		if err = json.Unmarshal([]byte(raw), &cfg); err != nil {
			return err
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if !set["bind"] && !set["listen"] {
		for _, arg := range []struct{ name, value string }{
			{"port", o.signal}, {"turn-port", o.turn}, {"relay-range", o.relay},
		} {
			if set[arg.name] && !strings.Contains(arg.value, ":") && !(arg.name == "turn-port" && arg.value == "0") {
				return fmt.Errorf("-%s requires an IPv4 listen address, e.g. 127.0.0.1:%s", arg.name, arg.value)
			}
		}
	}
	if set["listen"] {
		if set["port"] || set["bind"] {
			return errors.New("use either -listen or -port")
		}
		host, p, err := net.SplitHostPort(o.listen)
		if err != nil {
			return err
		}
		if host == "" {
			host = "0.0.0.0"
		}
		cfg.Port, err = strconv.Atoi(p)
		if err != nil {
			return err
		}
		cfg.Bind, cfg.TurnBind, cfg.RelayBind = host, host, host
	}
	if set["bind"] {
		if net.ParseIP(o.Bind).To4() == nil {
			return errors.New("-bind must be a local IPv4 address")
		}
		cfg.Bind, cfg.TurnBind, cfg.RelayBind = o.Bind, o.Bind, o.Bind
	}
	// Older databases only stored a shared Bind.
	if cfg.TurnBind == "" {
		cfg.TurnBind = cfg.Bind
	}
	if cfg.RelayBind == "" {
		cfg.RelayBind = cfg.Bind
	}
	if set["port"] {
		if cfg.Port, err = listenPort(o.signal, &cfg.Bind); err != nil {
			return fmt.Errorf("-port: %w", err)
		}
	}
	if set["turn-port"] {
		if cfg.TurnPort, err = listenPort(o.turn, &cfg.TurnBind); err != nil {
			return fmt.Errorf("-turn-port: %w", err)
		}
	}
	if set["relay-range"] {
		if cfg.Range, err = listenPart(o.relay, &cfg.RelayBind); err != nil {
			return fmt.Errorf("-relay-range: %w", err)
		}
	}
	if set["public"] {
		cfg.Public = o.Public
	}
	if set["turn-public"] {
		cfg.TurnPublic = o.TurnPublic
	}
	o.settings = cfg
	if set["public"] {
		host, port, err := endpoint(o.Public, o.Port)
		if err != nil {
			return fmt.Errorf("-public: %w", err)
		}
		if !set["port"] && !set["listen"] && (raw == "" || set["bind"]) {
			o.Port, _ = strconv.Atoi(port)
		}
		o.Public = net.JoinHostPort(host, port)
	}
	for _, host := range []string{o.Bind, o.TurnBind, o.RelayBind} {
		if net.ParseIP(host).To4() == nil {
			return errors.New("invalid local IPv4 address")
		}
	}
	if o.Port < 1 || o.Port > 65535 || o.TurnPort < 0 || o.TurnPort > 65535 {
		return errors.New("invalid listen port")
	}
	if o.external == "" && o.TurnPort == o.Port {
		return errors.New("signaling and TURN require different TCP ports")
	}
	if _, _, err := o.ports(); err != nil {
		return err
	}
	if o.TurnPublic != "" && o.TurnPort != 0 && o.external == "" {
		if _, _, err := endpoint(o.TurnPublic, o.TurnPort); err != nil {
			return fmt.Errorf("-turn-public: %w", err)
		}
	}
	if set["public"] {
		data, err := json.Marshal(o.settings)
		if err != nil {
			return err
		}
		_, err = db.Exec("INSERT INTO network VALUES(1,?) ON CONFLICT(id) DO UPDATE SET config=excluded.config", string(data))
		return err
	}
	return nil
}
func endpoint(value string, port int) (string, string, error) {
	host, p := value, strconv.Itoa(port)
	if strings.Contains(value, ":") {
		var err error
		host, p, err = net.SplitHostPort(value)
		if err != nil {
			return "", "", err
		}
	}
	n, err := strconv.Atoi(p)
	if ip := net.ParseIP(host); ip != nil && !(ip.IsGlobalUnicast() || ip.IsLoopback()) {
		return "", "", errors.New("invalid public IPv4")
	}
	if err != nil || n < 1 || n > 65535 || len(host) > 253 || host == "0.0.0.0" {
		return "", "", errors.New("invalid public endpoint")
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return "", "", errors.New("invalid IPv4 or DNS name")
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
				return "", "", errors.New("invalid hostname")
			}
		}
	}
	return host, strconv.Itoa(n), nil
}
func (o options) ports() (int, int, error) {
	a, b, ok := strings.Cut(o.Range, "-")
	lo, e1 := strconv.Atoi(a)
	hi, e2 := strconv.Atoi(b)
	if !ok || e1 != nil || e2 != nil || lo < 1024 || hi > 65535 || hi < lo || o.TurnPort >= lo && o.TurnPort <= hi {
		return 0, 0, errors.New("invalid -relay-range, use 1024-65535 inclusive and exclude the TURN listener")
	}
	return lo, hi, nil
}
func (o options) mediaAddress() (net.IP, int, error) {
	addr := o.TurnPublic
	if addr == "" && o.Public != "" {
		addr, _, _ = net.SplitHostPort(o.Public)
	}
	if addr == "" && o.TurnBind != "0.0.0.0" {
		addr = o.TurnBind
	}
	if addr == "" {
		addrs, _ := net.InterfaceAddrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && publicPeer(n.IP) {
				addr = n.IP.String()
				break
			}
		}
	}
	if addr == "" {
		return nil, 0, errors.New("set -turn-public PUBLIC_IPV4 or run -public HOST[:PORT] once; use -turn-port 0 for signaling only")
	}
	host, p, err := endpoint(addr, o.TurnPort)
	if err != nil {
		return nil, 0, err
	}
	port, _ := strconv.Atoi(p)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupIP(ctx, "ip4", host)
	if err != nil {
		return nil, 0, err
	}
	for _, ip := range ips {
		if ip.To4() != nil && (ip.IsGlobalUnicast() || ip.IsLoopback()) {
			return ip.To4(), port, nil
		}
	}
	return nil, 0, errors.New("no usable IPv4 for TURN")
}
