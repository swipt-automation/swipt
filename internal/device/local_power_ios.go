//go:build ios && cgo

package device

/*
#cgo CFLAGS: -fmodules -fobjc-arc
#cgo LDFLAGS: -framework CoreFoundation -framework Foundation -framework IOKit
#include <stdlib.h>
#include "local_power_ios.h"
*/
import "C"

import (
	"context"
	"unsafe"

	E "github.com/sagernet/sing/common/exceptions"
	"github.com/swipt-automation/swipt/internal/coredevice/diagnostics"

	"howett.net/plist"
)

func (b *iosLocalBackend) SmartBattery(context.Context) (*diagnostics.SmartBattery, error) {
	var length C.size_t
	data := C.swipt_local_smart_battery(&length)
	if data == nil {
		return nil, E.New("the device did not report its battery")
	}
	defer C.free(data)
	var battery diagnostics.SmartBattery
	_, err := plist.Unmarshal(unsafe.Slice((*byte)(data), int(length)), &battery)
	if err != nil {
		return nil, E.Cause(err, "decode the battery")
	}
	return &battery, nil
}
