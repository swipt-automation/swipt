package direct

import (
	"net/netip"
	"sync"
)

// Dialer reaches TCP services on the same device through a local IPv4
// interface instead of a loopback VPN.
type Dialer struct {
	access sync.Mutex
	source netip.Addr
}

func (d *Dialer) preferred() netip.Addr {
	d.access.Lock()
	defer d.access.Unlock()
	return d.source
}

func (d *Dialer) setPreferred(source netip.Addr) {
	d.access.Lock()
	d.source = source
	d.access.Unlock()
}
