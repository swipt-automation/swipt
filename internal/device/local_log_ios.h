#pragma once

#include <stdbool.h>
#include <stdint.h>

typedef struct {
    double time;
    int32_t pid;
    uint8_t type;
    const char *process;
    const char *subsystem;
    const char *category;
    const char *message;
} swipt_local_log_entry;

void *swipt_local_log_start(uintptr_t handle, const char *predicate, bool info, bool debug);
void swipt_local_log_stop(void *stream);
