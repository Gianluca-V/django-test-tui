package dbinstall

import (
	"context"
	"net"
	"strconv"
)

// Dialer dials network/address and returns the resulting connection. It
// is an injectable seam mirroring internal/orchestration/tcpwait.go's own
// unexported dialer type: production code uses the real
// net.Dialer.DialContext (via Detect's nil-dial fallback); tests inject a
// fake so Detect is testable with zero real sockets (spec:
// guided-db-install/Detect DB Availability).
type Dialer func(ctx context.Context, network, address string) (net.Conn, error)

// Detect reports whether host:port accepts a raw TCP connection, via a
// SINGLE dial attempt -- unlike orchestration.TCPWaitProvider.Setup (which
// retries until a bounded deadline), Detect is a one-shot pre-flight
// check: "is the DB already there right now", not "wait for it to become
// ready" (that remains tcp_wait's job once setup actually starts). A nil
// dial defaults to the real net.Dialer.DialContext. A successful dial's
// connection is closed immediately -- Detect only proves reachability, it
// never holds the connection open or issues any DB protocol traffic.
func Detect(ctx context.Context, host string, port int, dial Dialer) bool {
	if dial == nil {
		dial = func(ctx context.Context, network, address string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, address)
		}
	}

	address := net.JoinHostPort(host, strconv.Itoa(port))
	conn, err := dial(ctx, "tcp", address)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}
