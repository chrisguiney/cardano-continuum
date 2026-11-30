package wire

import (
	"github.com/chrisguiney/cardano-continuum/internal/agenda"
	"github.com/chrisguiney/cardano-continuum/internal/sched"
)

// IdleWakes is the body of an IdleWakes decision: one actor's run of
// consecutive idle decisions, logged once in place of an IntentChosen per
// wake. The run is logged, at the time it ends, just before the actor's
// next decision that is not idle, before a lifecycle hazard (which can stop
// its wakes), when it reaches MaxIdleWakes, or at the run's End input.
type IdleWakes struct {
	// Count is the number of wakes, at least one.
	Count int `json:"count"`
	// From and To are the first and the last wake's times.
	From sched.Time `json:"from"`
	To   sched.Time `json:"to"`
	// Gaps are the times from each wake to the next, Count-1 of them: wake
	// i is at From plus the first i gaps.
	Gaps []sched.Time `json:"gaps,omitempty"`
	// Marks is one Mark per wake, the market position its scores read;
	// empty when no wake read one.
	Marks string `json:"marks,omitempty"`
	// Last is the last wake's decision: why the actor is still waiting.
	Last agenda.Decision `json:"last"`
}

// MaxIdleWakes bounds a run, so an actor that never acts still reaches the
// log while the run lasts and its record stays small.
const MaxIdleWakes = 256

// Mark is one idle wake's market position, a byte of IdleWakes.Marks:
// MarkNone for a wake that read none, else '0' plus its flags.
type Mark byte

// The marks' base, none, and flags.
const (
	// MarkNone is a wake that read no market position.
	MarkNone Mark = '-'
	// MarkBase is a wake that read a position, with no flag set.
	MarkBase Mark = '0'
	// MarkDry is set when no exchange had ADA free (agenda.Position.Dry).
	MarkDry Mark = 1
	// MarkUnder is set when the wallet was under water by at least
	// agenda.LossGain.
	MarkUnder Mark = 2
	// MarkGain is set when the wallet's gain on its basis was above zero
	// and MarkLoss when it was below: what a paper gain or loss is
	// counted from.
	MarkGain Mark = 4
	MarkLoss Mark = 8
)

// MarkOf is the mark of a wake that read p, nil for none.
func MarkOf(p *agenda.Position) Mark {
	if p == nil {
		return MarkNone
	}
	m := MarkBase
	if p.Dry {
		m |= MarkDry
	}
	if p.Gain <= -agenda.LossGain {
		m |= MarkUnder
	}
	switch {
	case p.Gain > 0:
		m |= MarkGain
	case p.Gain < 0:
		m |= MarkLoss
	}
	return m
}

// Positioned reports whether the wake read a market position.
func (m Mark) Positioned() bool { return m != MarkNone }

// Dry reports whether the wake found every exchange dry.
func (m Mark) Dry() bool { return m.Positioned() && m&MarkDry != 0 }

// Under reports whether the wake found the wallet under water.
func (m Mark) Under() bool { return m.Positioned() && m&MarkUnder != 0 }

// Gain reports whether the wake found the wallet above its basis.
func (m Mark) Gain() bool { return m.Positioned() && m&MarkGain != 0 }

// Loss reports whether the wake found the wallet below its basis.
func (m Mark) Loss() bool { return m.Positioned() && m&MarkLoss != 0 }
