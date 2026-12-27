//go:build ios && cgo

package device

/*
#cgo CFLAGS: -fmodules -fobjc-arc
#cgo LDFLAGS: -framework CoreFoundation -framework Foundation -framework UIKit
#include <stdlib.h>
#include "local_accessibility_ios.h"
*/
import "C"

import (
	"context"
	"sync/atomic"
	"time"
	"unsafe"

	E "github.com/sagernet/sing/common/exceptions"
	"github.com/swipt-automation/libcoredevice/accessibility"
)

type localAX struct {
	pushed func(accessibility.Push)
}

var activeLocalAX atomic.Pointer[localAX]

//export goSwiptAXNotification
func goSwiptAXNotification(notification C.uint64_t, pid C.int32_t) {
	if translator := activeLocalAX.Load(); translator != nil {
		translator.pushed(accessibility.Push{Notification: uint64(notification), PID: uint64(pid)})
	}
}

func (b *iosLocalBackend) OpenAX(ctx context.Context, display func() int, pushed func(accessibility.Push)) (*accessibility.Client, error) {
	translator := &localAX{pushed: pushed}
	activeLocalAX.Store(translator)
	return accessibility.OpenLocal(ctx, translator, display), nil
}

func (t *localAX) Process(request []byte, wait time.Duration) ([]byte, error) {
	var outBytes unsafe.Pointer
	var outLength C.size_t
	var outError *C.char
	if !C.swipt_ax_process_request(unsafe.Pointer(unsafe.SliceData(request)), C.size_t(len(request)), C.double(wait.Seconds()), &outBytes, &outLength, &outError) {
		return nil, E.New(takeCString(outError))
	}
	defer C.free(outBytes)
	return C.GoBytes(outBytes, C.int(outLength)), nil
}

func (t *localAX) Close() error {
	activeLocalAX.CompareAndSwap(t, nil)
	return nil
}
