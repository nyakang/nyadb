package manticore

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestNativeWarningCountsUseOriginalOKAndEOFLayouts(t *testing.T) {
	cases := []struct {
		name   string
		packet []byte
		count  uint16
	}{
		{"legacy EOF", []byte{0xfe, 7, 0, 2, 0}, 7},
		{"deprecated EOF with info", append([]byte{0xfe, 0, 0, 2, 0, 1, 0}, bytes.Repeat([]byte{'x'}, 100)...), 1},
		{"clean deprecated EOF", []byte{0xfe, 0, 0, 2, 0, 0, 0}, 0},
		{"OK with wide native counts", []byte{0, 0xfc, 7, 1, 0xfe, 1, 2, 3, 4, 5, 6, 7, 8, 2, 0, 19, 0}, 19},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := packetWarnings(c.packet[:min(len(c.packet), 32)], len(c.packet))
			if err != nil || got != c.count {
				t.Fatal(got, err)
			}
		})
	}
	for _, p := range [][]byte{nil, {0xff, 1, 2, 3, 4}, {0xfe, 0}, {0, 0xfb, 0, 2, 0, 0, 0}, {0, 0xfe, 0, 0}, {0, 0, 0, 2}} {
		if _, err := packetWarnings(p, len(p)); err == nil {
			t.Fatalf("malformed terminal accepted: %x", p)
		}
	}
}

func TestNativeWarningCaptureIsBoundedAcrossFragmentedRowsAndResets(t *testing.T) {
	packet := func(payload []byte) []byte {
		out := make([]byte, 4+len(payload))
		binary.LittleEndian.PutUint32(out, uint32(len(payload)))
		out[3] = 1
		copy(out[4:], payload)
		return out
	}
	row := bytes.Repeat([]byte{'r'}, 1<<20)
	terminal := append([]byte{0xfe, 0, 0, 2, 0, 1, 0}, bytes.Repeat([]byte{'i'}, 100)...)
	data := append(packet(row), packet(terminal)...)
	for _, size := range []int{1, 3, 7, 4096, len(data)} {
		wire := &warningWire{}
		c := &warningConnection{wire: wire}
		wire.observe(packet([]byte("authentication bytes are never retained")))
		if wire.lastBytes != 0 || wire.prefixBytes != 0 {
			t.Fatal("handshake observed")
		}
		c.beginWarnings()
		for i := 0; i < len(data); i += size {
			wire.observe(data[i:min(len(data), i+size)])
		}
		if got, err := c.originalWarnings(); err != nil || got != 1 || wire.lastBytes != 32 {
			t.Fatal(size, got, err, wire.lastBytes)
		}
		c.beginWarnings()
		if _, err := c.originalWarnings(); err == nil {
			t.Fatal("previous warning leaked before new acknowledgement")
		}
		clean := packet([]byte{0xfe, 0, 0, 2, 0, 0, 0})
		wire.observe(clean[:len(clean)-1])
		if _, err := c.originalWarnings(); err == nil {
			t.Fatal("partial terminal accepted")
		}
		wire.observe(clean[len(clean)-1:])
		if got, err := c.originalWarnings(); err != nil || got != 0 {
			t.Fatal("clean acknowledgement inherited previous warnings", got, err)
		}
	}
}
