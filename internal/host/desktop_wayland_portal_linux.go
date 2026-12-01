package host

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	desktopPortalBus      = "org.freedesktop.portal.Desktop"
	desktopPortalPath     = "/org/freedesktop/portal/desktop"
	desktopPortalRemote   = "org.freedesktop.portal.RemoteDesktop"
	desktopPortalCast     = "org.freedesktop.portal.ScreenCast"
	desktopPortalRequest  = "org.freedesktop.portal.Request"
	desktopPortalSession  = "org.freedesktop.portal.Session"
	portalKeyboardPointer = uint32(1 | 2)
	portalMonitor         = uint32(1)
	portalVirtual         = uint32(4)
	portalCursorHidden    = uint32(1)
)

var portalNoOptions = map[string]dbus.Variant{}
var errWaylandSessionEnded = fmt.Errorf("%w：Wayland 桌面门户已结束共享会话，请重新接管", ErrDesktopConsent)

type waylandPortal struct {
	conn           *dbus.Conn
	desktop        dbus.BusObject
	handle         dbus.ObjectPath
	node           uint32
	serial         uint64
	bounds         image.Rectangle
	fixVirtualMode bool

	ctx       context.Context
	cancel    context.CancelCauseFunc
	closeOnce sync.Once

	mu      sync.Mutex
	mouseX  int
	mouseY  int
	buttons map[int32]bool
	keys    map[int32]bool
}

func checkWaylandDesktop(ctx context.Context) error {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		return errors.New("Wayland 接管需要安装 FFmpeg")
	}
	if _, err := exec.LookPath("gst-launch-1.0"); err != nil {
		return errors.New("Wayland 接管需要安装 GStreamer 和 PipeWire 插件")
	}
	probe, err := exec.LookPath("gst-inspect-1.0")
	if err != nil {
		return errors.New("Wayland 接管需要安装 gst-inspect-1.0 和 PipeWire 插件")
	}
	timeout, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	if err := exec.CommandContext(timeout, probe, "pipewiresrc").Run(); err != nil {
		return errors.New("GStreamer 未找到可用的 pipewiresrc 插件")
	}
	conn, err := connectWaylandSessionBus(timeout)
	if err != nil {
		return fmt.Errorf("无法连接 Wayland 桌面会话的 D-Bus：%w", err)
	}
	defer conn.Close()
	_, err = waylandPortalOptions(timeout, conn.Object(desktopPortalBus, desktopPortalPath))
	return err
}

func connectWaylandSessionBus(ctx context.Context) (*dbus.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	conn, err := dbus.SessionBusPrivateNoAutoStartup()
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if err = conn.Auth(nil); err == nil {
		err = conn.Hello()
	}
	if err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}

func waylandPortalProperty(ctx context.Context, desktop dbus.BusObject, iface, name string) (uint32, error) {
	var result dbus.Variant
	if err := desktop.CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, iface, name).Store(&result); err != nil {
		return 0, err
	}
	property, ok := result.Value().(uint32)
	if !ok {
		return 0, errors.New("Wayland 门户返回了无效的能力字段")
	}
	return property, nil
}

func waylandPortalOptions(ctx context.Context, desktop dbus.BusObject) (map[string]dbus.Variant, error) {
	devices, err := waylandPortalProperty(ctx, desktop, desktopPortalRemote, "AvailableDeviceTypes")
	if err != nil || devices&portalKeyboardPointer != portalKeyboardPointer {
		return nil, errors.New("当前 Wayland 桌面门户未提供 RemoteDesktop 键盘与指针控制")
	}
	sources, err := waylandPortalProperty(ctx, desktop, desktopPortalCast, "AvailableSourceTypes")
	monitorTypes := sources & (portalMonitor | portalVirtual)
	if err != nil || monitorTypes == 0 {
		return nil, errors.New("当前 Wayland 桌面门户未提供 ScreenCast 显示器采集")
	}
	options := map[string]dbus.Variant{
		"types":    dbus.MakeVariant(monitorTypes),
		"multiple": dbus.MakeVariant(false),
	}
	modes, err := waylandPortalProperty(ctx, desktop, desktopPortalCast, "AvailableCursorModes")
	if err == nil && modes&portalCursorHidden != 0 {
		options["cursor_mode"] = dbus.MakeVariant(portalCursorHidden)
	}
	return options, nil
}

func portalToken() string {
	var token [16]byte
	rand.Read(token[:])
	return "botora_" + hex.EncodeToString(token[:])
}

func requestWaylandPortal(ctx context.Context, conn *dbus.Conn, signals <-chan *dbus.Signal, method string, options map[string]dbus.Variant, args ...any) (map[string]dbus.Variant, error) {
	options["handle_token"] = dbus.MakeVariant(portalToken())
	var handle dbus.ObjectPath
	if err := conn.Object(desktopPortalBus, desktopPortalPath).CallWithContext(ctx, method, 0, append(args, options)...).Store(&handle); err != nil {
		return nil, fmt.Errorf("Wayland 桌面门户请求失败：%w", err)
	}
	if !handle.IsValid() || !strings.HasPrefix(string(handle), "/org/freedesktop/portal/desktop/request/") {
		return nil, errors.New("Wayland 桌面门户返回了无效的请求句柄")
	}
	for {
		select {
		case <-ctx.Done():
			shutdown, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
			_ = conn.Object(desktopPortalBus, handle).CallWithContext(shutdown, desktopPortalRequest+".Close", 0).Err
			cancel()
			return nil, ctx.Err()
		case signal, ok := <-signals:
			if !ok {
				return nil, errors.New("Wayland 桌面门户连接已关闭")
			}
			if signal.Name == desktopPortalSession+".Closed" {
				return nil, errWaylandSessionEnded
			}
			if signal.Path != handle || signal.Name != desktopPortalRequest+".Response" || len(signal.Body) != 2 {
				continue
			}
			code, valid := signal.Body[0].(uint32)
			if !valid {
				return nil, errors.New("Wayland 桌面门户应答无效")
			}
			switch code {
			case 0:
				if result, ok := signal.Body[1].(map[string]dbus.Variant); ok {
					return result, nil
				}
				return nil, errors.New("Wayland 桌面门户应答缺少会话信息")
			case 1:
				return nil, fmt.Errorf("%w：本机用户取消了 Wayland 桌面共享请求", ErrDesktopConsent)
			default:
				return nil, fmt.Errorf("%w：Wayland 桌面门户未授权此次接管", ErrDesktopConsent)
			}
		}
	}
}

func waylandSessionPath(result map[string]dbus.Variant) dbus.ObjectPath {
	var handle dbus.ObjectPath
	switch value := result["session_handle"].Value().(type) {
	case dbus.ObjectPath:
		handle = value
	case string:
		handle = dbus.ObjectPath(value)
	}
	if !strings.HasPrefix(string(handle), "/org/freedesktop/portal/desktop/session/") || !handle.IsValid() {
		return ""
	}
	return handle
}

type waylandStream struct {
	Node       uint32
	Properties map[string]dbus.Variant
}

func waylandStreamInfo(result map[string]dbus.Variant) (waylandStream, image.Rectangle, error) {
	var streams []waylandStream
	streamValue := result["streams"].Value()
	if streamValue == nil || dbus.Store([]any{streamValue}, &streams) != nil || len(streams) != 1 || streams[0].Node == 0 {
		return waylandStream{}, image.Rectangle{}, errors.New("Wayland 桌面门户未返回单一可控的 PipeWire 显示器")
	}
	properties := streams[0].Properties
	size, ok := properties["size"]
	if !ok {
		size, ok = properties["logical_size"]
	}
	if !ok {
		sourceType, _ := properties["source_type"].Value().(uint32)
		if sourceType == portalVirtual {
			// A newly selected virtual monitor may only acquire a mode
			// after the PipeWire consumer negotiates the source format.
			return streams[0], image.Rectangle{}, nil
		}
	}
	var logical struct{ Width, Height int32 }
	if size.Value() == nil || dbus.Store([]any{size.Value()}, &logical) != nil ||
		logical.Width <= 0 || logical.Height <= 0 || logical.Width > 32768 || logical.Height > 32768 {
		return waylandStream{}, image.Rectangle{}, errors.New("Wayland 桌面门户未返回有效的逻辑坐标尺寸")
	}
	return streams[0], image.Rect(0, 0, int(logical.Width), int(logical.Height)), nil
}

func startWaylandPortal(ctx, lifetime context.Context) (*waylandPortal, error) {
	consent, cancelConsent := context.WithTimeout(ctx, 90*time.Second)
	defer cancelConsent()
	stopConsent := context.AfterFunc(lifetime, cancelConsent)
	defer stopConsent()
	conn, err := connectWaylandSessionBus(consent)
	if err != nil {
		return nil, fmt.Errorf("无法连接 Wayland 桌面会话的 D-Bus：%w", err)
	}
	ok := false
	defer func() {
		if !ok {
			conn.Close()
		}
	}()
	desktop := conn.Object(desktopPortalBus, desktopPortalPath)
	options, err := waylandPortalOptions(consent, desktop)
	if err != nil {
		return nil, err
	}
	signals := make(chan *dbus.Signal, 16)
	conn.Signal(signals)
	if err := conn.AddMatchSignalContext(consent, dbus.WithMatchSender(desktopPortalBus),
		dbus.WithMatchInterface(desktopPortalRequest), dbus.WithMatchMember("Response")); err != nil {
		return nil, err
	}
	created, err := requestWaylandPortal(consent, conn, signals, desktopPortalRemote+".CreateSession",
		map[string]dbus.Variant{"session_handle_token": dbus.MakeVariant(portalToken())})
	if err != nil {
		return nil, err
	}
	handle := waylandSessionPath(created)
	if handle == "" {
		return nil, errors.New("Wayland 门户返回了无效的接管会话")
	}
	if err := conn.AddMatchSignalContext(consent, dbus.WithMatchSender(desktopPortalBus),
		dbus.WithMatchInterface(desktopPortalSession), dbus.WithMatchMember("Closed"), dbus.WithMatchObjectPath(handle)); err != nil {
		return nil, err
	}
	if _, err := requestWaylandPortal(consent, conn, signals, desktopPortalRemote+".SelectDevices",
		map[string]dbus.Variant{"types": dbus.MakeVariant(portalKeyboardPointer)}, handle); err != nil {
		return nil, err
	}
	if _, err := requestWaylandPortal(consent, conn, signals, desktopPortalCast+".SelectSources", options, handle); err != nil {
		return nil, err
	}
	started, err := requestWaylandPortal(consent, conn, signals, desktopPortalRemote+".Start", map[string]dbus.Variant{}, handle, "")
	if err != nil {
		return nil, err
	}
	devices, _ := started["devices"].Value().(uint32)
	if devices&portalKeyboardPointer != portalKeyboardPointer {
		return nil, fmt.Errorf("%w：当前 Wayland 门户会话没有授予键盘和指针控制", ErrDesktopConsent)
	}
	stream, bounds, err := waylandStreamInfo(started)
	if err != nil {
		return nil, err
	}
	fixVirtualMode := bounds.Empty()
	if fixVirtualMode {
		bounds = image.Rect(0, 0, waylandVirtualWidth, waylandVirtualHeight)
	}
	serial, _ := stream.Properties["pipewire-serial"].Value().(uint64)
	active, cancel := context.WithCancelCause(lifetime)
	portal := &waylandPortal{
		conn: conn, desktop: desktop, handle: handle, node: stream.Node, serial: serial, bounds: bounds,
		fixVirtualMode: fixVirtualMode,
		ctx:            active, cancel: cancel, buttons: make(map[int32]bool), keys: make(map[int32]bool),
	}
	ok = true
	go func() {
		defer portal.close()
		for {
			select {
			case <-active.Done():
				return
			case signal, ok := <-signals:
				if !ok || signal.Path == handle && signal.Name == desktopPortalSession+".Closed" {
					return
				}
			}
		}
	}()
	return portal, nil
}

func (p *waylandPortal) close() {
	p.closeOnce.Do(func() {
		p.cancel(errWaylandSessionEnded)
		p.mu.Lock()
		defer p.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
		defer cancel()
		for key := range p.keys {
			_ = p.notify(ctx, "NotifyKeyboardKeysym", dbus.FlagNoReplyExpected, key, uint32(0))
		}
		for button := range p.buttons {
			_ = p.notify(ctx, "NotifyPointerButton", dbus.FlagNoReplyExpected, button, uint32(0))
		}
		_ = p.conn.Object(desktopPortalBus, p.handle).CallWithContext(ctx, desktopPortalSession+".Close", 0).Err
		p.conn.Close()
	})
}

func (p *waylandPortal) contextError(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return context.Cause(p.ctx)
}

type waylandPortalSetup struct {
	done   chan struct{}
	portal *waylandPortal
	err    error
}

// Encoder restarts share a grant with the same viewer. Keep an ended grant
// until the viewer closes so retries cannot prompt again after a revocation.
var waylandViewers sync.Map

func activeWaylandPortal(ctx, lifetime context.Context) (*waylandPortal, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := lifetime.Err(); err != nil {
		return nil, err
	}
	key := lifetime.Done()
	if key == nil {
		return startWaylandPortal(ctx, lifetime)
	}
	pending := &waylandPortalSetup{done: make(chan struct{})}
	value, exists := waylandViewers.LoadOrStore(key, pending)
	if exists {
		current := value.(*waylandPortalSetup)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-key:
			return nil, lifetime.Err()
		case <-current.done:
			if err := lifetime.Err(); err != nil {
				return nil, err
			}
			if current.err != nil {
				return nil, current.err
			}
			if err := current.portal.contextError(ctx); err != nil {
				return nil, err
			}
			return current.portal, nil
		}
	}
	pending.portal, pending.err = startWaylandPortal(ctx, lifetime)
	close(pending.done)
	if pending.err == nil {
		context.AfterFunc(lifetime, func() { waylandViewers.Delete(key) })
	} else {
		waylandViewers.Delete(key)
	}
	return pending.portal, pending.err
}
