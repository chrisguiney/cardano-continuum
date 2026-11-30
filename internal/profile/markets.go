package profile

import (
	"fmt"
	"math"
	"regexp"
	"slices"
)

// Markets parameterises the ADA market the population trades in
// (internal/market): the currencies wallets think in, the exchanges they
// trade through, and how the ADA rate moves births. Times are seconds of
// simulated time and rates are per hour of it: a fake run lasts minutes,
// so the defaults compress a market's swings into that span on purpose.
//
// A file without a markets section has no market; a section that leaves a
// field out takes the field's DefaultMarkets value.
type Markets struct {
	// Step is the seconds between moves of every price path; the paths are
	// constant in between.
	Step float64 `yaml:"step"`
	// QuoteEvery is the seconds between Quote records in the log.
	QuoteEvery float64 `yaml:"quote_every"`
	// ADA is the ADA/USD path.
	ADA ADAPath `yaml:"ada"`
	// FX is the currencies' paths against USD.
	FX FXPath `yaml:"fx"`
	// Currencies are the currencies wallets hold, by population share.
	Currencies []Currency `yaml:"currencies"`
	// Exchanges are the venues that quote ADA.
	Exchanges []Exchange `yaml:"exchanges"`
	// Extra is the chance of each further preferred currency: a wallet has
	// k extra currencies with probability (1-Extra) Extra^k.
	Extra float64 `yaml:"extra"`
	// Venue is how a wallet picks an exchange.
	Venue Venue `yaml:"venue"`
	// Births is how the ADA rate in a currency moves that currency's births.
	Births BirthResponse `yaml:"births"`
	// Deaths is how a prolonged fall moves the dormancy and abandonment of
	// the wallets whose profiles opt in (Hazards.Market).
	Deaths DeathResponse `yaml:"deaths"`
	// Panic is when a market wallet panics and sells.
	Panic Panic `yaml:"panic"`
}

// Panic is a threshold rule on how fast ADA/USD falls (Granovetter 1978;
// lab/selling.ipynb section 4). Wallet i is triggered while the log
// return over the last Window seconds is below -k_i sigma sqrt(w), w the
// window in steps and sigma the step returns' moving sd over Span seconds
// as of the step before the window, floored at Floor times the walk's step
// sd, with k_i = KMin + KScale E_i / impatience_i and E_i a standard
// exponential drawn once per wallet. A triggered wallet panics once, then
// re-arms Refractory seconds later once its trigger has cleared, so it
// panics at most once per episode. The thresholds' density is largest at
// KMin, E[impatience] / KScale there, which keeps the panic loop's gain
// under one (0.26 at m1's numbers); a point mass of thresholds is the
// avalanche the spread exists to prevent.
type Panic struct {
	// Window is the seconds the fall is measured over.
	Window float64 `yaml:"window"`
	// Span is the seconds of the moving variance of step returns.
	Span float64 `yaml:"span"`
	// Floor is the least sd the trigger reads, in step sds of the walk.
	Floor float64 `yaml:"floor"`
	// Refractory is the seconds after a panic before the wallet can re-arm.
	Refractory float64 `yaml:"refractory"`
	// KMin is the least threshold, in sds of the window's return.
	KMin float64 `yaml:"k_min"`
	// KScale spreads the thresholds above KMin.
	KScale float64 `yaml:"k_scale"`
}

// Steps are the window and the refractory time in steps of step seconds.
func (p Panic) Steps(step float64) (window, refractory int) {
	return max(1, int(math.Round(p.Window/step))), int(math.Round(p.Refractory / step))
}

// Threshold is a wallet's threshold k = KMin + KScale e / impatience,
// from its standard exponential draw e and its impatience in (0, 1].
func (p Panic) Threshold(e, impatience float64) float64 {
	return p.KMin + p.KScale*e/impatience
}

// ADAPath is ADA/USD: a log fundamental that news moves, a price that
// takes the news at once and wanders off the fundamental on noise trading,
// a pull back, and the excess demand of the wallets' own orders against a
// supply of ADA from outside. Per step of dt hours,
//
//	ln F' = ln F + (Trend + Drift*regime) dt + NewsVol √(v dt) z1 + jumps
//	ln P' = ln P + ((ln F' - ln F) + NoiseVol √(v dt) z2) / d
//	        + Kappa*(ln F - ln P) dt + Impact*tanh(e / d)
//	e     = avg((wanted buys - wanted sales) / depth) - S / depth
//	S     = Supply.S0 * depth * exp(Supply.Eta (ln P - ln F))
//
// where v is the step's trading clock, a variance multiplier of mean 1
// (Activity; 1 with none), regime is +1 (bull) or -1 (bear) and flips at
// RegimeRate per hour, jumps of log size N(JumpMean, JumpSD) arrive at
// JumpRate per hour, the
// wanted buys and sales are the ADA the wallets' orders wanted in the step
// before, filled or not, avg is their moving average over Smooth seconds,
// depth is WalletDepth times the active wallets, and S is the standing
// supply the exchanges are restocked with, and d the book's share of its
// depth, which thins when the price has lately moved more than the walk
// alone moves it (Depth; 1 at Depth.Min 1). The
// regime and the jumps are news: they reprice the fundamental. A Shock
// moves the price alone, so the pull and the flow heal it.
//
// Without the flow and with the whole book, the gap ln P - ln F is an
// Ornstein-Uhlenbeck process whose spread settles at NoiseVol/√(2 Kappa),
// while ln F wanders as a walk. A step's return carries both: its variance
// is (NewsVol² + NoiseVol² + the jumps') dt, and only that total shows in
// a price series; a book that thins raises it, in bursts.
// Flow and depth are in ADA: a book's USD depth scales with the price, so
// this is USD flow over a USD depth that moves with the price. There
// is no -vol²/2 term: ln P, not P, is driftless without regime and flow, so
// the median price holds its level instead of decaying.
// internal/market implements it; lab/noise.ipynb derives the split into
// news and noise and lab/closed.ipynb the excess demand and the supply.
type ADAPath struct {
	// Start is ADA/USD at time zero, and the fundamental's starting level.
	Start float64 `yaml:"start"`
	// NewsVol is the fundamental's volatility per √hour: news, which the
	// price takes on at once and nothing pulls back.
	NewsVol float64 `yaml:"news_vol"`
	// NoiseVol is the price's own volatility per √hour around the
	// fundamental: noise trading, which the pull undoes.
	NoiseVol float64 `yaml:"noise_vol"`
	// Drift is the regime's drift per hour of the fundamental, in log
	// units.
	Drift float64 `yaml:"drift"`
	// RegimeRate is regime flips per hour.
	RegimeRate float64 `yaml:"regime_rate"`
	// JumpRate is jumps per hour.
	JumpRate float64 `yaml:"jump_rate"`
	// JumpMean is a jump's mean log size; 0 makes jumps symmetric.
	JumpMean float64 `yaml:"jump_mean"`
	// JumpSD is a jump's log size spread.
	JumpSD float64 `yaml:"jump_sd"`
	// Activity is the shape nu of the trading clock (Clark 1973): each
	// step's news and noise draws are scaled by the root of a variance
	// multiplier drawn from Gamma(nu, 1/nu), mean 1, so a step's variance
	// is kept on average while quiet steps are quieter and busy ones
	// wilder. A step is then a Gaussian of random variance, kurtosis
	// 3 (1 + 1/nu); at nu 1 it is Laplace. The jumps are not scaled. 0 is
	// no clock, every step's variance the same. Nil takes the default, so
	// 0 can be set.
	Activity *float64 `yaml:"activity"`
	// WalletDepth is the ADA of one step's net flow per active wallet that
	// moves log rate by about Impact: the book is WalletDepth times the
	// active wallets deep, so a population ten times the size, trading ten
	// times the flow, moves the price alike. A step's flow saturates at the
	// depth through tanh, so no step moves it by more than twice Impact.
	WalletDepth float64 `yaml:"wallet_depth"`
	// Average is the seconds over which ADA/USD's moving average is taken:
	// the level a dip buyer compares the price to (market Price.Dip).
	Average float64 `yaml:"average"`
	// Smooth is the seconds over which the wanted net flow, in depths, is
	// averaged (a moving average's time constant) before it meets the
	// supply and tanh saturates the excess: a lumpy flow then rests the
	// price where its mean meets the supply, as lab/closed.ipynb derives,
	// instead of where its saturated steps cancel. A minute, so a crash's
	// buying and news still move the price within a few steps. 0 hears
	// each step alone. Nil takes the default.
	Smooth *float64 `yaml:"smooth"`
	// Impact is the log move one depth of saturated excess demand makes; 0
	// leaves the path exogenous. Nil takes the default,
	// so 0 can be set.
	Impact *float64 `yaml:"impact"`
	// Kappa is the pull of log rate back to the fundamental per hour; 0 is
	// no fundamental. Nil takes the default, so 0 can be set.
	Kappa *float64 `yaml:"kappa"`
	// Trend is the fundamental's log drift per hour.
	Trend float64 `yaml:"trend"`
	// Shocks are scheduled moves of the exogenous walk, such as a crash to
	// test recovery against; none by default.
	Shocks []Shock `yaml:"shocks,omitempty"`
	// Supply is the ADA that comes into the exchanges from outside the
	// population.
	Supply Supply `yaml:"supply"`
	// Depth is how the book thins when the price has lately moved more
	// than the walk alone moves it.
	Depth Depth `yaml:"depth"`
	// Excite is how trades and price moves draw more trading.
	Excite Excite `yaml:"excite"`
}

// Depth thins the book in turmoil (lab/depth.ipynb, variant iv): the
// whole step trades through a book left with a share
//
//	d[k]     = clamp(sigma_bar / sigma[k], Min, 1)
//	sigma[k] = sqrt(v[k]),  v[k+1] = v[k] + l (r[k]^2 - v[k]),  l = 1 - exp(-dt/Window)
//
// of its depth, sigma_bar the walk's own step sd (news, noise and jumps)
// and sigma the step returns' moving sd as of the step before, so the
// news and the noise move log price 1/d as far and the excess demand
// meets a book d as deep: tanh(e/d). The fundamental moves by the news
// alone, so a thin book overshoots it and the pull brings the price back;
// a shock moves the price as it would at full depth. No step moves more
// than 1/Min times what it would at full depth, which bounds the variance.
// A walk with no volatility has no calm to measure a move against: any
// move thins its book to Min.
type Depth struct {
	// Min is the least share of its depth the book keeps; 1 is no
	// thinning. 0.6 puts the |r| autocorrelation at lag 1 at real ADA's
	// 0.166 in the lab model with the trading clock at 1.5 (0.67 without
	// it: lab/depth.ipynb section 5). Nil takes the default.
	Min *float64 `yaml:"min"`
	// Window is the seconds of the moving variance of step returns the
	// share reads: a step, since real ADA's clustering lasts a day or two
	// and a longer memory puts autocorrelation at lag 5 that it lacks.
	Window float64 `yaml:"window"`
}

// Share is the depth's least share of the book, 1 where unset.
func (d Depth) Share() float64 {
	if d.Min == nil {
		return 1
	}
	return *d.Min
}

// Supply is the stream of ADA that restocks the exchanges' floats from
// outside the wallets (on a devnet the faucet; in a fake run a source
// funded at genesis): the holders, reserves and other markets the
// population is a small sample of. It is what stops the population's
// standing net buy from ratcheting the price: fiat-sized buying of B a
// step meets S0 depths a wallet at P* = B / (S0 depth), and above P* buys
// fewer ADA. Every number here is synthetic: exchange trades are off
// chain, and nothing in the chain data fits them. lab/closed.ipynb derives
// each one.
type Supply struct {
	// S0 is the standing supply per active wallet per step, in depths
	// (WalletDepth ADA) at the fundamental. The default is fitted to the
	// engine's own wanted flow, so the start is the resting price: the
	// wanted net buying, (wanted buys - wanted sales) / depth brought back
	// to the start price (times P/P0, fiat-sized), averaged over the first
	// thirty run minutes of fake runs of seeds 1-8 at 200 wallets with
	// s0 1.1, the median over seeds (one seed's 3.3 skews the pooled mean,
	// 1.48). It is fitted, but to the engine's synthetic population. Scaling with the
	// active wallets, a growing population trading as before leaves the
	// price where it was. 0 is no supply. Nil takes the default.
	S0 *float64 `yaml:"s0"`
	// Eta is the supply's elasticity to the price's gap to the
	// fundamental: more is offered above F, less below. It is how much
	// news the price keeps: the resting price follows a share
	// Eta/(1+Eta) of the fundamental's moves (about 0.8 at 4). Chosen,
	// not fitted. Nil takes the default.
	Eta *float64 `yaml:"eta"`
	// Rho is the pull per hour of each exchange's float back to Target:
	// a drained float is refilled and a swollen one pays ADA back. It
	// moves ADA in and out of the floats, not into the market, so it is
	// not in the excess demand. Chosen for the float band. Nil takes the
	// default.
	Rho *float64 `yaml:"rho"`
	// Target is the lovelace each exchange's float is restocked toward; 0
	// takes the exchange's own Float.
	Target uint64 `yaml:"target"`
	// Every is the seconds between restocks of each exchange: the supply
	// accrues every step and is delivered in one transaction an interval,
	// shared among the exchanges by the ADA each one's wallets wanted to
	// buy over that interval (equally when none wanted any).
	Every float64 `yaml:"every"`
}

// Terms are the supply's s0, eta and rho, zero where unset.
func (s Supply) Terms() (s0, eta, rho float64) {
	if s.S0 != nil {
		s0 = *s.S0
	}
	if s.Eta != nil {
		eta = *s.Eta
	}
	if s.Rho != nil {
		rho = *s.Rho
	}
	return s0, eta, rho
}

// Shock is one scheduled move of ADA/USD's exogenous walk: at the step At
// falls in, log rate moves by Log on top of the walk's own step. The
// fundamental does not move, so a shock is a crash, not news: it opens a
// gap the feedback closes.
type Shock struct {
	// At is the seconds of simulated time the shock lands in.
	At float64 `yaml:"at"`
	// Log is the shock's log size: -0.693 halves the price.
	Log float64 `yaml:"log"`
}

// Feedback is the impact and kappa, zero where unset.
func (a ADAPath) Feedback() (impact, kappa float64) {
	if a.Impact != nil {
		impact = *a.Impact
	}
	if a.Kappa != nil {
		kappa = *a.Kappa
	}
	return impact, kappa
}

// FXPath moves each currency's USD rate as a log Ornstein-Uhlenbeck
// process around its Currency.USD level, which trends at Currency.Drift.
// Vol and Reversion are the fallback for a currency that sets none.
type FXPath struct {
	// Vol is the volatility per √hour.
	Vol float64 `yaml:"vol"`
	// Reversion is the pull back to the level per hour.
	Reversion float64 `yaml:"reversion"`
	// DriftScale multiplies every currency's Drift: a fitted drift is per
	// year, a run lasts hours, so the full value would collapse a weak
	// currency within a run.
	DriftScale float64 `yaml:"drift_scale"`
}

// Currency is one fiat currency.
type Currency struct {
	// Code is the ISO 4217 code.
	Code string `yaml:"code"`
	// Share is the share of wallets whose primary currency it is.
	Share float64 `yaml:"share"`
	// USD is the USD one unit buys at time zero.
	USD float64 `yaml:"usd"`
	// Vol is the volatility per √hour; 0 takes FX.Vol.
	Vol float64 `yaml:"vol"`
	// Drift is the trend of the log USD rate per hour before FX.DriftScale;
	// negative when the currency depreciates. 0 is no trend.
	Drift float64 `yaml:"drift"`
	// Reversion is the pull back to the trend per hour; 0 takes FX.Reversion.
	Reversion float64 `yaml:"reversion"`
}

// FXOf is a currency's volatility, drift (scaled) and reversion, with the
// section's fx values standing in for what the currency leaves out.
func (m Markets) FXOf(c Currency) (vol, drift, reversion float64) {
	vol, reversion = c.Vol, c.Reversion
	if vol == 0 {
		vol = m.FX.Vol
	}
	if reversion == 0 {
		reversion = m.FX.Reversion
	}
	return vol, c.Drift * m.FX.DriftScale, reversion
}

// Exchange is one venue. Its quotes are the mid rate times its basis, a
// log Ornstein-Uhlenbeck drift of its own, less or plus half its spread.
type Exchange struct {
	// Name names the exchange and its actor's profile (exchange-<name>).
	Name string `yaml:"name"`
	// Spread is ask over bid, minus one.
	Spread float64 `yaml:"spread"`
	// Fee is the lovelace a withdrawal pays on chain beside the fee.
	Fee uint64 `yaml:"fee"`
	// Float is the lovelace the exchange's hot wallet holds: its budget,
	// which the genesis or the faucet tops up.
	Float uint64 `yaml:"float"`
	// Currencies are the codes the exchange quotes in.
	Currencies []string `yaml:"currencies"`
	// BasisVol and BasisReversion shape the basis, per √hour and per hour.
	BasisVol       float64 `yaml:"basis_vol"`
	BasisReversion float64 `yaml:"basis_reversion"`
}

// Venue is how a wallet picks among the exchanges that quote one of its
// currencies: the lowest effective price per ADA in its primary currency,
// after Conversion for a non-primary one, Loyalty off its last venue, and
// Gumbel noise of scale Noise.
type Venue struct {
	Conversion float64 `yaml:"conversion"`
	Loyalty    float64 `yaml:"loyalty"`
	Noise      float64 `yaml:"noise"`
}

// BirthResponse scales a currency's birth hazard by
// clamp(exp(Beta * ln(rate now / rate Window seconds ago)), Min, Max).
type BirthResponse struct {
	Beta   float64 `yaml:"beta"`
	Window float64 `yaml:"window"`
	Min    float64 `yaml:"min"`
	Max    float64 `yaml:"max"`
}

// DeathResponse scales an opted-in wallet's dormancy onset and abandonment
// hazards by clamp(exp(-Beta * ln(rate now / rate Window seconds ago)),
// Min, Max): a fall raises them. A hodl wallet takes the factor to the
// power Hodl, in (0, 1], so it resists in both directions.
type DeathResponse struct {
	Beta   float64 `yaml:"beta"`
	Window float64 `yaml:"window"`
	Min    float64 `yaml:"min"`
	Max    float64 `yaml:"max"`
	Hodl   float64 `yaml:"hodl"`
}

const ada = 1_000_000

// The price feedback's defaults (ADAPath), synthetic, not fitted. With the
// wanted flow counted and the supply restocking the floats, the wallets'
// fiat-sized buying heals a crash: a halving is half healed in about ten
// run minutes, the flow doing over 90% of it against kappa's pull, and the
// floats hold within about 0.6-1.3 of their target at rho 8
// (lab/closed.ipynb sections 8 and 9). The supply reads the fundamental
// with eta 4, so the price keeps about 79% of its news over four hours and
// about half of four-hour runs stay within 0.25x-4x of their start.
//
// The walk's defaults are fitted to real ADA's volatility first
// (lab/noise.ipynb, option B): news, noise and jumps add up to the daily
// variance of the year behind the snapshot's ada.vol (0.75 a year, a step
// standing for a day), the noise is what gives the gap a spread of 0.3 at
// kappa 0.3, and the rest is news. The book then thins in turmoil
// (Depth), which makes the bursts bigger, and the trading clock (Activity)
// moves variance from quiet steps to busy ones, so news, noise and jumps
// are 0.8491 of that walk (lab/market/depth.py calm_scale at min 0.6 with
// the clock at 1.5, the factor that keeps the thinned, clocked walk's step
// sd at real ADA's): calm steps are quieter than real ADA's, and the
// bursts make up the difference. The gap's spread is 0.25 in calm.
const (
	defaultWalletDepth = 40
	defaultS0          = 1.34
	defaultEta         = 4
	defaultRho         = 8
	defaultEvery       = 60
	defaultSmooth      = 60
	defaultAverage     = 7200
	defaultImpact      = 0.02
	defaultKappa       = 0.3
	defaultNewsVol     = 0.5904
	defaultNoiseVol    = 0.1973
	defaultJumpSD      = 0.06793
	defaultDepthMin    = 0.6
	defaultDepthWindow = 10
	defaultActivity    = 1.5
)

// The excitation's defaults are lab/hawkes.ipynb's variant (c): a
// branching ratio of 0.8 with a quarter of a trade's offspring on the
// other side (n (1 - c) and n c), decaying over five steps, the scale on
// which real ADA's volume autocorrelation halves; the earlier moves'
// attention over one step at 0.8 of the same step's. The notebook fitted
// the same step's to 1.68 on its model (section 4); 2.4 is the engine's
// fit to real ADA's vol-volume correlation, 0.428, on the agendas' trade
// count (lab/market/engine.py price_targets) over eight m1 seeds of 200
// wallets: 0.422, 0.428 and 0.467 at 1.68, 3 and 5, each within about
// 0.014, and 2.4 on the line through them.
const (
	defaultBranching     = 0.8
	defaultCross         = 0.25
	defaultExciteSpan    = 50
	defaultBackground    = 50
	defaultGainAverage   = 3600
	defaultAttentionSame = 2.4
	defaultAttentionPast = 1.92
	defaultAttentionSpan = 10
)

func ptr(v float64) *float64 { return &v }

// DefaultMarkets is the market a bare markets section gets.
func DefaultMarkets() Markets {
	snap := LoadSnapshot()
	cs := make([]Currency, len(defaultShares))
	for i, d := range defaultShares {
		f := snap.Currencies[d.code]
		cs[i] = Currency{Code: d.code, Share: d.share, USD: f.USD, Vol: f.Vol, Drift: f.Drift, Reversion: f.Reversion}
		if d.code == "USD" {
			cs[i] = Currency{Code: "USD", Share: d.share, USD: 1}
		}
	}

	return Markets{
		Step: 10, QuoteEvery: 60,
		ADA: ADAPath{
			Start:       snap.ADA.USD,
			NewsVol:     defaultNewsVol,
			NoiseVol:    defaultNoiseVol,
			RegimeRate:  2,
			JumpRate:    3,
			JumpSD:      defaultJumpSD,
			Activity:    ptr(defaultActivity),
			WalletDepth: defaultWalletDepth,
			Average:     defaultAverage,
			Smooth:      ptr(defaultSmooth),
			Impact:      ptr(defaultImpact),
			Kappa:       ptr(defaultKappa),
			Supply:      Supply{S0: ptr(defaultS0), Eta: ptr(defaultEta), Rho: ptr(defaultRho), Every: defaultEvery},
			Depth:       Depth{Min: ptr(defaultDepthMin), Window: defaultDepthWindow},
			Excite:      defaultExcite(),
		},
		FX:         FXPath{Vol: 0.02, Reversion: 1, DriftScale: 0.2},
		Currencies: cs,
		Exchanges: []Exchange{
			{Name: "north", Spread: 0.004, Fee: ada / 2, Float: 200_000 * ada, Currencies: []string{"USD", "EUR", "GBP", "JPY", "ZAR"}, BasisVol: 0.003, BasisReversion: 4},
			{Name: "harbor", Spread: 0.006, Fee: 3 * ada / 10, Float: 200_000 * ada, Currencies: []string{"USD", "JPY", "KRW", "INR", "IDR", "PHP", "VND"}, BasisVol: 0.003, BasisReversion: 4},
			{Name: "summit", Spread: 0.01, Fee: ada / 5, Float: 200_000 * ada, Currencies: []string{"USD", "EUR", "GBP", "BRL", "MXN", "ARS", "TRY"}, BasisVol: 0.003, BasisReversion: 4},
			{Name: "bazaar", Spread: 0.015, Fee: ada / 5, Float: 200_000 * ada, Currencies: []string{"NGN", "TRY", "ZAR", "INR", "ARS", "USD"}, BasisVol: 0.004, BasisReversion: 4},
		},
		Extra:  0.15,
		Venue:  Venue{Conversion: 0.01, Loyalty: 0.003, Noise: 0.002},
		Births: BirthResponse{Beta: 4, Window: 300, Min: 0.25, Max: 4},
		Deaths: DeathResponse{Beta: 3, Window: 1800, Min: 0.5, Max: 4, Hodl: 0.5},
		Panic:  Panic{Window: 30, Span: 300, Floor: 0.5, Refractory: 600, KMin: 2, KScale: 3},
	}
}

// defaultExcite is the excitation a markets section that leaves it out
// gets.
func defaultExcite() Excite {
	own, other := defaultBranching*(1-defaultCross), defaultBranching*defaultCross
	keep := true
	return Excite{
		N: [][]float64{{own, other}, {other, own}}, Span: defaultExciteSpan, Background: defaultBackground, GainAverage: defaultGainAverage,
		AttentionPast: ptr(defaultAttentionPast), AttentionSame: ptr(defaultAttentionSame), AttentionSpan: defaultAttentionSpan, KeepRate: &keep,
	}
}

// defaultShares are the default currencies and their share of wallets.
// The shares are rough and synthetic: they are not fitted to any data, and
// are chosen to spread wallets over majors and volatile currencies alike.
var defaultShares = []struct {
	code  string
	share float64
}{
	{"USD", 0.21}, {"EUR", 0.13}, {"GBP", 0.05}, {"JPY", 0.08}, {"KRW", 0.06},
	{"BRL", 0.07}, {"MXN", 0.05}, {"ZAR", 0.03}, {"TRY", 0.05}, {"ARS", 0.03},
	{"NGN", 0.05}, {"INR", 0.08}, {"IDR", 0.04}, {"PHP", 0.03}, {"VND", 0.04},
}

var codeRE = regexp.MustCompile(`^[A-Z]{3}$`)

// fill gives every zero field of m its default. A list replaces the
// default list whole; an exchange's zero basis takes the default basis.
func (m Markets) fill() Markets {
	d := DefaultMarkets()
	or := func(v *float64, def float64) {
		if *v == 0 {
			*v = def
		}
	}
	orNil := func(v **float64, def *float64) {
		if *v == nil {
			*v = def
		}
	}
	or(&m.Step, d.Step)
	or(&m.QuoteEvery, d.QuoteEvery)
	or(&m.ADA.Start, d.ADA.Start)
	or(&m.ADA.NewsVol, d.ADA.NewsVol)
	or(&m.ADA.NoiseVol, d.ADA.NoiseVol)
	or(&m.ADA.Drift, d.ADA.Drift)
	or(&m.ADA.RegimeRate, d.ADA.RegimeRate)
	or(&m.ADA.JumpRate, d.ADA.JumpRate)
	or(&m.ADA.JumpMean, d.ADA.JumpMean)
	or(&m.ADA.JumpSD, d.ADA.JumpSD)
	or(&m.ADA.WalletDepth, d.ADA.WalletDepth)
	or(&m.ADA.Average, d.ADA.Average)
	orNil(&m.ADA.Impact, d.ADA.Impact)
	orNil(&m.ADA.Kappa, d.ADA.Kappa)
	orNil(&m.ADA.Smooth, d.ADA.Smooth)
	orNil(&m.ADA.Supply.S0, d.ADA.Supply.S0)
	orNil(&m.ADA.Supply.Eta, d.ADA.Supply.Eta)
	orNil(&m.ADA.Supply.Rho, d.ADA.Supply.Rho)
	or(&m.ADA.Supply.Every, d.ADA.Supply.Every)
	orNil(&m.ADA.Activity, d.ADA.Activity)
	orNil(&m.ADA.Depth.Min, d.ADA.Depth.Min)
	or(&m.ADA.Depth.Window, d.ADA.Depth.Window)
	m.ADA.Excite = m.ADA.Excite.fill(d.ADA.Excite)
	or(&m.FX.Vol, d.FX.Vol)
	or(&m.FX.Reversion, d.FX.Reversion)
	or(&m.FX.DriftScale, d.FX.DriftScale)
	or(&m.Extra, d.Extra)
	or(&m.Venue.Conversion, d.Venue.Conversion)
	or(&m.Venue.Loyalty, d.Venue.Loyalty)
	or(&m.Venue.Noise, d.Venue.Noise)
	or(&m.Births.Beta, d.Births.Beta)
	or(&m.Births.Window, d.Births.Window)
	or(&m.Births.Min, d.Births.Min)
	or(&m.Births.Max, d.Births.Max)
	or(&m.Deaths.Beta, d.Deaths.Beta)
	or(&m.Deaths.Window, d.Deaths.Window)
	or(&m.Deaths.Min, d.Deaths.Min)
	or(&m.Deaths.Max, d.Deaths.Max)
	or(&m.Deaths.Hodl, d.Deaths.Hodl)
	or(&m.Panic.Window, d.Panic.Window)
	or(&m.Panic.Span, d.Panic.Span)
	or(&m.Panic.Floor, d.Panic.Floor)
	or(&m.Panic.Refractory, d.Panic.Refractory)
	or(&m.Panic.KMin, d.Panic.KMin)
	or(&m.Panic.KScale, d.Panic.KScale)
	if len(m.Currencies) == 0 {
		m.Currencies = d.Currencies
	}
	if len(m.Exchanges) == 0 {
		m.Exchanges = d.Exchanges
	}
	m.Exchanges = slices.Clone(m.Exchanges)
	for i := range m.Exchanges {
		or(&m.Exchanges[i].BasisVol, d.Exchanges[0].BasisVol)
		or(&m.Exchanges[i].BasisReversion, d.Exchanges[0].BasisReversion)
	}
	return m
}

// validate checks a filled section.
func (m Markets) validate() error {
	for _, f := range []struct {
		name string
		v    float64
	}{
		{"step", m.Step}, {"quote_every", m.QuoteEvery}, {"ada.start", m.ADA.Start}, {"ada.news_vol", m.ADA.NewsVol}, {"ada.noise_vol", m.ADA.NoiseVol},
		{"ada.regime_rate", m.ADA.RegimeRate}, {"ada.jump_rate", m.ADA.JumpRate}, {"ada.jump_sd", m.ADA.JumpSD}, {"ada.activity", *m.ADA.Activity},
		{"ada.wallet_depth", m.ADA.WalletDepth}, {"ada.average", m.ADA.Average}, {"ada.smooth", *m.ADA.Smooth}, {"ada.impact", *m.ADA.Impact}, {"ada.kappa", *m.ADA.Kappa},
		{"ada.supply.s0", *m.ADA.Supply.S0}, {"ada.supply.eta", *m.ADA.Supply.Eta}, {"ada.supply.rho", *m.ADA.Supply.Rho}, {"ada.supply.every", m.ADA.Supply.Every},
		{"fx.vol", m.FX.Vol}, {"fx.reversion", m.FX.Reversion}, {"fx.drift_scale", m.FX.DriftScale}, {"venue.conversion", m.Venue.Conversion},
		{"venue.loyalty", m.Venue.Loyalty}, {"venue.noise", m.Venue.Noise}, {"births.window", m.Births.Window},
		{"births.min", m.Births.Min},
	} {
		if err := finiteNonNeg("markets."+f.name, f.v); err != nil {
			return err
		}
	}
	if m.Step <= 0 || m.QuoteEvery < m.Step {
		return fieldErr("markets.quote_every", "must be at least step (%s), got %s", ff(m.Step), ff(m.QuoteEvery))
	}
	if math.IsNaN(m.ADA.Drift) || math.IsNaN(m.ADA.JumpMean) || math.IsNaN(m.Births.Beta) || math.IsNaN(m.ADA.Trend) || math.IsInf(m.ADA.Trend, 0) {
		return fieldErr("markets", "drift, jump_mean, ada.trend and births.beta must be numbers")
	}
	for i, sh := range m.ADA.Shocks {
		if !(sh.At >= 0) || math.IsInf(sh.At, 0) || math.IsNaN(sh.Log) || math.IsInf(sh.Log, 0) {
			return fieldErr(fmt.Sprintf("markets.ada.shocks[%d]", i), "need a finite at >= 0 and a finite log, got %+v", sh)
		}
	}

	if !(m.ADA.WalletDepth > 0) || !(m.ADA.Average > 0) {
		return fieldErr("markets.ada", "need wallet_depth and average > 0, got %s and %s", ff(m.ADA.WalletDepth), ff(m.ADA.Average))
	}
	if m.ADA.Supply.Every < m.Step {
		return fieldErr("markets.ada.supply.every", "must be at least step (%s), got %s", ff(m.Step), ff(m.ADA.Supply.Every))
	}
	if dm := *m.ADA.Depth.Min; !(dm > 0 && dm <= 1) || !(m.ADA.Depth.Window > 0) || math.IsInf(m.ADA.Depth.Window, 0) {
		return fieldErr("markets.ada.depth", "need 0 < min <= 1 and a finite window > 0, got min %s, window %s", ff(dm), ff(m.ADA.Depth.Window))
	}
	if err := stable(m.ADA, m.Step); err != nil {
		return err
	}
	if err := m.ADA.Excite.validate(); err != nil {
		return err
	}
	if !(m.Extra >= 0 && m.Extra < 1) {
		return fieldErr("markets.extra", "must be in [0, 1), got %s", ff(m.Extra))
	}
	if !(m.Births.Min > 0 && m.Births.Min <= m.Births.Max) || math.IsInf(m.Births.Max, 0) {
		return fieldErr("markets.births", "need 0 < min <= max, got min %s max %s", ff(m.Births.Min), ff(m.Births.Max))
	}
	if !(m.Deaths.Min > 0 && m.Deaths.Min <= m.Deaths.Max) || math.IsInf(m.Deaths.Max, 0) || !(m.Deaths.Window > 0) || math.IsNaN(m.Deaths.Beta) {
		return fieldErr("markets.deaths", "need window > 0 and 0 < min <= max, got %+v", m.Deaths)
	}
	if !(m.Deaths.Hodl > 0 && m.Deaths.Hodl <= 1) {
		return fieldErr("markets.deaths.hodl", "must be in (0, 1], got %s", ff(m.Deaths.Hodl))
	}
	if err := m.Panic.validate(m.Step); err != nil {
		return err
	}
	if err := validateCurrencies(m.Currencies); err != nil {
		return err
	}
	return validateExchanges(m.Exchanges, m.Currencies)
}

// stable refuses a filled ADA path a whose price rule or float pull does
// not settle. The profile does not know the flows, so the price map is
// checked at a market resting at the start on fiat-sized buying alone,
// q_fiat = s0 and q_forced = 0 (Settles), steps of step seconds apart,
// with the book whole and at its thinnest (Depth.Min): a thinner book
// divides the excess by its share, so it raises a and the supply's part
// of c by up to 1/Min. Jury's conditions hold at both ends if and only if
// they hold for every share between, as each is linear or convex in the
// gains. A
// path with no feedback at all (no impact, or no supply, and no pull) is
// the exogenous walk and has nothing to settle. A restock moves a float
// rho times the interval of the way to its target, so past one it
// overshoots.
func stable(a ADAPath, step float64) error {
	impact, kappa := a.Feedback()
	s0, eta, rho := a.Supply.Terms()
	gamma := 1.0
	if *a.Smooth > 0 {
		gamma = -math.Expm1(-step / *a.Smooth)
	}
	kdt := kappa * step / 3600
	for _, d := range []float64{1, a.Depth.Share()} {
		flow, now := impact*s0/d, impact*eta*s0/d+kdt
		if (flow != 0 || now != 0) && !Settles(flow, now, gamma) {
			return fieldErr("markets.ada", "the price map does not settle at the start's rest with the book at %s of its depth: a = impact × s0 / share = %s, c = impact × eta × s0 / share + kappa × dt = %s, gamma = %s fail Jury's test (impact %s, supply.s0 %s, supply.eta %s, kappa %s, smooth %s s)",
				ff(d), ff(flow), ff(now), ff(gamma), ff(impact), ff(s0), ff(eta), ff(kappa), ff(*a.Smooth))
		}
	}
	if pull := rho * a.Supply.Every / 3600; pull > 1 {
		return fieldErr("markets.ada.supply", "rho × every (hours) must be at most 1, got %s (rho %s per hour, every %s s)", ff(pull), ff(rho), ff(a.Supply.Every))
	}
	return nil
}

// Settles reports whether the closed market's price map takes a small gap
// back to rest (lab/market/closed.py stable, derived in lab/derive/closed.py
// smoothed_map). a is the flow's part of the linearised gain, impact
// (q_fiat - q_forced) at the rest with the q the fiat-sized flows per
// wallet a step in depths; it acts through the wanted flow's average, of
// weight gamma a step (1 with no average). c, impact eta s0 + kappa dt, is
// the part that acts at once: the supply and the pull read the price
// itself. On the gap and the averaged flow the map has trace
// T = 2 - gamma - c - gamma a and determinant D = (1 - gamma)(1 - c), and
// Jury's conditions put both eigenvalues inside the unit circle iff
// |D| < 1, 1 - T + D = gamma (a + c) > 0 and 1 + T + D =
// (2 - gamma)(2 - c) - gamma a > 0. With no average that is 0 < a + c < 2:
// a gain at or below zero, as forced sales past fiat buying give, does not
// shrink the gap. A map that settles may ring: complex eigenvalues are not
// instability.
func Settles(a, c, gamma float64) bool {
	d := (1 - gamma) * (1 - c)
	return math.Abs(d) < 1 && gamma*(a+c) > 0 && (2-gamma)*(2-c)-gamma*a > 0
}

// validate checks a filled panic section against the step.
func (p Panic) validate(step float64) error {
	for _, f := range []struct {
		name string
		v    float64
	}{
		{"window", p.Window}, {"span", p.Span}, {"floor", p.Floor}, {"refractory", p.Refractory}, {"k_min", p.KMin}, {"k_scale", p.KScale},
	} {
		if err := finiteNonNeg("markets.panic."+f.name, f.v); err != nil {
			return err
		}
	}
	if p.Window < step || p.Span < step || !(p.Floor > 0) {
		return fieldErr("markets.panic", "need window and span of at least step (%s) and floor > 0, got %+v", ff(step), p)
	}
	return nil
}

func validateCurrencies(cs []Currency) error {
	seen := map[string]bool{}
	var sum float64

	for i, c := range cs {
		field := fmt.Sprintf("markets.currencies[%d]", i)
		if !codeRE.MatchString(c.Code) || seen[c.Code] {
			return fieldErr(field+".code", "%q must be a distinct ISO 4217 code", c.Code)
		}
		seen[c.Code] = true
		if err := share(field+".share", c.Share); err != nil {
			return err
		}
		if !(c.USD > 0) || math.IsInf(c.USD, 0) {
			return fieldErr(field+".usd", "must be > 0, got %s", ff(c.USD))
		}
		if err := finiteNonNeg(field+".vol", c.Vol); err != nil {
			return err
		}
		if err := finiteNonNeg(field+".reversion", c.Reversion); err != nil {
			return err
		}
		if math.IsNaN(c.Drift) || math.IsInf(c.Drift, 0) {
			return fieldErr(field+".drift", "must be a finite number, got %s", ff(c.Drift))
		}
		sum += c.Share
	}

	if math.Abs(sum-1) > weightTolerance {
		return fieldErr("markets.currencies", "shares must sum to 1, got %s", ff(sum))
	}
	return nil
}

func validateExchanges(xs []Exchange, cs []Currency) error {
	known := map[string]bool{}
	for _, c := range cs {
		known[c.Code] = true
	}
	names := map[string]bool{}

	for i, x := range xs {
		field := fmt.Sprintf("markets.exchanges[%d]", i)
		if !identRE.MatchString(x.Name) || names[x.Name] {
			return fieldErr(field+".name", "%q must be distinct and match %s", x.Name, identRE)
		}
		names[x.Name] = true
		if !(x.Spread >= 0 && x.Spread < 1) {
			return fieldErr(field+".spread", "must be in [0, 1), got %s", ff(x.Spread))
		}
		if x.Float == 0 {
			return fieldErr(field+".float", "must be > 0")
		}
		if err := finiteNonNeg(field+".basis_vol", x.BasisVol); err != nil {
			return err
		}
		if err := finiteNonNeg(field+".basis_reversion", x.BasisReversion); err != nil {
			return err
		}
		if len(x.Currencies) == 0 {
			return fieldErr(field+".currencies", "at least one is required")
		}
		for _, c := range x.Currencies {
			if !known[c] {
				return fieldErr(field+".currencies", "%q is not a markets currency", c)
			}
		}
	}
	return nil
}

// parseMarkets fills and validates a file's markets section; nil stays nil.
func parseMarkets(raw *Markets) (*Markets, error) {
	if raw == nil {
		return nil, nil
	}
	m := raw.fill()
	if err := m.validate(); err != nil {
		return nil, err
	}
	return &m, nil
}
