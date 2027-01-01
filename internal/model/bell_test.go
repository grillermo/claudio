package model

import (
	"testing"
	"time"
)

func TestBellNotificationCursorRoundTrip(t *testing.T) {
	ts := time.UnixMilli(1735689600123)
	c := BellCursorAfter(BellNotification{ID: 42, CreatedAt: ts})
	if c.String() != "1735689600123:42" {
		t.Fatalf("cursor = %q", c.String())
	}
	parsed, err := ParseBellNotificationCursor(c.String())
	if err != nil {
		t.Fatal(err)
	}
	if parsed != c {
		t.Fatalf("parsed = %+v, want %+v", parsed, c)
	}
	for _, bad := range []string{"", "123", "abc:1", "123:abc", "123:1:2"} {
		if _, err := ParseBellNotificationCursor(bad); err == nil {
			t.Errorf("ParseBellNotificationCursor(%q) succeeded", bad)
		}
	}
}
