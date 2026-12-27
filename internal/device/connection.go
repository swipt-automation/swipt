package device

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	E "github.com/sagernet/sing/common/exceptions"
	"github.com/sagernet/sing/common/logger"
	M "github.com/sagernet/sing/common/metadata"
	"github.com/swipt-automation/libcoredevice"
	"github.com/swipt-automation/libcoredevice/display"
	"github.com/swipt-automation/libcoredevice/imagemounter"
	"github.com/swipt-automation/swipt/internal/fault"
	"github.com/swipt-automation/swipt/internal/netwatch"
	"github.com/swipt-automation/swipt/internal/rfb"
	"github.com/swipt-automation/swipt/internal/version"
)

var errRerouted = E.New("a new connection to the device would take a different route; reconnecting")

var retryDelays = []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 10 * time.Second}

const (
	stableConnection    = 30 * time.Second
	defaultIdleTimeout  = 30 * time.Second
	displayPollInterval = 5 * time.Second
	displaySettleDelay  = time.Second
	routeCheckInterval  = 5 * time.Second
	failureRetry        = 10 * time.Second
	connectPatience     = 10 * time.Second
)

type State int

const (
	StateStopped State = iota
	StateConnecting
	StatePreparing
	StateRunning
	StateFailed
)

func (s State) String() string {
	switch s {
	case StateStopped:
		return "stopped"
	case StateConnecting:
		return "connecting"
	case StatePreparing:
		return "preparing"
	case StateRunning:
		return "running"
	case StateFailed:
		return "failed"
	}
	return "State(" + strconv.Itoa(int(s)) + ")"
}

type Mode int

const (
	Direct Mode = iota
	Relayed
	Local
)

type Options struct {
	Name               string
	Mode               Mode
	Connect            func(ctx context.Context) (*coredevice.Device, error)
	Logger             logger.ContextLogger
	EnvironmentChanged func(Environment)

	// BLSBacklightState: 0 off, 1 inactiveOn, 2 activeOn, 3 dimmed (BacklightServices
	// 24A446, NSStringFromBLSBacklightState 0x22582161c, table 0x268a47640).
	BacklightState func() int32

	DiskImageDirectory        string
	IdleTimeout               time.Duration
	DeferAccessibilityRestart bool
}

type Settings struct {
	UnavailableReason      string
	CheckingAuthorization  bool
	AutoUnlockPasscode     string
	AutoUnlockPasscodeType PasscodeType
}

type Connection struct {
	options  Options
	settings atomic.Pointer[Settings]
	logger   logger.ContextLogger
	streams  *streamManager
	screens  *screenStreams
	input    *hidQueue
	clip     *clipboardBridge
	phone    *Phone
	viewing  *screenViewing

	ctx             context.Context
	cancel          context.CancelFunc
	done            chan struct{}
	retry           chan struct{}
	demand          chan struct{}
	displayWake     chan struct{}
	displayRevision atomic.Uint64

	access         sync.Mutex
	started        bool
	closed         bool
	state          State
	stateErr       error
	closeErr       error
	leases         int
	idle           *time.Timer
	endSession     context.CancelFunc
	failure        error
	failedAt       time.Time
	unavailable    error
	availability   chan struct{}
	attemptErr     error
	failedAttempts uint64
	attached       *conn
	detachedAt     time.Time
	detachCause    error
	deviceWake     chan struct{}
	screen         rfb.ServerScreen
	display        display.DisplayInfo
	videoProblem   error
	rfb            *rfb.Server
	daemonClean    bool
	stalls         []time.Time

	frontends sync.Mutex
	listening bool
	retired   bool
	sharing   *frontend

	environmentAccess sync.Mutex
	images            *imagemounter.Manager
	info              coredevice.DeviceInfo
	language          string
	timeZone          string
}

func New(options Options) *Connection {
	if options.Logger == nil {
		options.Logger = logger.NOP()
	}
	if options.IdleTimeout == 0 {
		options.IdleTimeout = defaultIdleTimeout
	}
	s := &Connection{
		options:      options,
		logger:       options.Logger,
		done:         make(chan struct{}),
		retry:        make(chan struct{}, 1),
		demand:       make(chan struct{}, 1),
		displayWake:  make(chan struct{}, 1),
		deviceWake:   make(chan struct{}),
		availability: make(chan struct{}),
	}
	if options.Mode == Direct {
		s.images = imagemounter.NewManager(imagemounter.ManagerOptions{
			Directory: options.DiskImageDirectory, RequiredService: display.Service, Logger: options.Logger,
		})
	}
	s.settings.Store(&Settings{})
	s.ctx, s.cancel = context.WithCancel(context.Background())
	s.streams = newStreamManager(s.logger)
	s.screens = newScreenStreams(s)
	s.input = newHIDQueue(s, s.logger)
	s.clip = newClipboardBridge(s, s.logger)
	s.phone = &Phone{connection: s, logger: s.logger}
	s.viewing = &screenViewing{connection: s}
	return s
}

func (s *Connection) Start() error {
	s.access.Lock()
	if s.closed {
		s.access.Unlock()
		return E.New("device: closed")
	}
	if s.started {
		s.access.Unlock()
		return E.New("device: already started")
	}
	s.started = true
	s.access.Unlock()
	go s.run()
	if s.options.Mode == Direct && !s.options.DeferAccessibilityRestart {
		go func() {
			_, release, err := s.acquire(s.ctx)
			if err != nil {
				s.logger.Debug(E.Cause(err, "connect to restart axauditd"))
				return
			}
			release()
		}()
	}
	return s.listen()
}

func (s *Connection) UpdateSettings(settings Settings) error {
	err := validateAutoUnlock(settings)
	if err != nil {
		return err
	}
	s.access.Lock()
	defer s.access.Unlock()
	previous := s.settings.Swap(&settings)
	if previous.UnavailableReason == settings.UnavailableReason {
		if previous.CheckingAuthorization && !settings.CheckingAuthorization {
			s.wakeWaitersLocked()
		}
		return nil
	}
	close(s.availability)
	s.availability = make(chan struct{})
	s.unavailable = nil
	if settings.UnavailableReason != "" {
		s.unavailable = E.New(settings.UnavailableReason)
		s.wakeWaitersLocked()
		if s.endSession != nil {
			s.endSession()
		}
	}
	s.wakeLoop()
	return nil
}

func (s *Connection) hold() (release func()) {
	s.access.Lock()
	s.leases++
	if s.failure != nil && time.Since(s.failedAt) >= failureRetry {
		s.failure = nil
	}
	if s.idle != nil {
		s.idle.Stop()
		s.idle = nil
	}
	if s.attached == nil && s.attemptErr != nil {
		select {
		case s.retry <- struct{}{}:
		default:
		}
	}
	s.access.Unlock()
	s.wakeLoop()
	var once sync.Once
	return func() { once.Do(s.release) }
}

func (s *Connection) release() {
	s.access.Lock()
	defer s.access.Unlock()
	s.leases--
	if s.leases > 0 || s.closed || s.options.Mode == Local {
		return
	}
	var timer *time.Timer
	timer = time.AfterFunc(s.options.IdleTimeout, func() {
		s.access.Lock()
		defer s.access.Unlock()
		if s.idle != timer {
			return
		}
		s.idle = nil
		if s.endSession != nil {
			s.logger.Debug("nothing uses the device connection; disconnecting")
			s.endSession()
		}
	})
	s.idle = timer
}

func (s *Connection) acquire(ctx context.Context) (*conn, func(), error) {
	release := s.hold()
	c, err := s.waitConn(ctx, false)
	if err != nil {
		release()
		return nil, nil, err
	}
	return c, release, nil
}

func (s *Connection) waitConn(ctx context.Context, persistent bool) (*conn, error) {
	s.access.Lock()
	attempts := s.failedAttempts
	s.access.Unlock()
	patience := time.NewTimer(connectPatience)
	defer patience.Stop()
	patient := true
	for {
		var err error
		s.access.Lock()
		c, wake := s.attached, s.deviceWake
		if c != nil && c.dropped() {
			c = nil
		}
		switch {
		case c != nil:
		case s.closed:
			err = E.Extend(fault.ErrDisconnected, "the device connection is closing")
		case s.unavailable != nil:
			if !s.settings.Load().CheckingAuthorization {
				err = E.Cause1(fault.ErrUnavailable, s.unavailable)
			}
		case s.failure != nil:
			err = E.Cause1(fault.ErrUnavailable, s.failure)
		case !patient && s.attemptErr != nil && s.failedAttempts != attempts:
			err = E.Cause1(fault.ErrUnavailable, s.attemptErr)
		}
		s.access.Unlock()
		if c != nil || err != nil {
			return c, err
		}
		select {
		case <-wake:
		case <-patience.C:
			patient = persistent
		case <-ctx.Done():
			s.access.Lock()
			attempt := s.attemptErr
			s.access.Unlock()
			if attempt != nil {
				return nil, E.Cause(ctx.Err(), "wait for the device, which did not connect: ", attempt)
			}
			return nil, E.Cause(ctx.Err(), "wait for the device")
		case <-s.ctx.Done():
			return nil, E.Extend(fault.ErrDisconnected, "the device connection is closing")
		}
	}
}

func (s *Connection) wakeLoop() {
	select {
	case s.demand <- struct{}{}:
	default:
	}
}

func (s *Connection) wakeWaitersLocked() {
	close(s.deviceWake)
	s.deviceWake = make(chan struct{})
}

func (s *Connection) Close() error {
	s.access.Lock()
	if s.closed {
		s.access.Unlock()
		<-s.done
		return s.closeErr
	}
	s.closed = true
	started := s.started
	if s.idle != nil {
		s.idle.Stop()
		s.idle = nil
	}
	s.access.Unlock()
	s.cancel()
	s.viewing.close()
	s.closeFrontends()
	if started {
		<-s.done
	} else {
		close(s.done)
	}
	s.access.Lock()
	s.setStateLocked(StateStopped, s.closeErr)
	s.access.Unlock()
	return s.closeErr
}

func (s *Connection) setStateLocked(state State, err error) {
	if s.state == state && errors.Is(err, s.stateErr) && errors.Is(s.stateErr, err) {
		return
	}
	s.state, s.stateErr = state, err
	if err != nil {
		s.logger.Info("state: ", state, ", ", ProblemOf(err), ": ", err)
	} else {
		s.logger.Debug("state: ", state)
	}
}

func (s *Connection) State() (State, error) {
	s.access.Lock()
	defer s.access.Unlock()
	return s.state, s.stateErr
}

func (s *Connection) Name() string {
	return s.options.Name
}

func (s *Connection) DeviceInfo() coredevice.DeviceInfo {
	s.access.Lock()
	defer s.access.Unlock()
	return s.info
}

func (s *Connection) syncEnvironment() {
	if s.options.EnvironmentChanged == nil {
		return
	}
	s.environmentAccess.Lock()
	defer s.environmentAccess.Unlock()
	s.options.EnvironmentChanged(s.phone.Environment())
}

func (s *Connection) run() {
	defer close(s.done)
	inputContext, stopInput := context.WithCancel(context.Background())
	go s.input.run(inputContext)
	defer func() {
		stopInput()
		<-s.input.done
	}()
	for {
		var session context.Context
		var end context.CancelFunc
		s.access.Lock()
		if !s.closed && (s.leases > 0 || s.options.Mode == Local) && s.unavailable == nil && s.failure == nil {
			session, end = context.WithCancel(s.ctx)
			s.endSession = end
		}
		s.access.Unlock()
		if session == nil {
			select {
			case <-s.ctx.Done():
				return
			case <-s.demand:
			}
			continue
		}
		if s.options.Mode == Local {
			s.serveLocal(session)
		} else {
			s.serveSession(session)
		}
		s.access.Lock()
		s.endSession = nil
		s.access.Unlock()
		end()
		if s.ctx.Err() != nil {
			return
		}
	}
}

func (s *Connection) serveSession(session context.Context) {
	failures := 0
	var lastErr error
	for session.Err() == nil {
		select {
		case <-s.retry:
		default:
		}
		s.access.Lock()
		s.setStateLocked(StateConnecting, lastErr)
		s.access.Unlock()
		var connected time.Time
		err := func() error {
			device, err := s.options.Connect(session)
			if err != nil {
				return err
			}
			if err := session.Err(); err != nil {
				_ = device.Close()
				return err
			}
			connected = time.Now()
			return s.serveDevice(session, device)
		}()
		if session.Err() != nil {
			break
		}
		switch {
		case E.IsMulti(err, imagemounter.ErrRemounted, errRerouted):
			lastErr = nil
			failures = 0
			continue
		case stopping(err):
			s.fail(err)
			return
		}
		if connected.IsZero() {
			s.logger.Debug("connect to the device: ", err)
		} else {
			s.logger.Info("device connection ended: ", err)
		}
		lastErr = err
		s.access.Lock()
		s.attemptErr = err
		s.failedAttempts++
		s.wakeWaitersLocked()
		s.setStateLocked(StateConnecting, err)
		s.access.Unlock()
		if !connected.IsZero() && time.Since(connected) >= stableConnection {
			failures = 0
		}
		if !s.wait(session, retryDelays[min(failures, len(retryDelays)-1)]) {
			break
		}
		failures++
	}
	if s.ctx.Err() == nil {
		s.access.Lock()
		s.setStateLocked(StateStopped, nil)
		s.access.Unlock()
	}
}

func stopping(err error) bool {
	switch ProblemOf(err) {
	case ProblemPairingRejected, ProblemDeveloperModeOff, ProblemNoDiskImage, ProblemDiskImage,
		ProblemListen, ProblemUnsupported, ProblemLoopbackAddress:
		return true
	}
	return false
}

func (s *Connection) fail(err error) {
	s.logger.Error("device connection stopped, ", ProblemOf(err), ": ", err)
	s.access.Lock()
	s.failure = err
	s.failedAt = time.Now()
	s.wakeWaitersLocked()
	s.setStateLocked(StateFailed, err)
	s.access.Unlock()
}

func (s *Connection) wait(session context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-session.Done():
		return false
	case <-s.retry:
		return true
	case <-timer.C:
		return true
	}
}

func (s *Connection) serveDevice(session context.Context, device *coredevice.Device) error {
	b := newRemoteBackend(device, s.logger, s.options.BacklightState)
	defer b.Close()
	info := s.describe(session, b)
	if current, ok := version.Parse(info.OSVersion); ok && !current.AtLeast(version.Version{17}) {
		return newError(ProblemUnsupported, "iOS ", info.OSVersion, " cannot share its screen; it needs iOS 17 or later")
	}
	s.access.Lock()
	s.setStateLocked(StatePreparing, nil)
	s.access.Unlock()
	if s.images != nil {
		if err := s.images.Prepare(session, device); err != nil {
			return lostOr(device, err)
		}
	}
	if !device.HasService(display.Service) {
		return newError(ProblemUnsupported, "the device does not offer ", display.Service)
	}
	if _, _, err := s.activeDisplay(session, b); err != nil {
		return lostOr(device, err)
	}
	c := s.attach(session, b)
	s.setRunning()
	rerouted := s.watchRoute(session, device)
	if err := s.detach(session, c); err != nil {
		return err
	}
	if err := session.Err(); err != nil {
		return err
	}
	if rerouted != nil {
		return rerouted
	}
	return &Error{Problem: ProblemNoTunnel, Err: E.Cause(device.Err(), "device connection lost")}
}

func (s *Connection) serveLocal(session context.Context) {
	s.access.Lock()
	s.setStateLocked(StatePreparing, nil)
	s.access.Unlock()
	b := openLocalBackend(s.logger, s.options.BacklightState)
	defer b.Close()
	s.describe(session, b)
	if _, _, err := s.activeDisplay(session, b); err != nil {
		s.fail(err)
		return
	}
	c := s.attach(session, b)
	s.setRunning()
	<-session.Done()
	_ = s.detach(session, c)
	if s.ctx.Err() == nil {
		s.access.Lock()
		s.setStateLocked(StateStopped, nil)
		s.access.Unlock()
	}
}

func (s *Connection) describe(ctx context.Context, b backend) coredevice.DeviceInfo {
	info := b.Info()
	s.logger.Info("device connected: ", info.UDID, ", ", info.ProductType, ", ", info.OSVersion, " (", info.BuildVersion, ")")
	language, err := b.Language(ctx)
	if err != nil {
		s.logger.Warn(err)
	}
	timeZone, err := b.TimeZone(ctx)
	if err != nil {
		s.logger.Warn(err)
	}
	s.access.Lock()
	s.info = info
	if language != "" {
		s.language = language
	}
	if timeZone != "" {
		s.timeZone = timeZone
	}
	s.access.Unlock()
	s.syncEnvironment()
	s.setModel(info.ProductType)
	return info
}

func (s *Connection) activeDisplay(ctx context.Context, b backend) (display.DisplayInfo, uint64, error) {
	revision := s.displayRevision.Load()
	displays, err := b.Displays(ctx)
	if err != nil {
		return display.DisplayInfo{}, 0, E.Cause(err, "read the device's displays")
	}
	active, found := display.Active(displays)
	if !found {
		return display.DisplayInfo{}, 0, E.New("the device lists no usable screen among its ", len(displays), " displays")
	}
	if s.updateDisplay(active) {
		revision++
	}
	return active, revision, nil
}

func (s *Connection) routeChanged(local, remote netip.AddrPort) bool {
	conn, err := net.DialUDP("udp", nil, net.UDPAddrFromAddrPort(remote))
	if err != nil {
		return false
	}
	current := M.AddrPortFromNet(conn.LocalAddr()).Addr().Unmap()
	_ = conn.Close()
	if current != local.Addr().Unmap() {
		s.logger.Debug("device route changed from ", local.Addr(), " to ", current)
		return true
	}
	return false
}

func (s *Connection) watchRoute(session context.Context, device *coredevice.Device) error {
	local, remote := device.TransportAddr()
	if s.options.Mode == Relayed || !local.IsValid() || !remote.IsValid() {
		select {
		case <-device.Done():
		case <-session.Done():
		}
		return nil
	}
	watchCtx, stopWatch := context.WithCancel(session)
	defer stopWatch()
	changes, err := netwatch.Watch(watchCtx)
	if err != nil {
		changes = nil
	}
	var tick <-chan time.Time
	for {
		if s.routeChanged(local, remote) {
			return errRerouted
		}
		if changes == nil && tick == nil {
			ticker := time.NewTicker(routeCheckInterval)
			defer ticker.Stop()
			tick = ticker.C
		}
		select {
		case <-device.Done():
			return nil
		case <-session.Done():
			return nil
		case _, ok := <-changes:
			if !ok {
				changes = nil
			}
		case <-tick:
		}
	}
}

func lostOr(device *coredevice.Device, err error) error {
	select {
	case <-device.Done():
		return &Error{Problem: ProblemNoTunnel, Err: E.Cause(device.Err(), "device connection lost")}
	default:
		return err
	}
}

func (s *Connection) setRunning() {
	s.access.Lock()
	s.setStateLocked(StateRunning, s.videoProblem)
	s.access.Unlock()
}

func (s *Connection) setVideoProblem(err error) {
	s.access.Lock()
	defer s.access.Unlock()
	changed := (err == nil) != (s.videoProblem == nil)
	s.videoProblem = err
	if s.state == StateRunning && (changed || err != nil) {
		s.setStateLocked(StateRunning, err)
	}
}

func (s *Connection) attach(session context.Context, b backend) *conn {
	c := newConn(s, session, b)
	s.access.Lock()
	s.attached = c
	s.attemptErr = nil
	s.videoProblem = nil
	s.wakeWaitersLocked()
	s.access.Unlock()
	go s.input.prepareTouches(c)
	go s.watchDisplay(c)
	s.clip.update()
	s.phone.attached(c)
	return c
}

func (s *Connection) detach(session context.Context, c *conn) error {
	s.access.Lock()
	s.attached = nil
	s.detachedAt = time.Now()
	s.detachCause = c.backend.Err()
	s.wakeWaitersLocked()
	s.access.Unlock()
	c.cancel()
	s.clip.update()
	inputErr := s.input.forgetAndWait(c)
	streamErr := s.streams.stopDevice(c.backend)
	c.close()
	err := E.Errors(inputErr, streamErr)
	if err == nil {
		return nil
	}
	s.access.Lock()
	closed := s.closed
	if closed {
		s.closeErr = err
	}
	s.access.Unlock()
	if !closed && session.Err() != nil {
		s.logger.Warn(E.Cause(err, "disconnect the device"))
	}
	return err
}

func (s *Connection) currentConn() *conn {
	s.access.Lock()
	defer s.access.Unlock()
	if s.attached != nil && s.attached.ctx.Err() == nil {
		return s.attached
	}
	return nil
}

func (s *Connection) watchDisplay(c *conn) {
	changed, relayed, cancel := c.darwin.watch()
	defer cancel()
	_ = c.darwin.waitReady(c.ctx)
	settle := time.NewTimer(displaySettleDelay)
	settle.Stop()
	defer settle.Stop()
	fallback := time.NewTimer(displayPollInterval)
	fallback.Stop()
	defer fallback.Stop()
	var settleC, fallbackC <-chan time.Time
	for {
		if !relayed() && fallbackC == nil {
			fallback.Reset(displayPollInterval)
			fallbackC = fallback.C
		}
		select {
		case <-c.ctx.Done():
			return
		case <-s.displayWake:
			settle.Reset(displaySettleDelay)
			settleC = settle.C
		case <-settleC:
			settleC = nil
		case <-changed:
			continue
		case <-fallbackC:
			fallbackC = nil
			if !s.streams.showing() {
				continue
			}
		}
		if _, _, err := s.activeDisplay(c.ctx, c.backend); err != nil && c.ctx.Err() == nil {
			s.logger.Debug(err)
		}
	}
}

func (s *Connection) checkDisplay() {
	s.displayRevision.Add(1)
	select {
	case s.displayWake <- struct{}{}:
	default:
	}
}

func (s *Connection) updateDisplay(info display.DisplayInfo) bool {
	s.access.Lock()
	previous := s.display
	s.display = info
	changed := previous.Width != info.Width || previous.Height != info.Height
	revisionChanged := changed || previous.ID != info.ID || previous.UniqueID != info.UniqueID || previous.CurrentOrientation != info.CurrentOrientation || previous.PointScale != info.PointScale || previous.NativeWidth != info.NativeWidth || previous.NativeHeight != info.NativeHeight
	if revisionChanged {
		s.displayRevision.Add(1)
	}
	if changed {
		shown := screenInfo(info)
		screen := rfb.ServerScreen{Width: shown.Width, Height: shown.Height, Scale: shown.Scale, Model: s.screen.Model}
		changed = screen != s.screen
		s.screen = screen
	}
	s.access.Unlock()
	if previous.ID != info.ID && previous.ID != 0 {
		s.logger.Info("the screen moved from display ", previous.ID, " to display ", info.ID)
		s.streams.follow(info.ID)
	}
	if previous.CurrentOrientation != info.CurrentOrientation && previous.CurrentOrientation != "" {
		s.logger.Debug("screen orientation: ", info.CurrentOrientation, ", ", info.Width, "x", info.Height)
	}
	if changed {
		s.logger.Debug("screen size changed: ", info.Width, "x", info.Height)
		s.screenChanged()
	}
	return revisionChanged
}

func (s *Connection) displayID() int {
	s.access.Lock()
	defer s.access.Unlock()
	return s.display.ID
}

func (s *Connection) setModel(model string) {
	s.access.Lock()
	changed := s.screen.Model != model
	s.screen.Model = model
	s.access.Unlock()
	if changed {
		s.screenChanged()
	}
}

func (s *Connection) videoSize(width, height int) {
	if width <= 0 || height <= 0 {
		return
	}
	s.access.Lock()
	changed := s.screen.Width != width || s.screen.Height != height
	s.screen.Width, s.screen.Height = width, height
	s.access.Unlock()
	if changed {
		s.logger.Debug("the video's size differs from the screen's: ", width, "x", height)
		go s.screenChanged()
	}
}

func (s *Connection) geometry() screenGeometry {
	s.access.Lock()
	defer s.access.Unlock()
	return screenGeometry{
		Width:   s.screen.Width,
		Height:  s.screen.Height,
		Scale:   s.screen.Scale,
		Density: s.screen.Density(),
		Turns:   touchTurns(s.display, s.screen.Width, s.screen.Height),
	}
}
