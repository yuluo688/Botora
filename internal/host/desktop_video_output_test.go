package host

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"testing"
)

const desktopAVIHeader = "RIFF\xff\xff\xff\xffAVI LIST\xff\xff\xff\xffmovi"

func TestDesktopAVIReaderReturnsPacketWithoutReadingFollowingFrame(t *testing.T) {
	first := []byte{0, 0, 0, 1, 9, 16, 0, 0, 1, 5, 1}
	second := []byte{0, 0, 1, 9, 48, 0, 0, 1, 1, 2}
	data := []byte("RIFF\xff\xff\xff\xffAVI JUNK\x01\x00\x00\x00\x07\x00LIST\xff\xff\xff\xffmovi")
	for _, unit := range [][]byte{nil, first, second} {
		data = append(data, "00dc"...)
		data = binary.LittleEndian.AppendUint32(data, uint32(len(unit)))
		data = append(data, unit...)
		if len(unit)%2 != 0 {
			data = append(data, 0)
		}
	}
	stream := bytes.NewReader(data)
	reader := &desktopAVIReader{Reader: stream}
	got, err := reader.ReadAccessUnit()
	if err != nil || !bytes.Equal(got, first) || stream.Len() != 8+len(second) {
		t.Fatalf("first packet = %x, error = %v, remaining bytes = %d", got, err, stream.Len())
	}
	got, err = reader.ReadAccessUnit()
	if err != nil || !bytes.Equal(got, second) {
		t.Fatalf("second packet = %x, error = %v", got, err)
	}
	if _, err := reader.ReadAccessUnit(); !errors.Is(err, io.EOF) {
		t.Fatalf("expected EOF after final packet, got %v", err)
	}
}

func TestDesktopAVIReaderRejectsOversizedPacket(t *testing.T) {
	data := binary.LittleEndian.AppendUint32([]byte(desktopAVIHeader+"00dc"), maxDesktopAccessUnit+1)
	reader := &desktopAVIReader{Reader: bytes.NewReader(data)}
	if _, err := reader.ReadAccessUnit(); err == nil || errors.Is(err, io.EOF) {
		t.Fatalf("expected a length error without reading the packet body, got %v", err)
	}
}
