package hub

import (
	"testing"
	"time"

	"claudio/internal/model"
)

func TestPublishWakesWaitersAndSubscribers(t *testing.T) {
	h := New()
	changed := h.Changed()
	events, cancel := h.Subscribe()
	defer cancel()
	h.Publish(model.Event{Type: "question.created", Question: &model.Question{ID: 7}})
	select {
	case <-changed:
	case <-time.After(time.Second):
		t.Fatal("waiter not woken")
	}
	select {
	case e := <-events:
		if e.Question.ID != 7 {
			t.Fatalf("got %+v", e)
		}
	case <-time.After(time.Second):
		t.Fatal("no event")
	}
}

func TestSlowSubscriberIsDropped(t *testing.T) {
	h := New()
	events, cancel := h.Subscribe()
	defer cancel()
	for i := 0; i < 65; i++ {
		h.Publish(model.Event{Type: "question.updated"})
	}
	n := 0
	for range events {
		n++
	}
	if n != 64 {
		t.Fatalf("want 64 buffered events then close, got %d", n)
	}
}
