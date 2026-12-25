//go:build ios && cgo

package device

/*
#cgo CFLAGS: -fmodules -fobjc-arc
#cgo LDFLAGS: -framework Foundation
#include <stdlib.h>
#include "local_log_ios.h"
*/
import "C"

import (
	"context"
	"math"
	"runtime/cgo"
	"time"
	"unsafe"

	E "github.com/sagernet/sing/common/exceptions"
	"github.com/swipt-automation/swipt/internal/coredevice/instruments"
)

type localLog struct {
	emit  func(instruments.LogEntry)
	ended chan uint64
}

//export goSwiptLocalLogEntry
func goSwiptLocalLogEntry(handle C.uintptr_t, entry *C.swipt_local_log_entry) {
	seconds, fraction := math.Modf(float64(entry.time))
	level := instruments.LogDefault
	// OSLogType, os/log.h.
	switch entry._type {
	case 0x01:
		level = instruments.LogInfo
	case 0x02:
		level = instruments.LogDebug
	case 0x10:
		level = instruments.LogError
	case 0x11:
		level = instruments.LogFault
	}
	cgo.Handle(handle).Value().(*localLog).emit(instruments.LogEntry{
		PID: uint64(entry.pid), Process: C.GoString(entry.process), At: time.Unix(int64(seconds), int64(fraction*1e9)), Level: level,
		Subsystem: C.GoString(entry.subsystem), Category: C.GoString(entry.category), Message: C.GoString(entry.message),
	})
}

//export goSwiptLocalLogEnded
func goSwiptLocalLogEnded(handle C.uintptr_t, reason C.uint64_t) {
	cgo.Handle(handle).Value().(*localLog).ended <- uint64(reason)
}

func (b *iosLocalBackend) WatchLog(ctx context.Context, options instruments.LogOptions, emit func(instruments.LogEntry)) error {
	log := &localLog{emit: emit, ended: make(chan uint64, 1)}
	handle := cgo.NewHandle(log)
	defer handle.Delete()
	predicate := C.CString(options.Filter())
	defer C.free(unsafe.Pointer(predicate))
	stream := C.swipt_local_log_start(
		C.uintptr_t(handle), predicate, C.bool(options.Includes(instruments.LogInfo)), C.bool(options.Includes(instruments.LogDebug)),
	)
	defer C.swipt_local_log_stop(stream)
	select {
	case reason := <-log.ended:
		return E.New("the log stream ended: reason ", reason)
	case <-ctx.Done():
		return context.Cause(ctx)
	}
}
