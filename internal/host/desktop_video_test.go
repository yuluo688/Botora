package host

import (
	"bytes"
	"errors"
	"image"
	"io"
	"testing"
	"testing/iotest"
)

func TestDesktopAccessUnitsPreserveFrameBoundaries(t *testing.T) {
	first := []byte{0, 0, 0, 1, 9, 0x10, 0, 0, 1, 0x67, 17, 0, 0, 1, 0x65, 33}
	second := []byte{0, 0, 1, 9, 0x30, 0, 0, 1, 0x41, 44}
	third := []byte{0, 0, 0, 1, 9, 0x30, 0, 0, 1, 0x41, 55}
	encoded := bytes.Join([][]byte{first, second, third}, nil)
	for _, source := range []io.Reader{bytes.NewReader(encoded), iotest.OneByteReader(bytes.NewReader(encoded)),
		iotest.DataErrReader(bytes.NewReader(encoded))} {
		stream := desktopAccessUnits{reader: source}
		for _, want := range [][]byte{first, second, third} {
			got, err := stream.next()
			if err != nil || !bytes.Equal(got, want) {
				t.Fatalf("access unit = %x, %v, want %x", got, err, want)
			}
		}
		if _, err := stream.next(); !errors.Is(err, io.EOF) {
			t.Fatalf("expected EOF, got %v", err)
		}
	}
}

func TestDesktopVideoReportsEndedSessionOnReadFailure(t *testing.T) {
	video := DesktopVideo{units: desktopAccessUnits{reader: bytes.NewReader(nil)}}
	if _, err := video.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("ordinary end of capture returned %v", err)
	}
	video.input.SessionError = func() error { return ErrDesktopConsent }
	if _, err := video.Next(); !errors.Is(err, ErrDesktopConsent) {
		t.Fatalf("ended session returned %v", err)
	}
}

func TestDesktopVideoSizeWithinProfile(t *testing.T) {
	for _, tc := range []struct {
		bounds   image.Rectangle
		expected image.Point
	}{
		{image.Rect(-1920, 0, 0, 1080), image.Pt(1920, 1080)},
		{image.Rect(0, 0, 3840, 2160), image.Pt(1920, 1080)},
		{image.Rect(0, 0, 1080, 1920), image.Pt(606, 1080)},
		{image.Rect(0, 0, 801, 605), image.Pt(800, 604)},
	} {
		w, h := desktopVideoSize(tc.bounds, desktopVideoProfiles[0])
		if image.Pt(w, h) != tc.expected {
			t.Errorf("size for %v = %dx%d, want %v", tc.bounds, w, h, tc.expected)
		}
	}
}

func TestDesktopVideoFilterKeepsNativeFramesAndPacesTimestamps(t *testing.T) {
	profile := desktopVideoProfiles[0]
	input := desktopVideoInput{Bounds: image.Rect(0, 0, 3840, 2160), HardwareFrames: true}
	if got := desktopVideoFilter(input, profile, "d3d11_qsv"); got !=
		"hwmap=derive_device=qsv,vpp_qsv=w=1920:h=1080:format=nv12:async_depth=1,setsar=1,settb=1/60,setpts=N" {
		t.Fatalf("DXGI-to-QSV filter = %q", got)
	}
	input.HardwareFrames = false
	input.Size = image.Pt(1920, 1080)
	if got := desktopVideoFilter(input, profile, "libx264"); got != "format=yuv420p,setsar=1,settb=1/60,setpts=N" {
		t.Fatalf("filter for already scaled capture = %q", got)
	}
}
