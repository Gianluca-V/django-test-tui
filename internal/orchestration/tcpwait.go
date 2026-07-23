package orchestration

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"time"
)

// defaultTCPWaitTimeout bounds TCPWaitProvider.Setup's retry loop when
// WaitTimeout is unset, so a target that never becomes reachable cannot
// hang Setup (and therefore the whole pipeline) indefinitely -- mirrors
// compose.go's defaultWaitTimeout.
const defaultTCPWaitTimeout = 60 * time.Second

// defaultTCPWaitInterval is the delay between dial retries when Interval is
// unset -- frequent enough to notice readiness promptly, coarse enough not
// to hammer a not-yet-listening service.
const defaultTCPWaitInterval = 500 * time.Millisecond

// dialer dials network/address and returns the resulting connection. It is
// an injectable seam: production code uses the real net.Dialer.DialContext
// (via TCPWaitProvider.dialer); tests inject a fake that scripts
// success/failure sequences, so the retry/backoff/deadline logic is
// testable with zero real sockets (spec: tcp-wait-provider, "Dialer is
// injectable for tests"). Mirrors compose.go's dockerRunner seam.
type dialer func(ctx context.Context, network, address string) (net.Conn, error)

// TCPWaitProvider is a Provider that waits for a host:port to accept a raw
// TCP connection, retrying at Interval until it succeeds or WaitTimeout
// elapses (spec: tcp-wait-provider, "TCP Readiness Provider"). It has no
// external tool dependency (no pg_isready, no shelled-out CLI) and behaves
// identically on every OS since it only uses net.Dial (spec: "Cross-
// platform, no external deps").
type TCPWaitProvider struct {
	// NameStr is returned verbatim by Name().
	NameStr string
	// Host is the TCP host to dial.
	Host string
	// Port is the TCP port to dial.
	Port int
	// WaitTimeout bounds the total retry budget. Zero uses
	// defaultTCPWaitTimeout.
	WaitTimeout time.Duration
	// Interval is the delay between dial retries. Zero uses
	// defaultTCPWaitInterval.
	Interval time.Duration

	// dial is the injectable dialer seam. nil selects the real
	// net.Dialer.DialContext.
	dial dialer
}

// Name returns NameStr.
func (p *TCPWaitProvider) Name() string { return p.NameStr }

// dialFunc returns the configured dialer, defaulting to the real
// net.Dialer.DialContext when none was injected.
func (p *TCPWaitProvider) dialFunc() dialer {
	if p.dial != nil {
		return p.dial
	}
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, address)
	}
}

// waitTimeout returns WaitTimeout, or defaultTCPWaitTimeout if unset.
func (p *TCPWaitProvider) waitTimeout() time.Duration {
	if p.WaitTimeout > 0 {
		return p.WaitTimeout
	}
	return defaultTCPWaitTimeout
}

// interval returns Interval, or defaultTCPWaitInterval if unset.
func (p *TCPWaitProvider) interval() time.Duration {
	if p.Interval > 0 {
		return p.Interval
	}
	return defaultTCPWaitInterval
}

// address returns the "host:port" string dialed by Setup.
func (p *TCPWaitProvider) address() string {
	return net.JoinHostPort(p.Host, strconv.Itoa(p.Port))
}

// Setup dials Host:Port in a retry loop (sleeping Interval between
// attempts) until a dial succeeds or the bounded WaitTimeout deadline
// elapses (spec: tcp-wait-provider, "Setup succeeds once reachable", "Setup
// fails clearly on deadline"). A successful dial's connection is closed
// immediately -- TCPWaitProvider only proves reachability, it does not hold
// the connection open.
func (p *TCPWaitProvider) Setup(ctx context.Context) error {
	dial := p.dialFunc()
	addr := p.address()

	deadlineCtx, cancel := context.WithTimeout(ctx, p.waitTimeout())
	defer cancel()

	for {
		conn, err := dial(deadlineCtx, "tcp", addr)
		if err == nil {
			conn.Close()
			return nil
		}

		select {
		case <-deadlineCtx.Done():
			return fmt.Errorf("orchestration: tcp_wait[%s]: %s not reachable after %s: %w", p.NameStr, addr, p.waitTimeout(), deadlineCtx.Err())
		case <-time.After(p.interval()):
		}
	}
}

// Teardown is a no-op: TCPWaitProvider never acquires anything that needs
// releasing (it only proves reachability, it does not own the underlying
// service's lifecycle -- a compose/command provider earlier in the profile
// owns that).
func (p *TCPWaitProvider) Teardown(ctx context.Context) error { return nil }
