package manticore

import (
	"database/sql/driver"
	"encoding/binary"
	"errors"
	"net"
	"sync"
)

// warningConnection retains only a bounded prefix of the final packet of an
// explicitly observed command. Handshakes are never observed. Driver decoding
// and ownership remain unchanged; this fills its omitted warning-count field.
type warningConnection struct {
	driver.Conn
	driver.ExecerContext
	driver.QueryerContext
	driver.Validator
	wire *warningWire
}

// Parsing uses fixed storage regardless of row size. After the driver finishes
// a successful command, the last complete packet must be its original OK/EOF.
type warningWire struct {
	net.Conn
	mu                    sync.Mutex
	enabled               bool
	header                [4]byte
	headerBytes           int
	remaining, length     int
	prefix                [32]byte
	prefixBytes           int
	last                  [32]byte
	lastBytes, lastLength int
	complete              bool
}

func (w *warningWire) Read(p []byte) (int, error) {
	n, err := w.Conn.Read(p)
	if n > 0 {
		w.observe(p[:n])
	}
	return n, err
}

func (w *warningWire) observe(p []byte) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.enabled {
		return
	}
	for len(p) > 0 {
		if w.headerBytes < 4 {
			n := copy(w.header[w.headerBytes:], p)
			w.headerBytes += n
			p = p[n:]
			if w.headerBytes < 4 {
				return
			}
			w.length = int(w.header[0]) | int(w.header[1])<<8 | int(w.header[2])<<16
			w.remaining = w.length
			w.prefixBytes = 0
			w.complete = false
		}
		n := min(w.remaining, len(p))
		w.prefixBytes += copy(w.prefix[w.prefixBytes:], p[:n])
		w.remaining -= n
		p = p[n:]
		if w.remaining == 0 {
			w.last = w.prefix
			w.lastBytes = w.prefixBytes
			w.lastLength = w.length
			w.complete = true
			w.headerBytes = 0
		}
	}
}

func (c *warningConnection) beginWarnings() {
	w := c.wire
	w.mu.Lock()
	defer w.mu.Unlock()
	// The previous driver command has consumed and closed its rows. No partially
	// read packet can belong to this next command or a replacement connection.
	w.enabled = true
	w.headerBytes = 0
	w.remaining = 0
	w.length = 0
	w.prefixBytes = 0
	w.lastBytes = 0
	w.lastLength = 0
	w.complete = false
	clear(w.header[:])
	clear(w.prefix[:])
	clear(w.last[:])
}

func (c *warningConnection) originalWarnings() (uint16, error) {
	w := c.wire
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.enabled || !w.complete || w.headerBytes != 0 || w.remaining != 0 {
		return 0, errors.New("original native warning count unavailable")
	}
	return packetWarnings(w.last[:w.lastBytes], w.lastLength)
}

func packetWarnings(p []byte, length int) (uint16, error) {
	invalid := errors.New("original native warning count unavailable")
	if length < 1 || len(p) < 1 {
		return 0, invalid
	}
	if p[0] == 0xfe && length == 5 && len(p) >= 5 {
		return binary.LittleEndian.Uint16(p[1:3]), nil
	}
	if p[0] != 0x00 && p[0] != 0xfe {
		return 0, invalid
	}
	// Both OK variants contain affected_rows, last_insert_id, status_flags and
	// warnings. Optional informational/session text is not part of this count.
	i := 1
	for n := 0; n < 2; n++ {
		if i >= len(p) {
			return 0, invalid
		}
		size := 1
		switch p[i] {
		case 0xfb, 0xff:
			return 0, invalid
		case 0xfc:
			size = 3
		case 0xfd:
			size = 4
		case 0xfe:
			size = 9
		}
		if i+size > len(p) {
			return 0, invalid
		}
		i += size
	}
	if i+4 > len(p) || i+4 > length {
		return 0, invalid
	}
	return binary.LittleEndian.Uint16(p[i+2 : i+4]), nil
}
