package httpd

// Minimal RFC 6455 WebSocket implementation (server side only). The project
// keeps a stdlib-only dependency footprint, so instead of gorilla/websocket
// we implement just what the browser terminal needs: one upgraded
// connection, binary frames in both directions, ping/pong, close.

import (
	"bufio"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
)

const wsGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

var (
	errWSBadHandshake = errors.New("bad websocket handshake")
	errWSMaxFrame     = errors.New("websocket frame too large")
	errWSClosed       = errors.New("websocket connection closed")
)

// wsConn wraps an upgraded connection with framed message I/O.
type wsConn struct {
	w    *bufio.ReadWriter
	nc   net.Conn
	mu   sync.Mutex // serializes writes (reader and ping loops both write)
	closed bool
}

// upgrader upgrades r/w to a WebSocket connection after verifying the
// handshake and the Origin (CSRF defence: browsers always send Origin on WS,
// cross-site scripts cannot forge it, and SameSite cookies only flow on
// same-site requests).
func upgrader(r *http.Request, w http.ResponseWriter) (*wsConn, error) {
	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") ||
		!strings.Contains(strings.ToLower(r.Header.Get("Connection")), "upgrade") {
		return nil, errWSBadHandshake
	}
	key := r.Header.Get("Sec-WebSocket-Key")
	if key == "" {
		return nil, errWSBadHandshake
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return nil, errWSBadHandshake
	}
	if !sameOrigin(origin, r.Host) {
		return nil, fmt.Errorf("origin %q not allowed", origin)
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		return nil, errors.New("connection does not support hijacking")
	}
	nc, rw, err := hj.Hijack()
	if err != nil {
		return nil, err
	}
	resp := "HTTP/1.1 101 Switching Protocols\r\n" +
		"Upgrade: websocket\r\n" +
		"Connection: Upgrade\r\n" +
		"Sec-WebSocket-Accept: " + wsAccept(key) + "\r\n\r\n"
	if _, err := io.WriteString(rw, resp); err != nil {
		nc.Close()
		return nil, err
	}
	return &wsConn{w: bufio.NewReadWriter(bufio.NewReader(nc), bufio.NewWriter(nc)), nc: nc}, nil
}

func wsAccept(key string) string {
	h := sha1.New() //nolint:gosec // handshake algorithm mandated by RFC 6455
	h.Write([]byte(key + wsGUID))
	return base64.StdEncoding.EncodeToString(h.Sum(nil))
}

func sameOrigin(origin, host string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	return strings.EqualFold(u.Host, host)
}

// ReadMessage returns the next full data frame's payload. Control frames
// (ping/pong/close) are handled internally.
func (c *wsConn) ReadMessage() ([]byte, error) {
	for {
		frame, opcode, err := c.readFrame()
		if err != nil {
			return nil, err
		}
		switch opcode {
		case opBinary, opText:
			return frame, nil
		case opPing:
			if err := c.writeFrame(opPong, frame); err != nil {
				return nil, err
			}
		case opPong:
			// ignore: liveness reply
		case opClose:
			_ = c.writeFrame(opClose, nil)
			return nil, errWSClosed
		}
	}
}

// WriteMessage sends one binary data frame.
func (c *wsConn) WriteMessage(payload []byte) error {
	return c.writeFrame(opBinary, payload)
}

func (c *wsConn) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.closed {
		c.closed = true
		_ = c.writeFrame(opClose, nil)
	}
	return c.nc.Close()
}

const (
	opContinuation = 0x0
	opText         = 0x1
	opBinary       = 0x2
	opClose        = 0x8
	opPing         = 0x9
	opPong         = 0xA
)

func (c *wsConn) readFrame() ([]byte, byte, error) {
	hdr := make([]byte, 2)
	if _, err := io.ReadFull(c.w, hdr); err != nil {
		return nil, 0, err
	}
	opcode := hdr[0] & 0x0F
	masked := hdr[1]&0x80 != 0
	length := int64(hdr[1] & 0x7F)
	switch length {
	case 126:
		ext := make([]byte, 2)
		if _, err := io.ReadFull(c.w, ext); err != nil {
			return nil, 0, err
		}
		length = int64(ext[0])<<8 | int64(ext[1])
	case 127:
		ext := make([]byte, 8)
		if _, err := io.ReadFull(c.w, ext); err != nil {
			return nil, 0, err
		}
		length = int64(ext[0])<<56 | int64(ext[1])<<48 | int64(ext[2])<<40 |
			int64(ext[3])<<32 | int64(ext[4])<<24 | int64(ext[5])<<16 |
			int64(ext[6])<<8 | int64(ext[7])
	}
	if length < 0 || length > 16*1024*1024 {
		return nil, 0, errWSMaxFrame
	}
	var maskKey []byte
	if masked {
		maskKey = make([]byte, 4)
		if _, err := io.ReadFull(c.w, maskKey); err != nil {
			return nil, 0, err
		}
	}
	payload := make([]byte, length)
	if _, err := io.ReadFull(c.w, payload); err != nil {
		return nil, 0, err
	}
	if masked {
		for i := range payload {
			payload[i] ^= maskKey[i%4]
		}
	}
	return payload, opcode, nil
}

func (c *wsConn) writeFrame(opcode byte, payload []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errWSClosed
	}
	hdr := []byte{0x80 | opcode}
	n := len(payload)
	switch {
	case n < 126:
		hdr = append(hdr, byte(n))
	case n < 65536:
		hdr = append(hdr, 126, byte(n>>8), byte(n))
	default:
		hdr = append(hdr, 127, 0, 0, 0, 0, 0, 0, 0, 0, byte(n>>56), byte(n>>48), byte(n>>40), byte(n>>32), byte(n>>24), byte(n>>16), byte(n>>8), byte(n))
	}
	if _, err := c.w.Write(hdr); err != nil {
		return err
	}
	_, err := c.w.Write(payload)
	if err != nil {
		return err
	}
	return c.w.Flush()
}

// wsSession couples a browser terminal connection to its shell streams:
// pump copies shell stdout to the websocket; Close stops everything once.
type wsSession struct {
	ws   *wsConn
	in   io.ReadCloser  // shell stdout
	out  io.WriteCloser // shell stdin
	once sync.Once
}

func (s *wsSession) pump() {
	buf := make([]byte, 32*1024)
	for {
		n, err := s.in.Read(buf)
		if n > 0 {
			if werr := s.ws.WriteMessage(buf[:n]); werr != nil {
				break
			}
		}
		if err != nil {
			break
		}
	}
	s.Close()
}

func (s *wsSession) Close() {
	s.once.Do(func() {
		_ = s.out.Close()
		_ = s.in.Close()
		_ = s.ws.Close()
	})
}