package syslog

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxLine is the most bytes Format writes for one message, newline
// included. journald splits a stdout line longer than its LineMax (48 KiB by
// default) and reads a level prefix at the start of each piece, so a longer
// line would let a sender choose the level of the second piece.
const MaxLine = 32 << 10

// Format renders m as one journal line for a unit with SyslogLevelPrefix=:
//
//	<severity>[host facility] tag: text
//
// peer stands in for a missing host. Control characters (CR, LF, NUL and
// the rest) become spaces, invalid UTF-8 becomes U+FFFD, and the line is cut
// to MaxLine, so a sender cannot start a line of its own.
func Format(m Message, peer string) []byte {
	sev := m.Severity
	if sev < 0 || sev > 7 {
		sev = DefaultSeverity
	}
	host := clean(m.Host, wordHost)
	if host == "" {
		host = clean(peer, wordHost)
	}
	if host == "" {
		host = "-"
	}
	tag := clean(m.Tag, wordTag)
	text := strings.TrimSpace(clean(m.Text, wordNone))

	var b strings.Builder
	b.Grow(len(host) + len(tag) + len(text) + 32)
	b.WriteByte('<')
	b.WriteString(strconv.Itoa(sev))
	b.WriteString(">[")
	b.WriteString(host)
	b.WriteByte(' ')
	b.WriteString(FacilityName(m.Facility))
	b.WriteByte(']')
	switch {
	case tag != "" && text != "":
		b.WriteString(" " + tag + ": " + text)
	case tag != "":
		b.WriteString(" " + tag + ":")
	case text != "":
		b.WriteString(" " + text)
	}
	return append(truncate(b.String(), MaxLine-1), '\n')
}

// clean replaces control characters with spaces and invalid UTF-8 with
// U+FFFD. In a word (host, tag) a space becomes '_', and so do brackets
// in the host, so neither can end the "[host facility]" part early.
func clean(s string, w word) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			r = ' '
		}
		switch {
		case w != wordNone && r == ' ':
			return '_'
		case w == wordHost && (r == '[' || r == ']'):
			return '_'
		}
		return r
	}, s)
}

type word int

const (
	wordNone word = iota
	wordHost
	wordTag
)

// truncate cuts s to at most n bytes on a rune boundary, ending it with
// "…" when anything was cut.
func truncate(s string, n int) []byte {
	if len(s) <= n {
		return []byte(s)
	}
	const mark = "…"
	cut := n - len(mark)
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return append([]byte(s[:cut]), mark...)
}
