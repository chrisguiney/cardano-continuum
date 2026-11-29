package agenda

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/chrisguiney/cardano-continuum/internal/population"
	"github.com/chrisguiney/cardano-continuum/internal/profile"
)

// trading is a world with a market: every actor holds pos.
type trading struct {
	world
	pos Position
}

func (t trading) Position(population.ActorID) (Position, bool) { return t.pos, true }

// tradeAgendas are the wallet agendas that trade on an exchange.
var tradeAgendas = []profile.AgendaName{"hodl", "dapp", "yield", "profit", "opportunist"}

func market(pos Position) trading {
	return trading{world: ok(fakeView{balance: 1000 * ada, stake: true}), pos: pos}
}

// Without a market no agenda scores a trade, not even at zero: a run
// without one decides, and logs its scores, as before.
func TestTradeNeedsAMarket(t *testing.T) {
	for _, name := range tradeAgendas {
		for _, s := range mustFor(t, name).Score(actor(profile.Wallet, 1), ok(fakeView{balance: 1000 * ada})) {
			if s.Kind == profile.IntentBuyADA || s.Kind == profile.IntentSellADA {
				t.Fatalf("%s scores %s without a market", name, s.Kind)
			}
		}
	}
}

// With a market every trading agenda buys and sells now and then, and a
// sale needs ADA to sell.
func TestTradeScores(t *testing.T) {
	for _, name := range tradeAgendas {
		ss := mustFor(t, name).Score(actor(profile.Wallet, 1), market(Position{Currency: "EUR"}))
		if value(ss, profile.IntentBuyADA) <= 0 || value(ss, profile.IntentSellADA) <= 0 {
			t.Fatalf("%s: buy %v sell %v", name, value(ss, profile.IntentBuyADA), value(ss, profile.IntentSellADA))
		}
		can, _ := Intents(name)
		if !slices.Contains(can, profile.IntentBuyADA) || !slices.Contains(can, profile.IntentSellADA) {
			t.Fatalf("%s does not declare its trades: %v", name, can)
		}
	}
	broke := market(Position{Currency: "EUR"})
	broke.balance = 0
	ss := mustFor(t, "hodl").Score(actor(profile.Wallet, 1), broke)
	if value(ss, profile.IntentSellADA) != 0 || value(ss, profile.IntentBuyADA) <= 0 {
		t.Fatal("an empty wallet sells, or cannot buy")
	}
}

// The decision carries the position its scores read, for the why box.
func TestDecideCarriesPosition(t *testing.T) {
	pos := Position{Currency: "JPY", Gain: -0.2, Trend: 0.01}
	d := Decide(actor(profile.Wallet, 1), rand.New(rand.NewPCG(1, 2)), market(pos), mustFor(t, "hodl"), nil)
	if d.Position == nil || *d.Position != pos {
		t.Fatalf("decision position %+v, want %+v", d.Position, pos)
	}
	d = Decide(actor(profile.Wallet, 1), rand.New(rand.NewPCG(1, 2)), ok(fakeView{}), mustFor(t, "hodl"), nil)
	if d.Position != nil {
		t.Fatal("a decision without a market carries a position")
	}
}

func trader(patience, aversion float64) population.Actor {
	a := actor(profile.Wallet, patience)
	a.Traits.LossAversion = aversion
	return a
}

// Under water a loss-averse, impatient wallet sells, more the deeper the
// loss; a patient or calm one sells less; a hodl wallet holds for the
// recovery whatever its traits.
func TestDrawdownSellVsHodl(t *testing.T) {
	down := market(Position{Currency: "USD", Gain: -0.3})
	deeper := market(Position{Currency: "USD", Gain: -0.5})
	flat := market(Position{Currency: "USD"})
	sell := func(name profile.AgendaName, a population.Actor, v View) float64 {
		return value(mustFor(t, name).Score(a, v), profile.IntentSellADA)
	}
	panicky := trader(0.5, 0.9)
	if !(sell("profit", panicky, down) > 5*sell("profit", panicky, flat)) {
		t.Fatalf("panic sale %v against a standing %v", sell("profit", panicky, down), sell("profit", panicky, flat))
	}
	if !(sell("profit", panicky, deeper) > sell("profit", panicky, down)) {
		t.Fatal("a deeper loss does not sell more")
	}
	if !(sell("profit", trader(20, 0.9), down) < sell("profit", panicky, down)) {
		t.Fatal("patience does not hold a sale back")
	}
	if !(sell("profit", trader(0.5, 0.1), down) < sell("profit", panicky, down)) {
		t.Fatal("a calm wallet sells as much as a loss-averse one")
	}
	ss := mustFor(t, "hodl").Score(panicky, down)
	if value(ss, profile.IntentSellADA) != 0 || !strings.Contains(why(ss, profile.IntentSellADA), "hodl") {
		t.Fatalf("hodl under water: sell %v (%q)", value(ss, profile.IntentSellADA), why(ss, profile.IntentSellADA))
	}
}

// On a gain past the take-profit line a wallet takes profit; in a rally a
// trader buys more, in a slide less.
func TestRallyBuysAndProfitTaking(t *testing.T) {
	a := trader(1, 0.5)
	sellAt := func(g float64) float64 {
		return value(mustFor(t, "hodl").Score(a, market(Position{Gain: g})), profile.IntentSellADA)
	}
	if !(sellAt(0.4) > sellAt(0)) {
		t.Fatal("no profit taking on a 40% gain")
	}
	buyAt := func(trend float64) float64 {
		return value(mustFor(t, "profit").Score(a, market(Position{Trend: trend})), profile.IntentBuyADA)
	}
	if !(buyAt(0.1) > buyAt(0) && buyAt(0) > buyAt(-0.1)) {
		t.Fatalf("buys %v %v %v do not follow the trend", buyAt(-0.1), buyAt(0), buyAt(0.1))
	}
}

// A holder leans against the price, not with it: it buys more the further
// ADA is under its moving average and less over it, whatever the trend over
// the short window says, so holders' buying lifts a crashed price instead
// of chasing it (models/specs/price-feedback).
func TestHodlBuysUnderTheAverage(t *testing.T) {
	a := trader(1, 0.5)
	buy := func(dip, trend float64) float64 {
		return value(mustFor(t, "hodl").Score(a, market(Position{Dip: dip, Trend: trend})), profile.IntentBuyADA)
	}
	if !(buy(-0.3, 0) > buy(0, 0) && buy(0, 0) > buy(0.3, 0)) {
		t.Fatalf("hodl buys %v %v %v under, at and over the average", buy(-0.3, 0), buy(0, 0), buy(0.3, 0))
	}
	if buy(0, 0.2) != buy(0, -0.2) {
		t.Fatal("a holder's buys follow the short trend")
	}
}

// A holder under water buys the dip, more the deeper it is, even in a
// slide that holds other buyers back; a trader does not. Holders' dip
// buying is the flow that lifts the price out of a crash
// (models/specs/price-feedback).
func TestHodlBuysTheDip(t *testing.T) {
	a := trader(1, 0.5)
	buy := func(name profile.AgendaName, gain float64) float64 {
		return value(mustFor(t, name).Score(a, market(Position{Gain: gain, Trend: -0.1})), profile.IntentBuyADA)
	}
	if !(buy("hodl", -0.5) > buy("hodl", -0.3) && buy("hodl", -0.3) > 2*buy("hodl", 0)) {
		t.Fatalf("hodl buys %v %v %v at gains -0.5 -0.3 0", buy("hodl", -0.5), buy("hodl", -0.3), buy("hodl", 0))
	}
	if buy("profit", -0.5) != buy("profit", 0) {
		t.Fatal("a trader's buys follow its loss")
	}
}

func why(ss []Score, k profile.IntentKind) string {
	for _, s := range ss {
		if s.Kind == k {
			return s.Why
		}
	}
	return ""
}

// A wallet still chooses to buy while no exchange has ADA free to pay out:
// the engine refuses the buy on chain but the price hears it, so a dry
// market raises the price instead of silencing its buyers. The buy scores
// as it would with ADA to pay it.
func TestTradeBuyIsScoredWhenExchangesAreDry(t *testing.T) {
	for _, name := range tradeAgendas {
		dry := mustFor(t, name).Score(actor(profile.Wallet, 1), market(Position{Currency: "EUR", Dry: true}))
		wet := mustFor(t, name).Score(actor(profile.Wallet, 1), market(Position{Currency: "EUR"}))
		if v := value(dry, profile.IntentBuyADA); v <= 0 || v != value(wet, profile.IntentBuyADA) {
			t.Fatalf("%s buys at %v with dry exchanges, %v with ADA to pay", name, v, value(wet, profile.IntentBuyADA))
		}
		if value(dry, profile.IntentSellADA) <= 0 {
			t.Fatalf("%s: a dry exchange stops a sale", name)
		}
	}
}

// A wallet whose owner has no fiat above its buffer scores no buy, and
// says why; its sales are unaffected.
func TestBrokeOwnerScoresNoBuy(t *testing.T) {
	a := actor(profile.Wallet, 0)
	for _, name := range tradeAgendas {
		pol, _ := For(name)
		v := trading{world: world{fakeView: fakeView{balance: 1000 * ada}}, pos: Position{Currency: "USD", Broke: true}}
		s := score(pol.Score(a, v), profile.IntentBuyADA)
		if s.Value != 0 || s.Why != "owner has no fiat above its buffer of bills" {
			t.Errorf("%s: buy %v (%s), want off for a broke owner", name, s.Value, s.Why)
		}
	}
}
