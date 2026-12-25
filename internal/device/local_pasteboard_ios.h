#pragma once

#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>

// data is NULL for a representation above the maximum size, and size is -1 for
// one that UIPasteboard has no data for.
typedef struct {
    char *type;
    void *data;
    int64_t size;
} swipt_local_pb_representation;

typedef struct {
    swipt_local_pb_representation *representations;
    size_t count;
} swipt_local_pb_item;

typedef struct {
    swipt_local_pb_item *items;
    size_t count;
    int64_t change_count;
} swipt_local_pb_snapshot;

int64_t swipt_local_pb_change_count(void);
// Answers from the types alone, without fetching the content.
bool swipt_local_pb_synced(void);
void swipt_local_pb_read(int64_t maximum_size, swipt_local_pb_snapshot *out);
int64_t swipt_local_pb_write(const swipt_local_pb_item *items, size_t count);
void swipt_local_pb_items_free(swipt_local_pb_item *items, size_t count);
