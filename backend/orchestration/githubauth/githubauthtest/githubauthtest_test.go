package githubauthtest

import (
	"context"
	"errors"
	"testing"
	"time"

	domain "heracles/backend/domain/github"
)

func TestClockFiresTimersInOrderOnlyWhenAdvanced(t *testing.T) {
	start := time.Unix(1_700_000_000, 0)
	c := NewClock(start)
	early := c.NewTimer(time.Second)
	late := c.NewTimer(3 * time.Second)
	var firedAt time.Time
	fn := c.AfterFunc(2*time.Second, func() { firedAt = c.Now() })
	if c.Waiters() != 2 {
		t.Fatalf("waiters = %d, want the two channel timers", c.Waiters())
	}
	select {
	case <-early.C():
		t.Fatal("a timer fired before the clock moved")
	default:
	}
	c.Advance(2 * time.Second)
	if got := <-early.C(); !got.Equal(start.Add(time.Second)) {
		t.Fatalf("early fired at %v", got)
	}
	if !firedAt.Equal(start.Add(2 * time.Second)) {
		t.Fatalf("AfterFunc ran at %v, want its own deadline", firedAt)
	}
	if !c.Now().Equal(start.Add(2*time.Second)) || c.Waiters() != 1 {
		t.Fatalf("now %v, waiters %d", c.Now(), c.Waiters())
	}
	if fn.Stop() {
		t.Fatal("a fired AfterFunc reported active")
	}
	if !late.Stop() || c.Waiters() != 0 {
		t.Fatal("Stop of a pending timer")
	}
	if late.Reset(time.Second) {
		t.Fatal("Reset of a stopped timer reported active")
	}
	c.Advance(time.Second)
	<-late.C()
	if fn.C() != nil {
		t.Fatal("an AfterFunc timer has a channel")
	}
}

func TestClockWaitForWaiters(t *testing.T) {
	c := NewClock(time.Unix(0, 0))
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	go func() { c.NewTimer(time.Second) }()
	if !c.WaitForWaiters(ctx, 1) {
		t.Fatal("WaitForWaiters did not see the timer")
	}
	short, cancelShort := context.WithCancel(context.Background())
	cancelShort()
	if c.WaitForWaiters(short, 5) {
		t.Fatal("WaitForWaiters reported a count never reached")
	}
}

func TestProviderDefaultsCountAndAnnounce(t *testing.T) {
	p := NewProvider()
	ctx := context.Background()
	if da, err := p.RequestDeviceCode(ctx); err != nil || da != DefaultDeviceAuthorization() {
		t.Fatalf("device code = %+v, %v", da, err)
	}
	if _, err := p.PollAccessToken(ctx, DeviceCode); !errors.Is(err, domain.ErrAuthorizationPending) {
		t.Fatalf("poll = %v", err)
	}
	if _, err := p.RefreshAccessToken(ctx, RefreshToken); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("refresh = %v", err)
	}
	if u, err := p.AuthenticatedUser(ctx, AccessToken); err != nil || u != DefaultUser() {
		t.Fatalf("user = %+v, %v", u, err)
	}
	for _, m := range []string{MethodDeviceCode, MethodPoll, MethodRefresh, MethodUser} {
		if p.Count(m) != 1 {
			t.Fatalf("%s counted %d times", m, p.Count(m))
		}
	}
	if arg, ok := p.WaitCall(ctx, MethodPoll); !ok || arg != DeviceCode {
		t.Fatalf("announced poll = %q, %v", arg, ok)
	}
	p.OnPoll(func(context.Context, string) (domain.Token, error) { return domain.Token{AccessToken: "x"}, nil })
	if tok, err := p.PollAccessToken(ctx, "d"); err != nil || tok.AccessToken != "x" {
		t.Fatalf("scripted poll = %+v, %v", tok, err)
	}
	done, cancel := context.WithCancel(ctx)
	cancel()
	if _, ok := p.WaitCall(done, MethodDeviceCode); ok {
		// The announcement of the first call is still buffered; drain it
		// and check a second wait gives up.
		if _, again := p.WaitCall(done, MethodDeviceCode); again {
			t.Fatal("WaitCall returned a call that never happened")
		}
	}
}
