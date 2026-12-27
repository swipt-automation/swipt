//go:build ios && cgo

package device

import (
	"net"
	"sync/atomic"

	"github.com/sagernet/sing/common/logger"
	"github.com/swipt-automation/libcoredevice"
)

type iosLocalBackend struct {
	*localScreens
	localLocation
	logger    logger.ContextLogger
	info      coredevice.DeviceInfo
	backlight func() int32
	closed    atomic.Bool
}

func openLocalBackend(logger logger.ContextLogger, backlight func() int32) backend {
	return &iosLocalBackend{localScreens: newLocalScreens(), logger: logger, info: localDeviceInfo(), backlight: backlight}
}

func (b *iosLocalBackend) Info() coredevice.DeviceInfo {
	return b.info
}

func (b *iosLocalBackend) Closed() bool {
	return b.closed.Load()
}

func (b *iosLocalBackend) Err() error {
	return nil
}

func (b *iosLocalBackend) Close() error {
	b.closed.Store(true)
	b.end(nil, net.ErrClosed)
	b.closeLocation()
	return nil
}
