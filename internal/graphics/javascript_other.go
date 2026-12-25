//go:build cgo && !darwin && !android

package graphics

/*
#include "graphics.h"
*/
import "C"

import "unsafe"

var operationNames = map[C.int32_t]string{
	C.SWIPT_GRAPHICS_CROP:      "crop",
	C.SWIPT_GRAPHICS_RESIZE:    "resize",
	C.SWIPT_GRAPHICS_ROTATE:    "rotate",
	C.SWIPT_GRAPHICS_GRAYSCALE: "grayscale",
	C.SWIPT_GRAPHICS_THRESHOLD: "threshold",
	C.SWIPT_GRAPHICS_MASK:      "mask",
	C.SWIPT_GRAPHICS_INVERT:    "invert",
	C.SWIPT_GRAPHICS_DILATE:    "dilate",
	C.SWIPT_GRAPHICS_ERODE:     "erode",
}

//export swiptGraphicsDerive
func swiptGraphicsDerive(argument unsafe.Pointer) {
	request := (*C.swipt_graphics_derive_call)(argument)
	setFailure(&request.failure, unsupported(operationNames[request.operation]))
}

//export swiptGraphicsRecordingFrame
func swiptGraphicsRecordingFrame(argument unsafe.Pointer) {
	setFailure(&(*C.swipt_graphics_frame_call)(argument).failure, unsupported("frame"))
}
