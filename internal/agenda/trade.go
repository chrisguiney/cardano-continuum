package agenda

import (
	"fmt"
	"math"
	"slices"

	"github.com/chrisguiney/cardano-continuum/internal/population"
	"github.com/chrisguiney/cardano-continuum/internal/profile"
)

// Position is a wallet's place in the ADA market, in its primary currency.
type Position struct {
	// Currency is the wallet's primary currency's code.
	Currency string `json:"currency"`
	// Gain is ADA's mid rate over the wallet's cost basis, minus one: -0.2
	// is 20% under water.
	Gain float64 `json:"gain"`
	// Trend is the log change of ADA in the currency over the market's
	// window: positive is a rally.
	Trend float64 `json:"trend"`
	// Dip is ADA's log price less its moving average (market Price.Dip):
	// negative under it.
	Dip float64 `json:"dip"`
	// Dry is true when no exchange has ADA free to pay a buy out: a buy is
	// refused on chain, but the price still hears what was wanted.
	Dry bool `json:"dry,omitempty"`
	// Broke is true when the wallet's owner has no fiat above the months
	// of bills it keeps back, so it cannot buy now.
	Broke bool `json:"broke,omitempty"`
	// Short is ADA/USD's log return over the panic window and Sigma the
	// step returns' recent sd the trigger scales it by (market Fall); zero
	// before the price has moved a window's steps.
	Short float64 `json:"short,omitzero"`
	Sigma float64 `json:"sigma,omitzero"`
	// Panic is true when the fall is past the wallet's threshold and its
	// alarm is armed (profile.Panic): a trader panics.
	Panic bool `json:"panic,omitempty"`
}

// Trading is the ADA market as the agendas see it. A view without it, or
// an actor with no position (an exchange, a pool, a run without a market),
// scores no trade at all, so a run without a market decides as before.
type Trading interface {
	// Position is the actor's position; ok is false when it has none.
	Position(id population.ActorID) (pos Position, ok bool)
}

// Trade scores against idle's 1. A wallet buys and sells now and then,
// about as often as a holder pays; the trend over the market window scales
// a trader's buying (rallies draw buyers), while a hodl wallet's buying
// scales by exp(-trendGain * dip) against ADA's moving average instead
// (more under it, less over it), and under water by exp(-trendGain * gain)
// when that is more, up to trendCeil, so holders are the flow that lifts a
// crashed price.
//
// A sale scores sellScore D(gain) for every wallet, D the disposition
// effect (Shefrin and Statman 1985; Odean 1998): gains are realised more
// readily than losses, and however deep the loss the score settles at the
// loss level d:
//
//	D(g) = 1 + gainSlope g                       g >= 0
//	     = d + (1 - d) exp(g / lossWidth)        g < 0
//	d    = 1 - lossSpan * loss aversion
//
// D is continuous at zero, where most wallets sit, and capped in the loss,
// so no wallet sells harder the deeper it is under water. A trader whose
// position says it is triggered and armed (profile.Panic) adds panicScore,
// and its sale is then a panic with the chance panicScore over the score
// (Score.Panic); a hodl wallet never panics. lab/selling.ipynb section 5
// chooses each number; the trader's PGR/PLR there is 1.66 and the pooled
// 1.80, inside Odean's 1.2-2.
const (
	buyScore   = 0.02
	sellScore  = 0.01
	trendGain  = 3.0
	trendFloor = 0.25
	trendCeil  = 4.0
	gainSlope  = 0.5
	lossSpan   = 0.7
	lossWidth  = 0.05
	panicScore = 2.0
	// LossGain is the loss on its basis past which a wallet counts as
	// under water in the log's marks (wire.MarkUnder).
	LossGain = 0.1
	// patienceScale is the patience at which half the impatience is gone:
	// impatience is patienceScale / (patienceScale + patience).
	patienceScale = 3.0
)

// Impatience is patienceScale / (patienceScale + patience), in (0, 1]: 1
// for no patience, a half at patience 3. It spreads a wallet's panic
// threshold (profile.Panic Threshold).
func Impatience(patience float64) float64 {
	return patienceScale / (patienceScale + max(0, patience))
}

// positionOf is the actor's position when the view has a market.
func positionOf(v View, id population.ActorID) (Position, bool) {
	t, ok := v.(Trading)
	if !ok {
		return Position{}, false
	}
	return t.Position(id)
}

// trade scores buying ADA with fiat and selling it back; nothing without a
// market. A buy spends fiat, so the balance does not bound it; a sale needs
// ADA to sell. hodl marks the holder's agenda, which buys dips and never
// panics.
func trade(a population.Actor, v View, bal purse, hodl bool) []Score {
	pos, ok := positionOf(v, a.ID)
	if !ok {
		return nil
	}
	pull := min(trendCeil, max(trendFloor, math.Exp(trendGain*finite0(pos.Trend))))
	buy := Score{Kind: profile.IntentBuyADA, Value: buyScore * pull,
		Why: fmt.Sprintf("ADA %+.1f%% in %s over the window: buys at %.2fx", 100*pos.Trend, pos.Currency, pull)}
	if hodl {
		pull = min(trendCeil, max(trendFloor, math.Exp(-trendGain*finite0(pos.Dip))))
		buy.Value = buyScore * pull
		buy.Why = fmt.Sprintf("ADA %+.1f%% against its average: hodl, buys at %.2fx", 100*pos.Dip, pull)
	}
	if dip := min(trendCeil, math.Exp(-trendGain*finite0(pos.Gain))); hodl && pos.Gain < 0 && dip > pull {
		buy.Value = buyScore * dip
		buy.Why = fmt.Sprintf("down %.0f%% on cost in %s: hodl, buys the dip at %.2fx", -100*pos.Gain, pos.Currency, dip)
	}
	if pos.Broke {
		buy = off(profile.IntentBuyADA, "owner has no fiat above its buffer of bills")
	}
	return []Score{buy, sell(a, pos, bal, hodl)}
}

// excite multiplies the sale and buy scores in ss by the market's boosts,
// sells and buys, each panic's part with its sale, so a panic keeps its
// share of the sale. A boost of 1 leaves a score as it was, bit for bit,
// reason and all.
func excite(ss []Score, sells, buys float64) []Score {
	out := slices.Clone(ss)
	for i, s := range out {
		f := sells
		switch s.Kind {
		case profile.IntentBuyADA:
			f = buys
		case profile.IntentSellADA:
		default:
			continue
		}
		if f == 1 || s.Value <= 0 {
			continue
		}
		s.Value *= f
		s.Panic *= f
		s.Why += fmt.Sprintf("; trading drawn %.2fx", f)
		out[i] = s
	}
	return out
}

// chances is the chance a draw from ss, weighted by w as Choose weights
// it, would pick a sale and a buy.
func chances(ss []Score, w map[profile.IntentKind]float64) (sell, buy float64) {
	var total float64
	for _, s := range ss {
		weight := 1.0
		if x, ok := w[s.Kind]; ok {
			weight = finite(x)
		}
		e := finite(s.Value) * weight
		total += e
		switch s.Kind {
		case profile.IntentSellADA:
			sell += e
		case profile.IntentBuyADA:
			buy += e
		}
	}
	if total <= 0 || math.IsInf(total, 0) {
		return 0, 0
	}
	return sell / total, buy / total
}

// sell scores a sale from the wallet's gain on its cost basis and, for a
// wallet that is not hodl, the panic its position reports.
func sell(a population.Actor, pos Position, bal purse, hodl bool) Score {
	gain := finite0(pos.Gain)
	loss := 1 - lossSpan*min(1, max(0, a.Traits.LossAversion))
	s := pick(profile.IntentSellADA, sellScore*disposition(gain, loss), bal,
		fmt.Sprintf("%+.0f%% on cost in %s: sells at %.2fx", 100*gain, pos.Currency, disposition(gain, loss)))
	if !pos.Panic || hodl || s.Value <= 0 {
		return s
	}
	s.Value += panicScore
	s.Panic = panicScore
	s.Why = fmt.Sprintf("ADA %+.0f%% over the panic window in %s: panics", 100*pos.Short, pos.Currency)
	return s
}

// disposition is D(gain) for the loss level loss: 1 plus gainSlope per
// unit of gain, and on a loss a smooth fall from 1 to loss over about
// lossWidth.
func disposition(gain, loss float64) float64 {
	if gain >= 0 {
		return 1 + gainSlope*gain
	}
	return loss + (1-loss)*math.Exp(gain/lossWidth)
}

// finite0 is x, or zero when x is NaN or infinite.
func finite0(x float64) float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return 0
	}
	return x
}
