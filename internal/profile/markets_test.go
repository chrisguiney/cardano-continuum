package profile

import (
	"bytes"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/chrisguiney/cardano-continuum/profiles"
)

const marketsHead = `version: 1
profiles:
  - name: holder
    kind: wallet
    agenda: hodl
    traits: {competence: "beta(8, 2)", patience: "const(1)", learning_rate: "const(0)", care: "const(1)"}
`

func TestMarketsAbsentIsOff(t *testing.T) {
	f, err := ParseFile(strings.NewReader(marketsHead))
	if err != nil {
		t.Fatal(err)
	}
	if f.Markets != nil {
		t.Fatalf("markets = %+v, want nil without a markets section", f.Markets)
	}
}

func TestMarketsEmptyTakesDefaults(t *testing.T) {
	f, err := ParseFile(strings.NewReader(marketsHead + "markets: {}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if f.Markets == nil {
		t.Fatal("markets nil")
	}
	if !reflect.DeepEqual(*f.Markets, DefaultMarkets()) {
		t.Fatalf("markets = %+v, want the defaults", *f.Markets)
	}
	m := DefaultMarkets()
	if len(m.Currencies) < 2 || len(m.Exchanges) < 2 {
		t.Fatalf("defaults have %d currencies, %d exchanges", len(m.Currencies), len(m.Exchanges))
	}
}

func TestMarketsRoundTrip(t *testing.T) {
	in := marketsHead + `markets:
  step: 5
  ada: {start: 1.5, news_vol: 0.2, noise_vol: 0.1, shocks: [{at: 3600, log: -0.693}]}
  currencies:
    - {code: USD, share: 0.6, usd: 1}
    - {code: EUR, share: 0.4, usd: 1.1}
  exchanges:
    - {name: one, spread: 0.01, fee: 100000, float: 1000000000, currencies: [USD, EUR]}
`
	f, err := ParseFile(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	m := f.Markets
	if m.Step != 5 || m.ADA.Start != 1.5 || m.ADA.NewsVol != 0.2 || m.ADA.NoiseVol != 0.1 || m.ADA.JumpRate != DefaultMarkets().ADA.JumpRate || len(m.ADA.Shocks) != 1 || m.ADA.Shocks[0] != (Shock{At: 3600, Log: -0.693}) {
		t.Fatalf("ada = %+v step %v: explicit values kept, the rest defaulted", m.ADA, m.Step)
	}
	raw, err := MarshalFile(f)
	if err != nil {
		t.Fatal(err)
	}
	back, err := ParseFile(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatalf("reparse: %v\n%s", err, raw)
	}
	if !reflect.DeepEqual(back.Markets, f.Markets) {
		t.Fatalf("round trip:\n got %+v\nwant %+v", back.Markets, f.Markets)
	}
}

func TestMarketsWithoutSectionMarshalsAsBefore(t *testing.T) {
	f, err := ParseFile(strings.NewReader(marketsHead))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := MarshalFile(f)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "markets") {
		t.Fatalf("a file without markets marshals a markets key:\n%s", raw)
	}
}

func TestMarketsRejects(t *testing.T) {
	for name, body := range map[string]string{
		"bad code":         "  currencies: [{code: usd, share: 1, usd: 1}]\n",
		"shares":           "  currencies: [{code: USD, share: 0.5, usd: 1}]\n",
		"unknown currency": "  currencies: [{code: USD, share: 1, usd: 1}]\n  exchanges: [{name: a, spread: 0.01, float: 1, currencies: [EUR]}]\n",
		"spread":           "  currencies: [{code: USD, share: 1, usd: 1}]\n  exchanges: [{name: a, spread: 1.5, float: 1, currencies: [USD]}]\n",
		"no float":         "  currencies: [{code: USD, share: 1, usd: 1}]\n  exchanges: [{name: a, spread: 0.01, currencies: [USD]}]\n",
		"duplicate":        "  currencies: [{code: USD, share: 0.5, usd: 1}, {code: USD, share: 0.5, usd: 1}]\n",
		"extra":            "  extra: 1\n",
		"birth bounds":     "  births: {min: 2, max: 1}\n",
		"negative vol":     "  ada: {vol: -1}\n",
		"currency vol":     "  currencies: [{code: USD, share: 1, usd: 1, vol: -1}]\n",
		"currency revert":  "  currencies: [{code: USD, share: 1, usd: 1, reversion: -1}]\n",
		"currency drift":   "  currencies: [{code: USD, share: 1, usd: 1, drift: .nan}]\n",
		"drift scale":      "  fx: {drift_scale: -1}\n",
		"depth":            "  ada: {wallet_depth: -1}\n",
		"old depth":        "  ada: {depth: 2000}\n",
		"old baseline":     "  ada: {baseline: 3600}\n",
		"supply s0":        "  ada: {supply: {s0: -0.1}}\n",
		"supply eta":       "  ada: {supply: {eta: .nan}}\n",
		"supply rho":       "  ada: {supply: {rho: -1}}\n",
		"supply every":     "  ada: {supply: {every: 5}}\n",
		"smooth":           "  ada: {smooth: -1}\n",
		"average":          "  ada: {average: -1}\n",
		"impact":           "  ada: {impact: -0.1}\n",
		"kappa":            "  ada: {kappa: .inf}\n",
		"trend":            "  ada: {trend: .nan}\n",
		"shock at":         "  ada: {shocks: [{at: -1, log: -0.5}]}\n",
		"shock log":        "  ada: {shocks: [{at: 60, log: .nan}]}\n",
		"panic window":     "  panic: {window: 5}\n",
		"panic span":       "  panic: {span: -1}\n",
		"panic floor":      "  panic: {floor: -0.5}\n",
		"panic refractory": "  panic: {refractory: -1}\n",
		"panic k_min":      "  panic: {k_min: .nan}\n",
		"panic k_scale":    "  panic: {k_scale: -3}\n",
	} {
		if _, err := ParseFile(strings.NewReader(marketsHead + "markets:\n" + body)); err == nil {
			t.Errorf("%s: parsed", name)
		}
	}
}

// The shipped m1 file spells out every market default, so its comments
// document the code's values.
func TestM1MarketsAreTheDefaults(t *testing.T) {
	f, err := ParseFile(bytes.NewReader(profiles.M1))
	if err != nil {
		t.Fatal(err)
	}
	if f.Markets == nil || !reflect.DeepEqual(*f.Markets, DefaultMarkets()) {
		t.Fatalf("m1 markets %+v, want DefaultMarkets", f.Markets)
	}
}

// The panic's defaults are lab/selling.ipynb's (section 5): a 3-step
// window against the step returns' sd over 30 steps, floored at half the
// walk's step sd; thresholds 2 + 3 E / impatience; re-armed 60 steps on.
func TestMarketsPanicDefaults(t *testing.T) {
	p := DefaultMarkets().Panic
	if p != (Panic{Window: 30, Span: 300, Floor: 0.5, Refractory: 600, KMin: 2, KScale: 3}) {
		t.Fatalf("panic defaults %+v", p)
	}
	if w, r := p.Steps(10); w != 3 || r != 60 {
		t.Fatalf("steps of 10 s: window %d refractory %d, want 3 and 60", w, r)
	}
	if k := p.Threshold(1, 0.5); k != 8 {
		t.Fatalf("threshold at E 1, impatience 0.5: %v, want 2 + 3/0.5", k)
	}
	if k := p.Threshold(0, 0.01); k != 2 {
		t.Fatalf("threshold at E 0: %v, want k_min", k)
	}
}

// Each default exchange's float, its restock target and genesis budget,
// is 200,000 ADA: several minutes of the restock flow, so a float is not
// emptied or doubled between rounds.
func TestDefaultFloatIs200kADA(t *testing.T) {
	m := DefaultMarkets()
	for _, x := range m.Exchanges {
		if x.Float != 200_000*ada {
			t.Errorf("exchange %s float %d, want 200,000 ADA", x.Name, x.Float)
		}
	}
	if m.ADA.Supply.Target != 0 {
		t.Errorf("supply target %d, want 0: each exchange's float", m.ADA.Supply.Target)
	}
}

func TestMarketHazardsOptIn(t *testing.T) {
	in := strings.Replace(marketsHead, `care: "const(1)"}`, `care: "const(1)"}
    hazards: {dormancy: "exp(1)", market: true}`, 1)
	f, err := ParseFile(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	if !f.Profiles[0].Hazards.Market {
		t.Fatal("hazards.market not read")
	}
	raw, err := MarshalFile(f)
	if err != nil {
		t.Fatal(err)
	}
	back, err := ParseFile(bytes.NewReader(raw))
	if err != nil || !back.Profiles[0].Hazards.Market {
		t.Fatalf("hazards.market lost in a round trip: %v\n%s", err, raw)
	}
	d := DefaultMarkets().Deaths
	if !(d.Beta > 0 && d.Window > DefaultMarkets().Births.Window && d.Min > 0 && d.Min <= 1 && d.Max >= 1 && d.Hodl > 0 && d.Hodl < 1) {
		t.Fatalf("death defaults %+v", d)
	}
	if _, err := ParseFile(strings.NewReader(marketsHead + "markets:\n  deaths: {hodl: 2}\n")); err == nil {
		t.Fatal("a hodl exponent above 1 parsed")
	}
}

func TestLossAversionTrait(t *testing.T) {
	in := strings.Replace(marketsHead, `care: "const(1)"}`, `care: "const(1)", loss_aversion: "const(0.8)"}`, 1)
	ps, err := Parse(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	if got := ps[0].Traits.Sample(constSource{}).LossAversion; got != 0.8 {
		t.Fatalf("loss aversion %v, want 0.8", got)
	}
	raw, err := Marshal(ps)
	if err != nil {
		t.Fatal(err)
	}
	if back, err := Parse(bytes.NewReader(raw)); err != nil || back[0].Traits.LossAversion.String() != "const(0.8)" {
		t.Fatalf("loss aversion lost in a round trip: %v\n%s", err, raw)
	}
	ps, err = Parse(strings.NewReader(marketsHead))
	if err != nil {
		t.Fatal(err)
	}
	if got := ps[0].Traits.Sample(constSource{}).LossAversion; got != DefaultLossAversion {
		t.Fatalf("unset loss aversion %v, want %v", got, DefaultLossAversion)
	}
}

type constSource struct{}

func (constSource) Float64() float64 { return 0.5 }

// The defaults are seeded from the committed snapshot: ADA/USD and every
// currency's rate and fitted dynamics come from it.
func TestDefaultsComeFromSnapshot(t *testing.T) {
	snap := LoadSnapshot()
	m := DefaultMarkets()
	if m.ADA.Start != snap.ADA.USD {
		t.Fatalf("ada start %v, snapshot %v", m.ADA.Start, snap.ADA.USD)
	}
	if len(m.Currencies) < 12 {
		t.Fatalf("%d default currencies, want at least 12", len(m.Currencies))
	}
	vols := map[float64]bool{}
	for _, c := range m.Currencies {
		s, ok := snap.Currencies[c.Code]
		if !ok || c.USD != s.USD {
			t.Fatalf("%s: usd %v, snapshot %+v", c.Code, c.USD, s)
		}
		if c.Code != "USD" && (c.Vol != s.Vol || c.Drift != s.Drift || c.Reversion != s.Reversion || c.Vol <= 0) {
			t.Fatalf("%s: dynamics %v %v %v, snapshot %+v", c.Code, c.Vol, c.Drift, c.Reversion, s)
		}
		vols[c.Vol] = true
	}
	if len(vols) < len(m.Currencies)/2 {
		t.Fatalf("only %d distinct vols over %d currencies", len(vols), len(m.Currencies))
	}
	if err := m.fill().validate(); err != nil {
		t.Fatal(err)
	}
}

// The snapshot is well formed. This never fetches: it checks the file that
// make market-snapshot wrote.
func TestSnapshotIsWellFormed(t *testing.T) {
	snap := LoadSnapshot()
	if _, err := time.Parse(time.DateOnly, snap.Fetched); err != nil {
		t.Fatalf("fetched %q: %v", snap.Fetched, err)
	}
	if snap.Sources.FX == "" || snap.Sources.ADA == "" {
		t.Fatalf("sources %+v", snap.Sources)
	}
	if !(snap.ADA.USD > 0) {
		t.Fatalf("ada usd %v", snap.ADA.USD)
	}
	for code, c := range snap.Currencies {
		for name, v := range map[string]float64{"usd": c.USD, "vol": c.Vol, "reversion": c.Reversion} {
			if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
				t.Fatalf("%s %s = %v", code, name, v)
			}
		}
		if code != "USD" && (c.USD <= 0 || c.Vol <= 0 || c.Reversion <= 0 || math.IsNaN(c.Drift) || math.IsInf(c.Drift, 0)) {
			t.Fatalf("%s = %+v", code, c)
		}
	}
	if snap.Currencies["USD"].USD != 1 {
		t.Fatal("USD is not 1")
	}
}

// A currency that leaves its dynamics out takes the section's fx values.
func TestFXOfFallsBack(t *testing.T) {
	m := Markets{FX: FXPath{Vol: 0.02, Reversion: 1, DriftScale: 0.5}}
	vol, drift, rev := m.FXOf(Currency{})
	if vol != 0.02 || drift != 0 || rev != 1 {
		t.Fatalf("fallback = %v %v %v", vol, drift, rev)
	}
	vol, drift, rev = m.FXOf(Currency{Vol: 0.3, Drift: -0.2, Reversion: 4})
	if vol != 0.3 || drift != -0.1 || rev != 4 {
		t.Fatalf("own = %v %v %v, want drift scaled by 0.5", vol, drift, rev)
	}
}

// The price's feedback terms default to the documented values, and an
// explicit zero impact, kappa or supply term is kept: zero impact is an
// exogenous path, zero kappa a price with no fundamental, zero s0 a market
// with no supply stream.
func TestMarketsFeedbackDefaults(t *testing.T) {
	d := DefaultMarkets().ADA
	if d.WalletDepth <= 0 || d.Average <= 0 || d.Impact == nil || *d.Impact <= 0 || d.Kappa == nil || *d.Kappa <= 0 || d.JumpMean != 0 {
		t.Fatalf("defaults %+v: want wallet depth, impact and kappa positive, symmetric jumps", d)
	}
	if s := d.Supply; *s.S0 != 1.34 || *s.Eta != 4 || *s.Rho != 8 || s.Target != 0 || s.Every != 60 {
		t.Fatalf("supply defaults %+v: want s0 1.34, eta 4, rho 8, target the floats, every 60 s", s)
	}

	f, err := ParseFile(strings.NewReader(marketsHead + "markets:\n  ada: {impact: 0, kappa: 0, trend: 0.1, smooth: 0, supply: {s0: 0, eta: 0, rho: 0}}\n"))
	if err != nil {
		t.Fatal(err)
	}
	a := f.Markets.ADA
	if *a.Impact != 0 || *a.Kappa != 0 || a.Trend != 0.1 || a.WalletDepth != d.WalletDepth || a.Average != d.Average {
		t.Fatalf("ada %+v: want impact and kappa 0 kept, trend set, depth and average defaulted", a)
	}
	if *d.Smooth != 60 || *a.Smooth != 0 {
		t.Fatalf("smooth %v by default, %v set to 0: want 60 and 0 kept", *d.Smooth, *a.Smooth)
	}
	if s := a.Supply; *s.S0 != 0 || *s.Eta != 0 || *s.Rho != 0 || s.Every != d.Supply.Every {
		t.Fatalf("supply %+v: want s0, eta and rho 0 kept, every defaulted", s)
	}
}

// calm is the factor on the vol-first walk that keeps the thinned walk's
// step sd at real ADA's (lab/market/depth.py calm_scale at depth min 0.6
// with the trading clock at shape 1.5).
const calm = 0.8491

// The default walk is fitted to real ADA's volatility first, then made
// calm times as quiet for the book that thins in turmoil: the news, the
// noise and the jumps add up to calm times the snapshot's daily sd (one
// step stands for a day), the noise is what gives the gap to the
// fundamental a spread of calm times 0.3 at the default kappa, and the
// regime is off, its variance spent on the news (lab/noise.ipynb, option
// B; lab/depth.ipynb section 7).
func TestADADefaultsAreVolFirst(t *testing.T) {
	m := DefaultMarkets()
	a := m.ADA
	_, kappa := a.Feedback()
	day := LoadSnapshot().ADA.Vol / math.Sqrt(365)
	jumps := a.JumpRate * (a.JumpSD*a.JumpSD + a.JumpMean*a.JumpMean)
	total := math.Sqrt((a.NewsVol*a.NewsVol + a.NoiseVol*a.NoiseVol + jumps) * m.Step / 3600)
	if math.Abs(total/(calm*day)-1) > 0.005 {
		t.Fatalf("step sd %.5f from news %v, noise %v and jumps, want %v times real ADA's daily sd %.5f", total, a.NewsVol, a.NoiseVol, calm, day)
	}
	if gap := a.NoiseVol / math.Sqrt(2*kappa); math.Abs(gap-calm*0.3) > 0.001 {
		t.Fatalf("gap sd %.4f, want %v", gap, calm*0.3)
	}
	if *a.Depth.Min != 0.6 || a.Depth.Window != m.Step {
		t.Fatalf("depth %v over %v s, want min 0.6 over one step", *a.Depth.Min, a.Depth.Window)
	}
	if *a.Activity != 1.5 {
		t.Fatalf("activity %v, want the trading clock at shape 1.5", *a.Activity)
	}
	if a.Drift != 0 {
		t.Fatalf("regime drift %v, want 0", a.Drift)
	}
}

// The closed market's price map is checked at the start's rest by Jury's
// test on its two-state map (Settles): heard step by step (smooth 0) it
// settles while 0 < a + c < 2, a = impact s0 and c = impact eta s0 + kappa
// dt, and averaged over smooth seconds the window lets a far larger flow
// gain through, a < 4/gamma - 2 with eta and kappa 0 (24.05 at a minute).
// Those cases keep the whole book (depth min 1); a book that thins to
// half its depth doubles both gains, so the bound on impact halves. The
// float pull overshoots its target once rho times the restock
// interval passes one. Each guard refuses its terms just past the bound,
// naming it, and takes them just inside; the default market, whose map
// rings, is taken.
func TestMarketsStabilityBounds(t *testing.T) {
	for _, c := range []struct {
		name, ada, bound string
		ok               bool
	}{
		{"heard alone inside", "{impact: 0.9995, kappa: 0, smooth: 0, supply: {s0: 1, eta: 1}, depth: {min: 1}}", "", true},
		{"heard alone at 2", "{impact: 1, kappa: 0, smooth: 0, supply: {s0: 1, eta: 1}, depth: {min: 1}}", "does not settle", false},
		{"heard alone past 2", "{impact: 1.0005, kappa: 0, smooth: 0, supply: {s0: 1, eta: 1}, depth: {min: 1}}", "does not settle", false},
		{"averaged at 2", "{impact: 1, kappa: 0, supply: {s0: 1, eta: 1}, depth: {min: 1}}", "", true},
		{"averaged inside", "{impact: 24, kappa: 0, supply: {s0: 1, eta: 0}, depth: {min: 1}}", "", true},
		{"averaged past the window's bound", "{impact: 24.1, kappa: 0, supply: {s0: 1, eta: 0}, depth: {min: 1}}", "does not settle", false},
		{"thin book inside", "{impact: 0.4995, kappa: 0, smooth: 0, supply: {s0: 1, eta: 1}, depth: {min: 0.5}}", "", true},
		{"thin book at 2", "{impact: 0.5, kappa: 0, smooth: 0, supply: {s0: 1, eta: 1}, depth: {min: 0.5}}", "at 0.5 of its depth", false},
		{"default", "{}", "", true},
		{"pull inside", "{supply: {rho: 60, every: 60}}", "", true},
		{"pull past one", "{supply: {rho: 60.06, every: 60}}", "rho × every", false},
		{"pull past one hourly", "{supply: {rho: 1.001, every: 3600}}", "rho × every", false},
	} {
		_, err := ParseFile(strings.NewReader(marketsHead + "markets:\n  ada: " + c.ada + "\n"))
		if c.ok && err != nil {
			t.Errorf("%s: %v", c.name, err)
		}
		if !c.ok && (err == nil || !strings.Contains(err.Error(), c.bound)) {
			t.Errorf("%s: err %v, want one naming %q", c.name, err, c.bound)
		}
	}
}

// The book's least share is in (0, 1] and its window positive; a section
// that leaves depth out takes min 0.6 over one step, and min 1 is kept.
func TestMarketsDepth(t *testing.T) {
	for _, c := range []struct {
		depth string
		ok    bool
	}{
		{"{min: 1}", true}, {"{min: 0.1, window: 5}", true}, {"{min: 0}", false}, {"{min: -0.5}", false},
		{"{min: 1.01}", false}, {"{window: -10}", false}, {"{min: .nan}", false}, {"{window: .inf}", false},
	} {
		_, err := ParseFile(strings.NewReader(marketsHead + "markets:\n  ada: {depth: " + c.depth + "}\n"))
		if c.ok != (err == nil) || err != nil && !strings.Contains(err.Error(), "markets.ada.depth") {
			t.Errorf("depth %s: err %v, want ok %v", c.depth, err, c.ok)
		}
	}
	f, err := ParseFile(strings.NewReader(marketsHead + "markets:\n  ada: {depth: {min: 1}}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if d := f.Markets.ADA.Depth; *d.Min != 1 || d.Window != 10 {
		t.Fatalf("depth %v over %v s, want min 1 kept and the window defaulted to 10", *d.Min, d.Window)
	}
}

// The trading clock's shape is finite and not negative; a section that
// leaves it out takes 1.5, and 0, the clock off, is kept.
func TestMarketsActivity(t *testing.T) {
	for _, c := range []struct {
		activity string
		ok       bool
	}{
		{"0", true}, {"1", true}, {"0.05", true}, {"40", true}, {"-0.5", false}, {".nan", false}, {".inf", false},
	} {
		_, err := ParseFile(strings.NewReader(marketsHead + "markets:\n  ada: {activity: " + c.activity + "}\n"))
		if c.ok != (err == nil) || err != nil && !strings.Contains(err.Error(), "markets.ada.activity") {
			t.Errorf("activity %s: err %v, want ok %v", c.activity, err, c.ok)
		}
	}
	for _, c := range []struct {
		ada  string
		want float64
	}{{"{}", 1.5}, {"{activity: 0}", 0}, {"{activity: 2}", 2}} {
		f, err := ParseFile(strings.NewReader(marketsHead + "markets:\n  ada: " + c.ada + "\n"))
		if err != nil {
			t.Fatal(err)
		}
		if got := *f.Markets.ADA.Activity; got != c.want {
			t.Errorf("ada %s: activity %v, want %v", c.ada, got, c.want)
		}
	}
}
