//go:build !android && cgo

package computer

import (
	"context"
	"crypto/rand"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/sagernet/sing/common"
	E "github.com/sagernet/sing/common/exceptions"
	"github.com/swipt-automation/libcoredevice"
	"github.com/swipt-automation/libcoredevice/afc"
	"github.com/swipt-automation/libcoredevice/apps"
	"github.com/swipt-automation/libcoredevice/instproxy"
	"github.com/swipt-automation/libcoredevice/lockdown"
	"github.com/swipt-automation/libcoredevice/misagent"
	"github.com/swipt-automation/swipt/internal/device"
	"github.com/swipt-automation/swipt/internal/usbmuxd"
)

const stagingDirectory = "PublicStaging"

type ListedDevice struct {
	Name    string `json:"name"`
	UDID    string `json:"udid"`
	Paired  bool   `json:"paired"`
	Virtual bool   `json:"virtual"`
}

func Devices(ctx context.Context, emit func(ListedDevice) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	listed, err := usbmuxd.ListDevices(ctx)
	var (
		access   sync.Mutex
		seen     = make(map[string]bool)
		failures = []error{usbmuxdFailure(err)}
		writeErr error
	)
	paired := func(udid string) bool {
		_, err := usbmuxd.ReadPairRecord(ctx, udid)
		return err == nil
	}
	report := func(device ListedDevice) {
		access.Lock()
		defer access.Unlock()
		if ctx.Err() != nil || writeErr != nil || seen[device.UDID] {
			return
		}
		seen[device.UDID] = true
		if writeErr = emit(device); writeErr != nil {
			cancel()
		}
	}
	fail := func(err error) {
		if err == nil {
			return
		}
		access.Lock()
		failures = append(failures, err)
		access.Unlock()
	}
	var tasks sync.WaitGroup
	for _, found := range preferUSB(listed) {
		tasks.Go(func() {
			name, err := peer{device: found}.name(ctx)
			if ctx.Err() != nil {
				return
			}
			fail(err)
			isPaired := paired(found.UDID)
			if ctx.Err() != nil {
				return
			}
			report(ListedDevice{Name: name, UDID: found.UDID, Paired: isPaired, Virtual: coredevice.IsGuest(found.UDID)})
		})
	}
	tasks.Go(func() {
		err := browseNetwork(ctx, listed, "", browseTimeout, func(it networkDevice) {
			report(ListedDevice{Name: it.record.DeviceName, UDID: it.udid, Paired: true})
		})
		if ctx.Err() == nil {
			fail(err)
		}
	})
	tasks.Wait()
	if writeErr != nil {
		return writeErr
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if len(seen) == 0 {
		return E.Errors(failures...)
	}
	return nil
}

func Trust(ctx context.Context, udid string) error {
	if _, err := usbmuxd.ReadPairRecord(ctx, udid); err == nil {
		return nil
	}
	machine, err := findVirtualMachine(udid)
	if err != nil {
		return err
	}
	devices, err := usbmuxd.ListDevices(ctx)
	if err != nil {
		return err
	}
	found := common.Find(preferUSB(devices), func(it usbmuxd.Device) bool { return it.UDID == udid })
	if found.ID == 0 {
		return E.Extend(ErrDeviceNotListed, udid)
	}
	buid, err := usbmuxd.ReadBUID(ctx)
	if err != nil {
		return err
	}
	client := lockdown.NewClient(peer{device: found}.lockdownOptions(nil))
	pairing, err := client.NewPairing(ctx, buid, udid, Name())
	if err != nil {
		return err
	}
	record := pairing.HostRecord
	if machine == nil {
		record, err = client.Pair(ctx, pairing)
	} else {
		err = machine.control.trust(ctx, pairing)
	}
	if err != nil {
		return err
	}
	return usbmuxd.SavePairRecord(ctx, found.ID, udid, record)
}

type Application struct {
	BundleIdentifier string `json:"bundleIdentifier"`
	Name             string `json:"name"`
	Version          string `json:"version"`
	BundleVersion    string `json:"bundleVersion"`
}

func (s *Session) Applications(ctx context.Context) ([]Application, error) {
	if s.virtual != nil {
		return s.virtual.control.applications(ctx)
	}
	conn, err := s.service(ctx, instproxy.Service)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	listed, err := instproxy.Browse(ctx, conn)
	if err != nil {
		return nil, err
	}
	applications := make([]Application, 0, len(listed))
	for _, it := range listed {
		applications = append(applications, Application{BundleIdentifier: it.BundleID, Name: it.Name, Version: it.Version, BundleVersion: it.BundleVersion})
	}
	return applications, nil
}

func (s *Session) Install(ctx context.Context, source, bundleID string) error {
	info, err := os.Stat(source)
	if err != nil {
		return err
	}
	archive := source
	if info.IsDir() {
		packaged, err := os.CreateTemp("", "swipt-*.ipa")
		if err != nil {
			return err
		}
		archive = packaged.Name()
		defer os.Remove(archive)
		err = zipApplication(packaged, source)
		if closeErr := packaged.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return E.Cause(err, "package ", source)
		}
	}
	file, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer file.Close()
	conn, err := s.service(ctx, afc.Service)
	if err != nil {
		return err
	}
	files := afc.New(conn)
	defer files.Close()
	err = files.MakeDirectory(ctx, stagingDirectory)
	if err != nil {
		return err
	}
	staged := path.Join(stagingDirectory, bundleID+"-"+rand.Text()+".ipa")
	defer func() {
		if err := files.Remove(ctx, staged); err != nil {
			s.logger.Warn("remove ", staged, ": ", err)
		}
	}()
	err = files.Upload(ctx, staged, file)
	if err != nil {
		return E.Cause(err, "upload ", source)
	}
	install, err := s.service(ctx, instproxy.Service)
	if err != nil {
		return err
	}
	defer install.Close()
	return instproxy.Install(ctx, install, staged, bundleID)
}

func (s *Session) Uninstall(ctx context.Context, bundleID string) error {
	if s.virtual != nil {
		_, err := s.virtual.control.call(ctx, "apps.uninstall", map[string]any{"bundle_id": bundleID, "force": true})
		return err
	}
	conn, err := s.service(ctx, instproxy.Service)
	if err != nil {
		return err
	}
	defer conn.Close()
	return instproxy.Uninstall(ctx, conn, bundleID)
}

func (s *Session) Launch(ctx context.Context, bundleID string, arguments []string) error {
	if s.virtual != nil {
		if len(arguments) > 0 {
			return E.New("a virtual machine launches an app without arguments")
		}
		return s.virtual.control.launch(ctx, bundleID)
	}
	target, err := s.device(ctx)
	if err != nil {
		return err
	}
	return device.LaunchRemoteApp(ctx, target, apps.LaunchOptions{
		BundleID: bundleID, Arguments: arguments, TerminateExisting: true,
	})
}

func (s *Session) installed(ctx context.Context, bundleID string) (apps.App, bool, error) {
	conn, err := s.service(ctx, instproxy.Service)
	if err != nil {
		return apps.App{}, false, err
	}
	listed, err := instproxy.Browse(ctx, conn)
	conn.Close()
	if err != nil {
		return apps.App{}, false, err
	}
	index := slices.IndexFunc(listed, func(it apps.App) bool { return it.BundleID == bundleID })
	if index < 0 {
		return apps.App{}, false, nil
	}
	return listed[index], true, nil
}

func (s *Session) Terminate(ctx context.Context, bundleID string) error {
	if s.virtual != nil {
		_, err := s.virtual.control.call(ctx, "apps.terminate", map[string]any{"bundle_id": bundleID})
		return err
	}
	target, err := s.device(ctx)
	if err != nil {
		return err
	}
	return apps.Change(ctx, target, bundleID, func() error {
		processes, err := s.processes(ctx, target, bundleID)
		if err != nil {
			return err
		}
		for _, process := range processes {
			if _, err = apps.Signal(ctx, target, process.PID, syscall.SIGKILL); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Session) Running(ctx context.Context, bundleID string) (bool, error) {
	target, err := s.device(ctx)
	if err != nil {
		return false, err
	}
	processes, err := s.processes(ctx, target, bundleID)
	return len(processes) > 0, err
}

func (s *Session) processes(ctx context.Context, target *coredevice.Device, bundleID string) ([]apps.Process, error) {
	application, found, err := s.installed(ctx, bundleID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, E.New(bundleID, " is not installed")
	}
	bundle := strings.TrimPrefix(strings.TrimSuffix(application.Path, "/")+"/", "/private")
	processes, err := apps.Processes(ctx, target)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(processes, func(process apps.Process) bool {
		return !strings.HasPrefix(strings.TrimPrefix(process.Executable, "/private"), bundle)
	}), nil
}

type Profile struct {
	Name           string    `json:"name"`
	UUID           string    `json:"uuid"`
	TeamIdentifier string    `json:"teamIdentifier"`
	CreationDate   time.Time `json:"creationDate"`
	ExpirationDate time.Time `json:"expirationDate"`
}

func (s *Session) Profiles(ctx context.Context) ([]Profile, error) {
	conn, err := s.service(ctx, misagent.Service)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	listed, err := misagent.Profiles(ctx, conn)
	if err != nil {
		return nil, err
	}
	profiles := make([]Profile, 0, len(listed))
	for _, it := range listed {
		profile := Profile{Name: it.Name, UUID: it.UUID, CreationDate: it.CreationDate, ExpirationDate: it.ExpirationDate}
		if len(it.TeamIdentifier) > 0 {
			profile.TeamIdentifier = it.TeamIdentifier[0]
		}
		profiles = append(profiles, profile)
	}
	return profiles, nil
}
