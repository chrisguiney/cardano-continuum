package conform

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/chrisguiney/cardano-continuum/internal/tla"
)

// ForkConsts are governance-change HardFork.tla's constants a replay needs.
type ForkConsts struct {
	// Start is the genesis protocol major version.
	Start int
	// Life is govActionLifetime.
	Life int
}

// ParseForkConsts reads the CONSTANTS of a HardFork.tla config.
func ParseForkConsts(cfg []byte) (ForkConsts, error) {
	kv := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(cfg))
	for sc.Scan() {
		if m := constLine.FindStringSubmatch(sc.Text()); m != nil {
			kv[m[1]] = m[3]
		}
	}

	if err := sc.Err(); err != nil {
		return ForkConsts{}, fmt.Errorf("read config: %w", err)
	}

	var c ForkConsts
	for name, dst := range map[string]*int{"Start": &c.Start, "Life": &c.Life} {
		n, err := strconv.Atoi(kv[name])
		if err != nil || n < 0 || n > 1000 {
			return ForkConsts{}, fmt.Errorf("config: %s = %q", name, kv[name])
		}
		*dst = n
	}
	return c, nil
}

// WriteFork writes the replay script for traces of HardFork.tla (run
// under models/conform/HardForkObs.tla) with constants c:
//
//	land K PREV VER OK     a proposal landing; OK is the model's verdict
//	approve ID             the votes on action ID pass
//	boundary PV HF PC FPV FHF FPC GONE
//	                       a boundary: the enact state in force after it,
//	                       the one it ratified and the actions it removes
func WriteFork(w io.Writer, c ForkConsts, traces []Named) error {
	b := &bytes.Buffer{}
	fmt.Fprintf(b, "hfconfig start=%d life=%d\n", c.Start, c.Life)

	for _, tr := range traces {
		if strings.ContainsAny(tr.Name, " \t\n") || tr.Name == "" {
			return fmt.Errorf("trace name %q", tr.Name)
		}
		fmt.Fprintf(b, "trace %s\n", tr.Name)

		for _, st := range tr.Trace.Steps[1:] {
			line, err := forkLine(st.State["obs"])
			if err != nil {
				return fmt.Errorf("trace %s state %d: %w", tr.Name, st.Num, err)
			}

			if line != "" {
				b.WriteString(line + "\n")
			}
		}
	}

	if _, err := w.Write(b.Bytes()); err != nil {
		return fmt.Errorf("write script: %w", err)
	}
	return nil
}

func forkLine(v tla.Value) (string, error) {
	o, ok := v.(map[string]tla.Value)
	if !ok {
		return "", fmt.Errorf("obs is %T, want a record", v)
	}

	switch o["op"] {
	case "none":
		return "", nil
	case "land":
		k, ok := o["k"].(string)
		if !ok || (k != "hf" && k != "pc") {
			return "", fmt.Errorf("land: kind %v", o["k"])
		}

		nums, err := smalls(o, "prev", "ver")
		if err != nil {
			return "", fmt.Errorf("land: %w", err)
		}

		acc, ok := o["ok"].(bool)
		if !ok {
			return "", errors.New("land: ok is not a boolean")
		}
		return fmt.Sprintf("land %s %d %d %s", k, nums[0], nums[1], bit(acc)), nil
	case "approve":
		n, err := smalls(o, "id")
		if err != nil {
			return "", fmt.Errorf("approve: %w", err)
		}
		return fmt.Sprintf("approve %d", n[0]), nil
	case "tick":
		return forkTick(o)
	}
	return "", fmt.Errorf("obs op %v", o["op"])
}

func forkTick(o map[string]tla.Value) (string, error) {
	es, ok := o["es"].(map[string]tla.Value)
	if !ok {
		return "", errors.New("tick: es is not a record")
	}

	fut, ok := o["fut"].(map[string]tla.Value)
	if !ok {
		return "", errors.New("tick: fut is not a record")
	}

	now, err := smalls(es, "pv", "hf", "pc")
	if err != nil {
		return "", fmt.Errorf("tick es: %w", err)
	}

	next, err := smalls(fut, "pv", "hf", "pc")
	if err != nil {
		return "", fmt.Errorf("tick fut: %w", err)
	}

	gone, err := ints(fut["gone"])
	if err != nil {
		return "", fmt.Errorf("tick gone: %w", err)
	}
	return fmt.Sprintf("boundary %d %d %d %d %d %d %s", now[0], now[1], now[2], next[0], next[1], next[2], gone), nil
}

// smalls reads integer fields of r, each in 0..1000.
func smalls(r map[string]tla.Value, names ...string) ([]int64, error) {
	out := make([]int64, len(names))
	for i, n := range names {
		x, ok := r[n].(int64)
		if !ok || x < 0 || x > 1000 {
			return nil, fmt.Errorf("%s = %v", n, r[n])
		}
		out[i] = x
	}
	return out, nil
}
