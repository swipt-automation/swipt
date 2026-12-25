//go:build ios && cgo

package device

/*
#cgo CFLAGS: -fmodules -fobjc-arc
#cgo LDFLAGS: -framework Foundation -framework UIKit
#include "local_pasteboard_ios.h"
#include <stdlib.h>
*/
import "C"

import (
	"context"
	"math"
	"sync"
	"unsafe"

	"github.com/sagernet/sing/common"
	E "github.com/sagernet/sing/common/exceptions"
	"github.com/swipt-automation/swipt/internal/coredevice/pasteboard"
)

const localPasteboardChanged = "com.apple.pasteboard.notify.changed"

type localPasteboard struct {
	observe func(context.Context, []string, func(), func(string)) error

	synced pasteboard.SyncedReads

	access  sync.Mutex
	written int64
}

func (b *iosLocalBackend) NewPasteboard(context.Context) pasteboardClient {
	return &localPasteboard{observe: b.ObserveNotifications, written: -1}
}

func (p *localPasteboard) Types(context.Context) (pasteboard.Snapshot, error) {
	return p.types(), nil
}

func (p *localPasteboard) types() pasteboard.Snapshot {
	snapshot, _ := p.read(pasteboard.Selection{Types: []string{}})
	return snapshot
}

func (p *localPasteboard) Read(ctx context.Context, selection pasteboard.Selection) (pasteboard.Snapshot, error) {
	if p.types().Synced() {
		end, err := p.synced.Begin(ctx)
		if err != nil {
			return pasteboard.Snapshot{}, err
		}
		defer end()
	}
	snapshot, _ := p.read(selection)
	if snapshot.Concealed() {
		return pasteboard.Snapshot{}, E.Extend(pasteboard.ErrRefused, "the pasteboard holds a concealed item")
	}
	return snapshot, nil
}

func (p *localPasteboard) read(selection pasteboard.Selection) (pasteboard.Snapshot, int64) {
	types := common.Map(selection.Types, func(it string) *C.char { return C.CString(it) })
	defer func() {
		for _, itemType := range types {
			C.free(unsafe.Pointer(itemType))
		}
	}()
	count := C.ptrdiff_t(len(types))
	if selection.Types == nil {
		count = -1
	}
	var out C.swipt_local_pb_snapshot
	C.swipt_local_pb_read(C.int64_t(selection.MaximumSize), unsafe.SliceData(types), count, &out)
	defer C.swipt_local_pb_items_free(out.items, out.count)
	items := common.Map(unsafe.Slice(out.items, out.count), func(entry C.swipt_local_pb_item) pasteboard.Item {
		item := pasteboard.Item{Data: make(map[string][]byte), Sizes: make(map[string]int64)}
		for _, representation := range unsafe.Slice(entry.representations, entry.count) {
			itemType := C.GoString(representation._type)
			item.Types = append(item.Types, itemType)
			if representation.data != nil {
				item.Data[itemType] = C.GoBytes(representation.data, C.int(representation.size))
			} else if representation.size >= 0 {
				item.Sizes[itemType] = int64(representation.size)
			}
		}
		return item
	})
	return pasteboard.Snapshot{Items: items}, int64(out.change_count)
}

func (p *localPasteboard) Watch(ctx context.Context, changed func(pasteboard.Snapshot)) error {
	signal := make(chan struct{}, 1)
	notify := func() {
		select {
		case signal <- struct{}{}:
		default:
		}
	}
	observed := make(chan error, 1)
	last := int64(C.swipt_local_pb_change_count())
	go func() {
		observed <- p.observe(ctx, []string{localPasteboardChanged}, notify, func(string) { notify() })
	}()
	for {
		select {
		case <-signal:
			changeCount := int64(C.swipt_local_pb_change_count())
			if changeCount == last {
				continue
			}
			if p.types().Synced() {
				last = changeCount
				continue
			}
			var snapshot pasteboard.Snapshot
			snapshot, last = p.read(pasteboard.Selection{MaximumSize: math.MaxInt64})
			p.access.Lock()
			own := last == p.written
			p.access.Unlock()
			if !own && !snapshot.Empty() && !snapshot.Concealed() {
				changed(snapshot)
			}
		case err := <-observed:
			return err
		}
	}
}

func (p *localPasteboard) Write(_ context.Context, items []pasteboard.Item, written func(error)) error {
	count := C.size_t(len(items))
	out := (*C.swipt_local_pb_item)(C.calloc(count, C.sizeof_swipt_local_pb_item))
	defer C.swipt_local_pb_items_free(out, count)
	entries := unsafe.Slice(out, count)
	for i, item := range items {
		entries[i].count = C.size_t(len(item.Types))
		entries[i].representations = (*C.swipt_local_pb_representation)(C.calloc(entries[i].count, C.sizeof_swipt_local_pb_representation))
		representations := unsafe.Slice(entries[i].representations, entries[i].count)
		for j, itemType := range item.Types {
			data := item.Data[itemType]
			representations[j] = C.swipt_local_pb_representation{_type: C.CString(itemType), data: C.CBytes(data), size: C.int64_t(len(data))}
		}
	}
	p.access.Lock()
	p.written = int64(C.swipt_local_pb_write(out, count))
	p.access.Unlock()
	written(nil)
	return nil
}
