package syslog

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
)

// MaxFrame is the largest message read, from a TCP frame or a UDP
// datagram: 64 KiB.
const MaxFrame = 64 << 10

// maxCountDigits is the most digits an RFC 6587 MSG-LEN may have here.
const maxCountDigits = 6

// NewFrameScanner reads syslog frames from a TCP stream. Each frame is
// either octet-counted (RFC 6587: "<len> <frame>") or ends with LF or NUL
// (a trailing CR is dropped). The method is chosen per frame from its first
// byte, so a stream may mix them. A delimited frame longer than max is cut
// to max bytes and the rest of it, up to the next delimiter, is dropped. An
// octet count above max is an error, and ends the stream. Empty frames are
// skipped.
func NewFrameScanner(r io.Reader, max int) *bufio.Scanner {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 4096), max+maxCountDigits+1)
	skipping := false
	sc.Split(func(data []byte, atEOF bool) (int, []byte, error) {
		if skipping {
			i := bytes.IndexAny(data, "\n\x00")
			if i < 0 {
				return len(data), nil, nil
			}
			skipping = false
			// An empty token, not nil: at EOF a nil one ends the scan
			// with the frames after it unread.
			return i + 1, []byte{}, nil
		}
		if len(data) == 0 {
			return 0, nil, nil
		}
		if n, digits, ok, more := octetCount(data, atEOF); more {
			return 0, nil, nil
		} else if ok {
			if n > max {
				return 0, nil, fmt.Errorf("octet-counted frame of %d bytes is over the %d limit", n, max)
			}
			start := digits + 1
			if len(data) < start+n {
				if atEOF {
					return len(data), nil, io.ErrUnexpectedEOF
				}
				return 0, nil, nil
			}
			return start + n, trimFrame(data[start : start+n]), nil
		}
		if i := bytes.IndexAny(data, "\n\x00"); i >= 0 {
			if i > max {
				skipping = true
				return max, trimFrame(data[:max]), nil
			}
			return i + 1, trimFrame(data[:i]), nil
		}
		if len(data) >= max {
			skipping = true
			return max, trimFrame(data[:max]), nil
		}
		if atEOF {
			return len(data), trimFrame(data), nil
		}
		return 0, nil, nil
	})
	return sc
}

// octetCount reads an RFC 6587 MSG-LEN and its space at the start of data:
// a digit 1-9, then up to maxCountDigits digits in all. more is true when
// data ends before that can be told.
func octetCount(data []byte, atEOF bool) (n, digits int, ok, more bool) {
	if data[0] < '1' || data[0] > '9' {
		return 0, 0, false, false
	}
	for i, c := range data {
		switch {
		case c >= '0' && c <= '9':
			if i == maxCountDigits {
				return 0, 0, false, false
			}
			n = n*10 + int(c-'0')
		case c == ' ':
			return n, i, true, false
		default:
			return 0, 0, false, false
		}
	}
	return 0, 0, false, !atEOF
}

// trimFrame drops a trailing CR, LF or NUL, which some senders add to an
// octet-counted frame or a datagram as well. An empty frame is returned
// as a non-nil empty slice, which the reader skips.
func trimFrame(b []byte) []byte {
	b = bytes.TrimRight(b, "\r\n\x00")
	if b == nil {
		return []byte{}
	}
	return b
}
