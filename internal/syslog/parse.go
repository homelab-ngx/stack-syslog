// Package syslog receives syslog messages over TCP and UDP and writes each
// one as a single line for journald to read from standard output.
package syslog

import (
	"bytes"
	"strconv"
	"time"
)

// Defaults for a message without a valid <PRI>.
const (
	DefaultFacility = 1 // user
	DefaultSeverity = 6 // info
)

var facilityNames = [...]string{
	"kern", "user", "mail", "daemon", "auth", "syslog", "lpr", "news",
	"uucp", "cron", "authpriv", "ftp", "ntp", "audit", "alert", "clock",
	"local0", "local1", "local2", "local3", "local4", "local5", "local6", "local7",
}

// FacilityName is the usual name of a facility code, or its number when it
// has none.
func FacilityName(f int) string {
	if f >= 0 && f < len(facilityNames) {
		return facilityNames[f]
	}
	return strconv.Itoa(f)
}

// Message is one syslog message, reduced to what reaches the journal. The
// sender's timestamp is dropped: journald stamps each line when it arrives.
type Message struct {
	Facility int
	Severity int
	// Host is the sender's HOSTNAME field, empty when the message has none.
	Host string
	// Tag is the program, as "name" or "name[pid]", empty when there is none.
	Tag  string
	Text string
}

// Parse reads one frame in RFC 5424 or RFC 3164 form, including the shorter
// forms OpenWrt's logd sends (no hostname, or no timestamp either). A frame
// without a valid <PRI> is kept whole as the text, at user.info.
func Parse(b []byte) Message {
	m := Message{Facility: DefaultFacility, Severity: DefaultSeverity}
	pri, rest, ok := parsePRI(b)
	if !ok {
		m.Text = string(b)
		return m
	}
	m.Facility, m.Severity = pri>>3, pri&7
	if len(rest) >= 2 && rest[0] == '1' && rest[1] == ' ' {
		parse5424(&m, rest[2:])
		return m
	}
	parse3164(&m, rest)
	return m
}

// parsePRI reads "<N>" with N from 0 to 191 in at most three digits, no
// leading zero but for 0 itself.
func parsePRI(b []byte) (int, []byte, bool) {
	if len(b) < 3 || b[0] != '<' {
		return 0, nil, false
	}
	end := bytes.IndexByte(b[:min(len(b), 5)], '>')
	if end < 2 {
		return 0, nil, false
	}
	digits := b[1:end]
	if len(digits) > 1 && digits[0] == '0' {
		return 0, nil, false
	}
	n := 0
	for _, c := range digits {
		if c < '0' || c > '9' {
			return 0, nil, false
		}
		n = n*10 + int(c-'0')
	}
	if n > 191 {
		return 0, nil, false
	}
	return n, b[end+1:], true
}

// parse5424 reads "TIMESTAMP HOSTNAME APP-NAME PROCID MSGID SD [MSG]", the
// part after "<PRI>1 ". Structured data other than "-" is kept in front of
// the text, but for the timeQuality element: it describes the sender's
// clock, and the timestamp is dropped.
func parse5424(m *Message, b []byte) {
	var fields [5][]byte
	for i := range fields {
		fields[i], b = field(b)
	}
	host, app, procid := nilValue(fields[1]), nilValue(fields[2]), nilValue(fields[3])
	m.Host = string(host)
	if len(app) > 0 {
		m.Tag = string(app)
		if len(procid) > 0 {
			m.Tag += "[" + string(procid) + "]"
		}
	}
	sd, msg := structuredData(b)
	sd = dropTimeQuality(sd)
	msg = bytes.TrimPrefix(msg, []byte("\xef\xbb\xbf"))
	switch {
	case len(sd) == 0:
		m.Text = string(msg)
	case len(msg) == 0:
		m.Text = string(sd)
	default:
		m.Text = string(sd) + " " + string(msg)
	}
}

// field cuts b at the next space.
func field(b []byte) (f, rest []byte) {
	if i := bytes.IndexByte(b, ' '); i >= 0 {
		return b[:i], b[i+1:]
	}
	return b, nil
}

// nilValue is the RFC 5424 NILVALUE "-" as empty.
func nilValue(b []byte) []byte {
	if len(b) == 1 && b[0] == '-' {
		return nil
	}
	return b
}

// structuredData splits RFC 5424 STRUCTURED-DATA from the MSG after it. It
// is "-" (returned as empty) or one or more "[...]" elements, where a
// quoted value may hold an escaped "]". Input that breaks the grammar is
// returned whole as the message.
func structuredData(b []byte) (sd, msg []byte) {
	if len(b) == 0 {
		return nil, nil
	}
	if b[0] == '-' {
		if len(b) == 1 {
			return nil, nil
		}
		if b[1] == ' ' {
			return nil, b[2:]
		}
		return nil, b
	}
	if b[0] != '[' {
		return nil, b
	}
	i := 0
	for i < len(b) && b[i] == '[' {
		quoted, closed := false, false
		for i++; i < len(b); i++ {
			c := b[i]
			if quoted && c == '\\' && i+1 < len(b) {
				i++
				continue
			}
			if c == '"' {
				quoted = !quoted
			} else if c == ']' && !quoted {
				closed = true
				i++
				break
			}
		}
		if !closed {
			return nil, b
		}
	}
	if i < len(b) && b[i] == ' ' {
		return b[:i], b[i+1:]
	}
	if i < len(b) {
		return nil, b
	}
	return b, nil
}

// parse3164 reads "[TIMESTAMP ][HOSTNAME ]TAG: MSG", the part after <PRI>.
// The timestamp is "Mmm dd hh:mm:ss" or an RFC 3339 time. After one, the
// next word is the host unless it has the form of a tag ("name:" or
// "name[pid]:"). Without a timestamp only a tag is looked for, and the
// whole rest is the text when there is none.
func parse3164(m *Message, b []byte) {
	rest, stamped := skipTimestamp(b)
	if !stamped {
		if tag, msg, ok := cutTag(rest); ok {
			m.Tag, m.Text = tag, string(msg)
			return
		}
		m.Text = string(rest)
		return
	}
	if tag, msg, ok := cutTag(rest); ok {
		m.Tag, m.Text = tag, string(msg)
		return
	}
	host, after := field(rest)
	if len(host) == 0 {
		m.Text = string(rest)
		return
	}
	m.Host = string(nilValue(host))
	if tag, msg, ok := cutTag(after); ok {
		m.Tag, m.Text = tag, string(msg)
		return
	}
	m.Text = string(after)
}

// dropTimeQuality removes "[timeQuality ...]" elements from structured
// data that structuredData accepted.
func dropTimeQuality(sd []byte) []byte {
	if !bytes.Contains(sd, []byte("[timeQuality")) {
		return sd
	}
	var out []byte
	for len(sd) > 0 {
		n := elementLen(sd)
		el := sd[:n]
		if !bytes.HasPrefix(el, []byte("[timeQuality ")) && !bytes.Equal(el, []byte("[timeQuality]")) {
			out = append(out, el...)
		}
		sd = sd[n:]
	}
	return out
}

// elementLen is the length of the SD-ELEMENT at the start of sd, which
// structuredData has checked.
func elementLen(sd []byte) int {
	quoted := false
	for i := 1; i < len(sd); i++ {
		switch c := sd[i]; {
		case quoted && c == '\\' && i+1 < len(sd):
			i++
		case c == '"':
			quoted = !quoted
		case c == ']' && !quoted:
			return i + 1
		}
	}
	return len(sd)
}

var months = [...]string{"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"}

// skipTimestamp drops a leading RFC 3164 or RFC 3339 timestamp and the space
// after it.
func skipTimestamp(b []byte) ([]byte, bool) {
	// "Mmm dd hh:mm:ss " with the day space-padded, as in "Nov  7".
	if len(b) >= 16 && b[3] == ' ' && b[6] == ' ' && b[15] == ' ' {
		okMonth := false
		for _, mo := range months {
			if string(b[:3]) == mo {
				okMonth = true
				break
			}
		}
		if okMonth && isDay(b[4:6]) && isClock(b[7:15]) {
			return b[16:], true
		}
	}
	// An RFC 3339 time, as rsyslog and syslog-ng send in this form.
	if len(b) > 0 && b[0] >= '0' && b[0] <= '9' {
		word, rest := field(b)
		if _, err := time.Parse(time.RFC3339Nano, string(word)); err == nil && len(rest) > 0 {
			return rest, true
		}
	}
	return b, false
}

func isDay(b []byte) bool {
	d0, d1 := b[0], b[1]
	if d1 < '0' || d1 > '9' {
		return false
	}
	return d0 == ' ' || (d0 >= '0' && d0 <= '3')
}

func isClock(b []byte) bool {
	for i, c := range b {
		if i == 2 || i == 5 {
			if c != ':' {
				return false
			}
		} else if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// maxTag is the longest tag taken as one. RFC 3164 allows 32 characters;
// some programs send longer names.
const maxTag = 64

// cutTag reads a tag at the start of b: a word of at most maxTag bytes with
// no space, colon or bracket, an optional "[pid]", then ":" and the end or a
// space. It returns the tag without the colon and the text after it.
func cutTag(b []byte) (tag string, msg []byte, ok bool) {
	i := 0
	for i < len(b) && i <= maxTag {
		c := b[i]
		if c <= ' ' || c == ':' || c == '[' || c == ']' || c == 0x7f {
			break
		}
		i++
	}
	if i == 0 || i > maxTag {
		return "", nil, false
	}
	end := i
	if end < len(b) && b[end] == '[' {
		j := bytes.IndexByte(b[end:min(len(b), end+maxTag)], ']')
		if j < 2 {
			return "", nil, false
		}
		for _, c := range b[end+1 : end+j] {
			if c <= ' ' || c == '[' || c == ':' {
				return "", nil, false
			}
		}
		end += j + 1
	}
	if end >= len(b) || b[end] != ':' {
		return "", nil, false
	}
	tag = string(b[:end])
	rest := b[end+1:]
	if len(rest) == 0 {
		return tag, nil, true
	}
	if rest[0] != ' ' {
		return "", nil, false
	}
	return tag, rest[1:], true
}
