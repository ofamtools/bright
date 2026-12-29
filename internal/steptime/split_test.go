package steptime

import (
	"testing"
	"time"
)

func TestSplit(t *testing.T) {
	if w, r := Split("2026-12-29 10:00:00  waited    12s  ran    45s  exit   0", 57*time.Second, 0); w != 12000 || r != 45000 {
		t.Errorf("heavy log format: got %d/%d", w, r)
	}
	if w, r := Split("waitMs=3500 workMs=1500", 5*time.Second, 0); w != 3500 || r != 1500 {
		t.Errorf("waitMs/workMs markers: got %d/%d", w, r)
	}
	if w, r := Split("plain output", 10*time.Second, 3*time.Second); w != 3000 || r != 7000 {
		t.Errorf("observed wait fallback: got %d/%d", w, r)
	}
}
