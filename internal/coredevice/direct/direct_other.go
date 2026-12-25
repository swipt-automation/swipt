//go:build !darwin

package direct

import (
	"context"
	"net"
	"net/netip"

	E "github.com/sagernet/sing/common/exceptions"
)

func Supported() bool {
	return false
}

func NewDialer() *Dialer {
	return nil
}

func Candidates() []netip.Addr {
	return nil
}

func (d *Dialer) Dial(ctx context.Context, port uint16) (net.Conn, error) {
	return nil, E.New("direct connections are not supported on this platform")
}

func (d *Dialer) Reachable(ctx context.Context) error {
	return E.New("direct connections are not supported on this platform")
}
