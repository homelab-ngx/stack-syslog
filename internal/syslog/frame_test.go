package syslog

import (
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

func scanAll(t *testing.T, r io.Reader, max int) ([]string, error) {
	t.Helper()
	sc := NewFrameScanner(r, max)
	var got []string
	for sc.Scan() {
		if len(sc.Bytes()) > 0 {
			got = append(got, sc.Text())
		}
	}
	return got, sc.Err()
}

func TestFrameScanner(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []string
	}{
		{"newline", "<13>a: one\n<13>a: two\n", []string{"<13>a: one", "<13>a: two"}},
		{"crlf", "<13>a: one\r\n<13>a: two\r\n", []string{"<13>a: one", "<13>a: two"}},
		{"nul", "<13>a: one\x00<13>a: two\x00", []string{"<13>a: one", "<13>a: two"}},
		{"last frame without delimiter", "<13>a: one\n<13>a: two", []string{"<13>a: one", "<13>a: two"}},
		{"empty frames skipped", "\n\n<13>x\n\x00\r\n", []string{"<13>x"}},
		{"octet counted", "10 <13>a: one10 <13>a: two", []string{"<13>a: one", "<13>a: two"}},
		{"octet counted holds a newline", "11 <13>a: o\nne10 <13>a: two", []string{"<13>a: o\nne", "<13>a: two"}},
		{"octet counted then newline", "10 <13>a: one\n10 <13>a: two\n", []string{"<13>a: one", "<13>a: two"}},
		{"mixed", "10 <13>a: one<13>a: two\n", []string{"<13>a: one", "<13>a: two"}},
		{"digits without a space are text", "2026-11-27 text\n", []string{"2026-11-27 text"}},
		{"leading zero is text", "05 <13>x\n", []string{"05 <13>x"}},
		{"too many digits is text", "1234567 x\n", []string{"1234567 x"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// One byte per read too, so every split point is tried.
			for _, r := range []io.Reader{strings.NewReader(c.in), iotest.OneByteReader(strings.NewReader(c.in))} {
				got, err := scanAll(t, r, 1024)
				if err != nil {
					t.Fatalf("err %v", err)
				}
				if strings.Join(got, "|") != strings.Join(c.want, "|") {
					t.Fatalf("got %q, want %q", got, c.want)
				}
			}
		})
	}
}

func TestFrameScannerLongDelimited(t *testing.T) {
	long := strings.Repeat("x", 100)
	got, err := scanAll(t, strings.NewReader(long+"\n<13>next\n"+long+"yz\n<13>last"), 64)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{long[:64], "<13>next", long[:64], "<13>last"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestFrameScannerLongJustOverLimit(t *testing.T) {
	// The delimiter is already in the buffer, just past the limit.
	in := strings.Repeat("x", 66) + "\n<13>next\n"
	got, err := scanAll(t, strings.NewReader(in), 64)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{strings.Repeat("x", 64), "<13>next"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestFrameScannerCountOverLimit(t *testing.T) {
	got, err := scanAll(t, strings.NewReader("5 <13>a99 "+strings.Repeat("x", 99)), 64)
	if err == nil || !strings.Contains(err.Error(), "over the 64 limit") {
		t.Fatalf("err %v, want the limit", err)
	}
	if len(got) != 1 || got[0] != "<13>a" {
		t.Fatalf("got %q before the error", got)
	}
}

func TestFrameScannerShortCount(t *testing.T) {
	_, err := scanAll(t, strings.NewReader("20 <13>short"), 64)
	if err != io.ErrUnexpectedEOF {
		t.Fatalf("err %v, want unexpected EOF", err)
	}
}
