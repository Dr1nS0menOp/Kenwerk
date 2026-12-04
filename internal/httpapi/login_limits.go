// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"context"
	"net/http"
	"strconv"
)

// The limits of logging in with a password, in a window of loginWindow (SEC-109). They count
// on each node in memory, and failed logins count in the database as well, so a restart
// forgets nothing and every node counts together (spec 110, D4).
const (
	loginTriesPerAddress = 50
	// loginTriesPerAccountAtAddress keeps a guesser at one address off an account. An account
	// alone is not the key: anyone could then lock a person out by guessing wrong on purpose
	// (spec 025).
	loginTriesPerAccountAtAddress = 10
	// loginTriesPerAccount stops guesses on one account from many addresses.
	loginTriesPerAccount = 100
)

// loginKeys are what a login with a password is counted by.
type loginKeys struct {
	address          string
	account          string
	accountAtAddress string
}

func newLoginKeys(email, ip string) loginKeys {
	account := "acc:" + identityKey(email)
	address := addressKey(ip)
	return loginKeys{address: address, account: account, accountAtAddress: account + "|" + address}
}

func (k loginKeys) all() []string { return []string{k.address, k.account, k.accountAtAddress} }

// loginMayTry counts a try against the limits of this node, then reads the failures that every
// node counted. It answers the request when it refuses, and otherwise gives the failures it read.
func (s *Server) loginMayTry(w http.ResponseWriter, r *http.Request, keys loginKeys) (map[string]int, bool) {
	// The node's own count goes first: it holds back a burst of tries that have not failed
	// yet, and a flood past it costs the database nothing.
	if !s.loginByIP.allow(keys.address) || !s.loginByAcc.allow(keys.accountAtAddress) || !s.loginByAllIPs.allow(keys.account) {
		refuseLogin(w)
		return nil, false
	}
	failures, err := s.deps.Identity.LoginFailures(r.Context(), keys.all())
	if err != nil {
		s.internalError(w, r, err)
		return nil, false
	}
	if failures[keys.address] >= loginTriesPerAddress || failures[keys.accountAtAddress] >= loginTriesPerAccountAtAddress ||
		failures[keys.account] >= loginTriesPerAccount {
		refuseLogin(w)
		return nil, false
	}
	return failures, true
}

// loginSucceeded gives back what a good login counted: its try at the address and on the
// account, and the run of failures of its account at its address.
func (s *Server) loginSucceeded(ctx context.Context, keys loginKeys, failures map[string]int) error {
	s.loginByIP.giveBack(keys.address)
	s.loginByAllIPs.giveBack(keys.account)
	s.loginByAcc.reset(keys.accountAtAddress)
	if failures[keys.accountAtAddress] == 0 {
		return nil
	}
	return s.deps.Identity.ForgetLoginFailures(ctx, keys.accountAtAddress)
}

func refuseLogin(w http.ResponseWriter) {
	w.Header().Set("Retry-After", strconv.Itoa(int(loginWindow.Seconds())))
	writeError(w, http.StatusTooManyRequests, "rate_limited", "Too many login attempts. Try again later.")
}
