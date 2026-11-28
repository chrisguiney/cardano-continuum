package conform

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/chrisguiney/cardano-continuum/internal/tla"
)

// Consts are the committee model's constants a replay needs.
type Consts struct {
	// Seats is NSeats.
	Seats int
	// MinSize is ccMinSize.
	MinSize int
	// Life is the last epoch A is open for votes.
	Life int
	// Terms is each seat's last epoch, seat 1 first.
	Terms []int
	// Env is the environment's committee event.
	Env string
	// Passes is EnvPasses.
	Passes bool
}

// Named is one decoded trace and the name the script gives it.
type Named struct {
	// Name identifies the trace in the replay's report: no spaces.
	Name string
	// Trace is the TLC counterexample of CommitteeObs.
	Trace tla.Trace
}

var (
	constLine = regexp.MustCompile(`^\s*(\w+)\s*(=|<-)\s*(.+?)\s*$`)
	envs      = []string{"none", "resign", "noconf", "remove"}
	kinds     = []string{"auth", "vote", "both", "resign"}
	choices   = []string{"yes", "no", "abs", "-"}
)

// termFar is the term TermFar gives every seat, beyond any run.
const termFar = 100

// ParseConsts reads the CONSTANTS of a committee model config.
func ParseConsts(cfg []byte) (Consts, error) {
	kv := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(cfg))
	for sc.Scan() {
		if m := constLine.FindStringSubmatch(sc.Text()); m != nil {
			kv[m[1]] = m[3]
		}
	}

	if err := sc.Err(); err != nil {
		return Consts{}, fmt.Errorf("read config: %w", err)
	}

	var c Consts
	for name, dst := range map[string]*int{"NSeats": &c.Seats, "MinSize": &c.MinSize, "Life": &c.Life} {
		n, err := strconv.Atoi(kv[name])
		if err != nil || n < 0 || n > 64 {
			return Consts{}, fmt.Errorf("config: %s = %q", name, kv[name])
		}
		*dst = n
	}

	if c.Seats == 0 {
		return Consts{}, errors.New("config: NSeats = 0")
	}

	c.Terms = slices.Repeat([]int{termFar}, c.Seats)
	switch kv["Term"] {
	case "TermFar":
	case "TermShort":
		c.Terms[c.Seats-1] = 1
	default:
		return Consts{}, fmt.Errorf("config: Term <- %q", kv["Term"])
	}

	c.Env = strings.Trim(kv["Env"], `"`)
	if !slices.Contains(envs, c.Env) {
		return Consts{}, fmt.Errorf("config: Env = %q", kv["Env"])
	}

	switch kv["EnvPasses"] {
	case "TRUE":
		c.Passes = true
	case "FALSE":
	default:
		return Consts{}, fmt.Errorf("config: EnvPasses = %q", kv["EnvPasses"])
	}
	return c, nil
}

// Write writes the replay script for traces of a model with constants c.
func Write(w io.Writer, c Consts, traces []Named) error {
	terms := make([]string, len(c.Terms))
	for i, t := range c.Terms {
		terms[i] = strconv.Itoa(t)
	}

	b := &bytes.Buffer{}
	fmt.Fprintf(b, "config seats=%d minsize=%d life=%d terms=%s env=%s passes=%s\n",
		c.Seats, c.MinSize, c.Life, strings.Join(terms, ","), c.Env, bit(c.Passes))

	for _, tr := range traces {
		if strings.ContainsAny(tr.Name, " \t\n") || tr.Name == "" {
			return fmt.Errorf("trace name %q", tr.Name)
		}
		fmt.Fprintf(b, "trace %s\n", tr.Name)

		for _, st := range tr.Trace.Steps[1:] {
			line, err := stepLine(st.State["obs"])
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

// stepLine is the script line for one obs value; empty for a step that
// decides nothing the ledger sees.
func stepLine(v tla.Value) (string, error) {
	o, ok := v.(map[string]tla.Value)
	if !ok {
		return "", fmt.Errorf("obs is %T, want a record", v)
	}

	switch o["op"] {
	case "none":
		return "", nil
	case "rollback":
		return "rollback", nil
	case "block":
		t, err := txFields(o["tx"])
		if err != nil {
			return "", err
		}
		return "block " + t, nil
	case "refuse":
		return refuseLine(o)
	case "tick":
		return tickLine(o)
	}
	return "", fmt.Errorf("obs op %v", o["op"])
}

// refuseLine is a refused submission: the new refusal record and the
// mempool it was judged behind.
func refuseLine(o map[string]tla.Value) (string, error) {
	errs, ok := o["errs"].([]tla.Value)
	if !ok || len(errs) != 1 {
		return "", fmt.Errorf("refuse: want one new refusal, got %v", o["errs"])
	}

	r, ok := errs[0].(map[string]tla.Value)
	if !ok {
		return "", errors.New("refuse: record expected")
	}

	kind, seat, err := kindSeat(r)
	if err != nil {
		return "", err
	}

	led, ok := r["ledger"].(bool)
	if !ok {
		return "", errors.New("refuse: ledger is not a boolean")
	}

	pend, ok := o["pend"].([]tla.Value)
	if !ok {
		return "", errors.New("refuse: pend is not a sequence")
	}

	parts := []string{"refuse", kind, strconv.FormatInt(seat, 10), bit(led)}
	for _, p := range pend {
		t, err := txFields(p)
		if err != nil {
			return "", err
		}
		parts = append(parts, t)
	}
	return strings.Join(parts, " "), nil
}

// tickLine is a boundary: AcceptedByCC on A, the actions held after it,
// those its ratification removes, the committee in force and the one it
// ratified.
func tickLine(o map[string]tla.Value) (string, error) {
	okA, ok := o["okA"].(bool)
	if !ok {
		return "", errors.New("tick: okA is not a boolean")
	}

	held, err := ints(o["held"])
	if err != nil {
		return "", fmt.Errorf("tick held: %w", err)
	}

	gone, err := ints(o["gone"])
	if err != nil {
		return "", fmt.Errorf("tick gone: %w", err)
	}

	cc, err := committee(o["cc"])
	if err != nil {
		return "", fmt.Errorf("tick cc: %w", err)
	}

	fcc, err := committee(o["fcc"])
	if err != nil {
		return "", fmt.Errorf("tick fcc: %w", err)
	}
	return strings.Join([]string{"tick", bit(okA), held, gone, cc, fcc}, " "), nil
}

// committee is "ON MEM": 1 or 0 for a committee, and its seats.
func committee(v tla.Value) (string, error) {
	r, ok := v.(map[string]tla.Value)
	if !ok {
		return "", errors.New("record expected")
	}

	on, ok := r["on"].(bool)
	if !ok {
		return "", errors.New("on is not a boolean")
	}

	mem, err := ints(r["mem"])
	if err != nil {
		return "", err
	}
	return bit(on) + " " + mem, nil
}

// txFields is "KIND SEAT CHOICE" for a model transaction.
func txFields(v tla.Value) (string, error) {
	r, ok := v.(map[string]tla.Value)
	if !ok {
		return "", errors.New("transaction: record expected")
	}

	kind, seat, err := kindSeat(r)
	if err != nil {
		return "", err
	}

	ch, ok := r["choice"].(string)
	if !ok || !slices.Contains(choices, ch) {
		return "", fmt.Errorf("transaction: choice %v", r["choice"])
	}
	return fmt.Sprintf("%s %d %s", kind, seat, ch), nil
}

func kindSeat(r map[string]tla.Value) (string, int64, error) {
	kind, ok := r["kind"].(string)
	if !ok || !slices.Contains(kinds, kind) {
		return "", 0, fmt.Errorf("transaction: kind %v", r["kind"])
	}

	seat, ok := r["seat"].(int64)
	if !ok || seat < 1 || seat > 64 {
		return "", 0, fmt.Errorf("transaction: seat %v", r["seat"])
	}
	return kind, seat, nil
}

// ints is a set of small integers as a sorted comma list, "-" when empty.
func ints(v tla.Value) (string, error) {
	xs, ok := v.([]tla.Value)
	if !ok {
		return "", fmt.Errorf("set expected, got %T", v)
	}

	ns := make([]int, 0, len(xs))
	for _, x := range xs {
		n, ok := x.(int64)
		if !ok || n < 0 || n > 64 {
			return "", fmt.Errorf("element %v", x)
		}
		ns = append(ns, int(n))
	}

	if len(ns) == 0 {
		return "-", nil
	}
	slices.Sort(ns)

	out := make([]string, len(ns))
	for i, n := range ns {
		out[i] = strconv.Itoa(n)
	}
	return strings.Join(out, ","), nil
}

func bit(b bool) string {
	if b {
		return "1"
	}
	return "0"
}
