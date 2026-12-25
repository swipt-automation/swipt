//go:build cgo

#include <math.h>
#include <stdlib.h>
#include <string.h>

#include <JavaScriptCore/JavaScript.h>

#include "graphics.h"
#include "_cgo_export.h"

typedef void *(*swipt_lock_function)(JSContextRef context);
typedef void (*swipt_unlock_function)(void *lock);
typedef void (*swipt_report_cost_function)(JSContextRef context, size_t bytes);
typedef void (*swipt_call_function)(void (*function)(void *argument), void *argument);
typedef void (*swipt_release_function)(void (*release)(uintptr_t handle), uintptr_t handle);

static swipt_lock_function swipt_lock;
static swipt_unlock_function swipt_unlock;
static swipt_report_cost_function swipt_report_cost;
static swipt_call_function swipt_call_go;
static swipt_release_function swipt_release_go;
static JSClassRef swipt_native_class;
static JSClassRef swipt_image_class;
static JSClassRef swipt_recording_class;
static JSClassRef swipt_text_class;
static JSClassRef swipt_resource_class;

static void swipt_set(JSContextRef context, JSObjectRef object, const char *name, JSValueRef value) {
    JSStringRef key = JSStringCreateWithUTF8CString(name);
    JSObjectSetProperty(context, object, key, value, kJSPropertyAttributeReadOnly | kJSPropertyAttributeDontDelete, NULL);
    JSStringRelease(key);
}

static JSValueRef swipt_string_value(JSContextRef context, const char *text) {
    JSStringRef string = JSStringCreateWithUTF8CString(text);
    JSValueRef value = JSValueMakeString(context, string);
    JSStringRelease(string);
    return value;
}

static char *swipt_string(JSContextRef context, JSValueRef value, JSValueRef *exception) {
    JSStringRef string = JSValueToStringCopy(context, value, exception);
    if (string == NULL) {
        return NULL;
    }
    size_t size = JSStringGetMaximumUTF8CStringSize(string);
    char *text = malloc(size);
    JSStringGetUTF8CString(string, text, size);
    JSStringRelease(string);
    return text;
}

static void swipt_throw(JSContextRef context, const char *name, const char *message, JSValueRef *exception) {
    bool native = strcmp(name, "TypeError") == 0 || strcmp(name, "RangeError") == 0;
    JSStringRef key = JSStringCreateWithUTF8CString(native ? name : "DOMException");
    JSValueRef constructor = JSObjectGetProperty(context, JSContextGetGlobalObject(context), key, NULL);
    JSStringRelease(key);
    JSValueRef arguments[2] = {swipt_string_value(context, message), swipt_string_value(context, name)};
    JSObjectRef error = NULL;
    if (constructor != NULL && JSValueIsObject(context, constructor) && JSObjectIsConstructor(context, (JSObjectRef)constructor)) {
        error = JSObjectCallAsConstructor(context, (JSObjectRef)constructor, native ? 1 : 2, arguments, NULL);
    }
    *exception = error != NULL ? error : JSObjectMakeError(context, 1, arguments, NULL);
}

static JSValueRef swipt_failed(JSContextRef context, swipt_graphics_failure *failure, JSValueRef *exception) {
    swipt_throw(context, failure->name, failure->message, exception);
    free(failure->name);
    free(failure->message);
    return JSValueMakeUndefined(context);
}

static void swipt_free_bytes(void *bytes, void *context) {
    free(bytes);
}

static JSValueRef swipt_bytes_value(JSContextRef context, void *bytes, size_t length, JSValueRef *exception) {
    JSObjectRef array = JSObjectMakeTypedArrayWithBytesNoCopy(context, kJSTypedArrayTypeUint8Array, bytes, length, swipt_free_bytes, NULL, exception);
    return array != NULL ? array : JSValueMakeUndefined(context);
}

static uintptr_t swipt_handle_of(JSContextRef context, JSValueRef value) {
    if (JSValueIsObjectOfClass(context, value, swipt_image_class) || JSValueIsObjectOfClass(context, value, swipt_recording_class) ||
        JSValueIsObjectOfClass(context, value, swipt_resource_class)) {
        return (uintptr_t)JSObjectGetPrivate((JSObjectRef)value);
    }
    return 0;
}

static JSObjectRef swipt_image_value(JSContextRef context, swipt_graphics_image shown) {
    JSObjectRef image = JSObjectMake(context, swipt_image_class, (void *)shown.handle);
    JSValueRef frame[4] = {JSValueMakeNumber(context, shown.x), JSValueMakeNumber(context, shown.y), JSValueMakeNumber(context, shown.width), JSValueMakeNumber(context, shown.height)};
    swipt_set(context, image, "width", JSValueMakeNumber(context, shown.width));
    swipt_set(context, image, "height", JSValueMakeNumber(context, shown.height));
    swipt_set(context, image, "scale", JSValueMakeNumber(context, shown.scale));
    swipt_set(context, image, "frame", JSObjectMakeArray(context, 4, frame, NULL));
    swipt_set(context, image, "time", JSValueMakeNumber(context, shown.time));
    swipt_set(context, image, "timestamp", JSValueMakeNumber(context, shown.timestamp));
    swipt_set(context, image, "pixelWidth", JSValueMakeNumber(context, (double)shown.pixel_width));
    swipt_set(context, image, "pixelHeight", JSValueMakeNumber(context, (double)shown.pixel_height));
    if (swipt_report_cost != NULL) {
        swipt_report_cost(context, shown.cost);
    }
    return image;
}

static uintptr_t swipt_engine_of(JSContextRef context, JSObjectRef object) {
    if (!JSValueIsObjectOfClass(context, object, swipt_native_class)) {
        return 0;
    }
    return (uintptr_t)JSObjectGetPrivate(object);
}

static JSValueRef swipt_prepare(JSContextRef context, JSObjectRef function, JSObjectRef self, size_t count, const JSValueRef arguments[], JSValueRef *exception) {
    void *lock = swipt_lock(context);
    JSValueRef result = JSValueMakeUndefined(context);
    char *method = NULL;
    char *text = NULL;
    swipt_graphics_object *objects = NULL;
    size_t total = 0;
    uintptr_t engine = swipt_engine_of(context, self);
    if (engine == 0 || count < 3 || !JSValueIsObject(context, arguments[2])) {
        swipt_throw(context, "TypeError", "graphics: prepare needs a method, its arguments and its objects", exception);
        goto done;
    }
    method = swipt_string(context, arguments[0], exception);
    text = method == NULL ? NULL : swipt_string(context, arguments[1], exception);
    if (text == NULL) {
        goto done;
    }
    JSStringRef key = JSStringCreateWithUTF8CString("length");
    double length = JSValueToNumber(context, JSObjectGetProperty(context, (JSObjectRef)arguments[2], key, NULL), exception);
    JSStringRelease(key);
    total = isfinite(length) && length > 0 ? (size_t)length : 0;
    objects = calloc(total > 0 ? total : 1, sizeof(swipt_graphics_object));
    for (size_t index = 0; index < total; index++) {
        JSValueRef item = JSObjectGetPropertyAtIndex(context, (JSObjectRef)arguments[2], (unsigned)index, exception);
        if (item == NULL) {
            goto done;
        }
        uintptr_t handle = swipt_handle_of(context, item);
        if (handle != 0) {
            objects[index].kind = SWIPT_GRAPHICS_HANDLE;
            objects[index].handle = handle;
            continue;
        }
        if (JSValueGetTypedArrayType(context, item, NULL) != kJSTypedArrayTypeUint8Array) {
            continue;
        }
        JSObjectRef array = (JSObjectRef)item;
        size_t size = JSObjectGetTypedArrayByteLength(context, array, NULL);
        // The pointer is to the start of the buffer rather than of the view
        // (oven-sh/WebKit d6375c72, Source/JavaScriptCore/API/JSTypedArray.cpp:248-251).
        uint8_t *buffer = size > 0 ? JSObjectGetTypedArrayBytesPtr(context, array, NULL) : NULL;
        if (size > 0 && buffer == NULL) {
            continue;
        }
        objects[index].kind = SWIPT_GRAPHICS_BYTES;
        objects[index].bytes = size > 0 ? buffer + JSObjectGetTypedArrayByteOffset(context, array, NULL) : NULL;
        objects[index].length = size;
    }
    swipt_graphics_prepare_call call = {.engine = engine, .method = method, .arguments = text, .objects = objects, .count = total};
    swipt_call_go(swiptGraphicsPrepare, &call);
    result = call.failure.name != NULL ? swipt_failed(context, &call.failure, exception) : JSValueMakeNumber(context, (double)call.identifier);
done:
    free(method);
    free(text);
    free(objects);
    swipt_unlock(lock);
    return result;
}

static JSValueRef swipt_take(JSContextRef context, JSObjectRef function, JSObjectRef self, size_t count, const JSValueRef arguments[], JSValueRef *exception) {
    void *lock = swipt_lock(context);
    JSValueRef result = JSValueMakeNull(context);
    uintptr_t engine = swipt_engine_of(context, self);
    double identifier = count > 0 ? JSValueToNumber(context, arguments[0], NULL) : NAN;
    swipt_graphics_take_call call = {.engine = engine};
    if (engine != 0 && isfinite(identifier)) {
        call.identifier = (int64_t)identifier;
        swipt_call_go(swiptGraphicsTake, &call);
    }
    switch (call.kind) {
    case SWIPT_GRAPHICS_IMAGE:
        result = swipt_image_value(context, call.image);
        break;
    case SWIPT_GRAPHICS_RECORDING: {
        JSObjectRef recording = JSObjectMake(context, swipt_recording_class, (void *)call.handle);
        swipt_set(context, recording, "info", swipt_string_value(context, call.info));
        free(call.info);
        result = recording;
        break;
    }
    case SWIPT_GRAPHICS_TEXT:
        result = JSObjectMake(context, swipt_text_class, (void *)call.handle);
        break;
    case SWIPT_GRAPHICS_HANDLE:
        result = JSObjectMake(context, swipt_resource_class, (void *)call.handle);
        break;
    }
    swipt_unlock(lock);
    return result;
}

static JSValueRef swipt_bytes(JSContextRef context, JSObjectRef function, JSObjectRef self, size_t count, const JSValueRef arguments[], JSValueRef *exception) {
    void *lock = swipt_lock(context);
    JSValueRef result = JSValueMakeNull(context);
    uintptr_t engine = swipt_engine_of(context, self);
    double identifier = count > 0 ? JSValueToNumber(context, arguments[0], NULL) : NAN;
    swipt_graphics_bytes_call call = {.engine = engine};
    if (engine != 0 && isfinite(identifier)) {
        call.identifier = (int64_t)identifier;
        swipt_call_go(swiptGraphicsBytes, &call);
    }
    if (call.bytes != NULL) {
        result = swipt_bytes_value(context, call.bytes, call.length, exception);
    }
    swipt_unlock(lock);
    return result;
}

static bool swipt_require(JSContextRef context, JSObjectRef self, JSClassRef class, const char *message, JSValueRef *exception) {
    if (JSValueIsObjectOfClass(context, self, class)) {
        return true;
    }
    swipt_throw(context, "TypeError", message, exception);
    return false;
}

static JSValueRef swipt_show_bytes(JSContextRef context, JSObjectRef function, JSObjectRef self, size_t count, const JSValueRef arguments[], JSValueRef *exception) {
    void *lock = swipt_lock(context);
    JSValueRef result = JSValueMakeUndefined(context);
    if (swipt_require(context, self, swipt_image_class, "graphics: showBytes needs an Image", exception)) {
        swipt_graphics_show_call call = {.image = (uintptr_t)JSObjectGetPrivate(self)};
        swipt_call_go(swiptGraphicsShow, &call);
        result = call.bytes == NULL ? swipt_failed(context, &call.failure, exception) : swipt_bytes_value(context, call.bytes, call.length, exception);
    }
    swipt_unlock(lock);
    return result;
}

static JSValueRef swipt_derive(JSContextRef context, JSObjectRef self, int32_t operation, size_t count, const JSValueRef arguments[], JSValueRef *exception) {
    void *lock = swipt_lock(context);
    JSValueRef result = JSValueMakeUndefined(context);
    if (swipt_require(context, self, swipt_image_class, "graphics: the operation needs an Image", exception)) {
        swipt_graphics_derive_call call = {.image = (uintptr_t)JSObjectGetPrivate(self), .operation = operation};
        for (size_t index = 0; index < count && index < 6; index++) {
            call.values[index] = JSValueToNumber(context, arguments[index], NULL);
        }
        swipt_call_go(swiptGraphicsDerive, &call);
        result = call.derived.handle == 0 ? swipt_failed(context, &call.failure, exception) : swipt_image_value(context, call.derived);
    }
    swipt_unlock(lock);
    return result;
}

#define SWIPT_OPERATION(name, operation)                                                                                                               \
    static JSValueRef swipt_##name(JSContextRef context, JSObjectRef function, JSObjectRef self, size_t count, const JSValueRef arguments[],           \
                                   JSValueRef *exception) {                                                                                         \
        return swipt_derive(context, self, operation, count, arguments, exception);                                                                  \
    }

SWIPT_OPERATION(crop, SWIPT_GRAPHICS_CROP)
SWIPT_OPERATION(resize, SWIPT_GRAPHICS_RESIZE)
SWIPT_OPERATION(rotate, SWIPT_GRAPHICS_ROTATE)
SWIPT_OPERATION(grayscale, SWIPT_GRAPHICS_GRAYSCALE)
SWIPT_OPERATION(threshold, SWIPT_GRAPHICS_THRESHOLD)
SWIPT_OPERATION(mask, SWIPT_GRAPHICS_MASK)
SWIPT_OPERATION(invert, SWIPT_GRAPHICS_INVERT)
SWIPT_OPERATION(dilate, SWIPT_GRAPHICS_DILATE)
SWIPT_OPERATION(erode, SWIPT_GRAPHICS_ERODE)

static JSValueRef swipt_frame(JSContextRef context, JSObjectRef function, JSObjectRef self, size_t count, const JSValueRef arguments[], JSValueRef *exception) {
    void *lock = swipt_lock(context);
    JSValueRef result = JSValueMakeUndefined(context);
    if (swipt_require(context, self, swipt_recording_class, "graphics: frame needs a ScreenRecording", exception)) {
        double time = count > 0 ? JSValueToNumber(context, arguments[0], NULL) : 0;
        swipt_graphics_frame_call call = {.recording = (uintptr_t)JSObjectGetPrivate(self), .time = isfinite(time) ? time : 0};
        swipt_call_go(swiptGraphicsRecordingFrame, &call);
        result = call.frame.handle == 0 ? swipt_failed(context, &call.failure, exception) : swipt_image_value(context, call.frame);
    }
    swipt_unlock(lock);
    return result;
}

static JSValueRef swipt_bounding_box(JSContextRef context, JSObjectRef function, JSObjectRef self, size_t count, const JSValueRef arguments[], JSValueRef *exception) {
    void *lock = swipt_lock(context);
    JSValueRef result = JSValueMakeUndefined(context);
    if (swipt_require(context, self, swipt_text_class, "graphics: boundingBox needs recognized text", exception)) {
        swipt_graphics_box_call call = {.text = (uintptr_t)JSObjectGetPrivate(self)};
        for (size_t index = 0; index < count && index < 4; index++) {
            call.values[index] = JSValueToNumber(context, arguments[index], NULL);
        }
        swipt_call_go(swiptGraphicsTextBox, &call);
        if (call.failure.name != NULL) {
            result = swipt_failed(context, &call.failure, exception);
        } else {
            JSStringRef json = JSStringCreateWithUTF8CString(call.box);
            result = JSValueMakeFromJSONString(context, json);
            JSStringRelease(json);
            free(call.box);
        }
    }
    swipt_unlock(lock);
    return result;
}

static void swipt_finalize(JSObjectRef object) {
    uintptr_t handle = (uintptr_t)JSObjectGetPrivate(object);
    if (handle != 0) {
        swipt_release_go(swiptGraphicsRelease, handle);
    }
}

static void swipt_finalize_native(JSObjectRef object) {
    uintptr_t engine = (uintptr_t)JSObjectGetPrivate(object);
    if (engine != 0) {
        swipt_release_go(swiptGraphicsDeleteHandle, engine);
    }
}

static JSClassRef swipt_class(const char *name, const JSStaticFunction *functions, JSObjectFinalizeCallback finalize) {
    JSClassDefinition definition = kJSClassDefinitionEmpty;
    definition.className = name;
    definition.staticFunctions = functions;
    definition.finalize = finalize;
    return JSClassCreate(&definition);
}

#define SWIPT_FUNCTION(name, function) {name, function, kJSPropertyAttributeReadOnly | kJSPropertyAttributeDontDelete | kJSPropertyAttributeDontEnum}

void swipt_graphics_setup(void *lock, void *unlock, void *report_cost, void *call, void *release) {
    swipt_lock = (swipt_lock_function)lock;
    swipt_unlock = (swipt_unlock_function)unlock;
    swipt_report_cost = (swipt_report_cost_function)report_cost;
    swipt_call_go = (swipt_call_function)call;
    swipt_release_go = (swipt_release_function)release;
    static const JSStaticFunction native[] = {
        SWIPT_FUNCTION("prepare", swipt_prepare),
        SWIPT_FUNCTION("take", swipt_take),
        SWIPT_FUNCTION("bytes", swipt_bytes),
        {NULL, NULL, 0},
    };
    static const JSStaticFunction image[] = {
        SWIPT_FUNCTION("crop", swipt_crop),
        SWIPT_FUNCTION("resize", swipt_resize),
        SWIPT_FUNCTION("rotate", swipt_rotate),
        SWIPT_FUNCTION("grayscale", swipt_grayscale),
        SWIPT_FUNCTION("threshold", swipt_threshold),
        SWIPT_FUNCTION("mask", swipt_mask),
        SWIPT_FUNCTION("invert", swipt_invert),
        SWIPT_FUNCTION("dilate", swipt_dilate),
        SWIPT_FUNCTION("erode", swipt_erode),
        SWIPT_FUNCTION("showBytes", swipt_show_bytes),
        {NULL, NULL, 0},
    };
    static const JSStaticFunction recording[] = {
        SWIPT_FUNCTION("frame", swipt_frame),
        {NULL, NULL, 0},
    };
    static const JSStaticFunction text[] = {
        SWIPT_FUNCTION("boundingBox", swipt_bounding_box),
        {NULL, NULL, 0},
    };
    swipt_native_class = swipt_class("GraphicsNative", native, swipt_finalize_native);
    swipt_image_class = swipt_class("Image", image, swipt_finalize);
    swipt_recording_class = swipt_class("ScreenRecording", recording, swipt_finalize);
    swipt_text_class = swipt_class("RecognizedText", text, swipt_finalize);
    swipt_resource_class = swipt_class("GraphicsHandle", NULL, swipt_finalize);
}

void swipt_graphics_install(void *context, int32_t command, void *value, uint64_t engine) {
    JSStringRef key = JSStringCreateWithUTF8CString("graphics");
    JSObjectSetProperty((JSContextRef)context, (JSObjectRef)value, key, JSObjectMake((JSContextRef)context, swipt_native_class, (void *)(uintptr_t)engine), kJSPropertyAttributeNone, NULL);
    JSStringRelease(key);
}
