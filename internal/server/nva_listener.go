package server

import (
	"bytes"
	"net"
	"strings"
)

type nvaListener struct {
	net.Listener
}

func wrapNVAListener(ln net.Listener) net.Listener {
	return &nvaListener{Listener: ln}
}

func (l *nvaListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return newNVACompatConn(conn), nil
}

// nvaCompatConn makes Go's net/http parser accept Bilibili NVA session requests.
//
// The Bilibili client opens every casting session with a non-standard request
// line, e.g. "SETUP /projection HTTP/1.0" (some versions use "NVA/1.0" as the
// protocol token instead of HTTP). net/http understands the SETUP method token
// but routes by path, so "/projection" would fall through to the catch-all
// settings handler and the NVA session would never be established.
//
// To mirror the upstream Python implementation (which dispatches NVA purely by
// method name and never validates the path) we:
//   - treat SETUP / RESTORE / STARTRESTORE requests, or any request whose
//     protocol token contains "NVA", as an NVA session;
//   - rewrite the request line to /nva/ (the NVA handler) with a syntactically
//     valid HTTP/1.0 request line;
//   - remember the client's original protocol token so the handler can echo it
//     back, and mark the request with X-CastDeck-NVA so the gzip middleware and
//     the NVA handler can recognise it.
type nvaCompatConn struct {
	net.Conn
	checked bool
	buf     []byte
}

func newNVACompatConn(c net.Conn) *nvaCompatConn {
	return &nvaCompatConn{Conn: c}
}

func isNVAMethod(method string) bool {
	switch strings.ToUpper(method) {
	case "SETUP", "RESTORE", "STARTRESTORE":
		return true
	}
	return false
}

func (c *nvaCompatConn) Read(p []byte) (int, error) {
	if !c.checked {
		c.checked = true
		c.buf = rewriteRequestLine(c.readLine())
	}
	if len(c.buf) > 0 {
		return c.drainBuf(p), nil
	}
	return c.Conn.Read(p)
}

// readLine reads a single LF-terminated line (up to 2048 bytes) from the conn.
func (c *nvaCompatConn) readLine() []byte {
	line := make([]byte, 0, 64)
	one := make([]byte, 1)
	for len(line) < 2048 {
		n, err := c.Conn.Read(one)
		if n > 0 {
			line = append(line, one[0])
			if one[0] == '\n' {
				break
			}
		}
		if err != nil {
			break
		}
	}
	return line
}

func rewriteRequestLine(line []byte) []byte {
	trimmed := strings.TrimRight(string(line), "\r\n")
	parts := strings.Fields(trimmed)
	if len(parts) < 3 {
		return line
	}
	method := parts[0]
	proto := parts[len(parts)-1]
	if !isNVAMethod(method) && !strings.Contains(proto, "NVA") {
		return line
	}
	var b bytes.Buffer
	// Force the path to /nva/ so ServeMux routes to the NVA handler regardless
	// of the path the client chose (e.g. /projection).
	b.WriteString(method)
	b.WriteString(" /nva/session HTTP/1.0\r\n")
	b.WriteString("X-CastDeck-NVA: 1\r\n")
	b.WriteString("X-CastDeck-NVA-Protocol: ")
	b.WriteString(proto)
	b.WriteString("\r\n")
	return b.Bytes()
}

func (c *nvaCompatConn) drainBuf(p []byte) int {
	n := copy(p, c.buf)
	c.buf = c.buf[n:]
	return n
}
