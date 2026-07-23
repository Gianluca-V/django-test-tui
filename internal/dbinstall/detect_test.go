package dbinstall

import (
	"context"
	"errors"
	"net"
	"testing"
)

// fakeConn is a minimal net.Conn stub -- Detect only ever calls Close() on
// a successful dial, mirroring orchestration/tcpwait_test.go's own fake
// connection wrapper.
type fakeConn struct{ net.Conn }

func (fakeConn) Close() error { return nil }

// TestDetect_DialSucceeds_ReturnsTrue covers the "DB present" path (spec:
// guided-db-install/Detect DB Availability, "DB present -- no prompt"):
// a single successful dial reports the DB as available.
func TestDetect_DialSucceeds_ReturnsTrue(t *testing.T) {
	dial := func(ctx context.Context, network, address string) (net.Conn, error) {
		if network != "tcp" || address != "localhost:5432" {
			t.Fatalf("dial(network=%q, address=%q), want tcp/localhost:5432", network, address)
		}
		return fakeConn{}, nil
	}

	if !Detect(context.Background(), "localhost", 5432, dial) {
		t.Error("Detect() = false, want true when the dial succeeds")
	}
}

// TestDetect_DialFails_ReturnsFalse covers the "DB absent" path -- Detect
// is a single-shot probe (no retry/backoff; that is tcp_wait's job during
// Setup), so one failed dial is enough to report unavailable.
func TestDetect_DialFails_ReturnsFalse(t *testing.T) {
	dial := func(ctx context.Context, network, address string) (net.Conn, error) {
		return nil, errors.New("connection refused")
	}

	if Detect(context.Background(), "localhost", 5432, dial) {
		t.Error("Detect() = true, want false when the dial fails")
	}
}

// TestDetect_NilDialer_UsesRealDialer_NeverPanics is a defensive seam
// guard mirroring TCPWaitProvider.dialFunc's own nil-dialer fallback: a
// nil dial argument must default to the real net.Dialer rather than
// panicking. It targets an address nothing is listening on (127.0.0.1:1,
// a reserved low port) and only asserts Detect returns without panicking
// -- it must NOT block for long, so it also proves Detect does not retry
// forever like tcp_wait's Setup does.
func TestDetect_NilDialer_UsesRealDialer_NeverPanics(t *testing.T) {
	got := Detect(context.Background(), "127.0.0.1", 1, nil)
	if got {
		t.Error("Detect() = true against an unused reserved port, want false")
	}
}
