package device

import (
	"context"
	"errors"
	"reflect"
	"time"

	"github.com/swipt-automation/swipt/internal/fault"
)

const observationRetry = time.Second

type Observable[T any] struct {
	phone *Phone
	read  func(ctx context.Context, c *conn) (T, error)
	watch func(ctx context.Context, c *conn) observation
}

type observation struct {
	changed <-chan struct{}
	every   func() time.Duration
	stop    func()
}

func (o Observable[T]) Get(ctx context.Context) (value T, err error) {
	c, ctx, done, err := o.phone.begin(ctx)
	if err != nil {
		return value, err
	}
	defer done()
	return o.read(ctx, c)
}

func (o Observable[T]) Values(ctx context.Context, emit func(T)) error {
	var last T
	first := true
	for {
		c, operation, done, err := o.phone.begin(ctx)
		if err != nil {
			return err
		}
		err = o.follow(operation, c, func(value T) {
			if first || !reflect.DeepEqual(value, last) {
				first, last = false, value
				emit(value)
			}
		})
		done()
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
}

func (o Observable[T]) follow(ctx context.Context, c *conn, emit func(T)) error {
	watched := o.watch(ctx, c)
	if watched.stop != nil {
		defer watched.stop()
	}
	for ctx.Err() == nil {
		started := time.Now()
		value, err := o.read(ctx, c)
		wait := watched.every()
		switch {
		case err == nil:
			emit(value)
		case errors.Is(err, fault.ErrUnsupported):
			return err
		case ctx.Err() == nil:
			o.phone.logger.Debug(err)
			wait = max(wait, observationRetry)
		}
		var again <-chan time.Time
		if wait > 0 {
			again = time.After(wait - time.Since(started))
		}
		select {
		case <-watched.changed:
		case <-again:
		case <-ctx.Done():
		}
	}
	return nil
}
