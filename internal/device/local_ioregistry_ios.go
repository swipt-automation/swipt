//go:build ios && cgo

package device

/*
#cgo CFLAGS: -fmodules -fobjc-arc
#cgo LDFLAGS: -framework CoreFoundation -framework Foundation -framework IOKit
#include <stdlib.h>
#include "local_ioregistry_ios.h"
*/
import "C"

import (
	"context"
	"fmt"
	"unsafe"

	E "github.com/sagernet/sing/common/exceptions"
	"github.com/swipt-automation/swipt/internal/coredevice/diagnostics"
	"github.com/swipt-automation/swipt/internal/fault"

	"howett.net/plist"
)

func (b *iosLocalBackend) IORegistryProperties(_ context.Context, matching diagnostics.Matching) (map[string]any, error) {
	plane, className, name := C.CString(matching.Plane), C.CString(matching.ClassName), C.CString(matching.Name)
	defer C.free(unsafe.Pointer(className))
	defer C.free(unsafe.Pointer(name))
	defer C.free(unsafe.Pointer(plane))
	var data unsafe.Pointer
	var length C.size_t
	result := C.swipt_local_ioregistry_properties(plane, className, name, C.uint64_t(matching.ID), &data, &length)
	var properties map[string]any
	_, err := decodeRegistry(result, data, length, &properties)
	return properties, err
}

func (b *iosLocalBackend) IORegistryEntries(_ context.Context, matching diagnostics.Matching) ([]diagnostics.RegistryEntry, error) {
	plane, className, name := C.CString(matching.Plane), C.CString(matching.ClassName), C.CString(matching.Name)
	defer C.free(unsafe.Pointer(plane))
	defer C.free(unsafe.Pointer(className))
	defer C.free(unsafe.Pointer(name))
	var data unsafe.Pointer
	var length C.size_t
	result := C.swipt_local_ioregistry_entries(plane, className, name, &data, &length)
	var entries []diagnostics.RegistryEntry
	found, err := decodeRegistry(result, data, length, &entries)
	if err == nil && !found {
		err = E.Extend(fault.ErrUnsupported, "iOS does not list the IORegistry plane ", matching.Plane)
	}
	if err != nil {
		return nil, err
	}
	return entries, nil
}

func decodeRegistry(result C.int, data unsafe.Pointer, length C.size_t, value any) (bool, error) {
	if result != 0 {
		return false, E.New("read the IORegistry: ", fmt.Sprintf("%#x", uint32(result)))
	}
	if data == nil {
		return false, nil
	}
	defer C.free(data)
	_, err := plist.Unmarshal(unsafe.Slice((*byte)(data), int(length)), value)
	if err != nil {
		return false, E.Cause(err, "read the IORegistry")
	}
	return true, nil
}
