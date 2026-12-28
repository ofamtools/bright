package dailyat

import (
	"testing"
	"time"
)

func TestARunOnTheDayTheClocksChangeIsNotPutOff(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip(err)
	}
	was := time.Local
	time.Local = loc
	defer func() { time.Local = was }()
	next, _ := Next("02:30", time.Date(2027, 3, 14, 0, 0, 0, 0, loc)) // 02:30 does not exist on this day
	if !Is("02:30", next) || Is("04:00", next) {
		t.Fatalf("run at %s is not seen as the run of 02:30", next.In(loc))
	}
}
