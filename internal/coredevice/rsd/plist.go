package rsd

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"

	E "github.com/sagernet/sing/common/exceptions"

	"howett.net/plist"
)

const maxPlistLength = 64 << 20

var ErrLocked = E.New("the device is locked")

type PlistConn struct {
	conn net.Conn
}

func NewPlistConn(conn net.Conn) *PlistConn {
	return &PlistConn{conn: conn}
}

func (c *PlistConn) Send(message map[string]any) error {
	data, err := plist.Marshal(message, plist.XMLFormat)
	if err != nil {
		return E.Cause(err, "encode ", fmt.Sprint(message))
	}
	frame := binary.BigEndian.AppendUint32(make([]byte, 0, 4+len(data)), uint32(len(data)))
	_, err = c.conn.Write(append(frame, data...))
	return err
}

func (c *PlistConn) Receive() (map[string]any, error) {
	var message map[string]any
	err := c.ReceiveValue(&message)
	if err != nil {
		return nil, err
	}
	return message, nil
}

func (c *PlistConn) ReceiveValue(value any) error {
	header := make([]byte, 4)
	_, err := io.ReadFull(c.conn, header)
	if err != nil {
		return err
	}
	length := binary.BigEndian.Uint32(header)
	if length > maxPlistLength {
		return E.New("rsd: message of ", length, " bytes is too large, at most ", maxPlistLength)
	}
	data := make([]byte, length)
	_, err = io.ReadFull(c.conn, data)
	if err != nil {
		return err
	}
	// CFPropertyList leaves the characters that XML 1.0 excludes in its strings,
	// such as the SerialString of a power adapter (iOS 27.4 24D5036l).
	if bytes.HasPrefix(data, []byte("<?xml")) {
		data = bytes.Map(xmlCharacter, data)
	}
	_, err = plist.Unmarshal(data, value)
	if err != nil {
		return E.Cause(err, "decode message")
	}
	return nil
}

func xmlCharacter(r rune) rune {
	if r < ' ' && r != '\t' && r != '\n' && r != '\r' || r == '\uFFFE' || r == '\uFFFF' {
		return -1
	}
	return r
}

func (c *PlistConn) Request(ctx context.Context, message map[string]any) (map[string]any, error) {
	var reply map[string]any
	err := c.RequestValue(ctx, message, &reply)
	if err != nil {
		return nil, err
	}
	return reply, nil
}

func (c *PlistConn) RequestValue(ctx context.Context, message map[string]any, reply any) error {
	return c.exchange(ctx, func() error {
		err := c.Send(message)
		if err != nil {
			return err
		}
		return c.ReceiveValue(reply)
	})
}

// pymobiledevice3 reads two replies after RSDCheckin: RSDCheckin first,
// then StartService, whose Error field reports a failure (pymobiledevice3
// 9c33842, pymobiledevice3/remote/remote_service_discovery.py:437-447).
func (c *PlistConn) Checkin(ctx context.Context, label string) error {
	return c.exchange(ctx, func() error { return c.checkin(label) })
}

func (c *PlistConn) exchange(ctx context.Context, exchange func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { c.conn.Close() })
	err := exchange()
	if !stop() {
		c.conn.Close()
		return ctx.Err()
	}
	return err
}

func (c *PlistConn) checkin(label string) error {
	err := c.Send(map[string]any{"Label": label, "ProtocolVersion": "2", "Request": "RSDCheckin"})
	if err != nil {
		return E.Cause(err, "RSDCheckin")
	}
	reply, err := c.Receive()
	if err != nil {
		return E.Cause(err, "RSDCheckin")
	}
	if reply["Request"] != "RSDCheckin" {
		return E.New("RSDCheckin: unexpected reply ", fmt.Sprint(reply))
	}
	reply, err = c.Receive()
	if err != nil {
		return E.Cause(err, "RSDCheckin")
	}
	if reply["Request"] != "StartService" {
		return E.New("RSDCheckin: unexpected reply ", fmt.Sprint(reply))
	}
	switch message := reply["Error"]; message {
	case nil:
		return nil
	// lockdownd refuses to start a service while the device is locked if it has not
	// been unlocked since it started, or not within the last 24 hours of its own
	// clock, for which an unlock later than the current time does not count (iOS
	// 27.3 24C5037i, lockdownd UUID 8A5552D1-A2A4-36C6-805A-E81C3B5B8DD9,
	// 0x10002083c..0x100020998, 0x10000c8f4..0x10000cbfc).
	case "PasswordProtected":
		return E.Cause(ErrLocked, "RSDCheckin")
	default:
		return E.New("RSDCheckin: service did not start: ", fmt.Sprint(message))
	}
}

func (c *PlistConn) Read(data []byte) (int, error) {
	return c.conn.Read(data)
}

func (c *PlistConn) Write(data []byte) (int, error) {
	return c.conn.Write(data)
}

func (c *PlistConn) Close() error {
	return c.conn.Close()
}
