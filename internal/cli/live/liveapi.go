package live

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"time"

	"github.com/blinklabs-io/gouroboros/ledger/conway"

	"github.com/chrisguiney/cardano-continuum/internal/cli/internal/serving"
	"github.com/chrisguiney/cardano-continuum/internal/engine"
	"github.com/chrisguiney/cardano-continuum/internal/eventlog"
	"github.com/chrisguiney/cardano-continuum/internal/httpapi"
	"github.com/chrisguiney/cardano-continuum/internal/httpapi/stream"
	"github.com/chrisguiney/cardano-continuum/internal/httpapi/view"
	"github.com/chrisguiney/cardano-continuum/internal/oracle"
	"github.com/chrisguiney/cardano-continuum/internal/sched"
	"github.com/chrisguiney/cardano-continuum/internal/store"
)

// This file serves the API of a live run (continuum run --serve), which
// continuum-ui proxy puts the web UI in front of: the engine's own log
// feeds the projection and the decision hub as it is appended, and POST
// /api/control queues controls the loop logs as inputs, so the run stays
// replayable.

// maxQueuedControls bounds the controls a server tracks for idempotency.
const maxQueuedControls = 10_000

// controlQueue is httpapi.Controls for a live engine and its
// engine.ControlSource: Submit queues, the loop drains.
type controlQueue struct {
	mu      sync.Mutex // protects seen, pending
	seen    map[string]bool
	pending [][]byte
}

func newControlQueue() *controlQueue { return &controlQueue{seen: map[string]bool{}} }

// Submit implements httpapi.Controls. The receipt has no seq: the loop
// gives the control one when it logs it.
func (q *controlQueue) Submit(_ context.Context, c httpapi.Control) (httpapi.Receipt, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.seen[c.RequestID] {
		return httpapi.Receipt{Duplicate: true}, nil
	}
	if len(q.seen) >= maxQueuedControls {
		return httpapi.Receipt{}, httpapi.ErrTooManyControls
	}
	body, err := eventlog.Encode(c.Input())
	if err != nil {
		return httpapi.Receipt{}, fmt.Errorf("encode control %s: %w", c.RequestID, err)
	}
	q.seen[c.RequestID] = true
	q.pending = append(q.pending, body)
	return httpapi.Receipt{}, nil
}

// Controls implements engine.ControlSource.
func (q *controlQueue) Controls(context.Context) ([][]byte, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := q.pending
	q.pending = nil
	return out, nil
}

// feedLog is the engine's log, feeding every record it appends to the
// live API's projection and hub.
type feedLog struct {
	engine.Log
	feed *stream.Feed
}

// Append implements eventlog.Writer. The log numbers records in order, so
// the appended ones end at LastSeq.
func (l feedLog) Append(ctx context.Context, recs ...eventlog.Record) error {
	if err := l.Log.Append(ctx, recs...); err != nil {
		return err
	}
	first := l.LastSeq() - uint64(len(recs)) + 1
	for i, r := range recs {
		r.Seq = first + uint64(i)
		l.feed.Apply(r)
	}
	return nil
}

// liveServer is the API of a live run.
type liveServer struct {
	log      feedLog
	controls *controlQueue
	src      *view.LogSource
	hub      *stream.Hub
	explorer *httpapi.Explorer
}

// newLiveServer feeds the records already in l, then wraps l so later ones
// follow.
// The findings page is the engine's own set, which the loop fills as it
// logs each finding; findings may be nil, and the page then folds them
// from the log.
func newLiveServer(ctx context.Context, l engine.Log, db *store.DB, slots sched.Slots, start time.Time, govLife uint64, findings *oracle.Set, pv poolView, cur *conway.ConwayProtocolParameters) (*liveServer, error) {
	proj, hub := view.NewProjection(), stream.NewHub(4096, 64, 256)
	feed := stream.NewFeed(proj, hub)
	var names view.Names
	if db != nil {
		names = db
	}
	ex := serving.NewExplorer(slots, pv.K, serving.DefaultBlocks, names, pv.Kube, pv.Tips, cur, nil)
	proj.Observe(ex.Apply)
	if err := l.Scan(ctx, 1, func(r eventlog.Record) error { feed.Apply(r); return nil }); err != nil {
		hub.Close()
		return nil, fmt.Errorf("read event log: %w", err)
	}
	cfg := view.LogSourceConfig{Projection: proj, Hub: hub, Slots: &slots, SystemStart: start, GovLifetime: govLife,
		Kube: pv.Kube, Tips: pv.Tips, K: pv.K, ForkDepth: pv.Depth}
	if findings != nil {
		cfg.Findings = findings
	}
	if db != nil {
		cfg.Names = db
	}
	src := view.NewLogSource(cfg)
	return &liveServer{log: feedLog{Log: l, feed: feed}, controls: newControlQueue(), src: src, hub: hub, explorer: ex}, nil
}

// poolView is what the Pools API reads: the cluster's pool objects, the
// followed chains, and the fork thresholds. Any part may be nil.
type poolView struct {
	Kube     view.Kube
	Tips     view.Tips
	K, Depth uint64
}

// serve runs the API on addr until ctx ends.
func (s *liveServer) serve(ctx context.Context, addr string, log *slog.Logger) error {
	defer s.hub.Close()
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	h := httpapi.NewHandler(httpapi.Config{Source: s.src, People: view.NewPeople(s.src), History: view.NewHistory(s.src), Distributions: view.NewDistributions(s.src), Controls: s.controls, Explorer: s.explorer, Logger: log})
	if err := httpapi.Serve(ctx, ln, h, log); err != nil && !errors.Is(err, context.Canceled) {
		return err
	}
	return nil
}
