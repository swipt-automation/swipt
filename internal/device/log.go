package device

import (
	"context"
	"time"

	E "github.com/sagernet/sing/common/exceptions"
	"github.com/swipt-automation/swipt/internal/coredevice/instruments"
	"github.com/swipt-automation/swipt/internal/fault"
)

const logInterval = 100 * time.Millisecond

func (p *Phone) WatchLog(ctx context.Context, predicate, minimumLevel string, emit func(instruments.LogEntry)) error {
	if err := checkLogPredicate(predicate); err != nil {
		return E.Cause1(fault.ErrInvalid, err)
	}
	options := instruments.LogOptions{Predicate: predicate, MinimumLevel: minimumLevel, Interval: logInterval}
	for {
		c, operation, done, err := p.begin(ctx)
		if err != nil {
			return err
		}
		err = c.backend.WatchLog(operation, options, emit)
		done()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !c.dropped() {
			return err
		}
	}
}
