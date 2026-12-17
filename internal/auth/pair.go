package auth

// Pairing a phone (plan PR 36): someone signed in on a computer asks for a 6-digit code, and typing
// it on the phone's sign-in page signs the phone in as them, so nobody types a password on a phone.
// A code works once and only for PairTTL. Guesses are counted per address like a password's, and
// after MaxPairMisses wrong codes while any are waiting, every waiting code stops working, so a
// million codes can't be walked through from many addresses either.

import (
	"crypto/rand"
	"crypto/subtle"
	"fmt"
	"math/big"
	"time"
)

const (
	// PairTTL is how long a pairing code works.
	PairTTL = 2 * time.Minute
	// MaxPairMisses is how many wrong codes void the waiting ones.
	MaxPairMisses = 20
	maxPairCodes  = 8
)

type pairCode struct {
	code, account string
	until         time.Time
}

type pairing struct {
	codes  []pairCode
	misses int
}

func (p *pairing) prune(now time.Time) {
	live := p.codes[:0]
	for _, c := range p.codes {
		if now.Before(c.until) {
			live = append(live, c)
		}
	}
	p.codes = live
	if len(p.codes) == 0 {
		p.misses = 0
	}
}

// PairCode is a new code that signs a phone in as accountID ("" for the shared password), and
// until when it works. Making one forgets the oldest past maxPairCodes.
func (a *Auth) PairCode(accountID string, now time.Time) (string, time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	p := &a.pairing
	p.prune(now)
	var code string
	for {
		n, _ := rand.Int(rand.Reader, big.NewInt(1_000_000))
		code = fmt.Sprintf("%06d", n.Int64())
		taken := false
		for _, c := range p.codes {
			taken = taken || c.code == code
		}
		if !taken {
			break
		}
	}
	if len(p.codes) >= maxPairCodes {
		p.codes = p.codes[1:]
	}
	until := now.Add(PairTTL)
	p.codes = append(p.codes, pairCode{code: code, account: accountID, until: until})
	return code, until
}

// UsePairCode uses up a code: the account it signs in as, and true, the first time it's given in time.
func (a *Auth) UsePairCode(code string, now time.Time) (string, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	p := &a.pairing
	p.prune(now)
	if len(code) == 6 {
		for i, c := range p.codes {
			if subtle.ConstantTimeCompare([]byte(c.code), []byte(code)) == 1 {
				p.codes = append(p.codes[:i], p.codes[i+1:]...)
				return c.account, true
			}
		}
	}
	if len(p.codes) > 0 {
		if p.misses++; p.misses >= MaxPairMisses {
			p.codes, p.misses = nil, 0
		}
	}
	return "", false
}
