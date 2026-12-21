// SPDX-License-Identifier: Apache-2.0

package nextcloud

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// Two nodes that find the access token out of date at the same moment spend the refresh token
// once: one takes the lease and calls Nextcloud, the other waits and reads the new pair. Both end
// with the same working token.
func TestTwoNodesRefreshingAtOnceSpendTheRefreshTokenOnce(t *testing.T) {
	w := newWorld(t)
	w.link(w.ann, "ann")
	w.expire(w.ann)
	nodes := []*Service{w.service(), w.service()}
	inside := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	w.stub.set(func(s *stubNextcloud) {
		s.onRefresh = func() {
			once.Do(func() { close(inside) })
			<-release
		}
	})
	got, errs := askAtOnce(w, nodes, func() {
		<-inside
		// Both nodes have asked by now, or are about to; give the second time to find the lease taken.
		time.Sleep(100 * time.Millisecond)
		close(release)
	})
	for i, err := range errs {
		if err != nil {
			t.Fatalf("node %d: %v", i, err)
		}
	}
	if w.stub.timesRefreshed() != 1 {
		t.Errorf("the refresh token was spent %d times", w.stub.timesRefreshed())
	}
	if got[0] != got[1] || got[0] == "" {
		t.Errorf("the nodes ended with different tokens")
	}
	if _, ok := w.stub.accesses[got[0]]; !ok {
		t.Error("the token the nodes ended with is not one Nextcloud gave")
	}
}

// askAtOnce has every node ask for Ann's access token at the same time, runs meanwhile while they
// wait, and answers what each got.
func askAtOnce(w *world, nodes []*Service, meanwhile func()) ([]string, []error) {
	got := make([]string, len(nodes))
	errs := make([]error, len(nodes))
	var wg sync.WaitGroup
	for i, node := range nodes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got[i], errs[i] = node.accessToken(w.ctx, w.ann)
		}()
	}
	meanwhile()
	wg.Wait()
	return got, errs
}

// While a node waits for Nextcloud to answer a refresh, it holds no lock on the row: another
// connection can lock it at once.
func TestNoRowLockIsHeldWhileNextcloudAnswersARefresh(t *testing.T) {
	w := newWorld(t)
	w.link(w.ann, "ann")
	w.expire(w.ann)
	var lockErr error
	w.stub.set(func(s *stubNextcloud) {
		s.onRefresh = func() {
			tx, err := w.pool.Pool.Begin(w.ctx)
			if err != nil {
				lockErr = err
				return
			}
			defer func() { _ = tx.Rollback(w.ctx) }()
			_, lockErr = tx.Exec(w.ctx, "SELECT 1 FROM tool_accounts WHERE user_id = $1 FOR UPDATE NOWAIT", w.ann)
		}
	})
	if _, err := w.svc.accessToken(w.ctx, w.ann); err != nil {
		t.Fatal(err)
	}
	if lockErr != nil {
		t.Errorf("the row was locked while Nextcloud answered: %v", lockErr)
	}
}

// A node that saw the token out of date, but comes after another node already refreshed it, takes
// no lease and spends nothing: it reads the new pair. Spending the old refresh token again would
// have made Nextcloud refuse it and asked the person to link again for nothing.
func TestANodeThatComesLateSpendsNothing(t *testing.T) {
	w := newWorld(t)
	w.link(w.ann, "ann")
	w.expire(w.ann)
	first, late := w.service(), w.service()
	token, err := first.accessToken(w.ctx, w.ann)
	if err != nil {
		t.Fatal(err)
	}
	// The late node goes straight to the refresh, as it would after its read of the stale row.
	again, err := late.refreshed(w.ctx, w.conn, w.ann)
	if err != nil {
		t.Fatal(err)
	}
	if again != token || w.stub.timesRefreshed() != 1 {
		t.Errorf("the late node refreshed again (%d refreshes)", w.stub.timesRefreshed())
	}
	if n := w.count("SELECT count(*) FROM tool_accounts WHERE needs_relink"); n != 0 {
		t.Error("the late node asked the person to link again")
	}
}

// A node whose lease ran out while Nextcloud answered, and which another node then took, writes
// nothing back: the pair and the lease of the other node stay as they are.
func TestANodeWhoseLeaseWasTakenOverWritesNothing(t *testing.T) {
	w := newWorld(t)
	w.link(w.ann, "ann")
	w.expire(w.ann)
	var before []byte
	if err := w.pool.Pool.QueryRow(w.ctx, "SELECT access_token_sealed FROM tool_accounts").Scan(&before); err != nil {
		t.Fatal(err)
	}
	w.stub.set(func(s *stubNextcloud) {
		s.onRefresh = func() {
			if _, err := w.pool.Pool.Exec(w.ctx,
				"UPDATE tool_accounts SET refreshing_until = now() + interval '1 hour'"); err != nil {
				t.Error(err)
			}
		}
	})
	if _, err := w.svc.accessToken(w.ctx, w.ann); !errors.Is(err, errMoment) {
		t.Errorf("a node without its lease answered %v", err)
	}
	var after []byte
	var held bool
	if err := w.pool.Pool.QueryRow(w.ctx, `SELECT access_token_sealed, refreshing_until > now() + interval '50 minutes'
		FROM tool_accounts`).Scan(&after, &held); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) || !held {
		t.Error("a node wrote its pair over the lease of another node")
	}
}

// When Nextcloud refuses the refresh token, for example after the person removed the access there,
// the tokens go, the person is asked to link again, and nothing retries: the next request answers
// at once without asking Nextcloud.
func TestARevokedRefreshTokenAsksToLinkAgain(t *testing.T) {
	w := newWorld(t)
	w.link(w.ann, "ann")
	w.expire(w.ann)
	w.stub.set(func(s *stubNextcloud) { s.refuseRefresh = true })
	if _, err := w.svc.accessToken(w.ctx, w.ann); !errors.Is(err, errRelink) {
		t.Fatalf("a refused refresh answered %v", err)
	}
	if n := w.count(`SELECT count(*) FROM tool_accounts WHERE needs_relink AND access_token_sealed IS NULL
		AND refresh_token_sealed IS NULL AND refreshing_until IS NULL`); n != 1 {
		t.Error("the account was not marked to link again, without its tokens")
	}
	if len(w.audited(ActionRelinkNeeded)) != 1 {
		t.Error("the refusal was not audited")
	}
	if _, err := w.svc.accessToken(w.ctx, w.ann); !errors.Is(err, errRelink) {
		t.Errorf("the next request answered %v", err)
	}
	if w.stub.timesRefreshed() != 1 {
		t.Errorf("Nextcloud was asked %d times", w.stub.timesRefreshed())
	}
	mine, _ := w.svc.Mine(w.ctx, w.caller(w.ann))
	if !mine[0].Account.NeedsRelink {
		t.Error("Connected tools does not ask to link again")
	}
	w.link(w.ann, "ann")
	if _, err := w.svc.accessToken(w.ctx, w.ann); err != nil {
		t.Errorf("linking again did not mend the account: %v", err)
	}
}

// A Nextcloud that does not answer, or answers with an error, is not a refusal: the person is not
// asked to link again, the lease ends at once, and the next request tries again.
func TestAnUnreachableNextcloudDoesNotAskToLinkAgain(t *testing.T) {
	w := newWorld(t)
	w.link(w.ann, "ann")
	w.expire(w.ann)
	w.stub.set(func(s *stubNextcloud) { s.failRefresh = true })
	if _, err := w.svc.accessToken(w.ctx, w.ann); !errors.Is(err, errMoment) {
		t.Fatalf("a failed refresh answered %v", err)
	}
	if n := w.count("SELECT count(*) FROM tool_accounts WHERE NOT needs_relink AND refreshing_until IS NULL"); n != 1 {
		t.Error("a failed refresh left a lease or asked to link again")
	}
	w.stub.set(func(s *stubNextcloud) { s.failRefresh = false })
	if _, err := w.svc.accessToken(w.ctx, w.ann); err != nil {
		t.Errorf("the next request did not try again: %v", err)
	}
}

// Unlinking while Nextcloud answers a refresh is not undone: the new pair is not written back.
func TestAnUnlinkDuringARefreshIsNotUndone(t *testing.T) {
	w := newWorld(t)
	w.link(w.ann, "ann")
	w.expire(w.ann)
	w.stub.set(func(s *stubNextcloud) {
		s.onRefresh = func() {
			if err := w.svc.Unlink(w.ctx, w.caller(w.ann)); err != nil {
				t.Error(err)
			}
		}
	})
	if _, err := w.svc.accessToken(w.ctx, w.ann); !errors.Is(err, errNotLinked) {
		t.Errorf("the refresh answered %v", err)
	}
	if n := w.count("SELECT count(*) FROM tool_accounts"); n != 0 {
		t.Error("the refresh wrote the account back")
	}
}

// A lease another node took and never ended, because it died, holds others back until it runs
// out, and no longer.
func TestTheLeaseOfANodeThatDiedRunsOut(t *testing.T) {
	w := newWorld(t)
	w.link(w.ann, "ann")
	w.expire(w.ann)
	if _, err := w.pool.Pool.Exec(w.ctx, "UPDATE tool_accounts SET refreshing_until = now() + interval '30 seconds'"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.accessToken(w.ctx, w.ann); !errors.Is(err, errMoment) {
		t.Fatalf("a held lease answered %v", err)
	}
	if w.stub.timesRefreshed() != 0 {
		t.Error("a node refreshed under another node's lease")
	}
	if _, err := w.pool.Pool.Exec(w.ctx, "UPDATE tool_accounts SET refreshing_until = now() - interval '1 second'"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.accessToken(w.ctx, w.ann); err != nil {
		t.Errorf("a lease that ran out still held: %v", err)
	}
}

// A token that still lasts is used as it is, and the use is noted.
func TestAFreshTokenIsUsedWithoutAskingNextcloud(t *testing.T) {
	w := newWorld(t)
	w.link(w.ann, "ann")
	if _, err := w.svc.accessToken(w.ctx, w.ann); err != nil {
		t.Fatal(err)
	}
	if w.stub.timesRefreshed() != 0 {
		t.Error("a fresh token was refreshed")
	}
	if n := w.count("SELECT count(*) FROM tool_accounts WHERE last_used_at IS NOT NULL"); n != 1 {
		t.Error("the use was not noted")
	}
	if _, err := w.svc.accessToken(w.ctx, w.admin); !errors.Is(err, errNotLinked) {
		t.Errorf("someone without an account got %v", err)
	}
}

// What Nextcloud said when it refused is never logged: its answer can name the token.
func TestARefusalOfARefreshLeavesNoTokenInTheLog(t *testing.T) {
	w := newWorld(t)
	w.link(w.ann, "ann")
	w.expire(w.ann)
	var spent []string
	for token := range w.stub.refreshes {
		spent = append(spent, token)
	}
	w.stub.set(func(s *stubNextcloud) { s.refuseRefresh = true })
	_, err := w.svc.accessToken(w.ctx, w.ann)
	w.mustNotContain("the log", w.logs.String(), spent...)
	w.mustNotContain("the error", err.Error(), spent...)
	if strings.Contains(w.logs.String(), w.stub.clientSecret) {
		t.Error("the log holds the client secret")
	}
}

// A request that ends while Nextcloud answers a refresh does not lose the new pair: the old refresh
// token is spent by then, so the pair is stored for the next request, which asks Nextcloud nothing.
func TestARequestThatEndsDuringARefreshStillStoresTheNewPair(t *testing.T) {
	w := newWorld(t)
	w.link(w.ann, "ann")
	w.expire(w.ann)
	ctx, cancel := context.WithCancel(w.ctx)
	defer cancel()
	w.stub.set(func(s *stubNextcloud) { s.onRefresh = cancel })
	_, _ = w.svc.accessToken(ctx, w.ann)
	w.stub.set(func(s *stubNextcloud) { s.onRefresh = nil })
	if _, err := w.svc.accessToken(w.ctx, w.ann); err != nil {
		t.Fatalf("the next request answered %v", err)
	}
	if w.stub.timesRefreshed() != 1 {
		t.Errorf("Nextcloud was asked %d times: the pair of the ended request was lost", w.stub.timesRefreshed())
	}
}

// A person the connection no longer lets link is refused the account they linked before (deny by
// default), and Connected tools shows it only as one they may not link, so they can unlink it.
func TestAPersonNoLongerLetInCannotUseTheirAccount(t *testing.T) {
	w := newWorld(t)
	w.link(w.ann, "ann")
	w.letInOnlyAGroup()
	if _, err := w.svc.accessToken(w.ctx, w.ann); !isForbidden(err) || !hasCode(err, "may_not_link") {
		t.Errorf("a person outside the chosen groups got %v", err)
	}
	mine, err := w.svc.Mine(w.ctx, w.caller(w.ann))
	if err != nil || len(mine) != 1 || mine[0].MayLink || mine[0].Account == nil {
		t.Fatalf("Connected tools shows %+v: %v", mine, err)
	}
}

// A person no longer let in can still unlink their account, which deletes the tokens; the tool is
// then gone from their Connected tools.
func TestAPersonNoLongerLetInCanUnlinkTheirAccount(t *testing.T) {
	w := newWorld(t)
	w.link(w.ann, "ann")
	w.letInOnlyAGroup()
	if err := w.svc.Unlink(w.ctx, w.caller(w.ann)); err != nil {
		t.Fatalf("a person no longer let in could not unlink: %v", err)
	}
	if n := w.count("SELECT count(*) FROM tool_accounts WHERE user_id = $1", w.ann); n != 0 {
		t.Errorf("unlinking left %d account(s)", n)
	}
	if mine, err := w.svc.Mine(w.ctx, w.caller(w.ann)); err != nil || len(mine) != 0 {
		t.Errorf("after unlinking, Connected tools shows %+v: %v", mine, err)
	}
}

// letInOnlyAGroup lets only the members of a new, empty group link, so Ann is no longer let in.
func (w *world) letInOnlyAGroup() {
	w.t.Helper()
	group, err := w.people.CreateGroup(w.ctx, w.caller(w.admin), identity.NewGroup{Name: "Files people"})
	if err != nil {
		w.t.Fatal(err)
	}
	ch := w.change()
	ch.ClientSecret.Action, ch.ClientSecret.Value = "keep", ""
	ch.LinkWho, ch.LinkGroups = LinkChosenGroups, []uuid.UUID{group.ID}
	if _, err := w.svc.Change(w.ctx, w.caller(w.admin), w.conn.ID, ch); err != nil {
		w.t.Fatal(err)
	}
}

// Nextcloud always answers a refresh with a new refresh token. An answer that hands back the one it
// was sent is not trusted: nothing is stored, and the person is not asked to link again.
func TestARefreshThatKeepsTheOldRefreshTokenStoresNothing(t *testing.T) {
	w := newWorld(t)
	w.link(w.ann, "ann")
	w.expire(w.ann)
	before := w.sealedPair()
	w.stub.set(func(s *stubNextcloud) { s.sameRefresh = true })
	if _, err := w.svc.accessToken(w.ctx, w.ann); !errors.Is(err, errMoment) {
		t.Fatalf("the refresh answered %v", err)
	}
	if after := w.sealedPair(); !bytes.Equal(before, after) {
		t.Error("a pair with the old refresh token was stored")
	}
	if n := w.count("SELECT count(*) FROM tool_accounts WHERE NOT needs_relink AND refreshing_until IS NULL"); n != 1 {
		t.Error("the answer left a lease or asked to link again")
	}
}

// Linking again while Nextcloud answers a refresh is not undone: the pair of the new link stays.
func TestALinkDuringARefreshIsNotOverwritten(t *testing.T) {
	w := newWorld(t)
	w.link(w.ann, "ann")
	w.expire(w.ann)
	var linked []byte
	w.stub.set(func(s *stubNextcloud) {
		s.onRefresh = func() {
			w.stub.set(func(s *stubNextcloud) { s.onRefresh = nil })
			w.link(w.ann, "ann")
			linked = w.sealedPair()
		}
	})
	if _, err := w.svc.accessToken(w.ctx, w.ann); !errors.Is(err, errMoment) {
		t.Errorf("the refresh answered %v", err)
	}
	if !bytes.Equal(linked, w.sealedPair()) {
		t.Error("the refresh wrote over the pair of the new link")
	}
}

// A node that lost its lease while Nextcloud answered changes nothing, whatever the answer: a refusal
// does not ask the person to link again, and a failure does not end the other node's lease.
func TestANodeWithoutItsLeaseLeavesTheAccountAsItIs(t *testing.T) {
	answers := map[string]func(*stubNextcloud){
		"refused": func(s *stubNextcloud) { s.refuseRefresh = true },
		"failed":  func(s *stubNextcloud) { s.failRefresh = true },
	}
	for what, answer := range answers {
		t.Run(what, func(t *testing.T) {
			w := newWorld(t)
			w.link(w.ann, "ann")
			w.expire(w.ann)
			before := w.sealedPair()
			w.stub.set(func(s *stubNextcloud) {
				answer(s)
				s.onRefresh = func() {
					if _, err := w.pool.Pool.Exec(w.ctx, "UPDATE tool_accounts SET refreshing_until = now() + interval '1 hour'"); err != nil {
						t.Error(err)
					}
				}
			})
			if _, err := w.svc.accessToken(w.ctx, w.ann); !errors.Is(err, errMoment) {
				t.Errorf("the refresh answered %v", err)
			}
			if n := w.count(`SELECT count(*) FROM tool_accounts WHERE NOT needs_relink
				AND refreshing_until > now() + interval '50 minutes'`); n != 1 || !bytes.Equal(before, w.sealedPair()) {
				t.Error("a node without its lease changed the account")
			}
			if len(w.audited(ActionRelinkNeeded)) != 0 {
				t.Error("a node without its lease audited a need to link again")
			}
		})
	}
}

// hasCode says whether err is an error of this application with the given code.
func hasCode(err error, code string) bool {
	e, ok := apperr.As(err)
	return ok && e.Code == code
}

// One node runs at most four refreshes at once.
func TestANodeRunsAtMostFourRefreshesAtOnce(t *testing.T) {
	w := newWorld(t)
	people := w.linkedPeople(maxRefreshesPerNode + 1)
	var mu sync.Mutex
	inside, most := 0, 0
	release := make(chan struct{})
	w.stub.set(func(s *stubNextcloud) {
		s.onRefresh = func() {
			mu.Lock()
			inside++
			most = max(most, inside)
			mu.Unlock()
			<-release
			mu.Lock()
			inside--
			mu.Unlock()
		}
	})
	errs := w.askEach(people, func() {
		// Wait until four are inside, then give a fifth time to come in if it could.
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			mu.Lock()
			full := inside >= maxRefreshesPerNode
			mu.Unlock()
			if full {
				break
			}
		}
		time.Sleep(300 * time.Millisecond)
		close(release)
	})
	for i, err := range errs {
		if err != nil {
			t.Errorf("person %d: %v", i, err)
		}
	}
	if most != maxRefreshesPerNode {
		t.Errorf("%d refreshes ran at once", most)
	}
}

// Requests waiting for another node's refresh hold no slot of their node: a refresh for someone
// else goes ahead at once.
func TestWaitingForAnotherNodeHoldsNoSlot(t *testing.T) {
	w := newWorld(t)
	people := w.linkedPeople(maxRefreshesPerNode + 1)
	waiting, other := people[:maxRefreshesPerNode], people[maxRefreshesPerNode]
	if _, err := w.pool.Pool.Exec(w.ctx, "UPDATE tool_accounts SET refreshing_until = now() + interval '1 hour' WHERE user_id <> $1",
		other); err != nil {
		t.Fatal(err)
	}
	w.svc.waitFor = 5 * time.Second
	errs := w.askEach(waiting, func() {
		time.Sleep(200 * time.Millisecond)
		start := time.Now()
		if _, err := w.svc.accessToken(w.ctx, other); err != nil {
			t.Error(err)
		}
		if took := time.Since(start); took > 2*time.Second {
			t.Errorf("the refresh waited %s for the slots of waiting requests", took)
		}
	})
	for i, err := range errs {
		if !errors.Is(err, errMoment) {
			t.Errorf("waiting request %d answered %v", i, err)
		}
	}
}

// linkedPeople makes n members with a linked account whose access token is out of date.
func (w *world) linkedPeople(n int) []uuid.UUID {
	w.t.Helper()
	people := make([]uuid.UUID, n)
	for i := range people {
		name := fmt.Sprintf("member%d", i)
		people[i] = w.person(name+"@example.com", identity.TypeMember)
		w.link(people[i], name)
		w.expire(people[i])
	}
	return people
}

// askEach has every person ask the main node for their access token at once, runs meanwhile while
// they wait, and answers what each got.
func (w *world) askEach(people []uuid.UUID, meanwhile func()) []error {
	errs := make([]error, len(people))
	var wg sync.WaitGroup
	for i, person := range people {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = w.svc.accessToken(w.ctx, person)
		}()
	}
	meanwhile()
	wg.Wait()
	return errs
}

// sealedPair is Ann's stored pair, sealed, to compare.
func (w *world) sealedPair() []byte {
	w.t.Helper()
	var access, refreshToken []byte
	if err := w.pool.Pool.QueryRow(w.ctx, "SELECT access_token_sealed, refresh_token_sealed FROM tool_accounts WHERE user_id = $1",
		w.ann).Scan(&access, &refreshToken); err != nil {
		w.t.Fatal(err)
	}
	return append(access, refreshToken...)
}
