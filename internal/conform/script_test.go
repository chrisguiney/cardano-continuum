package conform

import (
	"bytes"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/chrisguiney/cardano-continuum/internal/tla"
)

type rec = map[string]tla.Value

func tx(kind string, seat int64, choice string) rec {
	return rec{
		"kind":   kind,
		"seat":   seat,
		"choice": choice,
	}
}

func steps(obs ...tla.Value) tla.Trace {
	tr := tla.Trace{Steps: []tla.Step{{Num: 1, State: map[string]tla.Value{"obs": rec{"op": "none"}}}}}
	for i, o := range obs {
		tr.Steps = append(tr.Steps, tla.Step{
			Num:   i + 2,
			State: map[string]tla.Value{"obs": o},
		})
	}
	return tr
}

// The committed configs parse: their constants are the replay's.
func TestParseConstsReadsModelConfigs(t *testing.T) {
	t.Parallel()
	tests := []struct {
		cfg  string
		want Consts
	}{
		{"Committee.cfg", Consts{Seats: 3, MinSize: 3, Life: 2, Terms: []int{100, 100, 100}, Env: "none"}},
		{"CommitteeExpiry.cfg", Consts{Seats: 3, MinSize: 3, Life: 2, Terms: []int{100, 100, 1}, Env: "none"}},
		{"CommitteeNoConfidenceBug.cfg", Consts{Seats: 3, MinSize: 3, Life: 3, Terms: []int{100, 100, 100}, Env: "noconf", Passes: true}},
	}

	for _, tc := range tests {
		b, err := os.ReadFile("../../models/specs/committee/" + tc.cfg)
		if err != nil {
			t.Fatal(err)
		}

		got, err := ParseConsts(b)
		if err != nil {
			t.Fatalf("%s: %v", tc.cfg, err)
		}

		if got.Seats != tc.want.Seats || got.MinSize != tc.want.MinSize || got.Life != tc.want.Life ||
			!slices.Equal(got.Terms, tc.want.Terms) || got.Env != tc.want.Env || got.Passes != tc.want.Passes {
			t.Errorf("%s: %+v, want %+v", tc.cfg, got, tc.want)
		}
	}
}

func TestParseConstsRejectsUnknownValues(t *testing.T) {
	t.Parallel()
	base := "NSeats = 3\nMinSize = 3\nLife = 2\nTerm <- TermFar\nEnv = \"none\"\nEnvPasses = FALSE\n"
	for name, bad := range map[string]string{
		"env":   strings.Replace(base, `"none"`, `"coup"`, 1),
		"term":  strings.Replace(base, "TermFar", "TermOdd", 1),
		"seats": strings.Replace(base, "NSeats = 3", "NSeats = 0", 1),
		"bool":  strings.Replace(base, "FALSE", "maybe", 1),
	} {
		if _, err := ParseConsts([]byte(bad)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// Each obs becomes one script line in order; steps that decide nothing
// (the view following, a submission the mempool took) write none.
func TestWriteRepeatsTheModelsDecisions(t *testing.T) {
	t.Parallel()
	tr := steps(
		rec{"op": "none"},
		rec{"op": "block", "tx": tx("auth", 1, "-")},
		rec{"op": "refuse", "errs": []tla.Value{rec{"kind": "both", "seat": int64(2), "mempool": false, "ledger": true}},
			"pend": []tla.Value{tx("vote", 1, "yes")}},
		rec{"op": "tick", "okA": false, "held": []tla.Value{int64(2), int64(1)}, "gone": []tla.Value{},
			"cc": rec{"on": true, "mem": []tla.Value{int64(1), int64(2), int64(3)}}, "fcc": rec{"on": false, "mem": []tla.Value{}}},
		rec{"op": "rollback"},
	)
	c := Consts{Seats: 3, MinSize: 3, Life: 2, Terms: []int{100, 100, 1}, Env: "noconf", Passes: true}

	var b bytes.Buffer
	if err := Write(&b, c, []Named{{Name: "walk-1", Trace: tr}}); err != nil {
		t.Fatal(err)
	}

	want := strings.Join([]string{
		"config seats=3 minsize=3 life=2 terms=100,100,1 env=noconf passes=1",
		"trace walk-1",
		"block auth 1 -",
		"refuse both 2 1 vote 1 yes",
		"tick 0 1,2 - 1 1,2,3 0 -",
		"rollback",
	}, "\n") + "\n"
	if b.String() != want {
		t.Fatalf("script:\n%s\nwant:\n%s", b.String(), want)
	}
}

func TestWriteRejectsMalformedObs(t *testing.T) {
	t.Parallel()
	c := Consts{Seats: 1, Terms: []int{100}, Env: "none"}
	for name, o := range map[string]tla.Value{
		"op":     rec{"op": "coup"},
		"kind":   rec{"op": "block", "tx": tx("mint", 1, "-")},
		"seat":   rec{"op": "block", "tx": tx("vote", 0, "yes")},
		"choice": rec{"op": "block", "tx": tx("vote", 1, "maybe")},
		"two":    rec{"op": "refuse", "errs": []tla.Value{rec{}, rec{}}, "pend": []tla.Value{}},
		"okA":    rec{"op": "tick", "okA": "yes"},
		"record": "block",
	} {
		if err := Write(&bytes.Buffer{}, c, []Named{{Name: "x", Trace: steps(o)}}); err == nil {
			t.Errorf("%s: no error", name)
		}
	}

	if err := Write(&bytes.Buffer{}, c, []Named{{Name: "a b", Trace: steps()}}); err == nil {
		t.Error("a name with a space: no error")
	}
}
