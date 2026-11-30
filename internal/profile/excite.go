package profile

import (
	"math"
	"slices"
)

// Excite is cross-excited order arrival (lab/hawkes.ipynb, variant c): a
// Hawkes process over the wallets' ADA trades, and attention, price moves
// drawing traders. Each wallet's sell and buy scores are multiplied by
//
//	m[k]      = (B + N (H[k] / mu[k])) * g[k]     (per side, H / mu elementwise)
//	B         = 1 - N 1                         (keep_rate; 1 without)
//	H[k+1]    = e^-b H[k] + (1 - e^-b) C[k],    b = step / Span
//	g[k]      = (1 + a_p A[k] + a_s |x[k]| / u) / (1 + a_p + a_s)
//	A[k+1]    = e^-c A[k] + (1 - e^-c) |r[k]| / u,  c = step / AttentionSpan,  A[0] = 1
//
// per side, sell then buy, C[k] the agenda trades counted in step k, mu
// the background, r[k] the step's return, x[k] the move the step's walk
// makes through the book (news, noise and jumps over the book's share,
// and any shock) and u = sigma_bar sqrt(2/pi), a calm step's mean size.
// The kernel (1 - e^-b) e^(-b (l - 1)) over lags l >= 1 sums to one, so
// a side-j trade causes N[i][j] mu_i / mu_j side-i trades over its
// lifetime: N in units of the sides' rates, the same at equal rates. In
// trades the branching matrix is D N D^-1, D = diag(mu), which has N's
// eigenvalues, so the process is stationary iff N's spectral radius, the
// branching ratio, is under 1. With keep_rate each side's background is
// 1 - (N[i][0] + N[i][1]) of its rate and the long-run rate is the
// background's own (lab/derive/hawkes.py relative); a row summing to 1
// or more would leave no background, so keep_rate refuses one. g is divided by
// its moving average over GainAverage seconds: g multiplies the heat too,
// so an average above 1 would multiply the branching ratio by it
// (internal/market). The lab sums each wallet's chance to trade in the
// step for mu; the engine's wallets choose one at a time as they wake, so
// mu is the moving average over Background seconds of the steps' sums of
// each decision's chance to sell and to buy at unexcited scores, a step
// behind.
//
// a_s reads the step a wallet is in: the walk's next step is exogenous
// and known before the wallets act (internal/market curve), and one
// engine step stands for a day, whose news draws traders as it is priced
// (the mixture of distributions of Clark 1973 and Tauchen and Pitts
// 1983). It is the one place a wallet reads the step it is in.
type Excite struct {
	// N is the branching matrix, rows the excited side and columns the
	// exciting one, sell then buy, in units of the sides' rates: N[0][1]
	// is the sales one buy causes, per sale the background makes for each
	// buy it makes.
	// Nil takes the default; a zero matrix is no trade excitation.
	N [][]float64 `yaml:"n"`
	// Span is the seconds a trade's excitation decays over (1/b steps).
	Span float64 `yaml:"span"`
	// Background is the seconds of the moving average of the decisions'
	// unexcited chances to trade that estimates the background mu: short,
	// since the multiplier must divide by the background the scores carry
	// now.
	Background float64 `yaml:"background"`
	// GainAverage is the seconds of the moving average of the attention
	// gain that keep_rate divides the gain by: long, or it would divide
	// away the clustering it measures.
	GainAverage float64 `yaml:"gain_average"`
	// AttentionPast is a_p, the weight on earlier moves. Nil takes the
	// default, so 0 can be set.
	AttentionPast *float64 `yaml:"attention_past"`
	// AttentionSame is a_s, the weight on the move the step itself makes.
	// Nil takes the default, so 0 can be set.
	AttentionSame *float64 `yaml:"attention_same"`
	// AttentionSpan is the seconds earlier moves' attention decays over.
	AttentionSpan float64 `yaml:"attention_span"`
	// KeepRate scales each side's background to 1 - its row of N's sum,
	// so trade excitation re-times trading instead of multiplying each
	// side's rate by its element of (I - N)^-1 1. Nil takes the default,
	// true.
	KeepRate *bool `yaml:"keep_rate"`
}

// Matrix is N as an array; zero where N is nil or not 2x2.
func (e Excite) Matrix() [2][2]float64 {
	var n [2][2]float64
	if len(e.N) != 2 || len(e.N[0]) != 2 || len(e.N[1]) != 2 {
		return n
	}
	n[0][0], n[0][1], n[1][0], n[1][1] = e.N[0][0], e.N[0][1], e.N[1][0], e.N[1][1]
	return n
}

// Active reports whether anything excites trading: a non-zero matrix or
// attention. An inactive section leaves the engine's runs as they were
// without one, bit for bit.
func (e Excite) Active() bool {
	return e.Matrix() != [2][2]float64{} || e.AttentionPast != nil && *e.AttentionPast != 0 || e.AttentionSame != nil && *e.AttentionSame != 0
}

// Radius is the spectral radius of n, the largest size of its
// eigenvalues: for a branching matrix, the expected trades one trade
// causes in the long run.
func Radius(n [2][2]float64) float64 {
	half := (n[0][0] + n[1][1]) / 2
	disc := (n[0][0]-n[1][1])*(n[0][0]-n[1][1])/4 + n[0][1]*n[1][0]
	if disc < 0 {
		return math.Sqrt(n[0][0]*n[1][1] - n[0][1]*n[1][0])
	}
	s := math.Sqrt(disc)
	return max(math.Abs(half+s), math.Abs(half-s))
}

// Stationary reports whether a Hawkes process with the non-negative
// branching matrix n settles to a finite mean rate, each side's mu times
// its element of (I - n)^-1 1 (Excite's units): iff
// its spectral radius is under 1, which for a non-negative matrix is
// I - n being a non-singular M-matrix, its diagonal and determinant
// positive. Row or column sums under 1 suffice but are not necessary.
func Stationary(n [2][2]float64) bool {
	return 1-n[0][0] > 0 && 1-n[1][1] > 0 && (1-n[0][0])*(1-n[1][1])-n[0][1]*n[1][0] > 0
}

// fill gives the section's unset fields their defaults.
func (e Excite) fill(d Excite) Excite {
	if e.N == nil {
		e.N = [][]float64{slices.Clone(d.N[0]), slices.Clone(d.N[1])}
	}
	if e.Span == 0 {
		e.Span = d.Span
	}
	if e.Background == 0 {
		e.Background = d.Background
	}
	if e.GainAverage == 0 {
		e.GainAverage = d.GainAverage
	}
	if e.AttentionPast == nil {
		e.AttentionPast = ptr(*d.AttentionPast)
	}
	if e.AttentionSame == nil {
		e.AttentionSame = ptr(*d.AttentionSame)
	}
	if e.AttentionSpan == 0 {
		e.AttentionSpan = d.AttentionSpan
	}
	if e.KeepRate == nil {
		keep := *d.KeepRate
		e.KeepRate = &keep
	}
	return e
}

// validate checks a filled section.
func (e Excite) validate() error {
	const field = "markets.ada.excite"
	if len(e.N) != 2 || len(e.N[0]) != 2 || len(e.N[1]) != 2 {
		return fieldErr(field+".n", "must be 2x2, [[sell from sell, sell from buy], [buy from sell, buy from buy]], got %v", e.N)
	}
	n := e.Matrix()
	for _, row := range n {
		for _, v := range row {
			if err := finiteNonNeg(field+".n", v); err != nil {
				return err
			}
		}
	}
	if !Stationary(n) {
		return fieldErr(field+".n", "the branching ratio, n's spectral radius, must be under 1 or trading grows without bound, got %s for %v", ff(Radius(n)), e.N)
	}
	for i, row := range n {
		if *e.KeepRate && !(row[0]+row[1] < 1) {
			return fieldErr(field+".n", "with keep_rate each row must sum to under 1, the share of its side's rate the excitation takes, got %s for row %d of %v", ff(row[0]+row[1]), i, e.N)
		}
	}
	for _, f := range []struct {
		name string
		v    float64
	}{{"span", e.Span}, {"background", e.Background}, {"gain_average", e.GainAverage}, {"attention_span", e.AttentionSpan}} {
		if !(f.v > 0) || math.IsInf(f.v, 0) {
			return fieldErr(field+"."+f.name, "must be finite and > 0, got %s", ff(f.v))
		}
	}
	if err := finiteNonNeg(field+".attention_past", *e.AttentionPast); err != nil {
		return err
	}
	return finiteNonNeg(field+".attention_same", *e.AttentionSame)
}
