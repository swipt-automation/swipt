package diagnostics

import (
	"context"

	E "github.com/sagernet/sing/common/exceptions"
	"github.com/swipt-automation/swipt/internal/coredevice"
)

// pymobiledevice3 reads IORegistry entries over RSD through this shim
// (pymobiledevice3 9537c0a, pymobiledevice3/services/diagnostics.py).
const serviceName = "com.apple.mobile.diagnostics_relay.shim.remote"

// SmartBattery has the properties of the AppleSmartBattery service. Voltages
// are in millivolts, currents in milliamperes, and PowerTelemetryData is in
// milliwatts. Amperage covers one pack of an iPhone Duo, whose BatteryPackCount
// is 2, while BatteryPower covers both (iOS 27.4 24D5036l). An iPhone X has no
// PowerTelemetryData (iOS 16.7.16 20H392).
type SmartBattery struct {
	UpdateTime        int64
	CurrentCapacity   int64
	MaxCapacity       int64
	IsCharging        bool
	ExternalConnected bool
	Voltage           int64
	Amperage          int64
	AdapterDetails    struct {
		Name       string
		IsWireless bool
		Watts      int64
	}
	PowerTelemetryData *struct {
		SystemPowerIn   int64
		SystemVoltageIn int64
		SystemCurrentIn int64
		SystemLoad      int64
		BatteryPower    int64
	}
}

func ReadSmartBattery(ctx context.Context, device *coredevice.Device) (*SmartBattery, error) {
	conn, err := device.DialShim(ctx, serviceName)
	if err != nil {
		return nil, E.Cause(err, "diagnostics: read the battery")
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	defer conn.Close()
	var reply struct {
		Status      string
		Diagnostics struct {
			IORegistry *SmartBattery
		}
	}
	err = conn.Send(map[string]any{"Request": "IORegistry", "EntryClass": "AppleSmartBattery"})
	if err == nil {
		err = conn.ReceiveValue(&reply)
	}
	if err != nil {
		return nil, E.Cause(err, "diagnostics: read the battery")
	}
	if reply.Status != "Success" || reply.Diagnostics.IORegistry == nil {
		return nil, E.New("diagnostics: read the battery: ", reply.Status)
	}
	return reply.Diagnostics.IORegistry, nil
}
