package host

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image/jpeg"
	"io"
	"mime/multipart"
	"os/exec"
	"time"
)

// Wayland's authorized PipeWire source also carries compatibility video on
// browsers and networks where H.264 could not be negotiated.
func (c *ScreenCast) runDesktopJPEG() {
	defer close(c.done)
	if err := c.pipeDesktopJPEG(); err != nil && c.ctx.Err() == nil {
		c.setErr(err)
	}
}

func (c *ScreenCast) pipeDesktopJPEG() error {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		return errors.New("Wayland 兼容画面需要 FFmpeg")
	}
	profile := desktopVideoProfile{Width: 1280, Height: 720, FPS: 10}
	input, err := openDesktopVideoInputForCast(c.ctx, c.ctx, profile)
	if err != nil {
		return err
	}
	defer c.useJPEGInput(&input)()
	encodeCtx, stop := context.WithCancel(c.ctx)
	defer stop()
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-filter_threads", "2"}
	args = append(args, input.Args...)
	w, h := desktopVideoSize(input.Bounds, profile)
	args = append(args, "-map", "0:v:0", "-an", "-vf", fmt.Sprintf("scale=%d:%d:flags=fast_bilinear", w, h),
		"-c:v", "mjpeg", "-threads", "2", "-q:v", "6", "-boundary_tag", "botora-jpeg", "-flush_packets", "1",
		"-f", "mpjpeg", "pipe:1")
	cmd := desktopVideoCommand(encodeCtx, ffmpeg, args...)
	cmd.Stdin, cmd.ExtraFiles = input.Reader, input.ExtraFiles
	cmd.WaitDelay = 300 * time.Millisecond
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		_ = out.Close()
		return err
	}
	defer func() {
		stop()
		_ = out.Close()
		_ = cmd.Wait()
	}()
	timer := time.AfterFunc(5*time.Second, stop)
	defer timer.Stop()
	parts := multipart.NewReader(out, "botora-jpeg")
	var last []byte
	for encodeCtx.Err() == nil {
		part, err := parts.NextPart()
		if err != nil {
			break
		}
		jpegBytes, err := io.ReadAll(io.LimitReader(part, maxCaptureJPEGBytes+1))
		if err != nil || len(jpegBytes) > maxCaptureJPEGBytes {
			break
		}
		timer.Reset(5 * time.Second)
		if bytes.Equal(jpegBytes, last) {
			continue
		}
		info, err := jpeg.DecodeConfig(bytes.NewReader(jpegBytes))
		if err != nil {
			break
		}
		last = jpegBytes
		frame := c.geometryFrame(input.Bounds, info.Width, info.Height)
		frame.JPEG = base64.StdEncoding.EncodeToString(jpegBytes)
		select {
		case <-c.Frames:
		default:
		}
		c.Frames <- frame
	}
	if err := input.sessionError(); err != nil {
		return err
	}
	return errors.New("Wayland 兼容画面停止输出")
}
