package host

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"strings"
)

const maxDesktopAccessUnit = 8 << 20

func desktopFFmpegAVIAvailable(ctx context.Context, ffmpeg string) bool {
	out, err := desktopVideoCommand(ctx, ffmpeg, "-hide_banner", "-muxers").Output()
	if err != nil {
		return false
	}
	for line := range strings.Lines(string(out)) {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "E" && fields[1] == "avi" {
			return true
		}
	}
	return false
}

// FFmpeg's non-seekable AVI output wraps each H.264 packet in a length-prefixed
// video chunk. Unlike raw Annex B, its receiver does not need the next frame
// to identify the current frame's end.
type desktopAVIReader struct {
	io.Reader
	started bool
	unit    []byte
}

func (r *desktopAVIReader) readHeader() error {
	var riff [12]byte
	if _, err := io.ReadFull(r.Reader, riff[:]); err != nil {
		return err
	}
	if string(riff[:4]) != "RIFF" || string(riff[8:]) != "AVI " {
		return errors.New("桌面视频未收到有效的 AVI 文件头")
	}
	remaining := int64(1 << 20)
	var header [8]byte
	for remaining >= int64(len(header)) {
		if _, err := io.ReadFull(r.Reader, header[:]); err != nil {
			return err
		}
		remaining -= int64(len(header))
		size := int64(binary.LittleEndian.Uint32(header[4:]))
		if string(header[:4]) == "LIST" && size >= 4 && remaining >= 4 {
			var list [4]byte
			if _, err := io.ReadFull(r.Reader, list[:]); err != nil {
				return err
			}
			if string(list[:]) == "movi" {
				return nil
			}
			size -= int64(len(list))
			remaining -= int64(len(list))
		}
		size += size & 1 // RIFF chunks align to an even byte offset.
		if size > remaining {
			break
		}
		if _, err := io.CopyN(io.Discard, r.Reader, size); err != nil {
			return err
		}
		remaining -= size
	}
	return errors.New("桌面视频未收到有效的 AVI 媒体块")
}

func (r *desktopAVIReader) ReadAccessUnit() ([]byte, error) {
	if !r.started {
		if err := r.readHeader(); err != nil {
			return nil, err
		}
		r.started = true
	}
	var chunk [8]byte
	for {
		if _, err := io.ReadFull(r.Reader, chunk[:]); err != nil {
			return nil, err
		}
		if string(chunk[:4]) != "00dc" {
			return nil, errors.New("桌面视频收到意外的 AVI 数据块")
		}
		size := binary.LittleEndian.Uint32(chunk[4:])
		if size == 0 {
			continue // AVI can emit an empty chunk to represent a skipped frame.
		}
		if size > maxDesktopAccessUnit {
			return nil, errors.New("桌面视频编码帧超出大小限制")
		}
		length := int(size + (size & 1))
		if cap(r.unit) < length {
			r.unit = make([]byte, length, max(length, min(cap(r.unit)*2, maxDesktopAccessUnit)))
		}
		r.unit = r.unit[:length]
		if _, err := io.ReadFull(r.Reader, r.unit); err != nil {
			return nil, err
		}
		unit := r.unit[:size]
		if len(unit) < 5 || !bytes.HasPrefix(unit, []byte{0, 0, 1}) && !bytes.HasPrefix(unit, []byte{0, 0, 0, 1}) {
			return nil, errors.New("桌面视频 AVI 数据块不含有效的 H.264 编码帧")
		}
		return unit, nil
	}
}
