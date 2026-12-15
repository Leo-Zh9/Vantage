package analytics

import (
	"testing"
	"time"
)

func TestSandboxPerClientAndGlobalLimits(t *testing.T) {
	s := NewSandbox(5*time.Second, 3, 1)
	now := time.Unix(1_000_000, 0)
	if ok, _ := s.Burst("a", now); !ok {
		t.Fatal("first burst refused")
	}
	if ok, wait := s.Burst("a", now.Add(time.Second)); ok || wait != 4*time.Second {
		t.Errorf("second burst within 5s: ok=%v wait=%v, want refused with 4s", ok, wait)
	}
	if ok, _ := s.Burst("a", now.Add(5*time.Second)); !ok {
		t.Error("burst after 5s refused")
	}
	if ok, _ := s.Burst("b", now.Add(6*time.Second)); !ok {
		t.Error("third burst in the minute refused")
	}
	if ok, wait := s.Burst("c", now.Add(7*time.Second)); ok || wait != 53*time.Second {
		t.Errorf("fourth burst in a minute: ok=%v wait=%v, want refused until the first ages out (53s)", ok, wait)
	}
	if ok, _ := s.Burst("c", now.Add(61*time.Second)); !ok {
		t.Error("burst after the minute window refused")
	}
	if len(s.lastByIP) > 3 {
		t.Errorf("per-client map holds %d entries; old ones should be pruned", len(s.lastByIP))
	}
}

func TestSandboxGrowsAndStartsOverAtCap(t *testing.T) {
	s := NewSandbox(0, 1<<30, 7)
	now := time.Unix(0, 0)
	s.Burst("a", now)
	v := s.View()
	if v.Requests != SandboxBurst || v.ExactVisitors == 0 || v.ExactVisitors > SandboxBurst {
		t.Fatalf("after one burst: %+v", v)
	}
	if v.TopPages[0].Key != "/" || v.TopPages[0].Sketch < v.TopPages[0].Exact {
		t.Errorf("top page = %+v, want / and a sketch count that never undercounts", v.TopPages[0])
	}
	for i := 0; v.Resets == 0 && i < 200; i++ {
		now = now.Add(time.Second)
		s.Burst("a", now)
		v = s.View()
		if v.ExactVisitors > SandboxCap+SandboxBurst {
			t.Fatalf("exact set grew past the cap: %d", v.ExactVisitors)
		}
	}
	if v.Resets != 1 || v.ExactVisitors > SandboxBurst {
		t.Errorf("expected one reset back to a single burst, got %+v", v)
	}
}
