//go:build cgo

#import "log_predicate_darwin.h"

#import <Foundation/Foundation.h>
#include <dlfcn.h>
#include <string.h>

@interface OSLogEventLiveStream : NSObject
- (instancetype)initWithLiveSource:(id)source;
- (void)setFilterPredicate:(NSPredicate *)predicate;
@end

char *swipt_log_predicate_failure(const char *predicate) {
    @autoreleasepool {
        dlopen("/System/Library/PrivateFrameworks/LoggingSupport.framework/LoggingSupport", RTLD_NOW);
        OSLogEventLiveStream *stream = [[NSClassFromString(@"OSLogEventLiveStream") alloc] initWithLiveSource:nil];
        @try {
            [stream setFilterPredicate:[NSPredicate predicateWithFormat:@(predicate) argumentArray:@[]]];
        } @catch (NSException *exception) {
            return strdup(exception.reason.UTF8String);
        }
        return NULL;
    }
}
