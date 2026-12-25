package device

import (
	"context"
	"slices"
	"strings"
	"time"

	E "github.com/sagernet/sing/common/exceptions"
)

type DarwinNotification struct {
	Name string
	Time time.Time
}

type notificationGroup struct {
	stop     context.CancelFunc
	watchers map[chan error]func(DarwinNotification)
}

func (p *Phone) WatchDarwinNotifications(ctx context.Context, names []string, emit func(DarwinNotification)) error {
	if len(names) == 0 {
		return E.New("at least one notification name is required")
	}
	for _, name := range names {
		if name == "" || strings.IndexByte(name, 0) >= 0 {
			return E.New("notification names must be non-empty strings without NUL")
		}
	}
	names = slices.Clone(names)
	slices.Sort(names)
	names = slices.Compact(names)
	key := strings.Join(names, "\x00")
	for {
		c, operation, done, err := p.begin(ctx)
		if err != nil {
			return err
		}
		err = c.darwin.watchNames(operation, key, names, emit)
		done()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !c.dropped() {
			return err
		}
	}
}

func (d *darwinNotifications) watchNames(ctx context.Context, key string, names []string, emit func(DarwinNotification)) error {
	ended := make(chan error, 1)
	d.access.Lock()
	group := d.groups[key]
	if group == nil {
		observe, stop := context.WithCancel(d.conn.ctx)
		group = &notificationGroup{stop: stop, watchers: make(map[chan error]func(DarwinNotification))}
		d.groups[key] = group
		go d.observeNames(observe, key, names, group)
	}
	group.watchers[ended] = emit
	d.access.Unlock()
	select {
	case err := <-ended:
		return err
	case <-ctx.Done():
		d.access.Lock()
		delete(group.watchers, ended)
		if len(group.watchers) == 0 && d.groups[key] == group {
			delete(d.groups, key)
			group.stop()
		}
		d.access.Unlock()
		return ctx.Err()
	}
}

func (d *darwinNotifications) observeNames(ctx context.Context, key string, names []string, group *notificationGroup) {
	defer group.stop()
	err := d.conn.backend.ObserveNotifications(ctx, names, func() {}, func(name string) {
		event := DarwinNotification{Name: name, Time: time.Now()}
		d.access.Lock()
		for _, emit := range group.watchers {
			emit(event)
		}
		d.access.Unlock()
	})
	d.access.Lock()
	if d.groups[key] == group {
		delete(d.groups, key)
	}
	for ended := range group.watchers {
		ended <- err
	}
	d.access.Unlock()
}
