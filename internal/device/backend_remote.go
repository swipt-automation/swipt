package device

import (
	"context"
	"errors"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/sagernet/sing/common"
	E "github.com/sagernet/sing/common/exceptions"
	"github.com/sagernet/sing/common/logger"
	"github.com/swipt-automation/libcoredevice"
	"github.com/swipt-automation/libcoredevice/accessibility"
	"github.com/swipt-automation/libcoredevice/apps"
	"github.com/swipt-automation/libcoredevice/diagnostics"
	"github.com/swipt-automation/libcoredevice/display"
	"github.com/swipt-automation/libcoredevice/hid"
	"github.com/swipt-automation/libcoredevice/instruments"
	"github.com/swipt-automation/libcoredevice/pasteboard"
	"github.com/swipt-automation/libcoredevice/springboard"
	"github.com/swipt-automation/swipt/internal/fault"
)

type remoteBackend struct {
	*coredevice.Device
	owner       context.Context
	cancelOwner context.CancelCauseFunc
	logger      logger.ContextLogger
	display     *display.Client
	backlight   func() int32

	locationAccess sync.Mutex
	location       *instruments.Location
}

func newRemoteBackend(device *coredevice.Device, logger logger.ContextLogger, backlight func() int32) *remoteBackend {
	owner, cancelOwner := context.WithCancelCause(context.Background())
	go func() {
		select {
		case <-device.Done():
			cancelOwner(device.Err())
		case <-owner.Done():
		}
	}()
	return &remoteBackend{
		Device: device, owner: owner, cancelOwner: cancelOwner, logger: logger,
		display: display.New(owner, device, logger), backlight: backlight,
	}
}

func (b *remoteBackend) Close() error {
	b.cancelOwner(context.Canceled)
	b.locationAccess.Lock()
	b.closeLocation()
	b.locationAccess.Unlock()
	return b.Device.Close()
}

func (b *remoteBackend) Displays(ctx context.Context) ([]display.DisplayInfo, error) {
	return b.display.Displays(ctx)
}

func (b *remoteBackend) StartVideo(ctx context.Context, options display.StreamOptions) (*display.Stream, error) {
	return b.display.StartVideo(ctx, options)
}

func (b *remoteBackend) StartAudio(ctx context.Context, options display.StreamOptions) (*display.Stream, error) {
	return b.display.StartAudio(ctx, options)
}

func (b *remoteBackend) BacklightState(ctx context.Context) (string, error) {
	if b.backlight != nil {
		return backlightName(b.backlight())
	}
	return b.display.BacklightState(ctx)
}

func (b *remoteBackend) WatchLog(ctx context.Context, options instruments.LogOptions, emit func(instruments.LogEntry)) error {
	stream, err := instruments.DialLogStream(ctx, ctx, b.Device, options)
	if err != nil {
		return err
	}
	defer stream.Close()
	for {
		select {
		case entry := <-stream.Entries():
			emit(entry)
		case <-stream.Done():
			if err = stream.Err(); err == nil {
				err = E.New("the log stream ended")
			}
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (b *remoteBackend) IORegistryProperties(ctx context.Context, matching diagnostics.Matching) (map[string]any, error) {
	properties, err := diagnostics.IORegistryProperties(ctx, b.Device, matching)
	if errors.Is(err, errors.ErrUnsupported) {
		return nil, E.Cause1(fault.ErrUnsupported, err)
	}
	return properties, err
}

func (b *remoteBackend) IORegistryEntries(ctx context.Context, matching diagnostics.Matching) ([]diagnostics.RegistryEntry, error) {
	return diagnostics.IORegistryEntries(ctx, b.Device, matching)
}

func (b *remoteBackend) NewHID(display func() int, mode hid.KeyboardMode) hidInput {
	return hid.New(b.owner, b.Device, b.logger, display, mode)
}

func (b *remoteBackend) NewPasteboard(ctx context.Context) pasteboardClient {
	return pasteboard.New(ctx, b.Device, b.logger)
}

func (b *remoteBackend) OpenAX(ctx context.Context, display func() int, pushed func(accessibility.Push)) (*accessibility.Client, error) {
	return accessibility.DialRemote(ctx, b.owner, b.Device, display, pushed)
}

func (b *remoteBackend) AXDaemon(ctx context.Context) (uint64, error) {
	processes, err := apps.Processes(ctx, b.Device)
	if err != nil {
		return 0, err
	}
	return common.Find(processes, func(it apps.Process) bool {
		return strings.HasSuffix(it.Executable, "/AccessibilityAudit.framework/Support/axauditd")
	}).PID, nil
}

func (b *remoteBackend) ListApps(ctx context.Context) ([]apps.App, error) {
	return apps.List(ctx, b.Device)
}

// The name in the list is the English localization of the app, whatever the
// language of the device is (iOS 27.4).
func (b *remoteBackend) LocalizeApps(ctx context.Context, list []apps.App) error {
	names, err := springboard.HomeScreenNames(ctx, b.Device)
	if err != nil {
		return err
	}
	for index := range list {
		if name, named := names[list[index].BundleID]; named {
			list[index].Name = name
		}
	}
	return nil
}

func (b *remoteBackend) AppIcon(ctx context.Context, bundleID string) ([]byte, error) {
	return springboard.IconPNG(ctx, b.Device, bundleID)
}

func (b *remoteBackend) LaunchApp(ctx context.Context, bundleID, payloadURL string, restart, animated bool) error {
	return LaunchRemoteApp(ctx, b.Device, apps.LaunchOptions{BundleID: bundleID, PayloadURL: payloadURL, TerminateExisting: restart, WithoutAnimation: !animated})
}

// FBSOpenApplicationErrorCodeToString (24A446 FrontBoardServices
// 0x1a7d2512c, table 0x1e0fb6220). Security also covers invalid signatures
// and inadequate entitlements (iOS 17.3.1 21D61 SpringBoard).
const (
	openApplicationErrorDomain = "FBSOpenApplicationErrorDomain"
	openApplicationSecurity    = 3
	openApplicationLocked      = 7
)

var ErrLaunchSecurity = E.New("iOS denied the launch for security reasons")

func LaunchRemoteApp(ctx context.Context, target *coredevice.Device, options apps.LaunchOptions) error {
	err := apps.Launch(ctx, target, options)
	feature, ok := errors.AsType[*coredevice.FeatureError](err)
	if !ok {
		return err
	}
	switch {
	case feature.CausedBy(openApplicationErrorDomain, openApplicationLocked):
		return E.Cause1(ErrLocked, err)
	case feature.CausedBy(openApplicationErrorDomain, openApplicationSecurity):
		return E.Cause1(ErrLaunchSecurity, E.Cause(feature, "apps: launch ", options.BundleID))
	default:
		return err
	}
}

func (b *remoteBackend) NewForeground(f *foreground) foregroundDriver {
	return &remoteForeground{
		foreground: f, device: b.Device, paths: make(map[uint64]string), focal: make(map[uint64]focalApp),
		roles: make(map[uint64]uint64), wake: make(chan struct{}, 1),
	}
}

func (b *remoteBackend) ListProcesses(ctx context.Context) ([]apps.Process, error) {
	return apps.Processes(ctx, b.Device)
}

func (b *remoteBackend) SignalProcess(ctx context.Context, pid uint64, signal syscall.Signal) (bool, error) {
	return apps.Signal(ctx, b.Device, pid, signal)
}

func (b *remoteBackend) OpenSysmon(ctx context.Context, interval time.Duration, processAttributes, systemAttributes []string) (sysmonStream, error) {
	tap, err := instruments.DialSysmon(ctx, ctx, b.Device, interval, processAttributes, systemAttributes)
	if err != nil {
		return nil, err
	}
	return tap, nil
}

func (b *remoteBackend) SetLocation(ctx context.Context, latitude, longitude float64) error {
	b.locationAccess.Lock()
	defer b.locationAccess.Unlock()
	if b.location != nil && b.location.Err() != nil {
		b.closeLocation()
	}
	if b.location == nil {
		location, err := instruments.DialLocation(ctx, b.owner, b.Device)
		if err != nil {
			return err
		}
		b.location = location
	}
	if err := b.location.Set(ctx, latitude, longitude); err != nil {
		b.closeLocation()
		return err
	}
	return nil
}

// DTLocationSimulationService stops the simulation when its channel disconnects
// (DVTInstrumentsFoundation 24B5110a, -[DTLocationSimulationService initWithChannel:]).
func (b *remoteBackend) ClearLocation(ctx context.Context) error {
	b.locationAccess.Lock()
	defer b.locationAccess.Unlock()
	if b.location == nil || b.location.Err() != nil {
		b.closeLocation()
		if b.Device.Proxy() == nil {
			return nil
		}
		location, err := instruments.DialLocation(ctx, b.owner, b.Device)
		if err != nil {
			return err
		}
		b.location = location
	}
	err := b.location.Clear(ctx)
	b.closeLocation()
	return err
}

func (b *remoteBackend) closeLocation() {
	if b.location == nil {
		return
	}
	if err := b.location.Close(); err != nil {
		b.logger.Debug(E.Cause(err, "close the location simulation"))
	}
	b.location = nil
}
