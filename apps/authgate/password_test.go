package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

func newTestChecker(t *testing.T) *passwordChecker {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte(testPassword), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	return newPasswordChecker(string(hash))
}

// fillSlots occupies every check slot, as a flood of wrong passwords would.
func fillSlots(c *passwordChecker) {
	for range cap(c.slots) {
		c.slots <- struct{}{}
	}
}

func shortCtx(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	t.Cleanup(cancel)
	return ctx
}

func TestPasswordChecker(t *testing.T) {
	c := newTestChecker(t)
	if got := c.check(context.Background(), "wrong-password"); got != passwordWrong {
		t.Errorf("wrong password: got %v, want passwordWrong", got)
	}
	if got := c.check(context.Background(), testPassword); got != passwordOK {
		t.Errorf("right password: got %v, want passwordOK", got)
	}
	if got := c.check(context.Background(), "wrong-password"); got != passwordWrong {
		t.Errorf("wrong password after a success: got %v, want passwordWrong", got)
	}
}

// Once the right password passed, it passes again without a slot, so clients
// that know it keep working while wrong passwords fill every slot.
func TestPasswordChecker_RememberedPasswordSkipsTheSlots(t *testing.T) {
	c := newTestChecker(t)
	if c.check(context.Background(), testPassword) != passwordOK {
		t.Fatal("right password rejected")
	}
	fillSlots(c)
	if got := c.check(shortCtx(t), testPassword); got != passwordOK {
		t.Errorf("remembered password with full slots: got %v, want passwordOK", got)
	}
	if got := c.check(shortCtx(t), "wrong-password"); got != checkerBusy {
		t.Errorf("unknown password with full slots: got %v, want checkerBusy", got)
	}
}

// The right password isn't remembered before it has passed once: with full
// slots it waits like any other.
func TestPasswordChecker_BusyBeforeFirstSuccess(t *testing.T) {
	c := newTestChecker(t)
	fillSlots(c)
	if got := c.check(shortCtx(t), testPassword); got != checkerBusy {
		t.Errorf("got %v, want checkerBusy", got)
	}
}

// A wrong password is never remembered.
func TestPasswordChecker_DoesNotRememberWrongPasswords(t *testing.T) {
	c := newTestChecker(t)
	c.check(context.Background(), "wrong-password")
	if c.known.Load() != nil {
		t.Error("a wrong password was remembered")
	}
}

// With every slot busy, Basic auth gets 429 with Retry-After instead of
// waiting on the CPU, and the login form shows a 429 page.
func TestGate_BusyAnswers429(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	defer upstream.Close()
	g := newTestGate(t, upstream)
	fillSlots(g.password)

	req := httptest.NewRequest(http.MethodGet, "/", nil).WithContext(shortCtx(t))
	req.Header.Set("Authorization", basicAuthHeader("any", testPassword))
	rec := httptest.NewRecorder()
	g.mux().ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Errorf("Basic auth: status %d, Retry-After %q; want 429 with Retry-After", rec.Code, rec.Header().Get("Retry-After"))
	}

	form := url.Values{"password": {testPassword}, "return": {"/"}}
	req = httptest.NewRequest(http.MethodPost, gatePathPrefix+"login", strings.NewReader(form.Encode())).WithContext(shortCtx(t))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	g.mux().ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests || !strings.Contains(rec.Body.String(), "Too many login attempts") {
		t.Errorf("login form: status %d; want 429 with the busy message", rec.Code)
	}
	if len(rec.Result().Cookies()) != 0 {
		t.Error("login form set a cookie without checking the password")
	}
}
