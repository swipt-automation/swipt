//go:build cgo && (darwin || android)

package graphics

/*
#include "graphics.h"
*/
import "C"

import (
	"runtime/cgo"
	"unsafe"
)

func clampedChannel(value C.double) byte {
	return byte(min(max(int(value), 0), 255))
}

//export swiptGraphicsDerive
func swiptGraphicsDerive(argument unsafe.Pointer) {
	request := (*C.swipt_graphics_derive_call)(argument)
	source, values := imageOf(request.image), request.values
	var derived *imageNode
	switch request.operation {
	case C.SWIPT_GRAPHICS_CROP:
		cropped, err := source.crop(rect{float64(values[0]), float64(values[1]), float64(values[2]), float64(values[3])})
		if err != nil {
			setFailure(&request.failure, err)
			return
		}
		derived = cropped
	case C.SWIPT_GRAPHICS_RESIZE:
		derived = source.resize(max(int(values[0]), 1), max(int(values[1]), 1))
	case C.SWIPT_GRAPHICS_ROTATE:
		derived = source.rotate(float64(values[0]))
	case C.SWIPT_GRAPHICS_GRAYSCALE:
		derived = source.grayscale()
	case C.SWIPT_GRAPHICS_THRESHOLD:
		derived = source.threshold(int(values[0]))
	case C.SWIPT_GRAPHICS_MASK:
		derived = source.mask(
			[3]byte{clampedChannel(values[0]), clampedChannel(values[1]), clampedChannel(values[2])},
			[3]byte{clampedChannel(values[3]), clampedChannel(values[4]), clampedChannel(values[5])})
	case C.SWIPT_GRAPHICS_INVERT:
		derived = source.invert()
	case C.SWIPT_GRAPHICS_DILATE, C.SWIPT_GRAPHICS_ERODE:
		derived = source.morph(max(int(values[0]), 1), request.operation == C.SWIPT_GRAPHICS_DILATE)
	default:
		setFailure(&request.failure, failure(nameType, "graphics: there is no image operation ", int(request.operation)))
		return
	}
	request.derived = shownImage(derived)
}

//export swiptGraphicsRecordingFrame
func swiptGraphicsRecordingFrame(argument unsafe.Pointer) {
	request := (*C.swipt_graphics_frame_call)(argument)
	request.frame = shownImage(cgo.Handle(request.recording).Value().(*screenRecording).frame(float64(request.time)))
}
