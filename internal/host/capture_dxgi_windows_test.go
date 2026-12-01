//go:build windows

package host

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"runtime"
	"testing"
	"time"
)

func TestDXGICopiesPaddedRowsAndRotations(t *testing.T) {
	src := []byte{
		1, 0, 0, 255, 2, 0, 0, 255, 0, 0, 0, 0,
		3, 0, 0, 255, 4, 0, 0, 255, 0, 0, 0, 0,
		5, 0, 0, 255, 6, 0, 0, 255,
	}
	cases := []struct {
		rotation uint32
		want     []byte
	}{
		{dxgiRotationIdentity, []byte{1, 2, 3, 4, 5, 6}},
		{dxgiRotation90, []byte{5, 3, 1, 6, 4, 2}},
		{dxgiRotation180, []byte{6, 5, 4, 3, 2, 1}},
		{dxgiRotation270, []byte{2, 4, 6, 1, 3, 5}},
	}
	pixels := make([]byte, 24)
	labels := make([]byte, 6)
	for _, tc := range cases {
		copyDXGIPixels(pixels, src, 2, 3, 12, tc.rotation)
		for i := range labels {
			labels[i] = pixels[i*4]
			if pixels[i*4+3] != 255 {
				t.Fatalf("rotation %d: lost a pixel at %d", tc.rotation, i)
			}
		}
		if !bytes.Equal(labels, tc.want) {
			t.Errorf("rotation %d: got %v, want %v", tc.rotation, labels, tc.want)
		}
	}
}

func TestWindowsInteractiveDesktopVideo(t *testing.T) {
	if os.Getenv("BOTORA_WINDOWS_DESKTOP_E2E") != "1" {
		t.Skip("set BOTORA_WINDOWS_DESKTOP_E2E=1 and add FFmpeg to PATH")
	}
	duration := 8 * time.Second
	if setting := os.Getenv("BOTORA_WINDOWS_DESKTOP_MEASURE_DURATION"); setting != "" {
		var err error
		duration, err = time.ParseDuration(setting)
		if err != nil || duration < time.Second {
			t.Fatalf("invalid measurement duration %q", setting)
		}
	}
	for quality, name := range []string{"1080p60", "1080p30"} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), duration+20*time.Second)
			defer cancel()
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			start := time.Now()
			video, err := OpenDesktopVideo(ctx, quality)
			if err != nil {
				t.Fatal(err)
			}
			defer video.Close()
			t.Logf("%dx%d %s first H.264 access unit in %s", video.Bounds.Dx(), video.Bounds.Dy(), video.Encoder, time.Since(start))
			start = time.Now()
			var frames, bytes int
			for time.Since(start) < duration {
				unit, err := video.Next()
				if err != nil {
					t.Fatal(err)
				}
				frames++
				bytes += len(unit)
			}
			elapsed := time.Since(start)
			runtime.ReadMemStats(&after)
			t.Logf("%d encoded frames in %.2fs (%.2f FPS), %.0f kb/s H.264 payload, Go heap at end %.1f MiB (%.1f MiB baseline)",
				frames, elapsed.Seconds(), float64(frames)/elapsed.Seconds(), float64(bytes*8)/1000/elapsed.Seconds(),
				float64(after.HeapAlloc)/(1<<20), float64(before.HeapAlloc)/(1<<20))
		})
	}
}

func TestDXGICapturesInteractiveWindowsDesktop(t *testing.T) {
	if os.Getenv("BOTORA_WINDOWS_DESKTOP_E2E") != "1" {
		t.Skip("set BOTORA_WINDOWS_DESKTOP_E2E=1 from an interactive Windows session")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	output, err := findDXGIPrimaryOutput(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer output.close()
	source, err := openDXGICapture(output)
	if err != nil {
		t.Fatal(err)
	}
	defer source.close()

	pixels := make([]byte, output.bounds.Dx()*output.bounds.Dy()*4)
	start := time.Now()
	for ctx.Err() == nil {
		changed, err := source.capture(pixels, 25, true)
		if err != nil {
			t.Fatal(err)
		}
		if changed {
			t.Logf("DXGI captured %dx%d from adapter %d output %d in %s", output.bounds.Dx(), output.bounds.Dy(), output.adapterIndex, output.outputIndex, time.Since(start))
			return
		}
	}
	t.Fatal(ctx.Err())
}

func TestWindowsRawDXGIFallbackEncodesWithSoftware(t *testing.T) {
	if os.Getenv("BOTORA_WINDOWS_DESKTOP_E2E") != "1" {
		t.Skip("set BOTORA_WINDOWS_DESKTOP_E2E=1 and add FFmpeg to PATH")
	}
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	profile := desktopVideoProfiles[2]
	output, err := findDXGIPrimaryOutput(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer output.close()
	input, err := openDXGIVideoReader(ctx, profile, output)
	if err != nil {
		t.Fatal(err)
	}
	defer input.close()
	video, err := startFFmpegDesktop(ctx, ffmpeg, input, profile, "libx264", desktopFFmpegAVIAvailable(ctx, ffmpeg))
	if err != nil {
		t.Fatal(err)
	}
	defer video.Close()
	for range 10 {
		unit, err := video.Next()
		if err != nil || len(unit) == 0 {
			t.Fatalf("missing H.264 access unit: %v", err)
		}
	}
}
