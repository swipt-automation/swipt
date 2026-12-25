package coredevice

import (
	"context"
	"fmt"

	E "github.com/sagernet/sing/common/exceptions"
)

const remoteLockdownService = "com.apple.mobile.lockdown.remote.trusted"

// Lockdown reports only the first of the preferred languages (iOS 27.2
// 24B115).
func (d *Device) Language(ctx context.Context) (string, error) {
	return lockdownValue[string](ctx, d, "com.apple.international", "Language")
}

func (d *Device) TimeZone(ctx context.Context) (string, error) {
	return lockdownValue[string](ctx, d, "", "TimeZone")
}

// CoreDeviceService implements its lockstate action by reading the lockdown
// PasswordProtected value without starting a session, rather than invoking
// deviceinfo's getlockstate feature (CoreDeviceService 651.19, macOS 27.0.1
// 26A434, UUID 1AF54B66-86E0-36F3-B054-FE83F8016E22, 0x10010677c..0x100106968;
// CoreDevice 651.19, UUID 090CB4EF-90CA-32E9-846D-9B5B45C52F7B, imports no
// AMDeviceStartSession).
func (d *Device) Locked(ctx context.Context) (bool, error) {
	return lockdownValue[bool](ctx, d, "", "PasswordProtected")
}

func lockdownValue[T any](ctx context.Context, d *Device, domain string, key string) (T, error) {
	request := map[string]any{
		"Label":           checkinLabel,
		"ProtocolVersion": "2",
		"Request":         "GetValue",
		"Key":             key,
	}
	if domain != "" {
		request["Domain"] = domain
	}
	var reply map[string]any
	err := d.Query(ctx, remoteLockdownService, request, &reply)
	if message, failed := reply["Error"]; err == nil && failed {
		err = E.New(fmt.Sprint(message))
	}
	value, ok := reply["Value"].(T)
	switch {
	case err != nil:
		return value, E.Cause(err, "read the device's ", key)
	case !ok:
		return value, E.New("the device did not report its ", key)
	}
	return value, nil
}
