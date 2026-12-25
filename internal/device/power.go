package device

import (
	"context"
	"reflect"
	"strings"

	E "github.com/sagernet/sing/common/exceptions"
	"github.com/swipt-automation/swipt/internal/coredevice/diagnostics"
)

// AppleSmartBattery updated its properties every 20 seconds, and powerd posted
// this within 100 ms of each update (iOS 27.4 24D5036l).
const powerSourcesChanged = "com.apple.system.powersources"

type PowerState struct {
	Time    int64         `json:"time"`
	Input   *PowerInput   `json:"input,omitempty"`
	Load    *float64      `json:"load,omitempty"`
	Battery Battery       `json:"battery"`
	Adapter *PowerAdapter `json:"adapter,omitempty"`
}

type PowerInput struct {
	Power   float64 `json:"power"`
	Voltage float64 `json:"voltage"`
	Current float64 `json:"current"`
}

type Battery struct {
	Level    float64 `json:"level"`
	Charging bool    `json:"charging"`
	Power    float64 `json:"power"`
}

type PowerAdapter struct {
	Name         string  `json:"name,omitempty"`
	Wireless     bool    `json:"wireless"`
	MaximumPower float64 `json:"maximumPower"`
}

func powerStateOf(battery *diagnostics.SmartBattery) PowerState {
	state := PowerState{
		Time: battery.UpdateTime * 1000,
		Battery: Battery{
			Level:    float64(battery.CurrentCapacity) / float64(battery.MaxCapacity),
			Charging: battery.IsCharging,
			Power:    float64(battery.Voltage*battery.Amperage) / 1e6,
		},
	}
	telemetry := battery.PowerTelemetryData
	if telemetry != nil {
		state.Battery.Power = float64(telemetry.BatteryPower) / 1000
	}
	if !battery.ExternalConnected {
		state.Load = new(-state.Battery.Power)
		return state
	}
	state.Adapter = &PowerAdapter{
		Name:         strings.TrimSpace(battery.AdapterDetails.Name),
		Wireless:     battery.AdapterDetails.IsWireless,
		MaximumPower: float64(battery.AdapterDetails.Watts),
	}
	if telemetry != nil {
		state.Load = new(float64(telemetry.SystemLoad) / 1000)
		state.Input = &PowerInput{
			Power:   float64(telemetry.SystemPowerIn) / 1000,
			Voltage: float64(telemetry.SystemVoltageIn) / 1000,
			Current: float64(telemetry.SystemCurrentIn) / 1000,
		}
	}
	return state
}

func (p *Phone) Power(ctx context.Context) (PowerState, error) {
	c, ctx, done, err := p.begin(ctx)
	if err != nil {
		return PowerState{}, err
	}
	defer done()
	battery, err := c.backend.SmartBattery(ctx)
	if err != nil {
		return PowerState{}, err
	}
	return powerStateOf(battery), nil
}

func (p *Phone) WatchPower(ctx context.Context, emit func(PowerState)) error {
	for {
		c, operation, done, err := p.begin(ctx)
		if err != nil {
			return err
		}
		err = c.watchPower(operation, emit)
		done()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !c.dropped() {
			return err
		}
	}
}

func (c *conn) watchPower(ctx context.Context, emit func(PowerState)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	changed := make(chan struct{}, 1)
	ended := make(chan error, 1)
	go func() {
		ended <- c.darwin.watchNames(ctx, powerSourcesChanged, []string{powerSourcesChanged}, func(DarwinNotification) {
			select {
			case changed <- struct{}{}:
			default:
			}
		})
	}()
	var last *PowerState
	for {
		battery, err := c.backend.SmartBattery(ctx)
		switch {
		case err == nil:
			state := powerStateOf(battery)
			if last == nil || !reflect.DeepEqual(state, *last) {
				last = &state
				emit(state)
			}
		case last == nil || ctx.Err() != nil:
			return err
		default:
			c.logger.Debug(E.Cause(err, "read the power state"))
		}
		select {
		case <-changed:
		case err = <-ended:
			return err
		}
	}
}
