package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// maxConcurrentChecks caps the bcrypt comparisons running at once. One takes
// about 0.7 s of the sidecar's 100m CPU limit at cost 10, so more in parallel
// would only queue on the CPU. Without a cap a flood of wrong passwords
// starves the proxy itself, which slows the app for logged-in users too.
const maxConcurrentChecks = 2

// checkSlotWait is how long a password check waits for a free slot before the
// gate answers 429. Long enough for a few logins arriving together.
const checkSlotWait = 2 * time.Second

// checkResult is the outcome of a password check.
type checkResult int

const (
	passwordWrong checkResult = iota
	passwordOK
	checkerBusy // no free slot: answer 429, the password wasn't checked
)

// passwordChecker verifies the gate password against its bcrypt hash.
//
// The gate has one valid password, so after a successful check it remembers
// that password as a keyed hash (HMAC with a random per-process key, so
// nothing that can be cracked offline is kept). A request with the remembered
// password then passes without bcrypt and without a slot. That keeps Basic
// auth clients, which send the password on every request, fast, and keeps
// them working while a flood of wrong passwords fills the slots. An attacker
// can't use that path without the password. The memory is per process: a new
// password restarts the pod with a new hash.
type passwordChecker struct {
	hash  []byte
	slots chan struct{}
	key   [32]byte
	known atomic.Pointer[[sha256.Size]byte]
}

func newPasswordChecker(hash string) *passwordChecker {
	c := &passwordChecker{hash: []byte(hash), slots: make(chan struct{}, maxConcurrentChecks)}
	if _, err := rand.Read(c.key[:]); err != nil {
		panic("authgate: read random key: " + err.Error())
	}
	return c
}

func (c *passwordChecker) mac(pass string) [sha256.Size]byte {
	m := hmac.New(sha256.New, c.key[:])
	m.Write([]byte(pass))
	var out [sha256.Size]byte
	copy(out[:], m.Sum(nil))
	return out
}

// check verifies pass. A remembered password passes at once. Otherwise the
// bcrypt comparison waits up to checkSlotWait for a free slot, and the result
// is checkerBusy when none frees up or ctx ends first.
func (c *passwordChecker) check(ctx context.Context, pass string) checkResult {
	sum := c.mac(pass)
	if known := c.known.Load(); known != nil && hmac.Equal(known[:], sum[:]) {
		return passwordOK
	}

	wait, cancel := context.WithTimeout(ctx, checkSlotWait)
	defer cancel()
	select {
	case c.slots <- struct{}{}:
	case <-wait.Done():
		return checkerBusy
	}
	ok := bcrypt.CompareHashAndPassword(c.hash, []byte(pass)) == nil
	<-c.slots

	if !ok {
		return passwordWrong
	}
	c.known.Store(&sum)
	return passwordOK
}
