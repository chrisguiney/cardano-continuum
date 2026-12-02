package view

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/chrisguiney/cardano-continuum/internal/adversary"
	"github.com/chrisguiney/cardano-continuum/internal/engine"
	"github.com/chrisguiney/cardano-continuum/internal/eventlog"
	"github.com/chrisguiney/cardano-continuum/internal/httpapi/dists"
	"github.com/chrisguiney/cardano-continuum/internal/httpapi/history"
	"github.com/chrisguiney/cardano-continuum/internal/httpapi/people"
	"github.com/chrisguiney/cardano-continuum/internal/oracle"
	"github.com/chrisguiney/cardano-continuum/internal/sched"
)

// totals are the run-wide counters the Overview reports.
type totals struct {
	lastSeq    uint64
	now        int64
	tip        *Point
	blocks     uint64
	rollbacks  uint64
	ada        Ada
	txs        TxCounts
	bodyErrors int
	// ctl folds the controls the engine applied: run-wide state, kept
	// here so Projection stays within its member budget.
	ctl *controlFold
	// mkt folds the market records, for the same reason.
	mkt *engine.Tape
	// ppl folds the humans' records, for the same reason.
	ppl *people.Fold
	// hist folds the charts' series, for the same reason.
	hist *history.Fold
	// dst folds the samples the Distributions page draws.
	dst *dists.Fold
}

// Projection is the read model built by folding event log records in order.
// It is the only state the log-backed Source answers from.
type Projection struct {
	mu     sync.Mutex // protects every field below
	obs    func(eventlog.Record)
	tot    totals
	actors actorIndex
	// findings are the log's oracle findings, deduplicated by ID. The set
	// has its own lock, taken inside mu.
	findings *oracle.Set
	// meter folds the attack steps and the metrics Measure reads.
	meter *engine.Meter
	gov   *govFold
}

// Observe sets f to be called with every record after it is folded, under
// the projection's lock: f must not call back into the projection.
func (p *Projection) Observe(f func(eventlog.Record)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.obs = f
}

// NewProjection returns an empty projection.
func NewProjection() *Projection {
	return &Projection{actors: newActorIndex(), findings: oracle.NewSet(), meter: engine.NewMeter(), gov: newGovFold(), tot: totals{ctl: newControlFold(), mkt: &engine.Tape{}, ppl: &people.Fold{}, hist: history.NewFold(), dst: &dists.Fold{}}}
}

// Apply folds one record. A body that does not decode is counted, shown as a
// failed invariant, and otherwise skipped: one bad record must not hide the
// rest of the run.
func (p *Projection) Apply(r eventlog.Record) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.tot.lastSeq = r.Seq
	p.tot.now = max(p.tot.now, int64(r.At))
	var err error
	if merr := p.meter.Add(r); merr != nil {
		p.tot.bodyErrors++
	}

	if cerr := foldControl(p, r); cerr != nil {
		p.tot.bodyErrors++
	}

	// Before the switch: a record opening a new step must close the last
	// one with the states as they were.
	p.tot.hist.Tick(int64(r.At), p.actors.byState)
	if derr := p.tot.dst.Add(r); derr != nil {
		p.tot.bodyErrors++
	}

	switch r.Class {
	case eventlog.Input:
		err = foldInput(p, r)
	case eventlog.Decision:
		err = errors.Join(foldDecision(p, r), p.tot.mkt.Add(r), p.tot.ppl.Add(r), p.tot.hist.Add(r))
	}
	if err != nil {
		p.tot.bodyErrors++
	}
	if p.obs != nil {
		p.obs(r)
	}
}

// foldControl folds a Control input or a Controlled decision; the other
// folds still see the record, so the Controlled decision stays on actor 0's
// timeline. The caller holds p.mu.
func foldControl(p *Projection, r eventlog.Record) error {
	switch {
	case r.Class == eventlog.Input && r.Kind == eventlog.KindControl:
		return p.tot.ctl.input(r)
	case r.Class == eventlog.Decision && r.Kind == engine.KindControlled:
		return p.tot.ctl.answer(r)
	}
	return nil
}

// MarketsView is /api/markets: the run's market as the log recorded it.
type MarketsView = engine.MarketSummary

// marketsOf is the Markets view; a function for the member budget too.
func marketsOf(p *Projection) MarketsView {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.tot.mkt.Summary()
}

// People is the People page over a LogSource: the humans the projection's
// records and the store's identity rows describe.
type People struct{ s *LogSource }

// NewPeople returns the People page of s.
func NewPeople(s *LogSource) People { return People{s} }

func (pv People) wallets(ctx context.Context) (people.Wallets, error) {
	n, err := pv.s.names(ctx)
	if err != nil {
		return people.Wallets{}, err
	}

	w := people.Wallets{Idents: pv.s.identities(), Profiles: map[uint64]string{}, States: map[uint64]string{}}
	for id, r := range n {
		w.Profiles[id] = r.Profile
	}

	for _, r := range pv.s.cfg.Projection.Rows() {
		w.States[r.ID] = r.State
		if r.Profile != "" {
			w.Profiles[r.ID] = r.Profile
		}
	}
	return w, nil
}

// People is every human and the fiat flows.
func (pv People) People(ctx context.Context) (people.View, error) {
	w, err := pv.wallets(ctx)
	if err != nil {
		return people.View{}, err
	}

	p := pv.s.cfg.Projection
	p.mu.Lock()
	defer p.mu.Unlock()
	return people.Build(w, p.tot.ppl), nil
}

// Person is one human, or ErrNotFound.
func (pv People) Person(ctx context.Context, id uint64) (people.Person, error) {
	w, err := pv.wallets(ctx)
	if err != nil {
		return people.Person{}, err
	}

	p := pv.s.cfg.Projection
	p.mu.Lock()
	defer p.mu.Unlock()
	h, ok := people.Detail(id, w, p.tot.ppl)
	if !ok {
		return people.Person{}, fmt.Errorf("%w: human %d", ErrNotFound, id)
	}
	nets := make([]history.SeriesView, 0, len(h.WalletList))
	for _, wl := range h.WalletList {
		nets = append(nets, p.tot.hist.Wallet(wl.ID))
	}
	h.Net = history.Sum(history.WalletCap, nets...)
	return h, nil
}

// History is the charts' series over a LogSource: the population over
// time and the decision mix by profile.
type History struct{ s *LogSource }

// NewHistory returns the charts' series of s.
func NewHistory(s *LogSource) History { return History{s} }

// Population is the population by lifecycle state over time, with births
// and deaths.
func (hv History) Population(context.Context) (history.CensusView, error) {
	p := hv.s.cfg.Projection
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.tot.hist.Population(p.actors.byState), nil
}

// Mix is the decision counts by profile. An actor the log did not spawn
// takes the store's profile, else UnknownProfile.
func (hv History) Mix(ctx context.Context) (history.MixView, error) {
	n, err := hv.s.names(ctx)
	if err != nil {
		return history.MixView{}, err
	}

	p := hv.s.cfg.Projection
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.tot.hist.Mix(func(id uint64) string {
		switch {
		case isFaucet(id):
			return FaucetProfile
		case p.actors.profile(id) != "":
			return p.actors.profile(id)
		case n[id].Profile != "":
			return n[id].Profile
		}
		return UnknownProfile
	}), nil
}

// walletOf is an actor's net confirmed lovelace over time; a function for
// the member budget.
func walletOf(p *Projection, id uint64) history.SeriesView {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.tot.hist.Wallet(id)
}

// Distributions is the Distributions page over a LogSource: the samples
// the projection's records hold and the traits in the store's identity
// rows.
type Distributions struct{ s *LogSource }

// NewDistributions returns the Distributions page of s.
func NewDistributions(s *LogSource) Distributions { return Distributions{s} }

// Distributions is every distribution the run samples from.
func (dv Distributions) Distributions(ctx context.Context) (dists.View, error) {
	w, err := People(dv).wallets(ctx)
	if err != nil {
		return dists.View{}, err
	}

	p := dv.s.cfg.Projection
	p.mu.Lock()
	defer p.mu.Unlock()
	return dists.Build(p.tot.dst, dists.Actors{Idents: w.Idents, Profiles: w.Profiles}), nil
}

// controlsOf is the steering the engine has applied. A function, not a
// method, like attackOwner: Projection is at its member budget.
func controlsOf(p *Projection) ControlState {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.tot.ctl.view()
}

// Profile returns the profile an actor spawned with, or "".
func (p *Projection) Profile(id eventlog.ActorID) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.actors.profile(uint64(id))
}

// NoteBodyError records a body the feed could not decode.
func (p *Projection) NoteBodyError() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.tot.bodyErrors++
}

// UnknownProfile counts an actor no source names a profile for.
const UnknownProfile = "unknown"

// FaucetProfile labels the faucet's account in the actor rows. The faucet
// funds actors but is not one: it is left out of the population counts.
const FaucetProfile = "faucet"

// ProfileCounts counts every actor by profile, so the counts sum to the
// actor total. An actor the log spawned carries its profile; any other
// (genesis) actor takes profileOf's answer, and an empty answer counts as
// UnknownProfile. profileOf must not do I/O: it runs under the lock.
func (p *Projection) ProfileCounts(profileOf func(uint64) string) map[string]int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.actors.profileCounts(profileOf)
}

// Snapshot builds the Overview. ByProfile is left for ProfileCounts, which
// needs the store.
// A nil slots leaves Epoch unset.
func (p *Projection) Snapshot(slots *sched.Slots) Snapshot {
	p.mu.Lock()
	defer p.mu.Unlock()
	t := &p.tot
	s := Snapshot{
		LastSeq: t.lastSeq, SimTimeMs: t.now, Blocks: t.blocks, Rollbacks: t.rollbacks,
		Ada: t.ada, Txs: t.txs,
		Population: Population{Total: p.actors.members(), ByState: maps(p.actors.byState)},
		Invariants: []Invariant{{Name: "log_gapless", OK: true}, {Name: "bodies_decode", OK: t.bodyErrors == 0}},
	}
	if t.bodyErrors > 0 {
		s.Invariants[1].Detail = fmt.Sprintf("%d body decode failures", t.bodyErrors)
	}
	if t.tip != nil {
		tip := *t.tip
		s.Tip = &tip
	}

	if g := p.gov.proto; g != nil {
		v := g.Version
		s.Protocol, s.Fork, s.Plan = &v, g.Pending, g.Plan
	}
	if slots != nil {
		e := slots.EpochAt(sched.Time(t.now))
		s.Epoch = &e
	}
	if t.now > 0 {
		secs := float64(t.now) / 1000
		s.TxPerSec = float64(t.txs.Confirmed) / secs
		s.SubmitPerSec = float64(t.txs.Submitted) / secs
	}
	return s
}

func maps(m map[string]int) map[string]int {
	out := make(map[string]int, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// Governance builds the Governance view: life is the governance action
// lifetime in epochs, and slots, when set, dates proposals and gives their
// status. An actor the log did not spawn takes profileOf's answer, which
// may be nil and must not do I/O: it runs under the lock.
func (p *Projection) Governance(slots *sched.Slots, life uint64, profileOf ...func(uint64) string) GovernanceView {
	p.mu.Lock()
	defer p.mu.Unlock()
	var tip uint64
	if p.tot.tip != nil {
		tip = p.tot.tip.Slot
	}
	return p.gov.view(slots, tip, life, func(id uint64) string {
		if a := p.actors.actors[id]; a != nil && a.profile != "" {
			return a.profile
		}
		for _, f := range profileOf {
			return f(id)
		}
		return ""
	})
}

// Proposal builds one proposal's detail like Governance does, or reports
// ErrNotFound for an ID the chain does not carry.
func (p *Projection) Proposal(id string, slots *sched.Slots, life uint64, profileOf ...func(uint64) string) (ProposalDetail, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var tip uint64
	if p.tot.tip != nil {
		tip = p.tot.tip.Slot
	}
	d, ok := p.gov.detail(id, slots, tip, life, func(a uint64) string {
		if r := p.actors.actors[a]; r != nil && r.profile != "" {
			return r.profile
		}
		for _, f := range profileOf {
			return f(a)
		}
		return ""
	})
	if !ok {
		return ProposalDetail{}, fmt.Errorf("%w: governance action %s", ErrNotFound, id)
	}
	return d, nil
}

// spoVotes counts each stake pool's votes in force, by pool id (hex).
func spoVotes(p *Projection) map[string]int {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := map[string]int{}
	for _, v := range p.gov.votes {
		if v.Voter == classSPO {
			out[v.VoterID]++
		}
	}
	return out
}

// Rows returns every actor's row, unsorted.
func (p *Projection) Rows() []ActorRow {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.actors.rows()
}

// Timeline returns one actor's timeline, or ErrNotFound.
func (p *Projection) Timeline(id uint64) (Timeline, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.actors.timeline(id)
}

// ActorLog returns the log's view of one actor, or ErrNotFound.
func (p *Projection) ActorLog(id uint64) (actorLog, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.actors.log(id)
}

// TxOwner is the actor that submitted the transaction, if the log shows it.
func (p *Projection) TxOwner(tx []byte) (uint64, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.actors.owner(tx)
}

// Attacks returns the meter's tallies and metrics.
func (p *Projection) Attacks() ([]engine.AttackStat, adversary.Metrics, int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.meter.Attacks(), p.meter.Metrics(), p.tot.now
}

// attackOwner is the adversary that sent tx, by an Attack decision or by
// its own Submitted record.
func attackOwner(p *Projection, tx []byte) (uint64, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if id, ok := p.meter.AttackActor(tx); ok {
		return id, true
	}
	return p.actors.owner(tx)
}
