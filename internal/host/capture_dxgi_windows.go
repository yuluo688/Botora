//go:build windows

package host

import (
	"context"
	"errors"
	"fmt"
	"image"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	createDXGIFactory1 = windows.NewLazySystemDLL("dxgi.dll").NewProc("CreateDXGIFactory1")
	createD3D11Device  = windows.NewLazySystemDLL("d3d11.dll").NewProc("D3D11CreateDevice")

	dxgiFactory1IID = windows.GUID{Data1: 0x770aae78, Data2: 0xf26f, Data3: 0x4dba, Data4: [8]byte{0xa8, 0x29, 0x25, 0x3c, 0x83, 0xd1, 0xb3, 0x87}}
	dxgiOutput1IID  = windows.GUID{Data1: 0x00cddea8, Data2: 0x939b, Data3: 0x4b83, Data4: [8]byte{0xa3, 0x40, 0xa6, 0x85, 0x22, 0x66, 0x66, 0xcc}}
	d3d11TextureIID = windows.GUID{Data1: 0x6f15aaf2, Data2: 0xd208, Data3: 0x4e89, Data4: [8]byte{0x9a, 0xb4, 0x48, 0x95, 0x35, 0xd3, 0x4f, 0x9c}}
)

// Method slots follow the Windows SDK COM vtables, including inherited methods.
const (
	comQueryInterface     = 0
	comRelease            = 2
	dxgiEnumAdapters1     = 12
	dxgiEnumOutputs       = 7
	dxgiGetOutputDesc     = 7
	dxgiDuplicateOutput   = 22
	dxgiAcquireNextFrame  = 8
	dxgiReleaseFrame      = 14
	d3d11CreateTexture2D  = 5
	d3d11GetTextureDesc   = 10
	d3d11MapResource      = 14
	d3d11UnmapResource    = 15
	d3d11CopyResource     = 47
	d3d11CreateDeviceBGRA = 0x20
	d3d11SDKVersion       = 7
	d3d11StagingUsage     = 3
	d3d11CPUAccessRead    = 0x20000
	d3d11MapRead          = 1
	dxgiFormatBGRA8       = 87
	dxgiErrorNotFound     = 0x887a0002
	dxgiErrorAccessLost   = 0x887a0026
	dxgiErrorWaitTimeout  = 0x887a0027
	dxgiRotationIdentity  = 1
	dxgiRotation90        = 2
	dxgiRotation180       = 3
	dxgiRotation270       = 4
)

type dxgiObject struct {
	vtable *[64]uintptr
}

//go:uintptrescapes
func (obj *dxgiObject) call(method int, args ...uintptr) uint32 {
	switch len(args) {
	case 0:
		result, _, _ := syscall.SyscallN(obj.vtable[method], uintptr(unsafe.Pointer(obj)))
		return uint32(result)
	default:
		params := make([]uintptr, 1, 7)
		params[0] = uintptr(unsafe.Pointer(obj))
		params = append(params, args...)
		result, _, _ := syscall.SyscallN(obj.vtable[method], params...)
		return uint32(result)
	}
}

func (obj *dxgiObject) release() {
	if obj != nil {
		obj.call(comRelease)
	}
}

func (obj *dxgiObject) query(iid *windows.GUID) (*dxgiObject, error) {
	var result *dxgiObject
	hr := obj.call(comQueryInterface, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&result)))
	return result, hresultError("QueryInterface", hr)
}

func hresultError(operation string, hr uint32) error {
	if int32(hr) >= 0 {
		return nil
	}
	return fmt.Errorf("%s 失败（HRESULT 0x%08x）", operation, hr)
}

type dxgiOutputDesc struct {
	name     [32]uint16
	bounds   winRect
	attached int32
	rotation uint32
	monitor  uintptr
}

type dxgiPrimaryOutput struct {
	adapter, output           *dxgiObject
	bounds                    image.Rectangle
	rotation                  uint32
	adapterIndex, outputIndex int
}

func (o dxgiPrimaryOutput) close() {
	o.output.release()
	o.adapter.release()
}

func findDXGIPrimaryOutput(ctx context.Context) (dxgiPrimaryOutput, error) {
	EnsureDPIAwareness()
	if err := createDXGIFactory1.Find(); err != nil {
		return dxgiPrimaryOutput{}, errors.New("当前 Windows 环境不提供 DXGI 桌面复制")
	}
	var factory *dxgiObject
	hr, _, _ := createDXGIFactory1.Call(uintptr(unsafe.Pointer(&dxgiFactory1IID)), uintptr(unsafe.Pointer(&factory)))
	if err := hresultError("CreateDXGIFactory1", uint32(hr)); err != nil {
		return dxgiPrimaryOutput{}, err
	}
	defer factory.release()

	for adapterIndex := 0; ; adapterIndex++ {
		if err := ctx.Err(); err != nil {
			return dxgiPrimaryOutput{}, err
		}
		var adapter *dxgiObject
		hr := factory.call(dxgiEnumAdapters1, uintptr(adapterIndex), uintptr(unsafe.Pointer(&adapter)))
		if hr == dxgiErrorNotFound {
			break
		}
		if err := hresultError("EnumAdapters1", hr); err != nil {
			return dxgiPrimaryOutput{}, err
		}
		found, ok := findDXGIOutputOnAdapter(adapter, adapterIndex)
		if ok {
			return found, nil
		}
		adapter.release()
	}
	return dxgiPrimaryOutput{}, desktopContextError(errors.New("DXGI 未找到当前会话的主显示器"))
}

func findDXGIOutputOnAdapter(adapter *dxgiObject, adapterIndex int) (dxgiPrimaryOutput, bool) {
	for outputIndex := 0; ; outputIndex++ {
		var output *dxgiObject
		hr := adapter.call(dxgiEnumOutputs, uintptr(outputIndex), uintptr(unsafe.Pointer(&output)))
		if int32(hr) < 0 {
			return dxgiPrimaryOutput{}, false
		}
		var desc dxgiOutputDesc
		if hr := output.call(dxgiGetOutputDesc, uintptr(unsafe.Pointer(&desc))); int32(hr) >= 0 && desc.attached != 0 {
			var mi monitorInfoExW
			mi.cbSize = uint32(unsafe.Sizeof(mi))
			ok, _, _ := procGetMonitorInfoW.Call(desc.monitor, uintptr(unsafe.Pointer(&mi)))
			if ok != 0 && (mi.dwFlags&monitorInfoPrimary) != 0 {
				r := desc.bounds
				bounds := image.Rect(int(r.Left), int(r.Top), int(r.Right), int(r.Bottom))
				if !bounds.Empty() {
					return dxgiPrimaryOutput{adapter, output, bounds, desc.rotation, adapterIndex, outputIndex}, true
				}
			}
		}
		output.release()
	}
}

type d3d11TextureDesc struct {
	width, height, mips, arraySize, format uint32
	sampleCount, sampleQuality             uint32
	usage, bindFlags, cpuAccessFlags, misc uint32
}

type dxgiFrameInfo struct {
	lastPresentTime, lastMouseUpdateTime int64
	accumulated, coalesced, masked       uint32
	pointerX, pointerY                   int32
	pointerVisible, metadata, pointer    uint32
}

type d3d11MappedResource struct {
	data                 unsafe.Pointer
	rowPitch, depthPitch uint32
}

type dxgiCapture struct {
	device, immediate, duplication, staging *dxgiObject
	bounds                                  image.Rectangle
	rotation                                uint32
	info                                    dxgiFrameInfo
	resource                                *dxgiObject
	mapped                                  d3d11MappedResource
	desc                                    d3d11TextureDesc
}

func openDXGICapture(output dxgiPrimaryOutput) (*dxgiCapture, error) {
	if err := createD3D11Device.Find(); err != nil {
		return nil, errors.New("当前 Windows 环境不提供 D3D11")
	}
	source := &dxgiCapture{bounds: output.bounds, rotation: output.rotation}
	hr, _, _ := createD3D11Device.Call(
		uintptr(unsafe.Pointer(output.adapter)), 0, 0, d3d11CreateDeviceBGRA,
		0, 0, d3d11SDKVersion, uintptr(unsafe.Pointer(&source.device)), 0,
		uintptr(unsafe.Pointer(&source.immediate)),
	)
	if err := hresultError("D3D11CreateDevice", uint32(hr)); err != nil {
		source.close()
		return nil, err
	}
	output1, err := output.output.query(&dxgiOutput1IID)
	if err != nil {
		source.close()
		return nil, err
	}
	defer output1.release()
	hr32 := output1.call(dxgiDuplicateOutput, uintptr(unsafe.Pointer(source.device)), uintptr(unsafe.Pointer(&source.duplication)))
	if err := hresultError("DuplicateOutput", hr32); err != nil {
		source.close()
		return nil, desktopContextError(err)
	}
	return source, nil
}

func (c *dxgiCapture) close() {
	c.staging.release()
	c.duplication.release()
	c.immediate.release()
	c.device.release()
}

func (c *dxgiCapture) capture(pixels []byte, timeoutMs uint32, initial bool) (bool, error) {
	c.resource = nil
	hr := c.duplication.call(dxgiAcquireNextFrame, uintptr(timeoutMs), uintptr(unsafe.Pointer(&c.info)), uintptr(unsafe.Pointer(&c.resource)))
	switch hr {
	case dxgiErrorWaitTimeout:
		return false, nil
	case dxgiErrorAccessLost:
		return false, errors.New("DXGI 桌面复制会话已失效")
	}
	if err := hresultError("AcquireNextFrame", hr); err != nil {
		return false, err
	}
	defer c.duplication.call(dxgiReleaseFrame)
	defer c.resource.release()
	if !initial && c.info.lastPresentTime == 0 {
		return false, nil // The desktop did not change.
	}

	texture, err := c.resource.query(&d3d11TextureIID)
	if err != nil {
		return false, err
	}
	defer texture.release()
	if c.staging == nil {
		if err := c.createStaging(texture); err != nil {
			return false, err
		}
	}
	c.immediate.call(d3d11CopyResource, uintptr(unsafe.Pointer(c.staging)), uintptr(unsafe.Pointer(texture)))
	hr = c.immediate.call(d3d11MapResource, uintptr(unsafe.Pointer(c.staging)), 0, d3d11MapRead, 0, uintptr(unsafe.Pointer(&c.mapped)))
	if err := hresultError("ID3D11DeviceContext::Map", hr); err != nil {
		return false, err
	}
	defer c.immediate.call(d3d11UnmapResource, uintptr(unsafe.Pointer(c.staging)), 0)
	width, height, stride := int(c.desc.width), int(c.desc.height), int(c.mapped.rowPitch)
	if c.mapped.data == nil || stride < width*4 || stride > 1<<20 || len(pixels) != width*height*4 {
		return false, errors.New("DXGI 返回了无效的桌面缓冲区")
	}
	data := unsafe.Slice((*byte)(c.mapped.data), stride*(height-1)+width*4)
	copyDXGIPixels(pixels, data, width, height, stride, c.rotation)
	return true, nil
}

func (c *dxgiCapture) createStaging(texture *dxgiObject) error {
	texture.call(d3d11GetTextureDesc, uintptr(unsafe.Pointer(&c.desc)))
	width, height := c.bounds.Dx(), c.bounds.Dy()
	if c.rotation == dxgiRotation90 || c.rotation == dxgiRotation270 {
		width, height = height, width
	}
	if c.desc.format != dxgiFormatBGRA8 || int(c.desc.width) != width || int(c.desc.height) != height {
		return errors.New("DXGI 桌面图像格式或尺寸已发生变化")
	}
	c.desc.usage = d3d11StagingUsage
	c.desc.bindFlags, c.desc.misc, c.desc.cpuAccessFlags = 0, 0, d3d11CPUAccessRead
	hr := c.device.call(d3d11CreateTexture2D, uintptr(unsafe.Pointer(&c.desc)), 0, uintptr(unsafe.Pointer(&c.staging)))
	return hresultError("ID3D11Device::CreateTexture2D", hr)
}

func copyDXGIPixels(dst, src []byte, width, height, pitch int, rotation uint32) {
	switch rotation {
	case dxgiRotation90:
		for y := range height {
			for x := range width {
				i, j := y*pitch+x*4, (x*height+height-1-y)*4
				copy(dst[j:j+4], src[i:i+4])
			}
		}
	case dxgiRotation180:
		for y := range height {
			for x := range width {
				i, j := y*pitch+x*4, ((height-1-y)*width+width-1-x)*4
				copy(dst[j:j+4], src[i:i+4])
			}
		}
	case dxgiRotation270:
		for y := range height {
			for x := range width {
				i, j := y*pitch+x*4, ((width-1-x)*height+y)*4
				copy(dst[j:j+4], src[i:i+4])
			}
		}
	default:
		for y := range height {
			row, start := y*width*4, y*pitch
			copy(dst[row:row+width*4], src[start:start+width*4])
		}
	}
}
