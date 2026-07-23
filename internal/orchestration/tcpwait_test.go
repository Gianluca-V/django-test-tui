package orchestration

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// fakeConn is a minimal net.Conn double whose Close is a safe no-op --
// unlike a zero-value *net.TCPConn (which panics on Close, since it wraps a
// nil file descriptor), this is safe for TCPWaitProvider.Setup to call
// conn.Close() on after a scripted "successful" dial.
type fakeConn struct{ net.Conn }

func (fakeConn) Close() error { return nil }

// scriptedDialer returns a dialer that fails the first failCount calls and
// succeeds thereafter, recording the number of calls made -- the injectable
// seam TCPWaitProvider.dial exists for (mirrors compose.go's dockerRunner
// fake pattern).
func scriptedDialer(failCount int) (d dialer, calls *int32) {
	var n int32
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		c := atomic.AddInt32(&n, 1)
		if int(c) <= failCount {
			return nil, errors.New("dial: connection refused")
		}
		return fakeConn{}, nil
	}, (*int32)(&n)
}

// alwaysFailDialer never succeeds, recording every call made.
func alwaysFailDialer() (d dialer, calls *int32) {
	var n int32
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		atomic.AddInt32(&n, 1)
		return nil, errors.New("dial: connection refused")
	}, &n
}

func TestTCPWaitProvider_Setup_SucceedsOnceConnectable(t *testing.T) {
	dial, calls := scriptedDialer(2) // fails twice, succeeds on the 3rd call
	p := &TCPWaitProvider{
		NameStr:     "wait-db",
		Host:        "localhost",
		Port:        5432,
		WaitTimeout: 5 * time.Second,
		Interval:    5 * time.Millisecond,
		dial:        dial,
	}

	start := time.Now()
	if err := p.Setup(context.Background()); err != nil {
		t.Fatalf("Setup() error = %v, want nil", err)
	}
	elapsed := time.Since(start)

	if got := atomic.LoadInt32(calls); got < 3 {
		t.Fatalf("dial called %d times, want at least 3", got)
	}
	if elapsed >= p.WaitTimeout {
		t.Fatalf("Setup() took %v, want it to return well before the %v deadline once connectable", elapsed, p.WaitTimeout)
	}
}

func TestTCPWaitProvider_Setup_ReturnsClearErrorOnDeadline(t *testing.T) {
	dial, calls := alwaysFailDialer()
	p := &TCPWaitProvider{
		NameStr:     "wait-db",
		Host:        "localhost",
		Port:        5432,
		WaitTimeout: 50 * time.Millisecond,
		Interval:    5 * time.Millisecond,
		dial:        dial,
	}

	err := p.Setup(context.Background())
	if err == nil {
		t.Fatal("Setup() error = nil, want a deadline error")
	}
	if !strings.Contains(err.Error(), "localhost") || !strings.Contains(err.Error(), "5432") {
		t.Errorf("error = %v, want it to name the target host:port", err)
	}
	if got := atomic.LoadInt32(calls); got < 2 {
		t.Fatalf("dial called %d times, want retries before giving up (at least 2)", got)
	}
}

func TestTCPWaitProvider_Setup_RetriesAtConfiguredInterval(t *testing.T) {
	dial, calls := scriptedDialer(3)
	p := &TCPWaitProvider{
		NameStr:     "wait-db",
		Host:        "localhost",
		Port:        5432,
		WaitTimeout: 2 * time.Second,
		Interval:    20 * time.Millisecond,
		dial:        dial,
	}

	start := time.Now()
	if err := p.Setup(context.Background()); err != nil {
		t.Fatalf("Setup() error = %v, want nil", err)
	}
	elapsed := time.Since(start)

	// 3 failures then a success means at least 3 interval sleeps elapsed.
	wantMin := 3 * p.Interval
	if elapsed < wantMin {
		t.Fatalf("elapsed = %v, want at least %v (3 retry intervals before success)", elapsed, wantMin)
	}
	if got := atomic.LoadInt32(calls); got != 4 {
		t.Fatalf("dial called %d times, want exactly 4 (3 failures + 1 success)", got)
	}
}

func TestTCPWaitProvider_Teardown_IsNoop(t *testing.T) {
	p := &TCPWaitProvider{NameStr: "wait-db", Host: "localhost", Port: 5432}
	if err := p.Teardown(context.Background()); err != nil {
		t.Fatalf("Teardown() error = %v, want nil", err)
	}
}

func TestTCPWaitProvider_Name(t *testing.T) {
	p := &TCPWaitProvider{NameStr: "wait-db"}
	if p.Name() != "wait-db" {
		t.Errorf("Name() = %q, want %q", p.Name(), "wait-db")
	}
}
