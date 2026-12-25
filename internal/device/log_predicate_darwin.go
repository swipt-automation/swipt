//go:build cgo

package device

/*
#cgo CFLAGS: -fmodules -fobjc-arc
#cgo LDFLAGS: -framework Foundation
#include <stdlib.h>
#include "log_predicate_darwin.h"
*/
import "C"

import (
	"unsafe"

	E "github.com/sagernet/sing/common/exceptions"
)

// The activity trace tap answers its start as usual when the predicate can't
// be parsed, and DTServiceHub crashes when LoggingSupport rejects it (iOS
// 27.2.1 24B156).
func checkLogPredicate(predicate string) error {
	if predicate == "" {
		return nil
	}
	format := C.CString(predicate)
	defer C.free(unsafe.Pointer(format))
	failure := C.swipt_log_predicate_failure(format)
	if failure == nil {
		return nil
	}
	defer C.free(unsafe.Pointer(failure))
	return E.New(C.GoString(failure))
}
