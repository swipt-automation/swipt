//go:build cgo

package graphics

/*
#cgo windows CFLAGS: -DJS_NO_EXPORT

#include <stdlib.h>
#include <string.h>
#include "graphics.h"
*/
import "C"

import (
	"context"
	"encoding/json"
	"runtime/cgo"
	"sync"
	"unsafe"

	"github.com/swipt-automation/swipt/internal/jsc"
)

var setupJavaScript sync.Once

func installer() uintptr {
	setupJavaScript.Do(func() {
		C.swipt_graphics_setup(jsc.APIFunctions())
	})
	return uintptr(unsafe.Pointer(C.swipt_graphics_install))
}

func failed(name string, message *C.char) error {
	defer C.free(unsafe.Pointer(message))
	return failure(name, C.GoString(message))
}

func copyOut(data []byte, length *C.size_t) unsafe.Pointer {
	out := C.malloc(C.size_t(max(len(data), 1)))
	if len(data) > 0 {
		C.memcpy(out, unsafe.Pointer(&data[0]), C.size_t(len(data)))
	}
	*length = C.size_t(len(data))
	return out
}

func imageOf(handle C.uintptr_t) *imageNode {
	return cgo.Handle(handle).Value().(*imageNode)
}

func shownImage(shown *imageNode) C.swipt_graphics_image {
	frame := shown.frame()
	return C.swipt_graphics_image{
		handle:       C.uintptr_t(cgo.NewHandle(shown)),
		x:            C.double(rounded(frame.x)),
		y:            C.double(rounded(frame.y)),
		width:        C.double(rounded(frame.width)),
		height:       C.double(rounded(frame.height)),
		scale:        C.double(rounded(shown.scale())),
		time:         C.double(shown.time),
		timestamp:    C.double(shown.timestamp),
		pixel_width:  C.int64_t(shown.width),
		pixel_height: C.int64_t(shown.height),
		cost:         C.size_t(shown.estimatedBytes()),
	}
}

//export swiptGraphicsShow
func swiptGraphicsShow(argument unsafe.Pointer) {
	request := (*C.swipt_graphics_show_call)(argument)
	data, err := encodeImage(context.Background(), imageOf(request.image), "png", nil)
	if err != nil {
		setFailure(&request.failure, err)
		return
	}
	request.bytes = copyOut(data, &request.length)
}

//export swiptGraphicsBytes
func swiptGraphicsBytes(argument unsafe.Pointer) {
	request := (*C.swipt_graphics_bytes_call)(argument)
	data, isBytes := engineOf(request.engine).take(int64(request.identifier)).([]byte)
	if isBytes {
		request.bytes = copyOut(data, &request.length)
	}
}

//export swiptGraphicsTextBox
func swiptGraphicsTextBox(argument unsafe.Pointer) {
	request := (*C.swipt_graphics_box_call)(argument)
	text := cgo.Handle(request.text).Value().(*recognizedText)
	corners, found, err := text.native.box(int(request.values[0]), int(request.values[1]), int(request.values[2]), int(request.values[3]))
	if err != nil {
		setFailure(&request.failure, err)
		return
	}
	if !found {
		request.box = C.CString("null")
		return
	}
	encoded, err := json.Marshal(text.placement.shape(corners))
	if err != nil {
		setFailure(&request.failure, err)
		return
	}
	request.box = C.CString(string(encoded))
}
