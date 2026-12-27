package audio

import (
	"context"
	"errors"
	"testing"
)

// slowStart is a backend whose recorder takes until go to start.
type slowStart struct {
	Backend
	asked, goOn chan struct{}
}

func (b slowStart) StartRecording(context.Context, string, string) (*Recorder, error) {
	b.asked <- struct{}{}
	<-b.goOn
	return nil, errors.New("no microphone")
}

func TestOnlyOneRecorderStartsAtATime(t *testing.T) {
	b := slowStart{asked: make(chan struct{}, 2), goOn: make(chan struct{})}
	s := NewServiceWithBackend(b, t.TempDir())
	first := make(chan error, 1)
	go func() {
		_, _, err := s.StartRecording(t.Context(), "")
		first <- err
	}()
	<-b.asked
	if _, _, err := s.StartRecording(t.Context(), ""); err == nil || len(b.asked) != 0 {
		t.Errorf("a second recorder was started: %v", err)
	}
	close(b.goOn)
	<-first
	if _, _, err := s.StartRecording(t.Context(), ""); len(b.asked) != 1 {
		t.Errorf("no new start after the first one failed: %v", err)
	}
}
