package dists

import (
	"math"
	"strings"

	"github.com/chrisguiney/cardano-continuum/internal/profile"
)

const (
	spreadID    = "humans/spread"
	investID    = "humans/invest_share"
	logReturnID = "market/ada/log_return"
)

func tierID(tier, field string) string { return "humans/" + tier + "/" + field }

var (
	spreadMeta = meta{"humans", "humans", "owner's delegation spread", "", "Drawn once per human."}
	investMeta = meta{"humans", "humans", "share of disposable income invested", "", "Drawn once per human."}
	// logReturnMeta's model is a normal with the step's news, noise and jump
	// variance. The trading clock mixes each step's variance over a Gamma,
	// which keeps the variance but fattens the tails, and the regime drift,
	// the wallets' trades and the pull to the fundamental are left out.
	logReturnMeta = meta{"market", "market", "ADA/USD log return between quotes", "",
		"The model is a normal with the walk's news, noise and jump variance per quote interval. The Gamma trading clock keeps that variance but fattens the tails, and regime drift, trade impact and the pull to the fundamental are left out, so expect a gap between curve and samples."}
)

// fieldMeta are the per-actor samples' metas by field.
var fieldMeta = map[string]func(string) meta{"amount": amountMeta, "dormancy": dormancyMeta}

func traitMeta(p, name string) meta {
	m := meta{p, "traits", strings.ReplaceAll(name, "_", " ") + " trait", "", "Drawn once per actor; from each actor's identity row as of the last checkpoint."}
	if name == "competence" {
		m.note = "Drawn once per actor; learning from its own fixes moves it, and a wallet's is its owner's. From each actor's identity row as of the last checkpoint."
	}
	return m
}

func amountMeta(p string) meta {
	return meta{p, "payments", "payment amount", "lovelace",
		"Drawn per payment between people, then clamped between the minimum output and the wallet's spendable balance. First attempts only, from Submitted records."}
}

func dormancyMeta(p string) meta {
	return meta{p, "lifecycle", "dormancy length", "s",
		"Completed dormancies, from Transition records. One still running when the log ends, or cut short by abandonment, is not counted, which favours short ones."}
}

func activityMeta(p string) meta {
	return meta{p, "activity", "activity rate multiplier", "",
		"Scales each actor's base rates, drawn once per actor. The log does not record it, so there are no samples."}
}

func incomeMeta(tier string) meta {
	return meta{"humans", "humans", "monthly income, " + tier + " tier", "USD",
		"Drawn in USD at birth, recorded in cents of the human's currency, and converted back at the last quote before the birth."}
}

func fiatMeta(tier string) meta {
	return meta{"humans", "humans", "starting fiat savings, " + tier + " tier", "USD",
		"Drawn in USD at birth, recorded in cents of the human's currency, and converted back at the last quote before the birth."}
}

func expensesMeta(tier string) meta {
	return meta{"humans", "humans", "monthly bills over income, " + tier + " tier", "", "Drawn once per human."}
}

// models are the distributions file describes, in file order.
func models(file *profile.File) []entry {
	if file == nil {
		return nil
	}

	var es []entry
	add := func(id string, m meta, d *Model, ok bool) {
		if ok {
			es = append(es, entry{id: id, meta: m, model: d})
		}
	}
	for _, p := range file.Profiles {
		for i, d := range traitDists(p.Traits) {
			m, ok := modelOf(d)
			add(p.Name+"/"+traitNames[i], traitMeta(p.Name, traitNames[i]), m, ok)
		}
		if p.Amount != nil {
			add(p.Name+"/amount", amountMeta(p.Name), amountModel(*p.Amount), true)
		}
		m, ok := modelOf(p.Hazards.Dormancy)
		add(p.Name+"/dormancy", dormancyMeta(p.Name), m, ok)
		if len(p.Rates.Base) > 0 {
			add(p.Name+"/activity", activityMeta(p.Name), &Model{Family: "pareto", Params: map[string]float64{"xm": 1, "alpha": p.Rates.TailIndex()}}, true)
		}
	}
	es = append(es, humanModels(file.Humans)...)
	if mk := file.Markets; mk != nil {
		es = append(es, entry{id: logReturnID, meta: logReturnMeta, model: logReturnModel(*mk)})
	}
	return append(es, populationModels(file.Populations)...)
}

func humanModels(h *profile.Humans) []entry {
	if h == nil {
		return nil
	}

	var es []entry
	add := func(id string, m meta, d profile.Dist) {
		if mo, ok := modelOf(d); ok {
			es = append(es, entry{id: id, meta: m, model: mo})
		}
	}
	add(spreadID, spreadMeta, h.Spread)
	for _, t := range h.Tiers {
		add(tierID(t.Name, "income"), incomeMeta(t.Name), t.Income)
		add(tierID(t.Name, "expenses"), expensesMeta(t.Name), t.Expenses)
		add(tierID(t.Name, "fiat"), fiatMeta(t.Name), t.Fiat)
	}
	add(investID, investMeta, h.Invest.Share)
	return es
}

// logReturnModel is one quote interval of the exogenous walk, without its
// regime drift: a normal whose variance is the diffusion's plus the
// compound Poisson jumps'.
func logReturnModel(mk profile.Markets) *Model {
	a, dt := mk.ADA, mk.QuoteEvery/3600
	jumps := a.JumpRate * dt
	sd := math.Sqrt((a.NewsVol*a.NewsVol+a.NoiseVol*a.NoiseVol)*dt + jumps*(a.JumpMean*a.JumpMean+a.JumpSD*a.JumpSD))
	return &Model{Family: "normal", Params: map[string]float64{"mu": jumps * a.JumpMean, "sigma": sd}}
}

func populationModels(ps []profile.Population) []entry {
	var es []entry
	for _, p := range ps {
		if p.Pool != nil {
			es = append(es, poolModels(p.Name, *p.Pool)...)
		}
		if c := p.Contract; c != nil {
			if m, ok := modelOf(c.Usage); ok {
				es = append(es, entry{id: p.Name + "/usage", meta: meta{p.Name, "population", "transactions per script address", "", populationNote}, model: m})
			}
		}
	}
	return es
}

const populationNote = "Drawn once per member when the population is built. The log does not record it, so there are no samples."

func poolModels(name string, pp profile.PoolParams) []entry {
	var es []entry
	for _, f := range []struct {
		name, label, unit string
		s                 profile.Spike
	}{{"pledge", "pool pledge", "lovelace", pp.Pledge}, {"margin", "pool margin", "", pp.Margin}, {"cost", "pool fixed cost", "lovelace", pp.Cost}} {
		if m, ok := spikeModel(f.s); ok {
			es = append(es, entry{id: name + "/" + f.name, meta: meta{name, "population", f.label, f.unit, populationNote}, model: m})
		}
	}
	return es
}
