//go:build ios && cgo

#import "local_ioregistry_ios.h"

#import <Foundation/Foundation.h>
#import <IOKit/IOKitLib.h>
#include <stdlib.h>
#include <string.h>

// IOKitUser, IOKitLibPrivate.h.
extern kern_return_t IOServiceGetState(io_service_t service, uint64_t *state);

// xnu, iokit/IOKit/IOService.h.
enum {
    swipt_service_inactive = 1 << 0,
    swipt_service_registered = 1 << 1,
    swipt_service_matched = 1 << 2,
};

static id swipt_property_list(id value) {
    if ([value isKindOfClass:NSSet.class]) {
        value = [value allObjects];
    }
    if ([value isKindOfClass:NSArray.class]) {
        NSMutableArray *items = [NSMutableArray arrayWithCapacity:[value count]];
        for (id item in value) {
            [items addObject:swipt_property_list(item)];
        }
        return items;
    }
    if ([value isKindOfClass:NSDictionary.class]) {
        NSMutableDictionary *entries = [NSMutableDictionary dictionaryWithCapacity:[value count]];
        for (id key in value) {
            entries[key] = swipt_property_list(value[key]);
        }
        return entries;
    }
    return value;
}

static int swipt_encode(id value, void **data, size_t *length) {
    NSData *encoded = [NSPropertyListSerialization dataWithPropertyList:value format:NSPropertyListBinaryFormat_v1_0 options:0 error:nil];
    if (encoded == nil) {
        return kIOReturnUnsupported;
    }
    *data = malloc(encoded.length);
    memcpy(*data, encoded.bytes, encoded.length);
    *length = encoded.length;
    return KERN_SUCCESS;
}

static BOOL swipt_matches(io_registry_entry_t entry, const char *plane, const char *class_name, const char *name, uint64_t entry_id) {
    io_name_t own_name = {0};
    uint64_t own_id = 0;
    return (class_name[0] == 0 || IOObjectConformsTo(entry, class_name)) &&
           (name[0] == 0 || (IORegistryEntryGetNameInPlane(entry, plane, own_name) == KERN_SUCCESS && strcmp(name, own_name) == 0)) &&
           (entry_id == 0 || (IORegistryEntryGetRegistryEntryID(entry, &own_id) == KERN_SUCCESS && own_id == entry_id));
}

int swipt_local_ioregistry_properties(const char *plane, const char *class_name, const char *name, uint64_t entry_id, void **data, size_t *length) {
    @autoreleasepool {
        io_iterator_t entries = IO_OBJECT_NULL;
        if (IORegistryCreateIterator(kIOMainPortDefault, plane, kIORegistryIterateRecursively, &entries) != KERN_SUCCESS) {
            return KERN_SUCCESS;
        }
        io_registry_entry_t entry = IORegistryGetRootEntry(kIOMainPortDefault);
        while (entry != IO_OBJECT_NULL && !swipt_matches(entry, plane, class_name, name, entry_id)) {
            IOObjectRelease(entry);
            entry = IOIteratorNext(entries);
        }
        IOObjectRelease(entries);
        if (entry == IO_OBJECT_NULL) {
            return KERN_SUCCESS;
        }
        CFMutableDictionaryRef properties = NULL;
        kern_return_t result = IORegistryEntryCreateCFProperties(entry, &properties, kCFAllocatorDefault, 0);
        IOObjectRelease(entry);
        if (result != KERN_SUCCESS) {
            return result;
        }
        return swipt_encode(swipt_property_list(CFBridgingRelease(properties)), data, length);
    }
}

static NSArray<NSString *> *swipt_superclasses(NSString *class_name, NSMutableDictionary<NSString *, NSArray<NSString *> *> *known) {
    NSArray<NSString *> *superclasses = known[class_name];
    if (superclasses == nil) {
        NSString *superclass = CFBridgingRelease(IOObjectCopySuperclassForClass((__bridge CFStringRef)class_name));
        superclasses = superclass == nil ? @[] : [@[superclass] arrayByAddingObjectsFromArray:swipt_superclasses(superclass, known)];
        known[class_name] = superclasses;
    }
    return superclasses;
}

static void swipt_collect(io_registry_entry_t entry, const char *plane, const char *class_name, const char *name, NSArray<NSString *> *parents, NSMutableDictionary *superclasses, NSMutableArray *entries) {
    io_name_t own_name = {0};
    IORegistryEntryGetNameInPlane(entry, plane, own_name);
    io_name_t location = {0};
    BOOL located = IORegistryEntryGetLocationInPlane(entry, plane, location) == KERN_SUCCESS;
    NSArray<NSString *> *path = [parents arrayByAddingObject:located ? [NSString stringWithFormat:@"%s@%s", own_name, location] : @(own_name)];
    if (swipt_matches(entry, plane, class_name, name, 0)) {
        uint64_t entry_id = 0;
        IORegistryEntryGetRegistryEntryID(entry, &entry_id);
        NSString *own_class = CFBridgingRelease(IOObjectCopyClass(entry)) ?: @"";
        NSMutableDictionary *found = [@{
            @"Matching" : @{@"Plane" : @(plane), @"ID" : @(entry_id)},
            @"Name" : @(own_name),
            @"ClassName" : own_class,
            @"Superclasses" : swipt_superclasses(own_class, superclasses),
            @"Path" : path,
        } mutableCopy];
        uint64_t state = 0;
        uint32_t busy = 0;
        if (IOObjectConformsTo(entry, "IOService") && IOServiceGetState(entry, &state) == KERN_SUCCESS && IOServiceGetBusyState(entry, &busy) == KERN_SUCCESS) {
            found[@"State"] = @{
                @"Registered" : (state & swipt_service_registered) != 0 ? @YES : @NO,
                @"Matched" : (state & swipt_service_matched) != 0 ? @YES : @NO,
                @"Active" : (state & swipt_service_inactive) == 0 ? @YES : @NO,
                @"Busy" : @(busy),
            };
        }
        [entries addObject:found];
    }
    io_iterator_t children = IO_OBJECT_NULL;
    if (IORegistryEntryGetChildIterator(entry, plane, &children) != KERN_SUCCESS) {
        return;
    }
    for (io_registry_entry_t child = IOIteratorNext(children); child != IO_OBJECT_NULL; child = IOIteratorNext(children)) {
        swipt_collect(child, plane, class_name, name, path, superclasses, entries);
        IOObjectRelease(child);
    }
    IOObjectRelease(children);
}

int swipt_local_ioregistry_entries(const char *plane, const char *class_name, const char *name, void **data, size_t *length) {
    @autoreleasepool {
        io_registry_entry_t root = IORegistryGetRootEntry(kIOMainPortDefault);
        io_registry_entry_t child = IO_OBJECT_NULL;
        if (IORegistryEntryGetChildEntry(root, plane, &child) != KERN_SUCCESS) {
            IOObjectRelease(root);
            return KERN_SUCCESS;
        }
        IOObjectRelease(child);
        NSMutableArray *entries = [NSMutableArray array];
        swipt_collect(root, plane, class_name, name, @[], [NSMutableDictionary dictionary], entries);
        IOObjectRelease(root);
        return swipt_encode(entries, data, length);
    }
}
