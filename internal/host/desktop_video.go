package host

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

type desktopVideoProfile struct{ Width, Height, FPS, Bitrate int }

var desktopVideoProfiles = [...]desktopVideoProfile{
	{1920, 1080, 60, 6_000_000},
	{1920, 1080, 30, 3_600_000},
	{1280, 720, 30, 2_000_000},
	{960, 540, 24, 950_000},
	{640, 360, 15, 480_000},
}

func DesktopVideoProfileCount() int { return len(desktopVideoProfiles) }

func DesktopVideoBitrate(quality int) int { return desktopVideoProfiles[quality].Bitrate }

type desktopVideoInput struct {
	Args              []string
	HardwareFrames    bool
	VariableFrameRate bool
	Reader            io.Reader
	ExtraFiles        []*os.File
	Close             func()
	SessionError      func() error
	Fallback          func() (desktopVideoInput, error)
	Bounds            image.Rectangle
	Size              image.Point
	Mouse             func(context.Context, MouseRequest) (MouseResult, error)
	Keyboard          func(context.Context, KeyboardRequest) (KeyboardResult, error)
}

type desktopNativeVideo struct {
	Reader          io.ReadCloser
	Close           func()
	Bounds          image.Rectangle
	RequestKeyframe func()
	SetBitrate      func(int) bool
	Encoder         string
}

var errDesktopVideoUnavailable = errors.New("当前桌面环境没有可用的 H.264 采集或编码器")
var ErrDesktopConsent = errors.New("本机用户未授权共享桌面")

type DesktopVideo struct {
	Bounds            image.Rectangle
	FPS               int
	Encoder           string
	VariableFrameRate bool
	input             desktopVideoInput
	units             desktopAccessUnits
	first             []byte
	close             func()
	key               func()
	bitrate           func(int) bool
}

func (v *DesktopVideo) Close() { v.close() }

func (v *DesktopVideo) RequestKeyframe() {
	if v.key != nil {
		v.key()
	}
}

func (v *DesktopVideo) SetBitrate(bits int) bool {
	return v.bitrate != nil && v.bitrate(bits)
}

func (v *DesktopVideo) Next() ([]byte, error) {
	if v.first != nil {
		first := v.first
		v.first = nil
		return first, nil
	}
	unit, err := v.units.next()
	if err != nil {
		if sessionErr := v.input.sessionError(); sessionErr != nil {
			return nil, sessionErr
		}
	}
	return unit, err
}

// CheckDesktopTakeover checks the session without starting any capture.
func CheckDesktopTakeover(ctx context.Context) error { return checkDesktopTakeoverPlatform(ctx) }

func OpenDesktopVideo(ctx context.Context, quality int) (*DesktopVideo, error) {
	return OpenDesktopVideoForCast(ctx, ctx, quality)
}

func OpenDesktopVideoForCast(ctx, lifetime context.Context, quality int) (*DesktopVideo, error) {
	if quality < 0 || quality >= len(desktopVideoProfiles) {
		return nil, errDesktopVideoUnavailable
	}
	profile := desktopVideoProfiles[quality]
	if runtime.GOOS == "darwin" {
		native, err := openNativeDesktopVideo(ctx, profile)
		if err != nil {
			return nil, err
		}
		video := &DesktopVideo{Bounds: native.Bounds, FPS: profile.FPS, Encoder: native.Encoder, VariableFrameRate: true,
			units: desktopAccessUnits{reader: native.Reader}, close: native.Close,
			key: native.RequestKeyframe, bitrate: native.SetBitrate}
		return primeDesktopVideo(ctx, video)
	}

	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		return nil, fmt.Errorf("%w（未找到 FFmpeg）", errDesktopVideoUnavailable)
	}
	probe, stop := context.WithTimeout(ctx, 3*time.Second)
	list, err := desktopVideoCommand(probe, ffmpeg, "-hide_banner", "-encoders").Output()
	avi := err == nil && desktopFFmpegAVIAvailable(probe, ffmpeg)
	stop()
	if err != nil {
		return nil, errDesktopVideoUnavailable
	}
	open := func() (desktopVideoInput, error) { return openDesktopVideoInputForCast(ctx, lifetime, profile) }
	input, err := open()
	if err != nil {
		return nil, err
	}
	for {
		candidates := desktopEncoders(string(list), input, profile)
		for _, encoder := range candidates {
			if ctx.Err() != nil {
				break
			}
			video, err := startFFmpegDesktop(ctx, ffmpeg, input, profile, encoder, avi)
			if err == nil {
				return video, nil
			}
			if err := input.sessionError(); err != nil {
				input.close()
				return nil, err
			}
			// A pipe-backed source cannot be rewound after a failed encoder.
			if input.Reader != nil && encoder != candidates[len(candidates)-1] {
				input.close()
				reopened, err := open()
				if err != nil {
					return nil, err
				}
				input = reopened
			}
		}
		next := input.Fallback
		input.close()
		if next == nil || ctx.Err() != nil {
			break
		}
		open = next
		input, err = open()
		if err != nil {
			return nil, err
		}
	}
	return nil, errDesktopVideoUnavailable
}

func (i desktopVideoInput) close() {
	if i.Close != nil {
		i.Close()
	}
}

func (i desktopVideoInput) sessionError() error {
	if i.SessionError != nil {
		return i.SessionError()
	}
	return nil
}

func desktopEncoders(list string, input desktopVideoInput, profile desktopVideoProfile) []string {
	order := []string{"libx264"}
	switch runtime.GOOS {
	case "windows":
		order = []string{"h264_nvenc", "h264_qsv", "h264_amf", "libx264"}
		if input.HardwareFrames {
			order = append([]string{"d3d11_qsv"}, order...)
			w, h := desktopVideoSize(input.Bounds, profile)
			if w == input.Bounds.Dx() && h == input.Bounds.Dy() {
				order = append([]string{"d3d11_nvenc"}, order...)
			}
		}
	case "linux":
		order = []string{"h264_vaapi", "h264_nvenc", "libx264"}
	}
	devices, _ := filepath.Glob("/dev/dri/renderD*")
	var result []string
	for _, encoder := range order {
		name := encoder
		if suffix, ok := strings.CutPrefix(name, "d3d11_"); ok {
			name = "h264_" + suffix
		}
		if !strings.Contains(list, " "+name+" ") {
			continue
		}
		if name == "h264_vaapi" {
			for _, device := range devices {
				result = append(result, encoder+":"+device)
			}
			continue
		}
		result = append(result, encoder)
	}
	return result
}

func startFFmpegDesktop(ctx context.Context, ffmpeg string, input desktopVideoInput, profile desktopVideoProfile, encoder string, avi bool) (*DesktopVideo, error) {
	runCtx, stop := context.WithCancel(ctx)
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-filter_threads", "2",
		"-fpsprobesize", "0", "-probesize", "32", "-analyzeduration", "0"}
	name, device, _ := strings.Cut(encoder, ":")
	if device != "" {
		args = append(args, "-vaapi_device", device)
	}
	args = append(args, input.Args...)
	args = append(args, "-map", "0:v:0", "-an", "-sn", "-dn")
	args = append(args, "-vf", desktopVideoFilter(input, profile, name))
	if suffix, ok := strings.CutPrefix(name, "d3d11_"); ok {
		name = "h264_" + suffix
	}
	rate := strconv.Itoa(profile.Bitrate)
	codecProfile := "baseline"
	if name == "h264_vaapi" || name == "h264_amf" {
		codecProfile = "constrained_baseline"
	}
	args = append(args, "-c:v", name, "-profile:v", codecProfile, "-bf", "0", "-g", strconv.Itoa(profile.FPS),
		"-b:v", rate, "-maxrate", rate, "-bufsize", strconv.Itoa(profile.Bitrate/5))
	switch name {
	case "h264_nvenc":
		args = append(args, "-preset", "p1", "-tune", "ull", "-zerolatency", "1", "-surfaces", "4", "-delay", "0")
	case "h264_qsv":
		args = append(args, "-preset", "veryfast", "-async_depth", "1", "-look_ahead", "0")
	case "h264_amf":
		args = append(args, "-usage", "ultralowlatency", "-quality", "speed")
	case "h264_vaapi":
		args = append(args, "-async_depth", "1", "-coder", "cavlc")
	case "libx264":
		args = append(args, "-preset", "ultrafast", "-tune", "zerolatency", "-threads", "3",
			"-x264-params", "repeat-headers=1:scenecut=0")
	}
	args = append(args, "-fps_mode", "passthrough", "-bsf:v", "h264_metadata=aud=insert,dump_extra=freq=keyframe",
		"-flush_packets", "1")
	if avi {
		args = append(args, "-tag:v", "H264", "-f", "avi", "pipe:1")
	} else {
		args = append(args, "-f", "h264", "pipe:1")
	}
	cmd := desktopVideoCommand(runCtx, ffmpeg, args...)
	cmd.Stdin, cmd.ExtraFiles = input.Reader, input.ExtraFiles
	cmd.WaitDelay = 300 * time.Millisecond
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		stop()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		stop()
		_ = pipe.Close()
		return nil, err
	}
	var reader io.Reader = pipe
	if avi {
		reader = &desktopAVIReader{Reader: pipe}
	}
	video := &DesktopVideo{Bounds: input.Bounds, FPS: profile.FPS, Encoder: encoder, input: input,
		VariableFrameRate: input.VariableFrameRate,
		units:             desktopAccessUnits{reader: reader}, close: func() {
			stop()
			_ = pipe.Close()
			_ = cmd.Wait()
		}}
	// FFmpeg reads stdin on a separate goroutine. A stalled capture must
	// not keep an exited encoder or the takeover alive.
	primed, err := primeDesktopVideo(ctx, video)
	if err == nil {
		closeEncoder := video.close
		video.close = func() {
			input.close()
			closeEncoder()
		}
	}
	return primed, err
}

func desktopVideoFilter(input desktopVideoInput, profile desktopVideoProfile, encoder string) string {
	// The capture source schedules frames. Give each one a consecutive encoder timestamp
	// so timestamp jitter cannot make FFmpeg drop a frame or insert a duplicate.
	timing := fmt.Sprintf("setsar=1,settb=1/%d,setpts=N", profile.FPS)
	width, height := desktopVideoSize(input.Bounds, profile)
	switch encoder {
	case "d3d11_nvenc":
		return timing
	case "d3d11_qsv":
		return fmt.Sprintf("hwmap=derive_device=qsv,vpp_qsv=w=%d:h=%d:format=nv12:async_depth=1,%s", width, height, timing)
	}
	source := input.Bounds.Size()
	if input.Size != (image.Point{}) {
		source = input.Size
		width, height = desktopVideoSize(image.Rectangle{Max: source}, profile)
	}
	var filters []string
	if input.HardwareFrames {
		filters = append(filters, "hwdownload", "format=bgra")
	}
	if width != source.X || height != source.Y {
		filters = append(filters, fmt.Sprintf("scale=%d:%d:flags=fast_bilinear", width, height))
	}
	switch encoder {
	case "h264_vaapi":
		filters = append(filters, "format=nv12", "hwupload")
	case "h264_qsv", "h264_amf", "h264_nvenc":
		filters = append(filters, "format=nv12")
	default:
		filters = append(filters, "format=yuv420p")
	}
	return strings.Join(append(filters, timing), ",")
}

func primeDesktopVideo(ctx context.Context, video *DesktopVideo) (*DesktopVideo, error) {
	if video.Bounds.Empty() {
		video.Close()
		return nil, errDesktopVideoUnavailable
	}
	type result struct {
		unit []byte
		err  error
	}
	ready := make(chan result, 1)
	go func() {
		unit, err := video.units.next()
		ready <- result{unit, err}
	}()
	timeout := time.NewTimer(3 * time.Second)
	defer timeout.Stop()
	select {
	case first := <-ready:
		if first.err == nil {
			video.first = first.unit
			return video, nil
		}
	case <-timeout.C:
	case <-ctx.Done():
	}
	video.Close()
	return nil, errDesktopVideoUnavailable
}

func desktopVideoSize(bounds image.Rectangle, p desktopVideoProfile) (int, int) {
	w, h := max(bounds.Dx(), 2), max(bounds.Dy(), 2)
	if w > p.Width {
		h, w = h*p.Width/w, p.Width
	}
	if h > p.Height {
		w, h = w*p.Height/h, p.Height
	}
	return max(2, w&^1), max(2, h&^1)
}

// Each encoder emits an access unit delimiter. Split immediately upon seeing the
// next delimiter's header to avoid waiting for a second full encoded frame.
type desktopAccessUnits struct {
	reader  io.Reader
	pending []byte
	chunk   [32 << 10]byte
	offset  int
	readErr error
}

var desktopAUD = []byte{0, 0, 1, 9}

func (u *desktopAccessUnits) next() ([]byte, error) {
	if reader, ok := u.reader.(interface{ ReadAccessUnit() ([]byte, error) }); ok {
		return reader.ReadAccessUnit()
	}
	u.pending = u.pending[u.offset:]
	search := 0
	found := u.offset != 0 && len(u.pending) >= len(desktopAUD)
	if found {
		search = len(desktopAUD)
	}
	u.offset = 0
	for {
		if i := bytes.Index(u.pending[search:], desktopAUD); i >= 0 {
			i += search
			if found {
				if i > 0 && u.pending[i-1] == 0 {
					i--
				}
				u.offset = i
				return u.pending[:i], nil
			}
			found, search = true, i+len(desktopAUD)
			continue
		}
		search = max(search, len(u.pending)-len(desktopAUD)+1)
		if len(u.pending) > maxDesktopAccessUnit {
			return nil, errors.New("桌面视频编码帧超出大小限制")
		}
		if u.readErr != nil {
			if errors.Is(u.readErr, io.EOF) && found && len(u.pending) >= len(desktopAUD) {
				u.offset = len(u.pending)
				return u.pending, nil
			}
			return nil, u.readErr
		}
		n, err := u.reader.Read(u.chunk[:])
		u.pending = append(u.pending, u.chunk[:n]...)
		u.readErr = err
	}
}
