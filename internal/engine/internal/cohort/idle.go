package cohort

import (
	"slices"

	"github.com/chrisguiney/cardano-continuum/internal/agenda"
	"github.com/chrisguiney/cardano-continuum/internal/engine/internal/wire"
	"github.com/chrisguiney/cardano-continuum/internal/sched"
)

// IdleRun is an actor's idle wakes not yet logged. The zero value is empty.
type IdleRun struct {
	w wire.IdleWakes
	// marks grows in place: a run is up to wire.MaxIdleWakes wakes, and a
	// string would be copied on every one.
	marks []byte
	// positioned is set once any wake read a market position.
	positioned bool
}

// ResumeIdle is the run a snapshot recorded.
func ResumeIdle(w wire.IdleWakes) *IdleRun {
	r := &IdleRun{w: w, marks: []byte(w.Marks), positioned: w.Marks != ""}
	r.w.Gaps = slices.Clone(w.Gaps)
	if !r.positioned {
		r.marks = slices.Repeat([]byte{byte(wire.MarkNone)}, w.Count)
	}
	return r
}

// Add appends a wake at at that decided d.
func (r *IdleRun) Add(at sched.Time, d agenda.Decision) {
	if r.w.Count == 0 {
		r.w.From = at
	} else {
		r.w.Gaps = append(r.w.Gaps, at-r.w.To)
	}
	r.w.Count++
	r.w.To = at
	r.w.Last = d
	r.marks = append(r.marks, byte(wire.MarkOf(d.Position)))
	r.positioned = r.positioned || d.Position != nil
}

// Len is the number of wakes.
func (r *IdleRun) Len() int { return r.w.Count }

// Wakes is the run as the log records it; it shares nothing with r.
func (r *IdleRun) Wakes() wire.IdleWakes {
	w := r.w
	w.Gaps = slices.Clone(r.w.Gaps)
	w.Marks = ""
	if r.positioned {
		w.Marks = string(r.marks)
	}
	return w
}
