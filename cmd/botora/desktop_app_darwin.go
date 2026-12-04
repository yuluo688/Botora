//go:build cgo

package main

/*
#cgo CFLAGS: -fobjc-arc
#cgo LDFLAGS: -framework Cocoa
#include <stdlib.h>

int botora_is_app_bundle(void);
void botora_run_app(void);
void botora_app_ready(const char *origin, const char *setup_code);
void botora_app_finished(const char *message);
*/
import "C"

import (
	"context"
	"os"
	"runtime"
	"unsafe"
)

var desktopApp bool
var stopDesktopService context.CancelFunc

func init() {
	if len(os.Args) == 1 && C.botora_is_app_bundle() != 0 {
		// AppKit's event loop must run on the process's initial thread.
		runtime.LockOSThread()
		desktopApp = true
	}
}

func runDesktopApp() bool {
	if !desktopApp {
		return false
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stopDesktopService = cancel
	go func() {
		err := run(ctx, func(origin, setupToken string) {
			address := C.CString(origin + "/")
			defer C.free(unsafe.Pointer(address))
			code := C.CString(setupToken)
			defer C.free(unsafe.Pointer(code))
			C.botora_app_ready(address, code)
		})
		if err == nil {
			C.botora_app_finished(nil)
			return
		}
		message := C.CString(err.Error())
		defer C.free(unsafe.Pointer(message))
		C.botora_app_finished(message)
	}()
	C.botora_run_app()
	return true
}

//export botora_stop_desktop_service
func botora_stop_desktop_service() {
	stopDesktopService()
}
