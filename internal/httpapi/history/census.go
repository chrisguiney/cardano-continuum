package history

import "maps"

// CensusPoint is one step of the population: the actors born and dead in
// it and the count in each lifecycle state at its end.
type CensusPoint struct {
	At     int64          `json:"at"`
	Births int            `json:"births"`
	Deaths int            `json:"deaths"`
	States map[string]int `json:"states"`
}

// CensusView is /api/population: one point per StepMs, oldest first; the
// last is the step in progress, with the current states.
type CensusView struct {
	StepMs int64         `json:"step_ms"`
	Points []CensusPoint `json:"points"`
}

// Census is the population over simulated time. Its last point is open:
// births and deaths still add to it, and its states are filled when the
// next step starts. Past its cap the step doubles and pairs of steps merge,
// summing births and deaths and keeping the later states.
type Census struct {
	step int64
	cap  int
	pts  []CensusPoint
}

// NewCensus returns an empty census of one point per step ms, at most cap
// points.
func NewCensus(step int64, cap int) *Census {
	return &Census{step: step, cap: max(cap, 2)}
}

// Tick moves the census to time at. states must be the counts before the
// record at that time is folded: when at opens a new step they are the
// previous step's end state.
func (c *Census) Tick(at int64, states map[string]int) {
	b := at / c.step * c.step
	n := len(c.pts)
	if n > 0 && c.pts[n-1].At == b {
		return
	}
	if n > 0 {
		c.pts[n-1].States = nonZero(states)
	}
	c.pts = append(c.pts, CensusPoint{At: b})
	for len(c.pts) > c.cap {
		c.step *= 2
		c.merge()
	}
}

func (c *Census) merge() {
	out := c.pts[:0]
	for _, p := range c.pts {
		p.At = p.At / c.step * c.step
		if n := len(out); n > 0 && out[n-1].At == p.At {
			out[n-1].Births += p.Births
			out[n-1].Deaths += p.Deaths
			out[n-1].States = p.States
			continue
		}
		out = append(out, p)
	}
	c.pts = out
}

// Born counts a birth in the open step.
func (c *Census) Born() {
	if n := len(c.pts); n > 0 {
		c.pts[n-1].Births++
	}
}

// Died counts a death in the open step.
func (c *Census) Died() {
	if n := len(c.pts); n > 0 {
		c.pts[n-1].Deaths++
	}
}

// View is a copy of the census, its open step showing states.
func (c *Census) View(states map[string]int) CensusView {
	v := CensusView{StepMs: c.step, Points: make([]CensusPoint, len(c.pts))}
	for i, p := range c.pts {
		p.States = maps.Clone(p.States)
		v.Points[i] = p
	}
	if n := len(v.Points); n > 0 {
		v.Points[n-1].States = nonZero(states)
	}
	return v
}

func nonZero(m map[string]int) map[string]int {
	out := make(map[string]int, len(m))
	for k, v := range m {
		if v != 0 {
			out[k] = v
		}
	}
	return out
}
