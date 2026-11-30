package market

import "testing"

// A wallet panics at most once per episode, a run of steps its trigger
// holds through, and re-arms only once refractory steps have passed since
// the panic and its trigger has cleared: a trigger that holds past the
// refractory time does not fire again (lab/selling.ipynb section 4).
func TestAlarmFiresOncePerEpisode(t *testing.T) {
	const refractory = 4
	//             0  1  2  3  4  5  6  7  8  9 10 11 12 13 14 15 16
	trig := []bool{0: false, 1: true, 2: true, 3: true, 4: true, 5: true, 6: true, 7: true, 8: false, 9: true, 10: true,
		11: false, 12: false, 13: true, 14: false, 15: true, 16: true}
	want := map[int]bool{1: true, 9: true, 15: true}
	var a Alarm
	for k, on := range trig {
		a.Rearm(k, on, refractory)
		fired := on && a.Armed()
		if fired {
			a.Fire(k)
		}
		if fired != want[k] {
			t.Fatalf("step %d: fired %v, want %v (alarm %+v)", k, fired, want[k], a)
		}
	}
	if (Alarm{}).Armed() != true {
		t.Fatal("the zero alarm is not armed")
	}
}
