package device

import (
	"context"

	"github.com/swipt-automation/libcoredevice/display"
	"github.com/swipt-automation/libcoredevice/screencapture"
)

func (p *Phone) Capture(ctx context.Context) ([]byte, float64, error) {
	c, ctx, done, err := p.begin(ctx)
	if err != nil {
		return nil, 0, err
	}
	defer done()
	geometry, err := c.readGeometry(ctx)
	if err != nil {
		return nil, 0, err
	}
	data, err := c.backend.CaptureScreenshot(ctx, geometry.display)
	if err != nil {
		return nil, 0, err
	}
	return data, geometry.Scale, nil
}

func (b *remoteBackend) CaptureScreenshot(ctx context.Context, shown display.DisplayInfo) ([]byte, error) {
	return screencapture.CaptureDisplay(ctx, b.Device, shown)
}
