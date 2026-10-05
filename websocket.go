package main

import (
	"bufio"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const websocketGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

type websocketConn struct {
	net.Conn
	mu sync.Mutex
}

func websocketAccept(key string) string {
	sum := sha1.Sum([]byte(key + websocketGUID))
	return base64.StdEncoding.EncodeToString(sum[:])
}

func upgradeWebsocket(w http.ResponseWriter, r *http.Request) (*websocketConn, error) {
	if r.Method != http.MethodGet || !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") || !headerToken(r.Header.Get("Connection"), "upgrade") {
		return nil, fmt.Errorf("websocket upgrade required")
	}
	key := r.Header.Get("Sec-WebSocket-Key")
	decodedKey, keyErr := base64.StdEncoding.DecodeString(key)
	if r.Header.Get("Sec-WebSocket-Version") != "13" || keyErr != nil || len(decodedKey) != 16 {
		return nil, fmt.Errorf("invalid websocket handshake")
	}
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		return nil, fmt.Errorf("websocket unsupported")
	}
	conn, rw, err := hijacker.Hijack()
	if err != nil {
		return nil, err
	}
	_, err = fmt.Fprintf(rw, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n", websocketAccept(key))
	if err == nil {
		err = rw.Flush()
	}
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return &websocketConn{Conn: conn}, nil
}

func headerToken(value, wanted string) bool {
	for _, token := range strings.Split(value, ",") {
		if strings.EqualFold(strings.TrimSpace(token), wanted) {
			return true
		}
	}
	return false
}

func (c *websocketConn) writeFrame(opcode byte, payload []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	header := []byte{0x80 | opcode}
	switch n := len(payload); {
	case n < 126:
		header = append(header, byte(n))
	case n <= 65535:
		header = append(header, 126, byte(n>>8), byte(n))
	default:
		header = append(header, 127, 0, 0, 0, 0, byte(uint64(n)>>24), byte(n>>16), byte(n>>8), byte(n))
	}
	if _, err := c.Write(header); err != nil {
		return err
	}
	_, err := c.Write(payload)
	return err
}

func (c *websocketConn) readUntilClosed(done chan<- struct{}) {
	defer close(done)
	reader := bufio.NewReader(c)
	for {
		_ = c.SetReadDeadline(time.Now().Add(45 * time.Second))
		first, err := reader.ReadByte()
		if err != nil {
			return
		}
		second, err := reader.ReadByte()
		if err != nil {
			return
		}
		opcode, masked, length := first&0x0f, second&0x80 != 0, uint64(second&0x7f)
		if length == 126 {
			var b [2]byte
			if _, err = io.ReadFull(reader, b[:]); err != nil {
				return
			}
			length = uint64(binary.BigEndian.Uint16(b[:]))
		} else if length == 127 {
			var b [8]byte
			if _, err = io.ReadFull(reader, b[:]); err != nil {
				return
			}
			length = binary.BigEndian.Uint64(b[:])
		}
		if !masked || length > 1<<20 {
			return
		}
		var mask [4]byte
		if _, err = io.ReadFull(reader, mask[:]); err != nil {
			return
		}
		payload := make([]byte, int(length))
		if _, err = io.ReadFull(reader, payload); err != nil {
			return
		}
		for i := range payload {
			payload[i] ^= mask[i%4]
		}
		switch opcode {
		case 0x8:
			_ = c.writeFrame(0x8, nil)
			return
		case 0x9:
			if c.writeFrame(0xA, payload) != nil {
				return
			}
		}
	}
}
