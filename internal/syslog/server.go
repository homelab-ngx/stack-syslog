package syslog

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/netip"
	"sync"
	"time"
)

// Server receives syslog on a TCP and a UDP address and writes each message
// to Out as one line (see Format).
type Server struct {
	// TCPAddr and UDPAddr are where to listen, such as ":1514". An empty
	// one is not listened on.
	TCPAddr string
	UDPAddr string
	// Out takes one Write per line. Writes are serialised.
	Out io.Writer
	// Log gets the server's own notes. Nil logs nothing.
	Log *log.Logger
	// MaxConns is the most TCP connections served at once; one more is
	// closed as soon as it is accepted. Zero means 64.
	MaxConns int
	// IdleTimeout closes a TCP connection that sends nothing for this
	// long. Zero means 10 minutes.
	IdleTimeout time.Duration
	// KeepAlive is the TCP keep-alive idle time, so a client that went away
	// without closing (a reboot) is found. Zero means 1 minute.
	KeepAlive time.Duration

	outMu sync.Mutex

	tcp net.Listener
	udp net.PacketConn

	mu     sync.Mutex
	conns  map[net.Conn]struct{}
	closed bool
	wg     sync.WaitGroup

	refusedMu   sync.Mutex
	refusedLast time.Time
	refusedN    int
}

// Listen opens the listeners. Call Serve next.
func (s *Server) Listen() error {
	if s.TCPAddr == "" && s.UDPAddr == "" {
		return errors.New("no address to listen on")
	}
	lc := net.ListenConfig{KeepAliveConfig: net.KeepAliveConfig{
		Enable:   true,
		Idle:     or(s.KeepAlive, time.Minute),
		Interval: 15 * time.Second,
		Count:    4,
	}}
	if s.TCPAddr != "" {
		l, err := lc.Listen(context.Background(), "tcp", s.TCPAddr)
		if err != nil {
			return fmt.Errorf("listen tcp %s: %w", s.TCPAddr, err)
		}
		s.tcp = l
	}
	if s.UDPAddr != "" {
		p, err := lc.ListenPacket(context.Background(), "udp", s.UDPAddr)
		if err != nil {
			if s.tcp != nil {
				s.tcp.Close()
			}
			return fmt.Errorf("listen udp %s: %w", s.UDPAddr, err)
		}
		s.udp = p
	}
	return nil
}

// TCPListenAddr is the bound TCP address, nil when not listening.
func (s *Server) TCPListenAddr() net.Addr {
	if s.tcp == nil {
		return nil
	}
	return s.tcp.Addr()
}

// UDPListenAddr is the bound UDP address, nil when not listening.
func (s *Server) UDPListenAddr() net.Addr {
	if s.udp == nil {
		return nil
	}
	return s.udp.LocalAddr()
}

// Serve receives until ctx is done, then closes the listeners and every
// open connection and returns once each handler has finished its last
// line.
func (s *Server) Serve(ctx context.Context) error {
	if s.tcp == nil && s.udp == nil {
		return errors.New("Serve before Listen")
	}
	s.mu.Lock()
	s.conns = map[net.Conn]struct{}{}
	s.mu.Unlock()

	errc := make(chan error, 2)
	var loops sync.WaitGroup
	if s.tcp != nil {
		loops.Add(1)
		go func() { defer loops.Done(); errc <- s.acceptLoop() }()
	}
	if s.udp != nil {
		loops.Add(1)
		go func() { defer loops.Done(); errc <- s.udpLoop() }()
	}

	var err error
	select {
	case <-ctx.Done():
	case err = <-errc:
	}
	s.shutdown()
	loops.Wait()
	s.wg.Wait()
	return err
}

func (s *Server) shutdown() {
	s.mu.Lock()
	s.closed = true
	for c := range s.conns {
		c.Close()
	}
	s.mu.Unlock()
	if s.tcp != nil {
		s.tcp.Close()
	}
	if s.udp != nil {
		s.udp.Close()
	}
}

func (s *Server) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

func (s *Server) acceptLoop() error {
	slots := make(chan struct{}, or(s.MaxConns, 64))
	for {
		c, err := s.tcp.Accept()
		if err != nil {
			if s.isClosed() {
				return nil
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				time.Sleep(50 * time.Millisecond)
				continue
			}
			return fmt.Errorf("accept: %w", err)
		}
		select {
		case slots <- struct{}{}:
		default:
			s.refused(c.RemoteAddr(), cap(slots))
			c.Close()
			continue
		}
		if !s.track(c) {
			c.Close()
			<-slots
			return nil
		}
		s.wg.Add(1)
		go func() {
			defer func() {
				s.untrack(c)
				c.Close()
				<-slots
				s.wg.Done()
			}()
			s.serveConn(c)
		}()
	}
}

func (s *Server) track(c net.Conn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false
	}
	s.conns[c] = struct{}{}
	return true
}

func (s *Server) untrack(c net.Conn) {
	s.mu.Lock()
	delete(s.conns, c)
	s.mu.Unlock()
}

// refused notes a connection over the limit, at most once a minute.
func (s *Server) refused(from net.Addr, limit int) {
	s.refusedMu.Lock()
	defer s.refusedMu.Unlock()
	s.refusedN++
	if time.Since(s.refusedLast) < time.Minute {
		return
	}
	s.logf("<4>refused %d connection(s), latest from %s: %d are open already", s.refusedN, from, limit)
	s.refusedLast, s.refusedN = time.Now(), 0
}

func (s *Server) serveConn(c net.Conn) {
	peer := peerHost(c.RemoteAddr())
	sc := NewFrameScanner(idleReader{c, or(s.IdleTimeout, 10*time.Minute)}, MaxFrame)
	for sc.Scan() {
		if f := sc.Bytes(); len(f) > 0 {
			s.emit(f, peer)
		}
	}
	if err := sc.Err(); err != nil && !s.isClosed() && !errors.Is(err, net.ErrClosed) {
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			return
		}
		s.logf("<4>tcp %s: %v", c.RemoteAddr(), err)
	}
}

func (s *Server) udpLoop() error {
	buf := make([]byte, MaxFrame)
	for {
		n, from, err := s.udp.ReadFrom(buf)
		if err != nil {
			if s.isClosed() {
				return nil
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			return fmt.Errorf("read udp: %w", err)
		}
		if f := trimFrame(buf[:n]); len(f) > 0 {
			s.emit(f, peerHost(from))
		}
	}
}

func (s *Server) emit(frame []byte, peer string) {
	line := Format(Parse(frame), peer)
	s.outMu.Lock()
	defer s.outMu.Unlock()
	if _, err := s.Out.Write(line); err != nil {
		s.logf("<3>write: %v", err)
	}
}

func (s *Server) logf(format string, args ...any) {
	if s.Log != nil {
		s.Log.Printf(format, args...)
	}
}

// peerHost is the address of a peer without its port, an IPv4-mapped IPv6
// address as plain IPv4.
func peerHost(a net.Addr) string {
	if a == nil {
		return ""
	}
	if ap, err := netip.ParseAddrPort(a.String()); err == nil {
		return ap.Addr().Unmap().WithZone("").String()
	}
	host, _, err := net.SplitHostPort(a.String())
	if err != nil {
		return a.String()
	}
	return host
}

// idleReader sets a read deadline before every read, so a connection that
// sends nothing for d fails with a timeout.
type idleReader struct {
	c net.Conn
	d time.Duration
}

func (r idleReader) Read(p []byte) (int, error) {
	if err := r.c.SetReadDeadline(time.Now().Add(r.d)); err != nil {
		return 0, err
	}
	return r.c.Read(p)
}

func or[T comparable](v, def T) T {
	var zero T
	if v == zero {
		return def
	}
	return v
}
