package server

import (
	"bytes"
	"io"
	"net"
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

// nvaCompatConn rewrites an incoming "METHOD /path NVA/1.0\r\n" request line
// to "METHOD /path HTTP/1.0\r\nX-CastDeck-NVA: 1\r\n" so Go's net/http parser
// routes NVA/1.0 requests to /nva/ without rejecting the non-HTTP protocol token.
type nvaCompatConn struct {
	net.Conn
	checked bool
	buf     []byte
}

func newNVACompatConn(c net.Conn) *nvaCompatConn {
	return &nvaCompatConn{Conn: c}
}

func (c *nvaCompatConn) Read(p []byte) (int, error) {
	if !c.checked {
		c.checked = true
		var line []byte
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
				if len(line) == 0 {
					return 0, err
				}
				if err != io.EOF {
					c.buf = line
					return c.drainBuf(p), nil
				}
				break
			}
		}
		if bytes.Contains(line, []byte(" NVA/1.0")) {
			rewritten := bytes.Replace(line, []byte(" NVA/1.0"), []byte(" HTTP/1.0"), 1)
			rewritten = append(rewritten, []byte("X-CastDeck-NVA: 1\r\n")...)
			c.buf = rewritten
		} else {
			c.buf = line
		}
	}
	if len(c.buf) > 0 {
		return c.drainBuf(p), nil
	}
	return c.Conn.Read(p)
}

func (c *nvaCompatConn) drainBuf(p []byte) int {
	n := copy(p, c.buf)
	c.buf = c.buf[n:]
	return n
}
