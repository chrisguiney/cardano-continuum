package dists

// MaxSamples bounds the samples served per distribution.
const MaxSamples = 500

// thinned keeps an evenly spaced subset of a stream of values, in order:
// every stride-th value, the stride doubling whenever twice MaxSamples are
// kept. It is deterministic, so a replay serves the same samples.
type thinned struct {
	n      int
	stride int
	vals   []float64
}

func (t *thinned) add(v float64) {
	if t.stride == 0 {
		t.stride = 1
	}
	t.n++
	if (t.n-1)%t.stride != 0 {
		return
	}

	t.vals = append(t.vals, v)
	if len(t.vals) < 2*MaxSamples {
		return
	}

	for i := range MaxSamples {
		t.vals[i] = t.vals[2*i]
	}
	t.vals = t.vals[:MaxSamples]
	t.stride *= 2
}

// values are at most MaxSamples of the kept values, evenly spaced; never
// nil, so an empty list encodes as [].
func (t *thinned) values() []float64 { return spread(t.vals) }

// spread picks at most MaxSamples of vs, evenly spaced and in order.
func spread(vs []float64) []float64 {
	if len(vs) <= MaxSamples {
		return append(make([]float64, 0, len(vs)), vs...)
	}

	out := make([]float64, MaxSamples)
	for i := range out {
		out[i] = vs[i*len(vs)/MaxSamples]
	}
	return out
}
