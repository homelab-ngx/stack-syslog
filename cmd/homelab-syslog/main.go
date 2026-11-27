// Command homelab-syslog receives syslog over TCP and UDP and writes each
// message to standard output as one line with a level prefix, for journald
// to store (SyslogLevelPrefix=true on its unit).
//
// It listens on SYSLOG_TCP_ADDR and SYSLOG_UDP_ADDR, both ":1514" when
// unset; "off" turns one of them off.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/homelab-ngx/stack-syslog/internal/syslog"
)

// version is set by the Nix build to the repo's short commit.
var version = "dev"

func main() {
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return
	}

	// journald stamps every line, so the notes carry no time of their own.
	logger := log.New(os.Stderr, "", 0)
	s := &syslog.Server{
		TCPAddr: addr("SYSLOG_TCP_ADDR"),
		UDPAddr: addr("SYSLOG_UDP_ADDR"),
		Out:     os.Stdout,
		Log:     logger,
	}
	if err := s.Listen(); err != nil {
		logger.Fatalf("<3>%v", err)
	}
	logger.Printf("<6>homelab-syslog %s listening on tcp %v and udp %v", version, s.TCPListenAddr(), s.UDPListenAddr())

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := s.Serve(ctx); err != nil {
		logger.Fatalf("<3>%v", err)
	}
	logger.Printf("<6>stopped")
}

// addr is the environment's value for key, ":1514" when unset and empty
// for "off".
func addr(key string) string {
	switch v := os.Getenv(key); v {
	case "":
		return ":1514"
	case "off":
		return ""
	default:
		return v
	}
}
