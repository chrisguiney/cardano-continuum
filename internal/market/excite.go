package market

import (
	"fmt"
	"math"

	"github.com/chrisguiney/cardano-continuum/internal/profile"
)

// Excitation is the state of the market's cross-excited order arrival
// (profile.Excite), sell then buy in every pair: the price's snapshot
// section beside State, nil without an active excitation.
type Excitation struct {
	// Heat is H, the kernel-weighted count of each side's earlier trades,
	// in trades a step: what excites this step.
	Heat [2]float64 `json:"heat"`
	// Counts are the agenda trades counted so far in State.Step.
	Counts [2]int `json:"counts"`
	// Expected is the sum, over the decisions so far in State.Step, of
	// their chance to sell and to buy at unexcited scores: the step's
	// background trades.
	Expected [2]float64 `json:"expected"`
	// Mean and Weight are the background mu's moving average of the
	// steps' Expected, Mean / Weight: weighted as a moving average and
	// normalised by the weight it has gathered, so the start reads the
	// steps seen, not zeros before them.
	Mean   [2]float64 `json:"mean"`
	Weight float64    `json:"weight"`
	// Attention is A, the moving average of earlier steps' |r| in calm
	// steps' mean sizes; 1 at the start.
	Attention float64 `json:"attention"`
	// Gain and GainWeight are the attention gain g's moving average,
	// Gain / GainWeight, which keep_rate divides g by.
	Gain       float64 `json:"gain"`
	GainWeight float64 `json:"gain_weight"`
}

// exciter is the excitation's terms: the numbers profile.Excite sets.
type exciter struct {
	// n is the branching matrix, rows the excited side.
	n [2][2]float64
	// trade is whether n is non-zero.
	trade bool
	// keep and give are the trade kernel's e^-b and 1 - e^-b.
	keep, give float64
	// avg and gainAvg are the background's and the gain's moving
	// averages' weights on a step.
	avg, gainAvg float64
	// keepRate scales each side's background to 1 less its row of n
	// and divides g by its average.
	keepRate bool
	// past and same are the attention weights a_p and a_s.
	past, same float64
	// keepA and giveA are the earlier moves' attention's e^-c and 1 - e^-c.
	keepA, giveA float64
	// unit is a calm step's mean size, sigma_bar sqrt(2/pi); 0 for a walk
	// with no volatility, which has no calm to measure a move against and
	// draws no attention.
	unit float64
}

// minRate is the background, in trades a step, below which a side has no
// rate to excite against: its boost is the attention's alone.
const minRate = 1e-12

// newExciter is e's terms at step seconds a step and a calm step sd of
// calm; nil when e is not active.
func newExciter(e profile.Excite, step, calm float64) *exciter {
	if !e.Active() {
		return nil
	}
	n := e.Matrix()
	return &exciter{
		n: n, trade: n != [2][2]float64{},
		keep: math.Exp(-step / e.Span), give: -math.Expm1(-step / e.Span),
		avg: -math.Expm1(-step / e.Background), gainAvg: -math.Expm1(-step / e.GainAverage),
		keepRate: *e.KeepRate,
		past:     *e.AttentionPast, same: *e.AttentionSame,
		keepA: math.Exp(-step / e.AttentionSpan), giveA: -math.Expm1(-step / e.AttentionSpan),
		unit: calm * math.Sqrt(2/math.Pi),
	}
}

// start is the state before the first step.
func (x *exciter) start() *Excitation { return &Excitation{Attention: 1} }

// background is mu per side, and whether the average has seen a step.
func (x *exciter) background(s *Excitation) (mu [2]float64, seen bool) {
	if s.Weight == 0 {
		return mu, false
	}
	return [2]float64{s.Mean[0] / s.Weight, s.Mean[1] / s.Weight}, true
}

// gain is the attention's g in a step whose walk moves the price by move
// through the book, 1 without attention.
func (x *exciter) gain(s *Excitation, move float64) float64 {
	if (x.past == 0 && x.same == 0) || x.unit == 0 {
		return 1
	}
	return (1 + x.past*s.Attention + x.same*math.Abs(move)/x.unit) / (1 + x.past + x.same)
}

// boost is the multiplier on the sell and buy scores in a step whose
// attention gain is g: lambda / mu times g, and with keep_rate times g
// over its moving average instead. Side j's heat excites side i in units
// of side j's rate, n[i][j] H[j] / mu[j], so with keep_rate side i's
// background is 1 - (n[i][0] + n[i][1]) of its rate: in trades this is n
// conjugated by the rates, D n D^-1 with D = diag(mu), which keeps n's
// spectral radius, so the long-run rate of each side is its background's
// own. Read in trades instead, (I - n) mu goes negative for the rarer
// side once the other trades more than (1 - n[i][i]) / n[i][j] times as
// often (m1's buys run two to a sale), and the clamp at 0 then lifts it.
//
// mu is the background the scores themselves carry, so lambda / mu must
// divide by the background now: over an average that lags it, the
// multiplier would scale the heat by the current background over the
// average, and a background a quarter over its average would make a
// branching ratio of 0.8 supercritical. The decisions' own chances give it
// (Expect), a step behind and averaged over a few.
//
// g averages a little above 1, since a thinning book makes moves larger
// than the calm unit, and it multiplies the heat as well as the
// background, so undivided it multiplies the branching ratio too: at 0.8
// an average g of 1.1 makes it 0.88 and nearly triples the rate of
// trading the profile fitted. Divided by its average over an hour it
// moves trading in time, not its level.
func (x *exciter) boost(s *Excitation, g float64) [2]float64 {
	m := [2]float64{1, 1}
	if mu, seen := x.background(s); x.trade && seen {
		var rel, live [2]float64
		for j := range mu {
			if mu[j] > minRate {
				rel[j], live[j] = s.Heat[j]/mu[j], 1
			}
		}
		for i := range m {
			if !(mu[i] > minRate) {
				continue
			}
			bg := 1.0
			if x.keepRate {
				bg -= x.n[i][0]*live[0] + x.n[i][1]*live[1]
			}
			m[i] = max(0, bg+x.n[i][0]*rel[0]+x.n[i][1]*rel[1])
		}
	}
	if x.keepRate && s.GainWeight > 0 {
		g /= s.Gain / s.GainWeight
	}
	return [2]float64{m[0] * g, m[1] * g}
}

// advance ends a step whose attention gain was g and whose return was r:
// the heat decays and takes the step's counts, the background average
// the step's expected trades, the attention |r|, the gain's average g,
// and the step's tallies restart.
//
// The first step starts the heat where its background would keep it, mu
// with keep_rate and mu times (I - n)^-1 1 without, as if the excitation
// had run before the run: from zero heat, keep_rate would hold the first
// minutes' trading to its background's share of its rate while the heat
// built.
func (x *exciter) advance(s *Excitation, g, r float64) {
	c := [2]float64{float64(s.Counts[0]), float64(s.Counts[1])}
	e := s.Expected
	s.Counts, s.Expected = [2]int{}, [2]float64{}
	if x.past != 0 && x.unit > 0 {
		s.Attention = x.keepA*s.Attention + x.giveA*math.Abs(r)/x.unit
	}
	s.Gain += x.gainAvg * (g - s.Gain)
	s.GainWeight += x.gainAvg * (1 - s.GainWeight)
	if !x.trade {
		return
	}
	_, seen := x.background(s)
	for i := range s.Mean {
		s.Mean[i] += x.avg * (e[i] - s.Mean[i])
	}
	s.Weight += x.avg * (1 - s.Weight)
	if !seen {
		mu, _ := x.background(s)
		s.Heat = x.settled(mu)
		return
	}
	for i := range s.Heat {
		s.Heat[i] = x.keep*s.Heat[i] + x.give*c[i]
	}
}

// settled is the long-run rate a background mu keeps up: mu itself with
// keep_rate, mu times (I - n)^-1 1 without (profile.Stationary keeps I -
// n invertible).
func (x *exciter) settled(mu [2]float64) [2]float64 {
	if x.keepRate {
		return mu
	}
	a, b, c, d := 1-x.n[0][0], -x.n[0][1], -x.n[1][0], 1-x.n[1][1]
	det := a*d - b*c
	return [2]float64{mu[0] * (d - b) / det, mu[1] * (a - c) / det}
}

// check refuses a state the process cannot reach.
func (x *exciter) check(s *Excitation) error {
	for _, v := range []float64{s.Heat[0], s.Heat[1], s.Expected[0], s.Expected[1], s.Mean[0], s.Mean[1], s.Weight, s.Attention, s.Gain, s.GainWeight} {
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
			return fmt.Errorf("market: excitation state holds %v, want finite numbers >= 0", v)
		}
	}
	if s.Weight > 1 || s.GainWeight > 1 || s.Counts[0] < 0 || s.Counts[1] < 0 {
		return fmt.Errorf("market: excitation state has weights %v and %v and counts %v, want weights at most 1 and counts >= 0", s.Weight, s.GainWeight, s.Counts)
	}
	return nil
}
