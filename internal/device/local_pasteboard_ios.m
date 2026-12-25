//go:build ios && cgo

#import "local_pasteboard_ios.h"

#import <Foundation/Foundation.h>
#import <UIKit/UIKit.h>
#include <stdlib.h>
#include <string.h>

int64_t swipt_local_pb_change_count(void) {
    return UIPasteboard.generalPasteboard.changeCount;
}

void swipt_local_pb_read(int64_t maximum_size, char *const *selected_types, ptrdiff_t type_count, swipt_local_pb_snapshot *out) {
    @autoreleasepool {
        NSMutableSet<NSString *> *selected = type_count < 0 ? nil : [NSMutableSet setWithCapacity:type_count];
        for (ptrdiff_t index = 0; index < type_count; index++) {
            [selected addObject:@(selected_types[index])];
        }
        UIPasteboard *pasteboard = UIPasteboard.generalPasteboard;
        out->change_count = pasteboard.changeCount;
        NSArray<NSArray<NSString *> *> *itemTypes = [pasteboard pasteboardTypesForItemSet:nil];
        out->count = itemTypes.count;
        out->items = calloc(itemTypes.count, sizeof(swipt_local_pb_item));
        for (NSUInteger index = 0; index < itemTypes.count; index++) {
            NSArray<NSString *> *types = itemTypes[index];
            NSIndexSet *itemSet = [NSIndexSet indexSetWithIndex:index];
            swipt_local_pb_item *item = &out->items[index];
            item->count = types.count;
            item->representations = calloc(types.count, sizeof(swipt_local_pb_representation));
            for (NSUInteger typeIndex = 0; typeIndex < types.count; typeIndex++) {
                @autoreleasepool {
                    swipt_local_pb_representation *representation = &item->representations[typeIndex];
                    representation->type = strdup(types[typeIndex].UTF8String);
                    representation->size = -1;
                    if (selected != nil && ![selected containsObject:types[typeIndex]]) {
                        continue;
                    }
                    NSData *data = [pasteboard dataForPasteboardType:types[typeIndex] inItemSet:itemSet].firstObject;
                    if (![data isKindOfClass:[NSData class]]) {
                        continue;
                    }
                    representation->size = (int64_t)data.length;
                    if (representation->size <= maximum_size) {
                        representation->data = malloc(data.length);
                        [data getBytes:representation->data length:data.length];
                    }
                }
            }
        }
    }
}

int64_t swipt_local_pb_write(const swipt_local_pb_item *items, size_t count) {
    @autoreleasepool {
        UIPasteboard *pasteboard = UIPasteboard.generalPasteboard;
        NSMutableArray<NSDictionary<NSString *, id> *> *values = [NSMutableArray arrayWithCapacity:count];
        for (size_t i = 0; i < count; i++) {
            NSMutableDictionary<NSString *, id> *value = [NSMutableDictionary dictionaryWithCapacity:items[i].count];
            for (size_t j = 0; j < items[i].count; j++) {
                swipt_local_pb_representation representation = items[i].representations[j];
                value[@(representation.type)] = [NSData dataWithBytes:representation.data length:(NSUInteger)representation.size];
            }
            [values addObject:value];
        }
        [pasteboard setItems:values options:@{UIPasteboardOptionLocalOnly: @YES}];
        return pasteboard.changeCount;
    }
}

void swipt_local_pb_items_free(swipt_local_pb_item *items, size_t count) {
    for (size_t i = 0; i < count; i++) {
        for (size_t j = 0; j < items[i].count; j++) {
            free(items[i].representations[j].type);
            free(items[i].representations[j].data);
        }
        free(items[i].representations);
    }
    free(items);
}
