//go:build ios && cgo

#import "local_log_ios.h"

#import <Foundation/Foundation.h>
#include <dlfcn.h>

@interface OSLogEventProxy : NSObject
@property (nonatomic, readonly) NSDate *date;
@property (nonatomic, readonly) NSString *process;
@property (nonatomic, readonly) int processIdentifier;
@property (nonatomic, readonly) NSUInteger logType;
@property (nonatomic, readonly) NSString *subsystem;
@property (nonatomic, readonly) NSString *category;
@property (nonatomic, readonly) NSString *composedMessage;
@end

@interface OSLogEventLiveStore : NSObject
+ (instancetype)liveLocalStore;
- (void)prepareWithCompletionHandler:(void (^)(id source, NSError *error))handler;
@end

@interface OSLogEventLiveStream : NSObject
- (instancetype)initWithLiveSource:(id)source;
- (void)setFlags:(NSUInteger)flags;
- (void)setFilterPredicate:(NSPredicate *)predicate;
- (void)setEventHandler:(void (^)(OSLogEventProxy *event))handler;
- (void)setInvalidationHandler:(void (^)(NSUInteger reason, id position))handler;
- (void)activate;
- (void)invalidate;
@end

extern void goSwiptLocalLogEntry(uintptr_t handle, swipt_local_log_entry *entry);
extern void goSwiptLocalLogEnded(uintptr_t handle, uint64_t reason);

// 24C5037i DVTInstrumentsFoundation 0x2671176e0..0x267117748, LoggingSupport
// 0x1c3d54a5c, 0x1c3d54ae4.
enum {
    swipt_log_info = 1 << 0,
    swipt_log_debug = 1 << 1,
    swipt_log_messages = 0xd4,
};

@interface SWLocalLog : NSObject
@end

@implementation SWLocalLog {
@public
    OSLogEventLiveStream *_stream;
    dispatch_semaphore_t _ended;
}
@end

void *swipt_local_log_start(uintptr_t handle, const char *predicate, bool info, bool debug) {
    @autoreleasepool {
        static dispatch_once_t once;
        dispatch_once(&once, ^{
            dlopen("/System/Library/PrivateFrameworks/LoggingSupport.framework/LoggingSupport", RTLD_NOW);
        });
        __block id liveSource = nil;
        [[NSClassFromString(@"OSLogEventLiveStore") liveLocalStore] prepareWithCompletionHandler:^(id source, __unused NSError *error) {
            liveSource = source;
        }];
        SWLocalLog *log = [[SWLocalLog alloc] init];
        log->_ended = dispatch_semaphore_create(0);
        log->_stream = [[NSClassFromString(@"OSLogEventLiveStream") alloc] initWithLiveSource:liveSource];
        [log->_stream setFlags:swipt_log_messages | (info ? swipt_log_info : 0) | (debug ? swipt_log_debug : 0)];
        if (predicate[0] != 0) {
            [log->_stream setFilterPredicate:[NSPredicate predicateWithFormat:@(predicate) argumentArray:@[]]];
        }
        [log->_stream setEventHandler:^(OSLogEventProxy *event) {
            swipt_local_log_entry entry = {
                .time = event.date.timeIntervalSince1970,
                .pid = event.processIdentifier,
                .type = (uint8_t)event.logType,
                .process = event.process.UTF8String,
                .subsystem = event.subsystem.UTF8String,
                .category = event.category.UTF8String,
                .message = event.composedMessage.UTF8String,
            };
            goSwiptLocalLogEntry(handle, &entry);
        }];
        dispatch_semaphore_t ended = log->_ended;
        [log->_stream setInvalidationHandler:^(NSUInteger reason, __unused id position) {
            goSwiptLocalLogEnded(handle, reason);
            dispatch_semaphore_signal(ended);
        }];
        [log->_stream activate];
        return (__bridge_retained void *)log;
    }
}

void swipt_local_log_stop(void *stream) {
    @autoreleasepool {
        SWLocalLog *log = (__bridge_transfer SWLocalLog *)stream;
        [log->_stream invalidate];
        dispatch_semaphore_wait(log->_ended, DISPATCH_TIME_FOREVER);
    }
}
