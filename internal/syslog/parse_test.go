package syslog

import "testing"

func TestParse(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want Message
	}{
		{
			"openwrt with host and pid",
			"<30>Nov 27 21:04:05 OpenWrt dnsmasq[1234]: query[A] example.com from 192.0.2.20",
			Message{3, 6, "OpenWrt", "dnsmasq[1234]", "query[A] example.com from 192.0.2.20"},
		},
		{
			"openwrt without host",
			"<30>Nov 27 21:04:05 netifd: Interface 'wan' is now up",
			Message{3, 6, "", "netifd", "Interface 'wan' is now up"},
		},
		{
			"openwrt kernel line",
			"<4>Nov  7 01:02:03 router kernel: [   12.345678] eth0: link up",
			Message{0, 4, "router", "kernel", "[   12.345678] eth0: link up"},
		},
		{
			"no timestamp, tag only",
			"<13>dropbear[811]: Exit (root): Disconnect received",
			Message{1, 5, "", "dropbear[811]", "Exit (root): Disconnect received"},
		},
		{
			"no timestamp, no tag",
			"<11>disk is full again",
			Message{1, 3, "", "", "disk is full again"},
		},
		{
			"host but no tag",
			"<14>Nov 27 21:04:05 nas just some text",
			Message{1, 6, "nas", "", "just some text"},
		},
		{
			"rfc3339 timestamp in bsd form",
			"<86>2026-11-27T21:04:05.123+01:00 nas sshd[42]: Accepted publickey",
			Message{10, 6, "nas", "sshd[42]", "Accepted publickey"},
		},
		{
			"tag with empty text",
			"<30>Nov 27 21:04:05 OpenWrt odhcpd:",
			Message{3, 6, "OpenWrt", "odhcpd", ""},
		},
		{
			"rfc5424 full",
			"<165>1 2003-10-11T22:14:15.003Z mymachine.example.com evntslog 99 ID47 [exampleSDID@32473 iut=\"3\" eventSource=\"Application\"] \xef\xbb\xbfAn application event",
			Message{20, 5, "mymachine.example.com", "evntslog[99]", "[exampleSDID@32473 iut=\"3\" eventSource=\"Application\"] An application event"},
		},
		{
			"rfc5424 nil fields",
			"<34>1 2003-10-11T22:14:15.003Z - su - - - 'su root' failed for lonvick on /dev/pts/8",
			Message{4, 2, "", "su", "'su root' failed for lonvick on /dev/pts/8"},
		},
		{
			"rfc5424 escaped bracket in sd",
			`<14>1 - host app - - [x a="b\]c"][y z="1"] hello`,
			Message{1, 6, "host", "app", `[x a="b\]c"][y z="1"] hello`},
		},
		{
			"rfc5424 sd without message",
			`<14>1 - host app 7 - [x a="1"]`,
			Message{1, 6, "host", "app[7]", `[x a="1"]`},
		},
		{
			"rfc5424 header only",
			"<14>1 - host app - -",
			Message{1, 6, "host", "app", ""},
		},
		{
			"rfc5424 timeQuality dropped",
			`<14>1 - host app - - [timeQuality tzKnown="1" isSynced="1"][x a="]"] hi`,
			Message{1, 6, "host", "app", `[x a="]"] hi`},
		},
		{
			"rfc5424 only timeQuality",
			`<14>1 - host app - - [timeQuality tzKnown="1"] hi`,
			Message{1, 6, "host", "app", "hi"},
		},
		{
			"pri zero",
			"<0>Nov 27 21:04:05 h kernel: panic",
			Message{0, 0, "h", "kernel", "panic"},
		},
		{
			"highest pri",
			"<191>Nov 27 21:04:05 h app: x",
			Message{23, 7, "h", "app", "x"},
		},
		{"no pri", "plain text line", Message{1, 6, "", "", "plain text line"}},
		{"pri too high", "<192>app: x", Message{1, 6, "", "", "<192>app: x"}},
		{"pri leading zero", "<013>app: x", Message{1, 6, "", "", "<013>app: x"}},
		{"pri not a number", "<a>app: x", Message{1, 6, "", "", "<a>app: x"}},
		{"pri not closed", "<13 app: x", Message{1, 6, "", "", "<13 app: x"}},
		{"pri only", "<13>", Message{1, 5, "", "", ""}},
		{"bad month is not a timestamp", "<13>Foo 27 21:04:05 h app: x", Message{1, 5, "", "", "Foo 27 21:04:05 h app: x"}},
		{"colon not followed by space", "<13>http://x is down", Message{1, 5, "", "", "http://x is down"}},
		{"unclosed pid", "<13>app[12: x", Message{1, 5, "", "", "app[12: x"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Parse([]byte(c.in)); got != c.want {
				t.Errorf("Parse(%q)\n got %+v\nwant %+v", c.in, got, c.want)
			}
		})
	}
}

func TestFacilityName(t *testing.T) {
	want := map[int]string{0: "kern", 4: "auth", 10: "authpriv", 13: "audit", 15: "clock", 16: "local0", 23: "local7", 24: "24"}
	for f, name := range want {
		if got := FacilityName(f); got != name {
			t.Errorf("FacilityName(%d) = %q, want %q", f, got, name)
		}
	}
}

func FuzzParseFormat(f *testing.F) {
	f.Add([]byte("<30>Nov 27 21:04:05 OpenWrt dnsmasq[1234]: query"))
	f.Add([]byte("<165>1 2003-10-11T22:14:15.003Z h a 1 - [x a=\"\\]\"] m"))
	f.Add([]byte("x\n<0>spoof"))
	f.Fuzz(func(t *testing.T, b []byte) {
		line := Format(Parse(b), "192.0.2.1")
		if len(line) > MaxLine {
			t.Fatalf("line of %d bytes", len(line))
		}
		for i, c := range line[:len(line)-1] {
			if c == '\n' || c == '\r' || c == 0 {
				t.Fatalf("control byte %q at %d in %q", c, i, line)
			}
		}
		if line[0] != '<' || line[2] != '>' || line[1] < '0' || line[1] > '7' {
			t.Fatalf("no level prefix: %q", line)
		}
	})
}
