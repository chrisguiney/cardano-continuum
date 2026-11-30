// Package live runs the engine against a real node: a devnet the operator
// stands up and the run follows, funds and attacks.
package live

import (
	"context"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"golang.org/x/sync/errgroup"

	"github.com/chrisguiney/cardano-continuum/internal/adversary"
	"github.com/chrisguiney/cardano-continuum/internal/build"
	"github.com/chrisguiney/cardano-continuum/internal/chain"
	"github.com/chrisguiney/cardano-continuum/internal/chain/node"
	"github.com/chrisguiney/cardano-continuum/internal/cli/internal/kube"
	"github.com/chrisguiney/cardano-continuum/internal/cli/internal/serving"
	"github.com/chrisguiney/cardano-continuum/internal/cli/internal/simflags"
	"github.com/chrisguiney/cardano-continuum/internal/engine"
	"github.com/chrisguiney/cardano-continuum/internal/eventlog"
	"github.com/chrisguiney/cardano-continuum/internal/genesis"
	"github.com/chrisguiney/cardano-continuum/internal/oracle"
	"github.com/chrisguiney/cardano-continuum/internal/policy"
	"github.com/chrisguiney/cardano-continuum/internal/profile"
	"github.com/chrisguiney/cardano-continuum/internal/protocol"
	"github.com/chrisguiney/cardano-continuum/internal/rng"
	"github.com/chrisguiney/cardano-continuum/internal/sched"
	"github.com/chrisguiney/cardano-continuum/internal/store"
	"github.com/chrisguiney/cardano-continuum/internal/submit"
)

// seedEnv names the environment variable holding the hex run seed, the one
// the genesis Job read: a flag would put the seed in the process list.
const seedEnv = "CONTINUUM_SEED"

// Flags are the flags only a run against a real node takes.
type Flags struct {
	Node        string
	Network     string
	State       string
	Genesis     string
	Faucet      uint64
	RefillEvery uint64
	Report      time.Duration
	GPools      int
	PoolStake   uint64
	Serve       string
	AllowRemote bool
	KubeNetwork string
	Namespace   string
	Kubeconfig  string
	PoolFormat  string
}

// Register adds the flags to fs.
func (l *Flags) Register(fs *flag.FlagSet) {
	fs.StringVar(&l.Node, "node", "", "node-to-client address of a live node (host:port, or a socket path with --node-network unix)")
	fs.StringVar(&l.Network, "node-network", "tcp", "network of --node: tcp or unix")
	fs.StringVar(&l.State, "state", "", "directory holding the live run's events.log and state.db; the run resumes from it")
	fs.StringVar(&l.Genesis, "genesis", "", "the devnet's Shelley genesis file, which the node must match")
	fs.Uint64Var(&l.Faucet, "faucet", genesis.Default().FaucetLovelace, "lovelace the genesis faucet holds")
	fs.Uint64Var(&l.RefillEvery, "refill-every", 20, "slots between faucet refill rounds")
	fs.DurationVar(&l.Report, "report-every", 30*time.Second, "interval between progress records")
	fs.IntVar(&l.GPools, "genesis-pools", genesis.Default().Pools, "pools the devnet genesis registers, operated by the first --pools operators")
	fs.Uint64Var(&l.PoolStake, "pool-stake", genesis.Default().PoolStake, "lovelace each genesis pool's owner holds delegated to it")
	fs.StringVar(&l.Serve, "serve", "", "serve the live API on this loopback address (continuum-ui proxy serves the web UI in front of it)")
	fs.BoolVar(&l.AllowRemote, "allow-remote", false, "accept a non-loopback --serve address; the API has no authentication")
	fs.StringVar(&l.KubeNetwork, "network", "", "ContinuumNetwork whose pools the engine's pool plan patches and whose pod health it reads")
	fs.StringVar(&l.Namespace, "namespace", "default", "namespace of --network")
	fs.StringVar(&l.Kubeconfig, "kubeconfig", "", "kubeconfig path (default: KUBECONFIG rules, or in-cluster)")
	fs.StringVar(&l.PoolFormat, "pool-id-format", "continuum-pool-%d", "spec.poolId of genesis pool i's ContinuumPool, as a fmt pattern")
}

// liveConfig is the engine configuration of a live run: the population from
// the flags, the slot shape and k from the node's genesis, the builder from
// the node's protocol parameters, and the run seed, so the faucet is the one
// internal/genesis funded.
func liveConfig(sf simflags.Flags, lf Flags, g chain.Genesis, np nodeParams, seed rng.Seed) (engine.Config, error) {
	bp := np.build
	fitted, cohorts, file, err := sf.Load()
	if err != nil {
		return engine.Config{}, err
	}
	reg, err := sf.Scaled(fitted)
	if err != nil {
		return engine.Config{}, err
	}
	if g.SlotLength%time.Millisecond != 0 {
		return engine.Config{}, fmt.Errorf("slot length %s is not whole milliseconds", g.SlotLength)
	}
	slots, err := sched.NewSlots(sched.Time(g.SlotLength.Milliseconds()), g.EpochLength)
	if err != nil {
		return engine.Config{}, err
	}
	bp.SystemStart, bp.SlotLength = g.Start, g.SlotLength
	// The run starts at the genesis version, whatever the node is at now:
	// the version is in the log header, which a restart after a hard fork
	// must match, and the view's fork history starts from it.
	if g.Version != (protocol.Version{}) {
		bp.Protocol = g.Version
	}
	mistakes, err := sf.MistakesOn(fitted)
	if err != nil {
		return engine.Config{}, err
	}

	fork, err := sf.HardForkSchedule(bp.Protocol)
	if err != nil {
		return engine.Config{}, err
	}

	gpools, err := genesisOperated(sf.Pools+populationPools(file), lf.GPools)
	if err != nil {
		return engine.Config{}, err
	}
	cfg := engine.Config{
		Seed: seed, Profiles: reg, Fitted: fitted, Scale: sf.Scale, Cohorts: cohorts, Slots: slots, K: g.SecurityParam, TTL: sf.TTL,
		Build: bp, BinaryVersion: simflags.Version, Faucet: lf.Faucet, RefillEvery: lf.RefillEvery,
		NOpt: np.nOpt, GovLifetime: np.govLifetime, GenesisPoolStake: lf.PoolStake, GenesisPools: gpools,
		Floor: policy.Config{Floor: sf.Floor, Margin: 1}, Committee: genesis.Default().Committee,
		Mistakes: mistakes, Horizon: g.StabilityWindow(), HardFork: fork, Run: sf.Oracle(mistakes, fork),
		Guardrail: np.guardrail,
	}
	// A live devnet's genesis pools are its own; a fitted file's pools
	// register themselves.
	if err := engine.Populate(&cfg, file); err != nil {
		return engine.Config{}, err
	}
	return cfg, nil
}

// genesisOperated is how many of the devnet's gpools genesis pools a run
// with ops pool actors operates. The guard needs every genesis pool's
// stake, so a run with pool actors operates all of them; one without has
// no pools to guard. The genesis pools hold the devnet's delegated stake,
// so a pool actor left to register a pool of its own has none: its SPO
// votes would carry no power.
func genesisOperated(ops, gpools int) (int, error) {
	if ops == 0 {
		return 0, nil
	}

	if ops < gpools {
		return 0, fmt.Errorf("%d pool actors (--pools and the profiles' pool populations) cannot operate the %d genesis pools", ops, gpools)
	}
	return gpools, nil
}

// populationPools counts the pool actors f's populations add, which
// engine.Populate makes cohorts of, as the fake chain's run does
// (simflags Config).
func populationPools(f profile.File) int {
	n := 0
	for _, p := range f.Populations {
		if p.Kind == profile.Pool {
			n += p.Count
		}
	}
	return n
}

// Run runs the engine against the live node lf names until epochs end (0:
// until stopped).
func Run(ctx context.Context, sf simflags.Flags, lf Flags, epochs uint64) error {
	if lf.State == "" || lf.Genesis == "" {
		return errors.New("run: a live run needs --state and --genesis")
	}
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	ctx, lr, err := openLive(ctx, sf, lf, log)
	if err != nil {
		return err
	}
	defer lr.close()
	return lr.loop(ctx, lf, epochs)
}

// liveRun is an opened live run: what runLive builds before its loop and
// releases after it.
type liveRun struct {
	log   *slog.Logger
	cfg   engine.Config
	deps  engine.Deps
	clock sched.Clock
	fl    *eventlog.FileLog
	r     *engine.Runner
	stop  func() error
	undo  []func()
	// params are the node's protocol parameters at start, which the
	// explorer reads parameter changes' current values from.
	params *conway.ConwayProtocolParameters
}

// later registers a release for close; releases run in reverse order.
func (lr *liveRun) later(f func()) { lr.undo = append(lr.undo, f) }

func (lr *liveRun) close() {
	for i := len(lr.undo) - 1; i >= 0; i-- {
		lr.undo[i]()
	}
}

// openLive connects to the node, opens the run's state, and starts the
// engine. The returned context ends when ctx does or the live API fails;
// on error everything opened so far is released.
func openLive(ctx context.Context, sf simflags.Flags, lf Flags, log *slog.Logger) (context.Context, *liveRun, error) {
	lr := &liveRun{log: log}
	ctx, err := lr.open(ctx, sf, lf)
	if err != nil {
		lr.close()
		return nil, nil, err
	}
	return ctx, lr, nil
}

func (lr *liveRun) open(ctx context.Context, sf simflags.Flags, lf Flags) (context.Context, error) {
	seed, err := readSeed(os.Getenv(seedEnv))
	if err != nil {
		return nil, err
	}
	want, err := readGenesis(lf.Genesis)
	if err != nil {
		return nil, err
	}
	n := node.Node{Network: lf.Network, Address: lf.Node, Magic: want.Magic, Log: lr.log}
	q := node.NewQuerier(n)
	cleared, err := guard(ctx, lr.log, q, want)
	if err != nil {
		return nil, err
	}
	np, err := queryParams(ctx, q)
	if err != nil {
		return nil, err
	}
	if lr.cfg, err = liveConfig(sf, lf, want, np, seed); err != nil {
		return nil, err
	}
	lr.params = np.chain
	lr.cfg.Adversaries = cleared
	db, err := lr.openState(ctx, lf.State)
	if err != nil {
		return nil, err
	}
	if lr.fl.LastSeq() == 0 {
		if err := checkFaucet(ctx, q, lr.cfg); err != nil {
			return nil, err
		}
	}
	return lr.start(ctx, lf, n, q, want, db)
}

// openState opens the run's event log and store under dir.
func (lr *liveRun) openState(ctx context.Context, dir string) (*store.DB, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	fl, err := eventlog.Open(filepath.Join(dir, "events.log"))
	if err != nil {
		return nil, err
	}
	lr.fl = fl
	lr.later(func() { _ = fl.Close() })
	db, err := store.Open(ctx, filepath.Join(dir, "state.db"), store.WithLog(fl))
	if err != nil {
		return nil, err
	}
	lr.later(func() { _ = db.Close() })
	return db, nil
}

// start connects the node, wires the engine's dependencies and starts it.
func (lr *liveRun) start(ctx context.Context, lf Flags, n node.Node, q *node.Querier, want chain.Genesis, db *store.DB) (context.Context, error) {
	dial := func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, lf.Network, lf.Node)
	}
	live := engine.NewLive(n, submit.NewLocal(dial, want.Magic), lr.cfg.K, lr.log)
	live.Start(ctx)
	lr.later(func() {
		c, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if err := live.Close(c); err != nil {
			lr.log.Warn("live node close", "err", err)
		}
	})
	lr.clock = sched.NewWall(want.Start)
	lr.deps = engine.Deps{Clock: lr.clock, Log: lr.fl, Store: db, Node: live, CheckpointEvery: 200, Logger: lr.log,
		Viewer: liveViewer{q: q, node: oracle.Node{Impl: "node", Pool: lf.Node}}, ViewEvery: viewEvery,
		Findings: oracle.NewSet()}
	lt, err := livePlan(&lr.deps, lr.cfg, lf, want.Magic, lr.log)
	if err != nil {
		return nil, err
	}
	if lt != nil {
		lr.later(lt.start(ctx, lr.log))
	}
	ctx, stop, err := liveServe(ctx, &lr.deps, db, lr.cfg, lf, lt, lr.params, lr.log)
	if err != nil {
		return nil, err
	}
	lr.stop = stop
	lr.later(func() { _ = stop() })
	if lr.r, err = engine.Start(ctx, lr.cfg, lr.deps); err != nil {
		return nil, err
	}
	return ctx, nil
}

// loop follows the node until epochs end and stops the live API.
func (lr *liveRun) loop(ctx context.Context, lf Flags, epochs uint64) error {
	end := sched.Time(math.MaxInt64)
	if epochs > 0 {
		end = lr.cfg.Slots.EpochStart(epochs)
	}
	return errors.Join(follow(ctx, lr.log, lr.cfg, lr.r, lr.fl, lr.clock, end, lf.Report), lr.stop())
}

// viewEvery is the simulated time between view monitor queries: each asks
// the node for every actor's UTxOs.
const viewEvery = sched.Time(time.Minute / time.Millisecond)

// liveViewer answers the view monitor from the node's local-state-query at
// the engine's settled point.
type liveViewer struct {
	q    *node.Querier
	node oracle.Node
}

// View implements engine.Viewer. Beside the UTxOs it reports the node's
// protocol version at its tip, for the protocol monitor, when the epoch
// stood still across the query: across a boundary the version could be
// either epoch's.
func (v liveViewer) View(ctx context.Context, at chain.Point, addrs []common.Address) (engine.ViewAnswer, error) {
	us, err := v.q.UtxosAtPoint(ctx, at, addrs)
	if err != nil {
		return engine.ViewAnswer{}, err
	}

	ver, ep, ok := nodeVersion(ctx, v.q)
	if !ok {
		return engine.ViewAnswer{Node: v.node, At: at, Utxos: us}, nil
	}
	return engine.ViewAnswer{Node: v.node, At: at, Utxos: us, Version: &ver, Epoch: ep}, nil
}

// nodeVersion is the node's protocol version in force and the epoch it is
// for; ok is false when a query failed or an epoch boundary passed
// between them. The version is optional evidence, so a failure only
// leaves it out.
func nodeVersion(ctx context.Context, q *node.Querier) (protocol.Version, uint64, bool) {
	before, err := q.Epoch(ctx)
	if err != nil {
		return protocol.Version{}, 0, false
	}

	pp, err := q.Params(ctx)
	if err != nil {
		return protocol.Version{}, 0, false
	}

	after, err := q.Epoch(ctx)
	cp, conway := pp.(*conway.ConwayProtocolParameters)
	if err != nil || after != before || !conway {
		return protocol.Version{}, 0, false
	}
	return protocol.Version{Major: cp.ProtocolVersion.Major, Minor: cp.ProtocolVersion.Minor}, after, true
}

// follow runs the loop in report-sized stretches, logging progress after
// each; every stretch ends with a checkpoint.
func follow(ctx context.Context, log *slog.Logger, cfg engine.Config, r *engine.Runner, l engine.Log, clock sched.Clock, end sched.Time, every time.Duration) error {
	for {
		until := min(clock.Now()+sched.Time(every.Milliseconds()), end)
		err := r.Run(ctx, until)
		if rerr := report(ctx, log, cfg, r, l, clock); rerr != nil {
			return errors.Join(err, rerr)
		}
		if err != nil {
			if errors.Is(err, context.Canceled) {
				return nil
			}
			return err
		}
		if until >= end {
			return r.Finish(ctx)
		}
	}
}

// report logs one progress record. Its keys are what the e2e suite reads.
func report(ctx context.Context, log *slog.Logger, cfg engine.Config, r *engine.Runner, l engine.Log, clock sched.Clock) error {
	t, err := engine.AuditLog(context.WithoutCancel(ctx), l)
	if err != nil {
		return err
	}
	e := r.Engine().Summary()
	now := clock.Now()
	log.Info("progress", "epoch", cfg.Slots.EpochAt(now), "slot", cfg.Slots.SlotAt(now), "tip_slot", e.Tip.Slot,
		"actors", e.Actors, "payments", t.Payments, "refills", t.Refills, "confirmed", t.Confirmed, "paid", t.Paid,
		"released", t.Released, "double_paid", t.DoublePaid, "pending", e.Pending,
		"tip_epoch", cfg.Slots.EpochOfSlot(e.Tip.Slot), "settled", t.Settled, "guarded", t.Guarded, "incidents", t.Incidents,
		"findings", t.Findings, "fatal", t.Fatal, "lost", t.Lost,
		"supply", e.Supply, "genesis", cfg.Faucet, "conserved", e.Supply == cfg.Faucet, "log_seq", l.LastSeq())
	return nil
}

// guard waits for the node to answer, then refuses a public network or a
// node on another genesis than the file the run was deployed with. The
// clearance it returns is what lets the run's adversaries attack.
func guard(ctx context.Context, log *slog.Logger, q *node.Querier, want chain.Genesis) (adversary.Clearance, error) {
	for {
		got, err := q.Genesis(ctx)
		if err == nil {
			return adversary.Clear(want, got)
		}
		log.Warn("node not answering yet", "err", err)
		t := time.NewTimer(5 * time.Second)
		select {
		case <-ctx.Done():
			t.Stop()
			return adversary.Clearance{}, ctx.Err()
		case <-t.C:
		}
	}
}

// nodeParams are what a live run takes from the node's protocol
// parameters: the builder's, so fees and min-UTxO match the ledger that
// judges them, and the view's nOpt and governance action lifetime.
type nodeParams struct {
	build             build.Params
	nOpt, govLifetime uint64
	// guardrail reports that the node's constitution names
	// build.Guardrail.
	guardrail bool
	// chain is the node's protocol parameters as it answered.
	chain *conway.ConwayProtocolParameters
}

func queryParams(ctx context.Context, q *node.Querier) (nodeParams, error) {
	pp, err := q.Params(ctx)
	if err != nil {
		return nodeParams{}, err
	}
	cp, ok := pp.(*conway.ConwayProtocolParameters)
	if !ok {
		return nodeParams{}, fmt.Errorf("node is not in Conway: protocol parameters are %T", pp)
	}
	bp := build.ParamsFromConway(cp, 0)
	gr, err := q.Guardrail(ctx)
	if err != nil {
		return nodeParams{}, err
	}

	// A guardrail other than continuum's would refuse every parameter
	// change and treasury withdrawal the engine builds.
	if gr != nil && *gr != build.Guardrail.Hash() {
		return nodeParams{}, fmt.Errorf("the node's constitution names guardrail %x, not continuum's %x", *gr, build.Guardrail.Hash())
	}
	return nodeParams{
		build:       bp,
		guardrail:   gr != nil,
		nOpt:        uint64(cp.NOpt),
		govLifetime: cp.GovActionValidityPeriod,
		chain:       cp,
	}, nil
}

// checkFaucet refuses a fresh run whose faucet does not hold its genesis
// output on the node: a wrong seed or faucet amount would otherwise show up
// only as every refill rejected.
func checkFaucet(ctx context.Context, q *node.Querier, cfg engine.Config) error {
	funds, err := cfg.Genesis()
	if err != nil {
		return err
	}
	f := funds[0]
	addr, err := f.Address.Bytes()
	if err != nil {
		return err
	}
	us, err := q.UtxosAt(ctx, []common.Address{f.Address})
	if err != nil {
		return err
	}
	ref := common.Blake2b256Hash(addr)
	for _, u := range us {
		if u.Id.Id() == ref && u.Id.Index() == 0 && u.Output.Amount().Uint64() == f.Lovelace {
			return nil
		}
	}
	return fmt.Errorf("faucet %s has no genesis output of %d lovelace on the node: check the seed and --faucet", f.Address, f.Lovelace)
}

func readGenesis(path string) (chain.Genesis, error) {
	f, err := os.Open(path)
	if err != nil {
		return chain.Genesis{}, err
	}
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(io.LimitReader(f, 1<<20+1))
	if err != nil {
		return chain.Genesis{}, fmt.Errorf("read %s: %w", path, err)
	}
	return chain.ParseShelleyGenesis(raw)
}

func readSeed(h string) (rng.Seed, error) {
	var s rng.Seed
	raw, err := hex.DecodeString(h)
	if err != nil || len(raw) != len(s) {
		// The value is secret: report only its shape.
		return s, fmt.Errorf("%s must be %d hex-encoded bytes (got %d characters)", seedEnv, len(s), len(h))
	}
	copy(s[:], raw)
	return s, nil
}

// livePlan connects the engine's pool plan and pod health to --network's
// ContinuumPools.
//
// It returns the pool tracker the run's API and fork monitor read, or nil
// without --network. The caller starts it.
func livePlan(d *engine.Deps, cfg engine.Config, lf Flags, magic uint32, log *slog.Logger) (*liveTips, error) {
	if lf.KubeNetwork == "" {
		return nil, nil
	}
	cl, err := kube.Open(lf.Kubeconfig, lf.Namespace)
	if err != nil {
		return nil, err
	}
	pc, ok := cl.(poolCluster)
	if !ok {
		return nil, errors.New("run: the cluster client cannot patch pools")
	}
	actors, err := cfg.GenesisPoolActors()
	if err != nil {
		return nil, err
	}
	lp := newLivePools(pc, lf.KubeNetwork, lf.PoolFormat, actors, log)
	d.Pools, d.Pods = lp, lp
	lt := newLiveTips(pc, lf.KubeNetwork, magic, cfg.K, log)
	lt.kube = kube.View{Cl: cl, Network: lf.KubeNetwork}
	d.Tips, d.ViewEvery = lt, viewEvery
	return lt, nil
}

// checkServe refuses a non-loopback --serve unless --allow-remote is set.
func checkServe(lf Flags) error { return serving.CheckAddr(lf.Serve, lf.AllowRemote) }

// liveServe starts the live API when --serve is set, wrapping the engine's
// log so the API follows it. The returned context ends when ctx does or the
// API fails; stop ends the server, waits for it, and returns its error.
func liveServe(ctx context.Context, d *engine.Deps, db *store.DB, cfg engine.Config, lf Flags, lt *liveTips, cur *conway.ConwayProtocolParameters, log *slog.Logger) (context.Context, func() error, error) {
	if lf.Serve == "" {
		return ctx, func() error { return nil }, nil
	}
	if err := checkServe(lf); err != nil {
		return nil, nil, err
	}
	s, err := newLiveServer(ctx, d.Log, db, cfg.Slots, cfg.Build.SystemStart, cfg.GovLifetime, d.Findings, lt.poolView(cfg.K), cur)
	if err != nil {
		return nil, nil, err
	}
	d.Log, d.Controls = s.log, s.controls
	ctx, cancel := context.WithCancel(ctx)
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error {
		if err := s.serve(gctx, lf.Serve, log); err != nil {
			return fmt.Errorf("live api: %w", err)
		}
		return nil
	})
	return gctx, func() error { cancel(); return g.Wait() }, nil
}
