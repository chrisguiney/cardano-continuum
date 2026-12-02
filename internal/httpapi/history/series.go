package history

import "slices"

// SeriesView is a bounded series as the API serves it: [time ms, value]
// pairs in time order, at most one per StepMs.
type SeriesView struct {
	StepMs int64      `json:"step_ms"`
	Points [][2]int64 `json:"points"`
}

// Series is a level over simulated time, such as a balance, kept as its
// last value in each step. Past its cap the step doubles and each wider
// step keeps only its last point, so the oldest detail goes first and the
// same records always thin to the same points.
type Series struct {
	step int64
	cap  int
	pts  [][2]int64
}

// NewSeries returns an empty series of one point per step ms, at most cap
// points.
func NewSeries(step int64, cap int) *Series {
	return &Series{step: step, cap: max(cap, 1)}
}

// Set records the level v at time at; times must not go backwards.
func (s *Series) Set(at, v int64) {
	if n := len(s.pts); n > 0 && s.pts[n-1][0]/s.step == at/s.step {
		s.pts[n-1] = [2]int64{at, v}
		return
	}
	s.pts = append(s.pts, [2]int64{at, v})
	for len(s.pts) > s.cap {
		s.step *= 2
		s.pts = thin(s.pts, s.step)
	}
}

// View is a copy of the series.
func (s *Series) View() SeriesView {
	return SeriesView{StepMs: s.step, Points: slices.Clone(s.pts)}
}

// thin keeps the last point of each step, in place.
func thin(pts [][2]int64, step int64) [][2]int64 {
	out := pts[:0]
	for _, p := range pts {
		if n := len(out); n > 0 && out[n-1][0]/step == p[0]/step {
			out[n-1] = p
			continue
		}
		out = append(out, p)
	}
	return out
}

// Sum adds level series: at each time any of them changes, the sum of
// each one's latest value. The result keeps the widest step and is
// thinned like a Series to at most cap points.
func Sum(cap int, vs ...SeriesView) SeriesView {
	var times []int64
	out := SeriesView{Points: [][2]int64{}}
	for _, v := range vs {
		out.StepMs = max(out.StepMs, v.StepMs)
		for _, p := range v.Points {
			times = append(times, p[0])
		}
	}
	slices.Sort(times)
	times = slices.Compact(times)
	next := make([]int, len(vs))
	cur := make([]int64, len(vs))
	for _, at := range times {
		var total int64
		for i, v := range vs {
			for next[i] < len(v.Points) && v.Points[next[i]][0] <= at {
				cur[i] = v.Points[next[i]][1]
				next[i]++
			}
			total += cur[i]
		}
		out.Points = append(out.Points, [2]int64{at, total})
	}
	for len(out.Points) > max(cap, 1) {
		out.StepMs = max(out.StepMs*2, 1)
		out.Points = thin(out.Points, out.StepMs)
	}
	return out
}
