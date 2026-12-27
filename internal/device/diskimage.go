package device

import (
	"context"
	"errors"

	"github.com/sagernet/sing/common/logger"
	"github.com/swipt-automation/libcoredevice"
	"github.com/swipt-automation/libcoredevice/display"
	"github.com/swipt-automation/libcoredevice/imagemounter"
)

func PrepareDiskImage(ctx context.Context, connect func(ctx context.Context) (*coredevice.Device, error), directory string, logger logger.ContextLogger) error {
	images := imagemounter.NewManager(imagemounter.ManagerOptions{Directory: directory, RequiredService: display.Service, Logger: logger})
	var err error
	for range 4 {
		var device *coredevice.Device
		device, err = connect(ctx)
		if err != nil {
			return err
		}
		err = images.Prepare(ctx, device)
		device.Close()
		if !errors.Is(err, imagemounter.ErrRemounted) {
			return err
		}
	}
	return err
}
