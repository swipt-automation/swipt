#pragma once

#include <stddef.h>
#include <stdint.h>

int swipt_local_ioregistry_properties(const char *plane, const char *class_name, const char *name, uint64_t entry_id, void **data, size_t *length);
int swipt_local_ioregistry_entries(const char *plane, const char *class_name, const char *name, void **data, size_t *length);
