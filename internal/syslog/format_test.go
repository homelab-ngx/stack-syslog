package syslog

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestFormat(t *testing.T) {
	cases := []struct {
		name string
		m    Message
		peer string
		want string
	}{
		{"all fields", Message{3, 6, "OpenWrt", "dnsmasq[1]", "query"}, "192.0.2.1", "<6>[OpenWrt daemon] dnsmasq[1]: query\n"},
		{"peer for a missing host", Message{3, 3, "", "netifd", "up"}, "192.0.2.1", "<3>[192.0.2.1 daemon] netifd: up\n"},
		{"no tag", Message{1, 6, "nas", "", "text"}, "192.0.2.1", "<6>[nas user] text\n"},
		{"no text", Message{1, 6, "nas", "app", ""}, "", "<6>[nas user] app:\n"},
		{"nothing", Message{1, 6, "", "", ""}, "", "<6>[- user]\n"},
		{"bad severity", Message{1, 9, "h", "", "x"}, "", "<6>[h user] x\n"},
		{"unknown facility", Message{30, 1, "h", "", "x"}, "", "<1>[h 30] x\n"},
		{
			"newlines cannot start a line",
			Message{1, 6, "h", "app", "first\n<0>[h kern] spoofed\r\nthird"},
			"", "<6>[h user] app: first <0>[h kern] spoofed  third\n",
		},
		{"nul and escape", Message{1, 6, "h", "", "a\x00b\x1b[31mc"}, "", "<6>[h user] a b [31mc\n"},
		{"host cannot close the bracket", Message{1, 6, "a] [b", "", "x"}, "", "<6>[a___b user] x\n"},
		{"host with a newline", Message{1, 6, "h\n<0>", "", "x"}, "", "<6>[h_<0> user] x\n"},
		{"tag keeps its pid", Message{1, 6, "h", "a b[1]", "x"}, "", "<6>[h user] a_b[1]: x\n"},
		{"invalid utf-8", Message{1, 6, "h", "", "a\xffb"}, "", "<6>[h user] a\uFFFDb\n"},
		{"line separator", Message{1, 6, "h", "", "a\u2028b"}, "", "<6>[h user] a b\n"},
		{"trailing space trimmed", Message{1, 6, "h", "", "  x \t"}, "", "<6>[h user] x\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := string(Format(c.m, c.peer)); got != c.want {
				t.Errorf("Format\n got %q\nwant %q", got, c.want)
			}
		})
	}
}

func TestFormatTruncates(t *testing.T) {
	text := strings.Repeat("é", MaxFrame)
	line := Format(Message{1, 6, "h", "app", text}, "")
	if len(line) > MaxLine {
		t.Fatalf("line of %d bytes, limit %d", len(line), MaxLine)
	}
	if !utf8.Valid(line) {
		t.Fatal("cut inside a rune")
	}
	if !strings.HasSuffix(string(line), "…\n") {
		t.Fatalf("no mark at the end: %q", line[len(line)-8:])
	}
}
