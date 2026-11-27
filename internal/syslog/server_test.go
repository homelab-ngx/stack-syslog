package syslog

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

// lines collects what the server writes.
type lines struct {
	mu  sync.Mutex
	buf bytes.Buffer
	ch  chan struct{}
}

func newLines() *lines { return &lines{ch: make(chan struct{}, 1024)} }

func (l *lines) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if bytes.Count(p, []byte("\n")) != 1 || p[len(p)-1] != '\n' {
		panic(fmt.Sprintf("write is not one line: %q", p))
	}
	l.buf.Write(p)
	select {
	case l.ch <- struct{}{}:
	default:
	}
	return len(p), nil
}

func (l *lines) all() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Split(strings.TrimSuffix(l.buf.String(), "\n"), "\n")
}

// wait returns once n lines are in, or fails the test after 5 s.
func (l *lines) wait(t *testing.T, n int) []string {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		got := l.all()
		if len(got) >= n && got[0] != "" {
			return got
		}
		select {
		case <-l.ch:
		case <-deadline:
			t.Fatalf("got %d lines %q, want %d", len(got), got, n)
		}
	}
}

func start(t *testing.T, s *Server) (stop func() error) {
	t.Helper()
	if err := s.Listen(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx) }()
	var once sync.Once
	var err error
	stop = func() error {
		once.Do(func() {
			cancel()
			select {
			case err = <-done:
			case <-time.After(5 * time.Second):
				err = fmt.Errorf("Serve did not return")
			}
		})
		return err
	}
	t.Cleanup(func() { stop() })
	return stop
}

func TestServerTCPAndUDP(t *testing.T) {
	out := newLines()
	s := &Server{TCPAddr: "127.0.0.1:0", UDPAddr: "127.0.0.1:0", Out: out}
	stop := start(t, s)

	tc, err := net.Dial("tcp", s.TCPListenAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprint(tc, "<30>Nov 27 21:04:05 OpenWrt dnsmasq[1234]: query\n")
	frame := "<11>1 - nas app 7 - - multi\nline"
	fmt.Fprintf(tc, "%d %s", len(frame), frame)
	fmt.Fprint(tc, "<13>logger: nul\x00")
	out.wait(t, 3)
	tc.Close()

	uc, err := net.Dial("udp", s.UDPListenAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer uc.Close()
	fmt.Fprint(uc, "<30>netifd: Interface 'wan' is now up\n")
	got := out.wait(t, 4)

	want := []string{
		"<6>[OpenWrt daemon] dnsmasq[1234]: query",
		"<3>[nas user] app[7]: multi line",
		"<5>[127.0.0.1 user] logger: nul",
		"<6>[127.0.0.1 daemon] netifd: Interface 'wan' is now up",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if err := stop(); err != nil {
		t.Fatal(err)
	}
}

func TestServerUDPLargeDatagram(t *testing.T) {
	out := newLines()
	s := &Server{UDPAddr: "127.0.0.1:0", Out: out}
	start(t, s)
	uc, err := net.Dial("udp", s.UDPListenAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer uc.Close()
	msg := "<14>app: " + strings.Repeat("x", 60000)
	if _, err := uc.Write([]byte(msg)); err != nil {
		t.Fatal(err)
	}
	got := out.wait(t, 1)
	if len(got[0]) > MaxLine || !strings.HasPrefix(got[0], "<6>[127.0.0.1 user] app: xxx") || !strings.HasSuffix(got[0], "…") {
		t.Fatalf("line of %d bytes: %.60q…", len(got[0]), got[0])
	}
}

func TestServerConnLimit(t *testing.T) {
	out := newLines()
	s := &Server{TCPAddr: "127.0.0.1:0", Out: out, MaxConns: 2}
	start(t, s)
	addr := s.TCPListenAddr().String()

	var held []net.Conn
	for i := range 2 {
		c, err := net.Dial("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		fmt.Fprintf(c, "<14>held%d: open\n", i)
		held = append(held, c)
	}
	out.wait(t, 2) // both are being served

	extra, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer extra.Close()
	extra.SetReadDeadline(time.Now().Add(5 * time.Second))
	if n, err := extra.Read(make([]byte, 1)); n != 0 || err == nil || isTimeout(err) {
		t.Fatalf("third connection: read %d, %v; want it closed", n, err)
	}

	// A slot frees once a held connection closes.
	held[0].Close()
	deadline := time.Now().Add(5 * time.Second)
	for {
		c, err := net.Dial("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprint(c, "<14>late: in\n")
		c.Close()
		if got := out.all(); len(got) >= 3 {
			break
		}
		time.Sleep(20 * time.Millisecond)
		if got := out.all(); len(got) >= 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no slot freed: %q", out.all())
		}
	}
}

func isTimeout(err error) bool {
	ne, ok := err.(net.Error)
	return ok && ne.Timeout()
}

func TestServerIdleTimeout(t *testing.T) {
	out := newLines()
	s := &Server{TCPAddr: "127.0.0.1:0", Out: out, IdleTimeout: 100 * time.Millisecond}
	start(t, s)
	c, err := net.Dial("tcp", s.TCPListenAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	fmt.Fprint(c, "<14>a: before\n")
	out.wait(t, 1)
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := c.Read(make([]byte, 1)); err == nil || isTimeout(err) {
		t.Fatalf("read %v; want the server to close the idle connection", err)
	}
	s.mu.Lock()
	n := len(s.conns)
	s.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d connections still tracked", n)
	}
}

func TestServerShutdownClosesConnections(t *testing.T) {
	out := newLines()
	s := &Server{TCPAddr: "127.0.0.1:0", UDPAddr: "127.0.0.1:0", Out: out}
	stop := start(t, s)
	var conns []net.Conn
	for range 5 {
		c, err := net.Dial("tcp", s.TCPListenAddr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		fmt.Fprint(c, "<14>a: open\n")
		conns = append(conns, c)
	}
	out.wait(t, 5)
	if err := stop(); err != nil {
		t.Fatal(err)
	}
	for _, c := range conns {
		c.SetReadDeadline(time.Now().Add(5 * time.Second))
		if _, err := c.Read(make([]byte, 1)); err == nil || isTimeout(err) {
			t.Fatalf("read %v; want closed by shutdown", err)
		}
	}
	if _, err := net.Dial("tcp", s.TCPListenAddr().String()); err == nil {
		t.Fatal("listener still accepts after shutdown")
	}
}

func TestServerConcurrentClients(t *testing.T) {
	out := newLines()
	s := &Server{TCPAddr: "127.0.0.1:0", Out: out}
	start(t, s)
	const clients, each = 20, 50
	var wg sync.WaitGroup
	for i := range clients {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, err := net.Dial("tcp", s.TCPListenAddr().String())
			if err != nil {
				t.Error(err)
				return
			}
			defer c.Close()
			for j := range each {
				fmt.Fprintf(c, "<14>c%d: line %d\n", i, j)
			}
		}()
	}
	wg.Wait()
	got := out.wait(t, clients*each)
	if len(got) != clients*each {
		t.Fatalf("got %d lines, want %d", len(got), clients*each)
	}
}

func TestServerNeedsAnAddress(t *testing.T) {
	if err := (&Server{Out: newLines()}).Listen(); err == nil {
		t.Fatal("Listen with no address succeeded")
	}
}

func TestPeerHost(t *testing.T) {
	cases := map[string]net.Addr{
		"192.0.2.1":   &net.UDPAddr{IP: net.ParseIP("192.0.2.1"), Port: 514},
		"192.0.2.2":   &net.TCPAddr{IP: net.ParseIP("::ffff:192.0.2.2"), Port: 514},
		"2001:db8::1": &net.TCPAddr{IP: net.ParseIP("2001:db8::1"), Port: 514},
		"":            nil,
	}
	for want, a := range cases {
		if got := peerHost(a); got != want {
			t.Errorf("peerHost(%v) = %q, want %q", a, got, want)
		}
	}
}
