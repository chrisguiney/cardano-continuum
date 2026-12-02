package history

import "testing"

func TestCensusClosesEachStepWithItsEndState(t *testing.T) {
	c := NewCensus(100, 8)
	states := map[string]int{}
	c.Tick(0, states)
	c.Born()
	states["born"] = 1
	c.Tick(50, states)
	states["active"], states["born"] = 1, 0
	c.Tick(150, states)
	c.Died()
	states["active"], states["abandoned"] = 0, 1
	v := c.View(states)
	if v.StepMs != 100 || len(v.Points) != 2 {
		t.Fatalf("got %+v, want two points at step 100", v)
	}
	p0, p1 := v.Points[0], v.Points[1]
	if p0.At != 0 || p0.Births != 1 || p0.States["active"] != 1 || p0.States["born"] != 0 {
		t.Fatalf("first point %+v: want the birth and the state at the step's end", p0)
	}
	if p1.At != 100 || p1.Deaths != 1 || p1.States["abandoned"] != 1 {
		t.Fatalf("open point %+v: want the death and the current states", p1)
	}
	if _, ok := p0.States["born"]; ok {
		t.Fatalf("first point %+v keeps an empty state", p0)
	}
}

func TestCensusThinsBySummingFlowsAndKeepingTheLaterState(t *testing.T) {
	c := NewCensus(10, 4)
	states := map[string]int{}
	for i := range 10 {
		states["active"] = i
		c.Tick(int64(i*10), states)
		c.Born()
	}
	v := c.View(states)
	if len(v.Points) > 4 {
		t.Fatalf("kept %d points past cap 4", len(v.Points))
	}
	births := 0
	for _, p := range v.Points {
		births += p.Births
	}
	if births != 10 {
		t.Fatalf("births %d after thinning, want all 10", births)
	}
	if last := v.Points[len(v.Points)-1]; last.States["active"] != 9 {
		t.Fatalf("last point %+v, want the current state", last)
	}
	for i := 1; i < len(v.Points); i++ {
		if v.Points[i].At%v.StepMs != 0 || v.Points[i].At <= v.Points[i-1].At {
			t.Fatalf("points %+v are not ascending step starts", v.Points)
		}
	}
}
