package conform

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/chrisguiney/cardano-continuum/internal/tla"
)

func TestParseForkConstsReadsModelConfig(t *testing.T) {
	t.Parallel()
	b, err := os.ReadFile("../../models/specs/governance-change/HardForkLife2.cfg")
	if err != nil {
		t.Fatal(err)
	}

	c, err := ParseForkConsts(b)
	if err != nil || c != (ForkConsts{Start: 10, Life: 2}) {
		t.Fatalf("consts %+v, err %v", c, err)
	}

	if _, err := ParseForkConsts([]byte("Start = ten\nLife = 1\n")); err == nil {
		t.Error("Start = ten: no error")
	}
}

func TestWriteForkRepeatsTheModelsDecisions(t *testing.T) {
	t.Parallel()
	tr := steps(
		rec{"op": "land", "k": "hf", "prev": int64(0), "ver": int64(11), "ok": true},
		rec{"op": "approve", "id": int64(1)},
		rec{"op": "none"},
		rec{"op": "tick", "es": rec{"pv": int64(10), "hf": int64(0), "pc": int64(0)},
			"fut": rec{"pv": int64(11), "hf": int64(1), "pc": int64(0), "gone": []tla.Value{int64(1)}}},
		rec{"op": "land", "k": "pc", "prev": int64(3), "ver": int64(10), "ok": false},
	)

	var b bytes.Buffer
	if err := WriteFork(&b, ForkConsts{Start: 10, Life: 1}, []Named{{Name: "w", Trace: tr}}); err != nil {
		t.Fatal(err)
	}

	want := strings.Join([]string{
		"hfconfig start=10 life=1",
		"trace w",
		"land hf 0 11 1",
		"approve 1",
		"boundary 10 0 0 11 1 0 1",
		"land pc 3 10 0",
	}, "\n") + "\n"
	if b.String() != want {
		t.Fatalf("script:\n%s\nwant:\n%s", b.String(), want)
	}
}

func TestWriteForkRejectsMalformedObs(t *testing.T) {
	t.Parallel()
	for name, o := range map[string]tla.Value{
		"kind": rec{"op": "land", "k": "info", "prev": int64(0), "ver": int64(11), "ok": true},
		"ver":  rec{"op": "land", "k": "hf", "prev": int64(0), "ver": int64(-1), "ok": true},
		"tick": rec{"op": "tick", "es": rec{}},
		"op":   rec{"op": "coup"},
	} {
		if err := WriteFork(&bytes.Buffer{}, ForkConsts{}, []Named{{Name: "x", Trace: steps(o)}}); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}
