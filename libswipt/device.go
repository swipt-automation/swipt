//go:build !android

package libSwipt

import (
	"context"
	"net/netip"
	"sync/atomic"
	"time"

	E "github.com/sagernet/sing/common/exceptions"
	"github.com/sagernet/sing/common/logger"
	"github.com/swipt-automation/swipt/internal/automation"
	"github.com/swipt-automation/swipt/internal/coredevice"
	"github.com/swipt-automation/swipt/internal/coredevice/direct"
	"github.com/swipt-automation/swipt/internal/coredevice/lockdown"
	"github.com/swipt-automation/swipt/internal/coredevice/vpnpeer"
	"github.com/swipt-automation/swipt/internal/device"
	"github.com/swipt-automation/swipt/internal/fault"
	"github.com/swipt-automation/swipt/internal/log"
	"github.com/swipt-automation/swipt/internal/rfb"
)

const deviceOS = automation.IOS

const (
	DeviceStopped int32 = iota
	DeviceConnecting
	DevicePreparing
	DeviceConnected
	DeviceFailed
)

const (
	DeviceErrorNone             = int32(device.ProblemNone)
	DeviceErrorNoTunnel         = int32(device.ProblemNoTunnel)
	DeviceErrorPairingRejected  = int32(device.ProblemPairingRejected)
	DeviceErrorDeveloperModeOff = int32(device.ProblemDeveloperModeOff)
	DeviceErrorNoDiskImage      = int32(device.ProblemNoDiskImage)
	DeviceErrorDiskImage        = int32(device.ProblemDiskImage)
	DeviceErrorUnsupported      = int32(device.ProblemUnsupported)
	DeviceErrorScreenInUse      = int32(device.ProblemScreenInUse)
	DeviceErrorLoopbackAddress  = int32(device.ProblemLoopbackAddress)
)

const (
	PasscodeTypePIN          = int32(device.PasscodePIN)
	PasscodeTypeNumeric      = int32(device.PasscodeNumeric)
	PasscodeTypeAlphanumeric = int32(device.PasscodeAlphanumeric)
)

type DeviceOptions struct {
	RemotePairingPort         int32
	DiskImageDirectory        string
	DeferAccessibilityRestart bool
}

type DeviceSettings struct {
	AutoUnlockPasscode     string
	AutoUnlockPasscodeType int32
}

type DeviceHandler interface {
	OnStateChanged(state int32, errorCode int32, message string)
	BacklightState() int32
}

const (
	defaultRemotePairingPort = 49152
	directConnectTimeout     = 5 * time.Second
	directProbeTimeout       = 2 * time.Second
)

type LoopbackAddress struct {
	LocalNetwork bool
	Direct       bool
	address      netip.AddrPort
}

func newLoopbackAddress(peer vpnpeer.Peer, port uint16) *LoopbackAddress {
	return &LoopbackAddress{LocalNetwork: peer.LocalNetwork, address: netip.AddrPortFrom(peer.Address, port)}
}

type LoopbackProbe struct {
	ctx    context.Context
	cancel context.CancelFunc
	port   uint16
	device *Device
}

func (d *Device) NewLoopbackProbe(remotePairingPort int32) *LoopbackProbe {
	port := uint16(remotePairingPort)
	if port == 0 {
		port = defaultRemotePairingPort
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &LoopbackProbe{ctx: ctx, cancel: cancel, port: port, device: d}
}

func (p *LoopbackProbe) Run() (*LoopbackAddress, error) {
	defer p.cancel()
	directAddress, directErr := p.device.probeDirect(p.ctx)
	if directAddress != nil {
		return directAddress, nil
	}
	peer, err := vpnpeer.Find(p.ctx, p.port, true)
	if p.ctx.Err() != nil {
		return nil, p.ctx.Err()
	}
	if err != nil {
		return nil, E.Errors(directErr, err)
	}
	return newLoopbackAddress(peer, p.port), nil
}

func (d *Device) probeDirect(parent context.Context) (*LoopbackAddress, error) {
	if !direct.Supported() {
		return nil, nil
	}
	file := d.pairing.Load()
	if file == nil || file.lockdown == nil {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(parent, directProbeTimeout)
	defer cancel()
	dialer := direct.NewDialer()
	kind, err := lockdown.QueryType(ctx, dialer.Dial)
	if err != nil {
		return nil, err
	}
	if kind == "com.apple.mobile.lockdown" {
		return &LoopbackAddress{Direct: true}, nil
	}
	return nil, E.New("direct: unexpected lockdown type ", kind)
}

func (p *LoopbackProbe) Cancel() {
	p.cancel()
}

type Device struct {
	logFactory  *log.Factory
	connection  *device.Connection
	services    *automation.Host
	pairingPort atomic.Uint32
	pairing     atomic.Pointer[pairingFile]
	loopback    atomic.Pointer[LoopbackAddress]
	direct      atomic.Pointer[direct.Dialer]
}

func newDevice(options *DeviceOptions, handler DeviceHandler, logFactory *log.Factory) *Device {
	if device.LocalAvailable() {
		return &Device{
			logFactory: logFactory,
			connection: device.New(device.Options{
				Name:           device.LocalDeviceName(),
				Local:          true,
				Logger:         logFactory.Logger(),
				Observer:       &deviceObserver{handler: handler},
				BacklightState: handler.BacklightState,
			}),
		}
	}
	d := &Device{logFactory: logFactory}
	d.setPairingPort(options.RemotePairingPort)
	connectLogger := logFactory.NewLogger("device")
	d.connection = device.New(device.Options{
		Name: "iPhone",
		Connect: func(ctx context.Context) (*coredevice.Device, error) {
			file := d.pairing.Load()
			if file == nil {
				return nil, E.Cause1(fault.ErrUnavailable, E.New("the device is not paired"))
			}
			d.direct.Store(nil)
			d.loopback.Store(nil)
			port := uint16(d.pairingPort.Load())
			var udid string
			if file.lockdown != nil {
				port = lockdown.Port
				udid = file.lockdown.UDID
			} else {
				udid = file.remote.DeviceUDID
			}
			var directErr error
			if direct.Supported() && file.lockdown != nil {
				connected, err := d.connectDirect(ctx, *file, connectLogger)
				if err == nil {
					return connected, nil
				}
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				directErr = err
				connectLogger.Debug("direct connection failed: ", err)
			}
			allowLocal := coredevice.IsGuest(udid)
			var localError error
			for {
				peer, err := vpnpeer.Find(ctx, port, allowLocal)
				var connected *coredevice.Device
				if err == nil {
					connectLogger.Info("device address: ", peer.Address, ", local network: ", peer.LocalNetwork)
					if file.lockdown != nil {
						connected, err = coredevice.ConnectLockdown(ctx, coredevice.LockdownOptions{Address: peer.Address, Record: file.lockdown, Logger: connectLogger})
					} else {
						connected, err = coredevice.ConnectRemotePairing(ctx, coredevice.RemotePairingOptions{
							Address: netip.AddrPortFrom(peer.Address, port), Record: file.remote, Logger: connectLogger,
						})
					}
					if err == nil {
						d.loopback.Store(newLoopbackAddress(peer, port))
						return connected, nil
					}
				}
				if !allowLocal || ctx.Err() != nil {
					return nil, E.Errors(directErr, localError, err)
				}
				connectLogger.Debug("local connection failed: ", err)
				localError = err
				allowLocal = false
			}
		},
		Reachable: func(ctx context.Context) error {
			if dialer := d.direct.Load(); dialer != nil {
				return dialer.Reachable(ctx)
			}
			address := d.loopback.Load()
			if address == nil {
				return E.New("the device transport is not ready")
			}
			return vpnpeer.Check(ctx, address.address)
		},
		Logger:                    logFactory.Logger(),
		Observer:                  &deviceObserver{handler: handler},
		DiskImageDirectory:        options.DiskImageDirectory,
		DeferAccessibilityRestart: options.DeferAccessibilityRestart,
		BacklightState:            handler.BacklightState,
	})
	return d
}

func (d *Device) SetPairingRecord(record []byte) error {
	if len(record) == 0 {
		d.pairing.Store(nil)
		d.connection.Retry()
		return nil
	}
	file, err := parsePairingFile(record)
	if err != nil {
		return err
	}
	d.pairing.Store(&file)
	if file.remote != nil && file.remote.DeviceName != "" {
		d.connection.SetName(file.remote.DeviceName)
	}
	d.connection.Retry()
	d.services.RetryServices()
	return nil
}

func (d *Device) SetUnavailable(message string) {
	if message != "" {
		d.connection.SetUnavailable(E.New(message))
		return
	}
	d.connection.SetUnavailable(nil)
}

func (d *Device) UpdateSettings(settings *DeviceSettings) error {
	return d.connection.UpdateSettings(device.Settings{
		AutoUnlockPasscode:     settings.AutoUnlockPasscode,
		AutoUnlockPasscodeType: device.PasscodeType(settings.AutoUnlockPasscodeType),
	})
}

func (d *Device) connectDirect(
	ctx context.Context, file pairingFile, connectLogger logger.ContextLogger,
) (*coredevice.Device, error) {
	dialer := direct.NewDialer()
	directCtx, cancel := context.WithTimeout(ctx, directConnectTimeout)
	defer cancel()
	connected, err := coredevice.ConnectLockdown(directCtx, coredevice.LockdownOptions{
		Dial: dialer.Dial, Heartbeat: true, Record: file.lockdown, Logger: connectLogger,
	})
	if err != nil {
		return nil, err
	}
	d.direct.Store(dialer)
	connectLogger.Info("connected directly to lockdown")
	return connected, nil
}

func (d *Device) LoopbackAddress() *LoopbackAddress {
	if d.direct.Load() != nil {
		return &LoopbackAddress{Direct: true}
	}
	return d.loopback.Load()
}

func (d *Device) CheckRoute() {
	d.connection.CheckRoute()
}

func (d *Device) SetRemotePairingPort(port int32) {
	if d.setPairingPort(port) {
		d.connection.Retry()
		d.services.RetryServices()
	}
}

func (d *Device) setPairingPort(port int32) bool {
	if port == 0 {
		port = defaultRemotePairingPort
	}
	return d.pairingPort.Swap(uint32(port)) != uint32(port)
}

type deviceObserver struct {
	handler DeviceHandler
}

func (o *deviceObserver) StateChanged(state device.State, err error) {
	code, message := deviceError(err)
	o.handler.OnStateChanged(stateCode(state), code, message)
}

func (o *deviceObserver) EnvironmentChanged(device.Environment) {}

func (o *deviceObserver) ViewerConnected(session *rfb.ServerSession) {}

func (o *deviceObserver) ViewerDisconnected(session *rfb.ServerSession, err error) {}

func (o *deviceObserver) StreamingChanged(active bool) {}

func stateCode(state device.State) int32 {
	switch state {
	case device.StateConnecting:
		return DeviceConnecting
	case device.StatePreparing:
		return DevicePreparing
	case device.StateRunning:
		return DeviceConnected
	case device.StateFailed:
		return DeviceFailed
	}
	return DeviceStopped
}

func deviceError(err error) (int32, string) {
	if err == nil {
		return DeviceErrorNone, ""
	}
	return int32(device.ProblemOf(err)), err.Error()
}
