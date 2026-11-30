package agenda

import (
	"math"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"

	"pgregory.net/rapid"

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

// A gain draws profit taking; in a rally a trader buys more, in a slide
// less.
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

// excitedMarket is a market whose excitation boosts sales by sell and
// buys by buy.
type excitedMarket struct {
	trading
	sell, buy float64
}

func (e excitedMarket) Boost() (sell, buy float64) { return e.sell, e.buy }

// The market's excitation multiplies every trading agenda's buy score by
// its buy boost and its sale score, the panic's part with it, by its sell
// boost before the draw, so a panic keeps its share of the sale; a sale
// off the table stays off. The decision keeps the chances of a sale and a
// buy the scores had before.
func TestDecideScoresTimesTheBoost(t *testing.T) {
	pos := Position{Currency: "EUR", Gain: -0.3, Short: -0.2, Sigma: 0.01, Panic: true}
	w := map[profile.IntentKind]float64{profile.IntentSellADA: 2}
	for _, name := range tradeAgendas {
		p := mustFor(t, name)
		plain := Decide(trader(1, 0.5), rand.New(rand.NewPCG(1, 2)), market(pos), p, w)
		hot := Decide(trader(1, 0.5), rand.New(rand.NewPCG(1, 2)), excitedMarket{trading: market(pos), sell: 2.5, buy: 0.4}, p, w)
		for _, k := range []profile.IntentKind{profile.IntentBuyADA, profile.IntentSellADA} {
			f := 2.5
			if k == profile.IntentBuyADA {
				f = 0.4
			}
			a, b := scoreOf(plain.Scores, k), scoreOf(hot.Scores, k)
			if b.Value != a.Value*f || b.Panic != a.Panic*f {
				t.Fatalf("%s %s: boosted %v (panic %v), want %v times %v (panic %v)", name, k, b.Value, b.Panic, f, a.Value, a.Panic)
			}
		}
		var total float64
		for _, s := range plain.Scores {
			total += s.Value * *s.Weight
		}
		sell, buy := hot.Unexcited()
		ws, wb := scoreOf(plain.Scores, profile.IntentSellADA).Value*2/total, scoreOf(plain.Scores, profile.IntentBuyADA).Value/total
		if math.Abs(sell-ws) > 1e-15 || math.Abs(buy-wb) > 1e-15 {
			t.Fatalf("%s: unexcited chances %v %v, want %v %v", name, sell, buy, ws, wb)
		}
		if s, b := plain.Unexcited(); s != 0 || b != 0 {
			t.Fatalf("%s: a decision without an excitation has unexcited chances %v %v", name, s, b)
		}
	}
	empty := excitedMarket{trading: market(pos), sell: 3, buy: 3}
	empty.balance = 0
	d := Decide(trader(1, 0.5), rand.New(rand.NewPCG(1, 2)), empty, mustFor(t, "profit"), nil)
	if v := scoreOf(d.Scores, profile.IntentSellADA).Value; v != 0 {
		t.Fatalf("an empty wallet's boosted sale scores %v", v)
	}
}

// scoreOf is the score of kind k in ss.
func scoreOf(ss []Score, k profile.IntentKind) Score {
	for _, s := range ss {
		if s.Kind == k {
			return s
		}
	}
	return Score{}
}

// A boost of exactly 1 and 1, which a market without an active
// excitation reports, is the identity: every trading agenda's decision,
// its draw, scores and reasons, equals a market's that has no excitation
// at all, on positions drawn across gains, trends, dips, panics and broke
// owners.
func boostOfOneIsTheIdentity(t *rapid.T) {
	pos := Position{
		Currency: "USD",
		Gain:     rapid.Float64Range(-0.9, 3).Draw(t, "gain"),
		Trend:    rapid.Float64Range(-0.5, 0.5).Draw(t, "trend"),
		Dip:      rapid.Float64Range(-0.5, 0.5).Draw(t, "dip"),
		Short:    rapid.Float64Range(-0.3, 0).Draw(t, "short"),
		Sigma:    0.01,
		Panic:    rapid.Bool().Draw(t, "panic"),
		Broke:    rapid.Bool().Draw(t, "broke"),
	}
	name := rapid.SampledFrom(tradeAgendas).Draw(t, "agenda")
	a := trader(rapid.Float64Range(0, 10).Draw(t, "patience"), rapid.Float64Range(0, 1).Draw(t, "aversion"))
	p, err := For(name)
	if err != nil {
		t.Fatal(err)
	}
	seed := rapid.Uint64().Draw(t, "seed")
	plain := Decide(a, rand.New(rand.NewPCG(seed, 1)), market(pos), p, nil)
	one := Decide(a, rand.New(rand.NewPCG(seed, 1)), excitedMarket{trading: market(pos), sell: 1, buy: 1}, p, nil)
	if !reflect.DeepEqual(plain.Intent, one.Intent) || !reflect.DeepEqual(plain.Scores, one.Scores) || !reflect.DeepEqual(plain.Position, one.Position) {
		t.Fatalf("%s at %+v: boost 1 decides %+v, no excitation %+v", name, pos, one, plain)
	}
}

func TestBoostOfOneIsTheIdentity(t *testing.T) { rapid.Check(t, boostOfOneIsTheIdentity) }
