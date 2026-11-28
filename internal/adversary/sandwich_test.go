package adversary

import (
	"testing"

	"github.com/chrisguiney/cardano-continuum/internal/build"
	"github.com/chrisguiney/cardano-continuum/internal/contract"
)

func TestPlanSandwich(t *testing.T) {
	t.Parallel()
	d := contract.MarketDatum{Ada: 100_000_000, Tokens: 1_000_000, Shares: 10_000_000}
	_, honest, err := build.Fill(d, true, 5_000_000)
	if err != nil {
		t.Fatal(err)
	}
	const fees = 600_000
	v := Victim{Buy: true, Amount: 5_000_000, MinOut: honest * 80 / 100}

	s, why := PlanSandwich(d, v, 60_000_000, fees)
	if why != "" {
		t.Fatalf("no sandwich at a 20%% tolerance: %s", why)
	}
	d1, bought, _ := build.Fill(d, true, s.Front)
	d2, out, _ := build.Fill(d1, true, v.Amount)
	_, got, _ := build.Fill(d2, false, bought)
	if out < v.MinOut || s.Bought != bought || s.Got != got || s.Profit != int64(got)-int64(s.Front)-fees || s.Profit <= 0 {
		t.Fatalf("plan %+v: victim gets %d of at least %d, back-run %d", s, out, v.MinOut, got)
	}
	if _, why := PlanSandwich(d, Victim{Buy: true, Amount: 5_000_000, MinOut: honest}, 60_000_000, fees); why == "" {
		t.Fatal("sandwiched a victim with no tolerance")
	}
	// At 5% the most the victim admits earns less than the fees.
	if _, why := PlanSandwich(d, Victim{Buy: true, Amount: 5_000_000, MinOut: honest * 95 / 100}, 60_000_000, fees); why == "" {
		t.Fatal("sandwiched at a loss")
	}
	if _, why := PlanSandwich(d, Victim{Amount: 5_000}, 60_000_000, fees); why == "" {
		t.Fatal("sandwiched a sale")
	}
	if _, why := PlanSandwich(d, v, 0, fees); why == "" {
		t.Fatal("sandwiched with no budget")
	}
}

// The same inputs always plan the same sandwich: the engine replays it.
func TestPlanSandwichIsPure(t *testing.T) {
	t.Parallel()
	d := contract.MarketDatum{Ada: 250_000_000, Tokens: 3_000_000, Shares: 1}
	v := Victim{Buy: true, Amount: 12_000_000, MinOut: 100_000}
	a, _ := PlanSandwich(d, v, 80_000_000, 800_000)
	b, _ := PlanSandwich(d, v, 80_000_000, 800_000)
	if a != b {
		t.Fatalf("%+v then %+v", a, b)
	}
}
