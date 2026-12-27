//go:build !android

package libSwipt

import (
	"context"
	"net"
	"os"

	E "github.com/sagernet/sing/common/exceptions"
	"github.com/swipt-automation/libcoredevice"
	"github.com/swipt-automation/swipt/internal/automation"
	"github.com/swipt-automation/swipt/internal/device"
)

const deviceOS = automation.IOS

const (
	PasscodeTypePIN          = int32(device.PasscodePIN)
	PasscodeTypeNumeric      = int32(device.PasscodeNumeric)
	PasscodeTypeAlphanumeric = int32(device.PasscodeAlphanumeric)
)

type DeviceSettings struct {
	UnavailableReason      string
	CheckingAuthorization  bool
	AutoUnlockPasscode     string
	AutoUnlockPasscodeType int32
}

func (p *Platform) connectDevice(ctx context.Context) (*coredevice.Device, error) {
	fd, err := p.handler.ConnectDevice()
	if err != nil {
		return nil, E.Cause(err, "connect to SwipDebug")
	}
	file := os.NewFile(uintptr(fd), "SwipDebug")
	conn, err := net.FileConn(file)
	file.Close()
	if err != nil {
		return nil, E.Cause(err, "open the SwipDebug connection")
	}
	return coredevice.ConnectProxy(ctx, conn, coredevice.TransportOptions{
		ClientName: "Swipt",
		Logger:     p.logFactory.NewLogger("device"),
	})
}

func (p *Platform) UpdateDeviceSettings(settings *DeviceSettings) error {
	return p.device.UpdateSettings(device.Settings{
		UnavailableReason:      settings.UnavailableReason,
		CheckingAuthorization:  settings.CheckingAuthorization,
		AutoUnlockPasscode:     settings.AutoUnlockPasscode,
		AutoUnlockPasscodeType: device.PasscodeType(settings.AutoUnlockPasscodeType),
	})
}
