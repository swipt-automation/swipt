package device

import (
	"context"
	"errors"
	"math"
	"sync"

	E "github.com/sagernet/sing/common/exceptions"
	"github.com/sagernet/sing/common/logger"
	"github.com/swipt-automation/swipt/internal/coredevice/pasteboard"
	"github.com/swipt-automation/swipt/internal/fault"
	"github.com/swipt-automation/swipt/internal/rfb"
)

var clipboardImageTypes = []string{
	pasteboard.TypePNG, pasteboard.TypeJPEG, pasteboard.TypeHEIC, pasteboard.TypeTIFF,
	pasteboard.TypeGIF, pasteboard.TypeWebP,
}

type clipboardBridge struct {
	connection *Connection
	logger     logger.ContextLogger

	access       sync.Mutex
	sharers      map[*rfb.ServerSession]bool
	watched      *conn
	watchContext context.Context
	stopWatch    context.CancelFunc
	latest       *rfb.Clipboard
	writing      *rfb.Clipboard
}

func newClipboardBridge(connection *Connection, logger logger.ContextLogger) *clipboardBridge {
	return &clipboardBridge{connection: connection, logger: logger, sharers: make(map[*rfb.ServerSession]bool)}
}

func (c *clipboardBridge) sharing(session *rfb.ServerSession, enabled bool) {
	c.access.Lock()
	if enabled {
		c.sharers[session] = true
	} else {
		delete(c.sharers, session)
	}
	c.access.Unlock()
	c.update()
}

func (c *clipboardBridge) update() {
	a := c.connection.currentConn()
	c.access.Lock()
	defer c.access.Unlock()
	want := a != nil && len(c.sharers) > 0
	if want && c.watched == a {
		return
	}
	if c.stopWatch != nil {
		c.stopWatch()
		c.stopWatch = nil
		c.watchContext = nil
		c.watched = nil
		c.latest = nil
	}
	if !want {
		return
	}
	ctx, cancel := context.WithCancel(a.ctx)
	c.stopWatch = cancel
	c.watchContext = ctx
	c.watched = a
	c.logger.Debug("watching the device's clipboard")
	go func() {
		defer cancel()
		err := a.pasteboard.Watch(ctx, func(snapshot pasteboard.Snapshot) {
			clipboard := clipboardOf(snapshot)
			c.access.Lock()
			current := c.watchContext == ctx && ctx.Err() == nil
			if current {
				c.latest = clipboard
			}
			c.access.Unlock()
			if viewers := c.connection.viewers(); current && viewers != nil {
				viewers.ClipboardChanged()
			}
		})
		c.access.Lock()
		if c.watchContext == ctx {
			c.watched = nil
			c.watchContext = nil
			c.stopWatch = nil
			c.latest = nil
		}
		c.access.Unlock()
		if err != nil && !errors.Is(err, context.Canceled) {
			c.logger.Warn(E.Cause(err, "watch the device's clipboard"))
		}
	}()
}

func (c *clipboardBridge) read(ctx context.Context) (*rfb.Clipboard, error) {
	c.access.Lock()
	latest := c.latest
	c.access.Unlock()
	if latest != nil {
		return latest, nil
	}
	a := c.connection.currentConn()
	if a == nil {
		return nil, fault.ErrDisconnected
	}
	snapshot, err := a.pasteboard.Read(ctx, pasteboard.Selection{MaximumSize: math.MaxInt64})
	if err != nil {
		return nil, err
	}
	clipboard := clipboardOf(snapshot)
	c.access.Lock()
	if c.watched == a && c.latest == nil {
		c.latest = clipboard
	}
	c.access.Unlock()
	return clipboard, nil
}

func (c *clipboardBridge) viewerClipboard(clipboard *rfb.Clipboard) {
	c.access.Lock()
	c.writing = clipboard
	c.access.Unlock()
	c.connection.input.postClipboard(clipboard)
}

func (c *clipboardBridge) written(a *conn, clipboard *rfb.Clipboard, err error) {
	c.access.Lock()
	current := c.writing == clipboard
	if current {
		c.writing = nil
	}
	announce := err == nil && current && c.watched == a
	if announce {
		c.latest = clipboard
	}
	c.access.Unlock()
	if err != nil {
		c.logger.Warn(E.Cause(err, "write the clipboard to the device"))
		return
	}
	if viewers := c.connection.viewers(); announce && viewers != nil {
		viewers.ClipboardChanged()
	}
}

func (q *hidQueue) writeClipboard(a *conn, clipboard *rfb.Clipboard) {
	board := a.pasteboard
	written := func(err error) {
		q.connection.clip.written(a, clipboard, err)
	}
	if text, found := clipboard.Text(); found {
		if err := board.Write(a.ctx, []pasteboard.Item{pasteboard.TextItem(text)}, written); err != nil {
			written(err)
		}
		return
	}
	for _, imageType := range clipboardImageTypes {
		for _, item := range clipboard.Items {
			for _, flavor := range item.Flavors {
				if flavor.Type == imageType && !flavor.Promise && len(flavor.Data) > 0 {
					if err := board.Write(a.ctx, []pasteboard.Item{pasteboard.ImageItem(imageType, flavor.Data)}, written); err != nil {
						written(err)
					}
					return
				}
			}
		}
	}
}

func clipboardOf(snapshot pasteboard.Snapshot) *rfb.Clipboard {
	if snapshot.Concealed() {
		return &rfb.Clipboard{}
	}
	var item rfb.ClipboardItem
	if text, found := snapshot.Text(); found {
		item.Flavors = append(item.Flavors, rfb.ClipboardFlavor{Type: rfb.TypeUTF8PlainText, Data: []byte(text)})
	}
	if imageType, data, found := snapshot.Image(); found {
		item.Flavors = append(item.Flavors, rfb.ClipboardFlavor{Type: imageType, Data: data})
	}
	if len(item.Flavors) == 0 {
		return &rfb.Clipboard{}
	}
	return &rfb.Clipboard{Items: []rfb.ClipboardItem{item}}
}
