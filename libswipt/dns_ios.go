//go:build ios

package libSwipt

/*
#cgo LDFLAGS: -lresolv
#include <netdb.h>
#include <resolv.h>

static int swipt_dns_server(uint32_t index, char *host, char *port) {
	struct __res_state state = {0};
	if (res_ninit(&state) != 0) return -1;
	union res_sockaddr_union servers[MAXNS];
	int count = res_getservers(&state, servers, MAXNS);
	res_ndestroy(&state);
	if (count <= 0) return 0;
	struct sockaddr *address = (struct sockaddr *)&servers[index % count];
	return getnameinfo(address, address->sa_len, host, NI_MAXHOST, port, NI_MAXSERV,
		NI_NUMERICHOST | NI_NUMERICSERV) == 0 ? 1 : -1;
}
*/
import "C"

import (
	"context"
	"net"
	"sync/atomic"

	E "github.com/sagernet/sing/common/exceptions"
)

var dnsServerIndex atomic.Uint32

func init() {
	net.DefaultResolver.Dial = dialSystemDNS
}

func dialSystemDNS(ctx context.Context, network, _ string) (net.Conn, error) {
	var host [C.NI_MAXHOST]C.char
	var port [C.NI_MAXSERV]C.char
	switch C.swipt_dns_server(C.uint32_t(dnsServerIndex.Add(1)), &host[0], &port[0]) {
	case -1:
		return nil, E.New("dns: read the system DNS configuration")
	case 0:
		return nil, E.New("dns: the system has no DNS server")
	}
	var dialer net.Dialer
	return dialer.DialContext(ctx, network, net.JoinHostPort(C.GoString(&host[0]), C.GoString(&port[0])))
}
