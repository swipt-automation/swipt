//go:build ios && cgo

#import "local_power_ios.h"

#import <Foundation/Foundation.h>
#import <IOKit/IOKitLib.h>
#include <stdlib.h>
#include <string.h>

void *swipt_local_smart_battery(size_t *length) {
    @autoreleasepool {
        io_service_t service = IOServiceGetMatchingService(kIOMainPortDefault, IOServiceMatching("AppleSmartBattery"));
        CFMutableDictionaryRef properties = NULL;
        IORegistryEntryCreateCFProperties(service, &properties, kCFAllocatorDefault, 0);
        IOObjectRelease(service);
        if (properties == NULL) {
            return NULL;
        }
        NSData *data = [NSPropertyListSerialization dataWithPropertyList:CFBridgingRelease(properties) format:NSPropertyListBinaryFormat_v1_0 options:0 error:nil];
        if (data == nil) {
            return NULL;
        }
        void *copied = malloc(data.length);
        memcpy(copied, data.bytes, data.length);
        *length = data.length;
        return copied;
    }
}
