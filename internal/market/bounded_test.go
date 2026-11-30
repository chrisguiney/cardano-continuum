package market

import (
	"math"
	"testing"

	"pgregory.net/rapid"

	"github.com/chrisguiney/cardano-continuum/internal/profile"
	"github.com/chrisguiney/cardano-continuum/internal/sched"
)

// flowStep is one step's wanted flow, in depths of the step's book, and
// its active wallets.
type flowStep struct {
	buy, sell, forced float64
	wallets           int
}

// lumpy is a step's wanted flow on one side: nothing half the time, a
// whale's 1e4 depths at the edge, as rapid favours the ends of a range.
func lumpy(t *rapid.T, label string) float64 {
	if rapid.Bool().Draw(t, label+" quiet") {
		return 0
	}
	return rapid.Float64Range(0, 1e4).Draw(t, label)
}

// drawFlows is 50-400 steps of wanted flow against 0-5000 active
// wallets: an empty market, a whale, a run on one side and noise alike.
func drawFlows(t *rapid.T) []flowStep {
	return rapid.SliceOfN(rapid.Custom(func(t *rapid.T) flowStep {
		return flowStep{lumpy(t, "buy"), lumpy(t, "sell"), lumpy(t, "forced"), rapid.IntRange(0, 5000).Draw(t, "wallets")}
	}), 50, 400).Draw(t, "flows")
}

// drawMarket is the default market with its feedback terms drawn over
// and past their plausible ranges, the walk's noise left on.
func drawMarket(t *rapid.T) profile.Markets {
	m := profile.DefaultMarkets()
	m.ADA.Impact = ptr(rapid.Float64Range(0, 0.5).Draw(t, "impact"))
	m.ADA.Kappa = ptr(rapid.Float64Range(0, 2).Draw(t, "kappa"))
	m.ADA.Smooth = ptr(rapid.Float64Range(0, 600).Draw(t, "smooth"))
	m.ADA.Supply.S0 = ptr(rapid.Float64Range(0, 3).Draw(t, "s0"))
	m.ADA.Supply.Eta = ptr(rapid.Float64Range(0, 8).Draw(t, "eta"))
	return m
}

// Whatever the wallets want, within a whale's 1e4 depths a step a side,
// the price stays a finite positive number, every move's impact is within
// impact of zero (tanh saturates the excess, so no flow moves a step by
// more), and the state stays one a snapshot restores. Bounded flow is the
// premise: a step's move is then bounded, so no finite run reaches an
// overflow.
func staysFinite(t *rapid.T) {
	m := drawMarket(t)
	impact, _ := m.ADA.Feedback()
	px := New(seed(uint64(rapid.IntRange(0, 255).Draw(t, "seed"))), m).Price()
	for k, f := range drawFlows(t) {
		at := sched.Time(k) * px.c.stepMs
		px.Advance(at, f.wallets)
		book := m.ADA.WalletDepth * float64(max(f.wallets, 1))
		px.Want(at, Buy, f.buy*book)
		px.Want(at, Sell, f.sell*book)
		px.Want(at, Forced, f.forced*book)
		for _, mv := range px.Advance(at+px.c.stepMs, f.wallets) {
			checkMove(t, mv, impact)
		}
	}
	if err := px.Load(px.Save()); err != nil {
		t.Fatalf("the state no longer restores: %v", err)
	}
}

// checkMove fails t unless mv's price is finite and positive and its
// impact within impact of zero.
func checkMove(t *rapid.T, mv Move, impact float64) {
	if !(mv.ADA > 0) || math.IsInf(mv.ADA, 0) || !(mv.Fund > 0) || math.IsInf(mv.Fund, 0) {
		t.Fatalf("step %d: ADA %v, fundamental %v", mv.Step, mv.ADA, mv.Fund)
	}
	if math.IsNaN(mv.Excess) || math.IsNaN(mv.Supply) || math.IsInf(mv.Supply, 0) || !(math.Abs(mv.Impact) <= impact) {
		t.Fatalf("step %d: excess %v, supply %v, impact %v past %v", mv.Step, mv.Excess, mv.Supply, mv.Impact, impact)
	}
}

func TestFinitePrice(t *testing.T) { rapid.Check(t, staysFinite) }

func FuzzFinitePrice(f *testing.F) { f.Fuzz(rapid.MakeFuzz(staysFinite)) }
