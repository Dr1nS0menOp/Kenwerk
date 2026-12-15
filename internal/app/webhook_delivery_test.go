// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/metrics"
)

// slowReceiver answers 200 after a pause, as a receiver across a network does, and notes when
// each delivery came.
type slowReceiver struct {
	*httptest.Server
	pause    time.Duration
	received atomic.Int64
	mu       sync.Mutex
	first    time.Time
}

func newSlowReceiver(t *testing.T, pause time.Duration) *slowReceiver {
	t.Helper()
	r := &slowReceiver{pause: pause}
	r.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(r.pause)
		r.mu.Lock()
		if r.first.IsZero() {
			r.first = time.Now()
		}
		r.mu.Unlock()
		r.received.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(r.Close)
	return r
}

func (r *slowReceiver) firstAt() time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.first
}

// endpoint makes an endpoint of the space for page.labelled at address, and gives its id.
func (u *user) endpoint(space, address string) string {
	u.e.t.Helper()
	made := u.ok("POST", "/api/v1/spaces/"+space+"/webhooks", map[string]any{"address": address, "events": []string{"page.labelled"}})
	return made["webhook"].(map[string]any)["id"].(string)
}

// waitingDeliveries puts n deliveries about page on the endpoint, due since a minute.
func (e *env) waitingDeliveries(endpoint, page, space string, n int) {
	e.t.Helper()
	e.sql(`INSERT INTO webhook_deliveries (id, endpoint_id, event_id, event_type, event_time, page_id, space_id, state, next_attempt)
		SELECT gen_random_uuid(), $1, gen_random_uuid(), 'page.labelled', now(), $2, $3, 'waiting', now() - interval '1 minute'
		FROM generate_series(1, $4)`, endpoint, page, space, n)
}

// The load budget of delivery (spec 015, H10): one endpoint that takes every event at the model's
// 5 a second, with four times that as room. A receiver that takes 50 ms gets 400 deliveries in one
// run of the task, at 20 a second or more.
func TestDeliveryKeepsPaceWithFourTimesTheModelOnOneEndpoint(t *testing.T) {
	e, owner, space, page, _ := hookTeam(t)
	r := newSlowReceiver(t, 50*time.Millisecond)
	id := owner.endpoint(space, r.URL)
	const n = 400
	e.waitingDeliveries(id, page, space, n)
	start := time.Now()
	if err := e.app.Webhooks().DeliverDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	took := time.Since(start)
	if got := r.received.Load(); got != n {
		t.Fatalf("%d of %d deliveries arrived in one run", got, n)
	}
	if rate := float64(n) / took.Seconds(); rate < 20 {
		t.Fatalf("%d deliveries took %s: %.1f a second, under 20", n, took, rate)
	}
	if left := e.count("SELECT count(*) FROM webhook_deliveries WHERE state = 'waiting'"); left != 0 {
		t.Fatalf("%d deliveries still wait", left)
	}
}

// One run of delivery ends within its time, and an endpoint with a long backlog does not hold
// up another: each gets its share in every round.
func TestAnEndpointWithABacklogDoesNotHoldUpAnother(t *testing.T) {
	e, owner, space, page, _ := hookTeam(t)
	backlogged, other := newSlowReceiver(t, 100*time.Millisecond), newSlowReceiver(t, 0)
	busy, quiet := owner.endpoint(space, backlogged.URL), owner.endpoint(space, other.URL)
	e.waitingDeliveries(busy, page, space, 1000)
	e.waitingDeliveries(quiet, page, space, 1)
	e.app.Webhooks().SetDeliveryTiming(2*time.Second, 500*time.Millisecond)
	start := time.Now()
	if err := e.app.Webhooks().DeliverDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 4*time.Second {
		t.Fatalf("a run with a budget of 2 s took %s", took)
	}
	if other.received.Load() != 1 {
		t.Fatal("the quiet endpoint got nothing while the other had a backlog")
	}
	if waited := other.firstAt().Sub(start); waited > time.Second {
		t.Fatalf("the quiet endpoint waited %s behind the backlog", waited)
	}
	if e.count("SELECT count(*) FROM webhook_deliveries WHERE state = 'waiting'") == 0 {
		t.Fatal("the backlog went in one run, so the budget was not tested")
	}
}

// A delivery that cannot be sent for a reason of this side, here a secret that does not open, is
// reported and left for the next run, and the others are delivered all the same.
func TestADeliveryThatCannotBeSentDoesNotStopTheOthers(t *testing.T) {
	e, owner, space, page, _ := hookTeam(t)
	broken, fine := newSlowReceiver(t, 0), newSlowReceiver(t, 0)
	bad, good := owner.endpoint(space, broken.URL), owner.endpoint(space, fine.URL)
	e.sql("UPDATE webhook_endpoints SET secret = 'not sealed' WHERE id = $1", bad)
	e.waitingDeliveries(bad, page, space, 3)
	e.waitingDeliveries(good, page, space, 3)
	e.app.Webhooks().SetDeliveryTiming(3*time.Second, 500*time.Millisecond)
	start := time.Now()
	if err := e.app.Webhooks().DeliverDue(context.Background()); err == nil {
		t.Fatal("deliveries that could not be sent were not reported")
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("the run tried the same deliveries again for %s", took)
	}
	if fine.received.Load() != 3 || broken.received.Load() != 0 {
		t.Fatalf("delivered %d and %d", fine.received.Load(), broken.received.Load())
	}
	if e.count("SELECT count(*) FROM webhook_deliveries WHERE endpoint_id = $1 AND state = 'waiting' AND attempts = 0", bad) != 3 {
		t.Fatal("the deliveries that could not be sent are not left for the next run")
	}
}

// Deliveries that fail side by side switch an endpoint off once: one audit event and one notice.
func TestFailuresSideBySideSwitchAnEndpointOffOnce(t *testing.T) {
	e, owner, space, page, r := hookTeam(t)
	r.status = 500
	id := owner.endpoint(space, r.URL)
	e.sql("UPDATE webhook_endpoints SET failures = 45, failing_since = now() - interval '2 hours' WHERE id = $1", id)
	e.waitingDeliveries(id, page, space, 20)
	if err := e.app.Webhooks().DeliverDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	if owner.ok("GET", "/api/v1/webhooks/"+id, nil)["enabled"] != false {
		t.Fatal("the endpoint stayed on")
	}
	if n := e.auditActions("webhook.switched_off"); n != 1 {
		t.Fatalf("switched off %d times", n)
	}
}

// A receiver that is down for a few minutes, however many deliveries fail meanwhile, does not
// get its endpoint switched off: the failures must span an hour.
func TestAShortOutageOfAReceiverLeavesItsEndpointOn(t *testing.T) {
	e, owner, space, page, r := hookTeam(t)
	r.status = 503
	id := owner.endpoint(space, r.URL)
	e.sql("UPDATE webhook_endpoints SET failures = 45, failing_since = now() - interval '5 minutes' WHERE id = $1", id)
	e.waitingDeliveries(id, page, space, 20)
	if err := e.app.Webhooks().DeliverDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	if owner.ok("GET", "/api/v1/webhooks/"+id, nil)["enabled"] != true {
		t.Fatal("a few minutes of failures switched the endpoint off")
	}
}

// One delivery that used every attempt, a day of them, switches off an endpoint that has failed
// without a success for longer than the span, whatever the count of failures.
func TestADeliveryThatUsedEveryAttemptSwitchesItsEndpointOff(t *testing.T) {
	e, owner, space, page, r := hookTeam(t)
	r.status = 503
	id := owner.endpoint(space, r.URL)
	e.sql("UPDATE webhook_endpoints SET failures = 3, failing_since = now() - interval '2 hours' WHERE id = $1", id)
	e.sql(`INSERT INTO webhook_deliveries (id, endpoint_id, event_id, event_type, event_time, page_id, space_id, state, next_attempt, attempts)
		VALUES (gen_random_uuid(), $1, gen_random_uuid(), 'page.labelled', now(), $2, $3, 'waiting', now() - interval '1 minute', 4)`, id, page, space)
	if err := e.app.Webhooks().DeliverDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	if owner.ok("GET", "/api/v1/webhooks/"+id, nil)["enabled"] != false {
		t.Fatal("the endpoint stayed on after a delivery failed for a day")
	}
}

// One delivery that the receiver never takes uses its last attempt on an endpoint that takes the
// others: the endpoint stays on, so the events after it are still queued for it.
func TestADeliveryThatUsedEveryAttemptLeavesAnEndpointThatTakesOthersOn(t *testing.T) {
	e, owner, space, page, r := hookTeam(t)
	r.status = 503
	id := owner.endpoint(space, r.URL)
	e.sql(`INSERT INTO webhook_deliveries (id, endpoint_id, event_id, event_type, event_time, page_id, space_id, state, next_attempt, attempts)
		VALUES (gen_random_uuid(), $1, gen_random_uuid(), 'page.labelled', now(), $2, $3, 'waiting', now() - interval '1 minute', 4)`, id, page, space)
	if err := e.app.Webhooks().DeliverDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	if owner.ok("GET", "/api/v1/webhooks/"+id, nil)["enabled"] != true {
		t.Fatal("one delivery the receiver never took switched off an endpoint that takes the others")
	}
	if n := e.count("SELECT count(*) FROM webhook_deliveries WHERE endpoint_id = $1 AND state = 'failed'", id); n != 1 {
		t.Fatalf("%d deliveries failed, want the one that used every attempt", n)
	}
}

// An endpoint that was switched off keeps its deliveries waiting instead of dropping them, and
// they leave once it is on again. They are no lag while it is off.
func TestAnEndpointSwitchedOffKeepsItsDeliveriesWaiting(t *testing.T) {
	e, owner, space, page, r := hookTeam(t)
	r.status = 500
	id := owner.endpoint(space, r.URL)
	e.sql("UPDATE webhook_endpoints SET failures = 49, failing_since = now() - interval '2 hours' WHERE id = $1", id)
	e.waitingDeliveries(id, page, space, 10)
	if err := e.app.Webhooks().DeliverDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	if owner.ok("GET", "/api/v1/webhooks/"+id, nil)["enabled"] != false {
		t.Fatal("the endpoint stayed on")
	}
	if n := e.count("SELECT count(*) FROM webhook_deliveries WHERE endpoint_id = $1 AND state = 'dropped'", id); n != 0 {
		t.Fatalf("%d deliveries were dropped when the endpoint went off", n)
	}
	if lag, due := webhookGauges(t, e); lag != 0 || due != 0 {
		t.Fatalf("the deliveries of an endpoint that is off count as lag %v and %v due", lag, due)
	}
	r.status = 200
	owner.ok("PATCH", "/api/v1/webhooks/"+id, map[string]any{"address": r.URL, "events": []string{"page.labelled"}, "enabled": true})
	e.sql("UPDATE webhook_deliveries SET next_attempt = now() WHERE endpoint_id = $1 AND state = 'waiting'", id)
	if err := e.app.Webhooks().DeliverDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := e.count("SELECT count(*) FROM webhook_deliveries WHERE endpoint_id = $1 AND state = 'delivered'", id); n != 10 {
		t.Fatalf("%d of 10 deliveries left once the endpoint was on again", n)
	}
}

// A delivery cut off because its run ended, as at a stop of the worker, is no failure of the
// receiver: it is not counted against the endpoint and waits as it was.
func TestADeliveryCutOffByItsRunIsNoFailureOfTheReceiver(t *testing.T) {
	e, owner, space, page, _ := hookTeam(t)
	ctx, stop := context.WithCancel(context.Background())
	receiving := make(chan struct{}, 1)
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The body is read first: only then does the server notice that the caller hung up.
		_, _ = io.Copy(io.Discard, r.Body)
		receiving <- struct{}{}
		<-r.Context().Done()
	}))
	t.Cleanup(slow.Close)
	id := owner.endpoint(space, slow.URL)
	e.waitingDeliveries(id, page, space, 1)
	go func() { <-receiving; stop() }()
	_ = e.app.Webhooks().DeliverDue(ctx)
	if n := e.count("SELECT failures FROM webhook_endpoints WHERE id = $1", id); n != 0 {
		t.Fatalf("the cut-off counted as %d failures of the receiver", n)
	}
	if n := e.count("SELECT count(*) FROM webhook_deliveries WHERE endpoint_id = $1 AND state = 'waiting' AND attempts = 0", id); n != 1 {
		t.Fatal("the cut-off delivery does not wait as it was")
	}
}

// A delivery the receiver took is stored as delivered, also when its run ends right after the
// answer, so it is not sent again.
func TestADeliveryTakenJustBeforeItsRunEndsIsStoredAsDelivered(t *testing.T) {
	e, owner, space, page, _ := hookTeam(t)
	ctx, stop := context.WithCancel(context.Background())
	quick := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		// The run ends while the answer is stored, which the trigger below makes take a second.
		time.AfterFunc(200*time.Millisecond, stop)
	}))
	t.Cleanup(quick.Close)
	e.sql(`CREATE FUNCTION slow_delivered() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN IF NEW.state = 'delivered' THEN PERFORM pg_sleep(1); END IF; RETURN NEW; END $$`)
	e.sql("CREATE TRIGGER slow_delivered BEFORE UPDATE ON webhook_deliveries FOR EACH ROW EXECUTE FUNCTION slow_delivered()")
	id := owner.endpoint(space, quick.URL)
	e.waitingDeliveries(id, page, space, 1)
	_ = e.app.Webhooks().DeliverDue(ctx)
	if n := e.count("SELECT count(*) FROM webhook_deliveries WHERE endpoint_id = $1 AND state = 'delivered'", id); n != 1 {
		t.Fatal("a delivery the receiver took was not stored as delivered")
	}
}

// Two endpoints whose receivers hang take no more than their share of the node's deliveries at
// once, so a third endpoint is served at once, and the run ends within its time and one call.
func TestEndpointsThatHangDoNotStarveAnother(t *testing.T) {
	e, owner, space, page, _ := hookTeam(t)
	hanging := []*slowReceiver{newSlowReceiver(t, 3*time.Second), newSlowReceiver(t, 3*time.Second)}
	quick := newSlowReceiver(t, 0)
	for _, r := range hanging {
		e.waitingDeliveries(owner.endpoint(space, r.URL), page, space, 8)
	}
	e.waitingDeliveries(owner.endpoint(space, quick.URL), page, space, 1)
	e.app.Webhooks().SetDeliveryTiming(2*time.Second, 500*time.Millisecond)
	start := time.Now()
	if err := e.app.Webhooks().DeliverDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 2*time.Second+3*time.Second+time.Second {
		t.Fatalf("a run with a budget of 2 s and calls of 3 s took %s", took)
	}
	if quick.received.Load() != 1 {
		t.Fatal("the quick endpoint got nothing")
	}
	if waited := quick.firstAt().Sub(start); waited > time.Second {
		t.Fatalf("the quick endpoint waited %s behind endpoints that hang", waited)
	}
}

// As many endpoints that hang as the node has room for, each with an older backlog, do not keep
// another from its turn: an endpoint that has not had a turn in a run goes before those that had.
func TestEndpointsThatHangTakeTurnsWithAnotherThatWaits(t *testing.T) {
	e, owner, space, page, _ := hookTeam(t)
	room := min(max(int(e.app.Pool().Config().MaxConns)/4, 1), 16)
	for range room {
		r := newSlowReceiver(t, 3*time.Second)
		e.waitingDeliveries(owner.endpoint(space, r.URL), page, space, 8)
	}
	quick := newSlowReceiver(t, 0)
	e.sql("UPDATE webhook_deliveries SET next_attempt = now() - interval '2 minutes'")
	e.waitingDeliveries(owner.endpoint(space, quick.URL), page, space, 1)
	e.app.Webhooks().SetDeliveryTiming(5*time.Second, 500*time.Millisecond)
	start := time.Now()
	if err := e.app.Webhooks().DeliverDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 5*time.Second+3*time.Second+time.Second {
		t.Fatalf("a run with a budget of 5 s and calls of 3 s took %s", took)
	}
	if quick.received.Load() != 1 {
		t.Fatalf("the endpoint that waited got nothing behind %d that hang", room)
	}
}

// An endpoint whose receiver hangs falls behind on its own: one beside it that answers in 50 ms
// keeps sending at its own pace while the hung calls wait, not one batch per hung call.
func TestAHealthyEndpointKeepsItsPaceBesideOneThatHangs(t *testing.T) {
	e, owner, space, page, _ := hookTeam(t)
	hung := newSlowReceiver(t, 4*time.Second)
	e.waitingDeliveries(owner.endpoint(space, hung.URL), page, space, 50)
	healthy := newSlowReceiver(t, 50*time.Millisecond)
	e.sql("UPDATE webhook_deliveries SET next_attempt = now() - interval '2 minutes'")
	e.waitingDeliveries(owner.endpoint(space, healthy.URL), page, space, 400)
	e.app.Webhooks().SetDeliveryTiming(4*time.Second, 500*time.Millisecond)
	start := time.Now()
	if err := e.app.Webhooks().DeliverDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 4*time.Second+4*time.Second+time.Second {
		t.Fatalf("a run with a budget of 4 s and calls of 4 s took %s", took)
	}
	if got := healthy.received.Load(); got < 40 {
		t.Fatalf("the healthy endpoint got %d deliveries in 4 s beside one that hangs", got)
	}
}

// The work of delivery, its reads included, stays within the share of the pool it is given, so
// many endpoints with a delivery due leave the rest of the pool to people.
func TestDeliveryStaysWithinItsShareOfThePool(t *testing.T) {
	e, owner, space, page, _ := hookTeam(t)
	r := newSlowReceiver(t, 20*time.Millisecond)
	for range 40 {
		e.waitingDeliveries(owner.endpoint(space, r.URL), page, space, 1)
	}
	pool := e.app.Pool()
	share := int32(max(pool.Config().MaxConns/4, 1))
	var most atomic.Int32
	done := make(chan struct{})
	go func() {
		for {
			select {
			case <-done:
				return
			default:
			}
			if n := pool.Stat().AcquiredConns(); n > most.Load() {
				most.Store(n)
			}
			time.Sleep(100 * time.Microsecond)
		}
	}()
	err := e.app.Webhooks().DeliverDue(context.Background())
	close(done)
	if err != nil {
		t.Fatal(err)
	}
	if r.received.Load() != 40 {
		t.Fatalf("%d of 40 deliveries left", r.received.Load())
	}
	if most.Load() > share {
		t.Fatalf("delivery held %d connections at once, its share is %d", most.Load(), share)
	}
}

// The lag of webhooks is how long the oldest delivery that is due has waited to be sent, not how
// far the consumer that writes the deliveries is behind; a retry planned for later is no lag.
func TestTheLagOfWebhooksMeasuresDelivery(t *testing.T) {
	e, owner, space, page, r := hookTeam(t)
	id := owner.endpoint(space, r.URL)
	e.sql(`INSERT INTO webhook_deliveries (id, endpoint_id, event_id, event_type, event_time, page_id, space_id, state, next_attempt, attempts)
		VALUES (gen_random_uuid(), $1, gen_random_uuid(), 'page.labelled', now(), $2, $3, 'waiting', now() - interval '90 seconds', 0),
		       (gen_random_uuid(), $1, gen_random_uuid(), 'page.labelled', now(), $2, $3, 'waiting', now() + interval '1 hour', 1)`, id, page, space)
	lag, due := webhookGauges(t, e)
	if lag < 89 || lag > 150 || due != 1 {
		t.Fatalf("lag %v and %v due, with one due for 90 s and one retry planned", lag, due)
	}
	e.sendHooks()
	if lag, due := webhookGauges(t, e); lag != 0 || due != 0 {
		t.Fatalf("lag %v and %v due once delivered", lag, due)
	}
}

func webhookGauges(t *testing.T, e *env) (lag, due float64) {
	t.Helper()
	var b bytes.Buffer
	if err := metrics.NewRequests().Write(&b, e.app.Gauges(context.Background())); err != nil {
		t.Fatal(err)
	}
	values := map[string]float64{}
	for line := range strings.Lines(b.String()) {
		name, value, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok || strings.HasPrefix(name, "#") {
			continue
		}
		v, err := strconv.ParseFloat(value, 64)
		if err != nil {
			t.Fatalf("%q: %v", line, err)
		}
		values[name] = v
	}
	lag, hasLag := values["kenwerk_webhook_delivery_lag_seconds"]
	due, hasDue := values["kenwerk_webhook_deliveries_due"]
	if !hasLag || !hasDue {
		t.Fatalf("the webhook gauges are missing:\n%s", b.String())
	}
	return lag, due
}
