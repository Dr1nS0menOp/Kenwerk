// SPDX-License-Identifier: Apache-2.0

package webhooks

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/db"
)

// The pace of delivery (spec 015, H10, load budget). The model is 5 events a second at 5,000
// people, all of which one endpoint may take; the budget is four times that. One run of the task
// sends for at most deliverBudget while deliveries are due, in turns: an endpoint with a delivery
// due gets a turn of up to deliverRound, the endpoints with the fewest turns in the run first and
// among them the longest waiting, and a turn sends batches of up to perEndpoint deliveries until
// it ends. The deliveries a node sends at once are shared out between the endpoints with a
// delivery due, at least one and at most perEndpoint each, so a backlog or a slow receiver of one
// endpoint never holds up another.
const (
	deliverBudget = 50 * time.Second
	deliverRound  = 5 * time.Second
	perEndpoint   = 4
	// deliveriesAtOnceMax bounds the deliveries of a node in flight together, whatever its pool.
	deliveriesAtOnceMax = 16
)

// deliveryTiming is how long a run may go on, and how long a turn lasts.
type deliveryTiming struct{ budget, round time.Duration }

// SetDeliveryTiming sets how long one run of delivery may go on and how long a turn of it lasts,
// for tests.
func (s *Service) SetDeliveryTiming(budget, round time.Duration) {
	s.timing = deliveryTiming{budget: budget, round: round}
}

// atOnce is how many deliveries this node works on together, the reads of a turn counted as
// one: a quarter of the node's pool of requests, the size of the node, and at most half the pool
// of work, where the deliveries take their connections since spec 122 (D34). A delivery holds a
// connection only between its calls, never while it waits for a receiver, so half leaves the
// other jobs of the node room.
func (s *Service) atOnce() int {
	node := db.MaxConns(context.Background(), s.pool) / 4
	work := db.MaxConns(db.WithClass(context.Background(), db.Work), s.pool) / 2
	return min(max(min(node, work), 1), deliveriesAtOnceMax)
}

// shareOf is how many deliveries one of a number of endpoints sends at once: its share
// of what the node sends at once, at least one and at most perEndpoint.
func shareOf(atOnce, endpoints int) int {
	return min(max(atOnce/max(endpoints, 1), 1), perEndpoint)
}

// setAside notes the endpoints of a run whose deliveries could not be sent for a reason of
// this side, such as a secret that cannot be opened or a database that did not answer, and those
// a failure switched off. The run sends nothing more to them, so a lasting fault costs one
// delivery a run, not a walk through the whole backlog; the next run tries again.
type setAside struct {
	mu        sync.Mutex
	endpoints []uuid.UUID
	first     error
}

// add sets an endpoint aside for err; a nil err, as for an endpoint switched off, is no fault.
func (a *setAside) add(endpoint uuid.UUID, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !slices.Contains(a.endpoints, endpoint) {
		a.endpoints = append(a.endpoints, endpoint)
	}
	if a.first == nil {
		a.first = err
	}
}

func (a *setAside) has(endpoint uuid.UUID) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Contains(a.endpoints, endpoint)
}

func (a *setAside) list() []uuid.UUID {
	a.mu.Lock()
	defer a.mu.Unlock()
	// Never nil: pgx sends nil as NULL, and NOT id = ANY(NULL) would let no endpoint through.
	return append([]uuid.UUID{}, a.endpoints...)
}

// err sums up what could not be sent, or nil.
func (a *setAside) err() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.first == nil {
		return nil
	}
	return fmt.Errorf("webhooks: %d endpoints could not be sent to and wait for the next run; the first fault: %w", len(a.endpoints), a.first)
}

// DeliverDue sends what is due, until nothing is due or its time is up. A person's wait for a
// slow receiver is a worker's, so this runs from the periodic tasks. An endpoint whose delivery
// cannot be sent for a reason of this side waits for the next run and is reported; the others
// go on.
//
// There is no round that waits for its slowest turn: whenever a turn ends, the next endpoint
// with the fewest turns in this run gets one, so an endpoint whose receiver hangs holds up only
// itself.
func (s *Service) DeliverDue(ctx context.Context) error {
	r := s.newDeliveryRun(time.Now().Add(s.timing.budget))
	var listErr error
	for {
		if listErr == nil && r.mayStart(ctx) {
			next, share, err := s.nextEndpoint(ctx, r)
			listErr = err
			if next != uuid.Nil {
				r.start(next)
				go s.runTurn(ctx, next, r, share)
				continue
			}
		}
		if r.running == 0 {
			break
		}
		r.finish(<-r.done)
	}
	return errors.Join(listErr, r.aside.err())
}

// deliveryRun is the state of one run of DeliverDue, which only its own goroutine changes; the
// turns report back through done.
type deliveryRun struct {
	deadline time.Time
	atOnce   int
	// slots holds a place for every delivery and every read under way, so the node never works
	// on more than atOnce of them together.
	slots   chan struct{}
	taken   map[uuid.UUID]int  // the turns each endpoint had in this run
	busy    map[uuid.UUID]bool // the endpoints whose turn is under way
	running int
	done    chan uuid.UUID
	aside   setAside
}

func (s *Service) newDeliveryRun(deadline time.Time) *deliveryRun {
	atOnce := s.atOnce()
	return &deliveryRun{deadline: deadline, atOnce: atOnce, slots: make(chan struct{}, atOnce),
		taken: map[uuid.UUID]int{}, busy: map[uuid.UUID]bool{}, done: make(chan uuid.UUID)}
}

// mayStart says whether the run may start another turn now.
func (r *deliveryRun) mayStart(ctx context.Context) bool {
	return ctx.Err() == nil && time.Now().Before(r.deadline) && r.running < r.atOnce
}

func (r *deliveryRun) start(endpoint uuid.UUID) {
	r.busy[endpoint] = true
	r.taken[endpoint]++
	r.running++
}

func (r *deliveryRun) finish(endpoint uuid.UUID) {
	delete(r.busy, endpoint)
	r.running--
}

// turnEnd is when a turn that starts now ends.
func (r *deliveryRun) turnEnd(round time.Duration) time.Time {
	end := time.Now().Add(round)
	if end.After(r.deadline) {
		return r.deadline
	}
	return end
}

// nextEndpoint finds the endpoint whose turn is next: one with a delivery due, no turn under way
// and not set aside, with the fewest turns in this run, and among those the one whose oldest due
// delivery waited longest. It gives uuid.Nil when there is none, and how many deliveries of the
// endpoint go at once: its share of the node among the endpoints with a delivery due.
func (s *Service) nextEndpoint(ctx context.Context, r *deliveryRun) (uuid.UUID, int, error) {
	r.slots <- struct{}{}
	endpoints, err := s.dueEndpoints(ctx, r.aside.list())
	<-r.slots
	if err != nil {
		return uuid.Nil, 0, err
	}
	share := shareOf(r.atOnce, len(endpoints))
	free := slices.DeleteFunc(endpoints, func(id uuid.UUID) bool { return r.busy[id] })
	if len(free) == 0 {
		return uuid.Nil, share, nil
	}
	return fewestTurnsFirst(free, r.taken)[0], share, nil
}

// fewestTurnsFirst orders endpoints by the turns they had in this run, and else as they came, so
// endpoints that hang with an old backlog cannot take every turn from one that waits behind them.
func fewestTurnsFirst(endpoints []uuid.UUID, taken map[uuid.UUID]int) []uuid.UUID {
	slices.SortStableFunc(endpoints, func(a, b uuid.UUID) int { return cmp.Compare(taken[a], taken[b]) })
	return endpoints
}

// dueEndpoints lists the endpoints that are on, have a delivery due and were not set aside by
// this run, the one whose oldest due delivery has waited longest first.
func (s *Service) dueEndpoints(ctx context.Context, aside []uuid.UUID) ([]uuid.UUID, error) {
	rows, err := s.pool.Query(ctx, `SELECT d.endpoint_id FROM webhook_deliveries d JOIN webhook_endpoints e ON e.id = d.endpoint_id
		WHERE e.enabled AND NOT e.id = ANY($1) AND d.state = 'waiting' AND d.next_attempt <= now()
		GROUP BY d.endpoint_id ORDER BY min(d.next_attempt)`, aside)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// turn is how an endpoint's turn goes: how many of its deliveries go at once, and when it ends.
type turn struct {
	share int
	end   time.Time
}

// runTurn is the turn of one endpoint: batches of up to perEndpoint of its due deliveries, the
// longest waiting first, share of them at once, until the turn ends, nothing is due, or the
// endpoint is set aside. It reports its end on the run's done.
func (s *Service) runTurn(ctx context.Context, endpoint uuid.UUID, r *deliveryRun, share int) {
	defer func() { r.done <- endpoint }()
	tn := turn{share: share, end: r.turnEnd(s.timing.round)}
	for ctx.Err() == nil && time.Now().Before(tn.end) && !r.aside.has(endpoint) {
		if !s.deliverBatch(ctx, endpoint, tn, r) {
			return
		}
	}
}

// deliverBatch reads the endpoint and its next due deliveries and sends them. It says whether
// there may be more to send. An endpoint that is off sends nothing; its deliveries wait for it
// to be on again.
func (s *Service) deliverBatch(ctx context.Context, endpoint uuid.UUID, tn turn, r *deliveryRun) bool {
	r.slots <- struct{}{}
	due, err := s.dueOf(ctx, endpoint)
	var t target
	if err == nil && len(due) > 0 {
		t, err = s.loadTarget(ctx, endpoint)
	}
	<-r.slots
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return false // deleted meanwhile, with its deliveries
	case err != nil:
		r.aside.add(endpoint, err)
		return false
	case len(due) == 0 || !t.Enabled:
		return false
	}
	s.sendBatch(ctx, t, due, tn, r)
	return true
}

// sendBatch sends due deliveries of an endpoint that is on, share of them at once, until the turn
// ends or the endpoint is set aside, and waits for those it sent.
func (s *Service) sendBatch(ctx context.Context, t target, due []delivery, tn turn, r *deliveryRun) {
	sending := make(chan struct{}, tn.share)
	var batch sync.WaitGroup
	defer batch.Wait()
	for _, d := range due {
		sending <- struct{}{}
		if ctx.Err() != nil || !time.Now().Before(tn.end) || r.aside.has(t.ID) {
			return
		}
		r.slots <- struct{}{}
		batch.Go(func() {
			defer func() { <-r.slots; <-sending }()
			off, err := s.deliver(ctx, t, d)
			if err != nil || off {
				r.aside.add(t.ID, err)
			}
		})
	}
}

// dueOf reads the next due deliveries of one endpoint, the longest waiting first.
func (s *Service) dueOf(ctx context.Context, endpoint uuid.UUID) ([]delivery, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, endpoint_id, event_id, event_type, event_time, page_id, space_id, attempts
		FROM webhook_deliveries WHERE endpoint_id = $1 AND state = 'waiting' AND next_attempt <= now()
		ORDER BY next_attempt LIMIT $2`, endpoint, perEndpoint)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (delivery, error) {
		var d delivery
		err := r.Scan(&d.id, &d.endpoint, &d.event, &d.eventType, &d.at, &d.page, &d.space, &d.attempts)
		return d, err
	})
}

// DeliveryLag is how long the oldest delivery that is due has waited to be sent, zero when none
// is due, and how many are due. A retry planned for later is not due, so it is no lag, and
// neither are the deliveries of an endpoint that is off: they wait for it to be on again.
func (s *Service) DeliveryLag(ctx context.Context) (time.Duration, int64, error) {
	var seconds float64
	var due int64
	err := s.pool.QueryRow(ctx, `SELECT COALESCE(EXTRACT(EPOCH FROM now() - min(d.next_attempt)), 0)::float8, count(*)
		FROM webhook_deliveries d JOIN webhook_endpoints e ON e.id = d.endpoint_id
		WHERE e.enabled AND d.state = 'waiting' AND d.next_attempt <= now()`).Scan(&seconds, &due)
	return time.Duration(seconds * float64(time.Second)), due, err
}
