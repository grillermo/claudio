package push

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"claudio/internal/model"
)

func reviewPayload(t *testing.T, raw any) (map[string]any, map[string]any) {
	t.Helper()
	var p map[string]any
	if err := json.Unmarshal(raw.([]byte), &p); err != nil {
		t.Fatal(err)
	}
	return p, p["aps"].(map[string]any)
}

func TestBuildReviewNotificationCreated(t *testing.T) {
	r := model.Review{ID: 42, Version: 1, App: "claudio", Title: "Async Document Review",
		Summary: "Design spec for non-blocking document review.", Attention: "buzz"}
	n := BuildReviewNotification(r, model.ReviewEventCreated, 3, "com.grillermo.claudio")
	if n == nil {
		t.Fatal("nil notification")
	}
	if n.Topic != "com.grillermo.claudio" || n.Priority != 10 {
		t.Fatalf("topic/priority: %+v", n)
	}
	p, aps := reviewPayload(t, n.Payload)
	alert := aps["alert"].(map[string]any)
	if alert["title"] != "Review: Async Document Review" || alert["subtitle"] != "claudio · v1" ||
		alert["body"] != "Design spec for non-blocking document review." {
		t.Fatalf("alert: %v", alert)
	}
	if aps["badge"] != float64(3) || aps["sound"] != "default" || aps["thread-id"] != "claudio" {
		t.Fatalf("aps: %v", aps)
	}
	if p["review_id"] != float64(42) || p["version"] != float64(1) || p["event"] != "review_created" {
		t.Fatalf("payload: %v", p)
	}
}

func TestBuildReviewNotificationRevised(t *testing.T) {
	r := model.Review{ID: 43, Version: 2, App: "claudio", Title: "Spec", Attention: "buzz",
		DiffSummary: "+18 / -7 lines across 3 sections", ChangeSummary: "Split section 4 in two."}
	n := BuildReviewNotification(r, model.ReviewEventRevised, 1, "t")
	_, aps := reviewPayload(t, n.Payload)
	alert := aps["alert"].(map[string]any)
	if alert["title"] != "Revised (v2): Spec" || alert["subtitle"] != "claudio · +18 / -7 lines across 3 sections" ||
		alert["body"] != "Split section 4 in two." {
		t.Fatalf("alert: %v", alert)
	}
	p, _ := reviewPayload(t, n.Payload)
	if p["review_id"] != float64(43) || p["version"] != float64(2) || p["event"] != "review_revised" {
		t.Fatalf("payload: %v", p)
	}
}

func TestBuildReviewNotificationDefaultsAndAttention(t *testing.T) {
	bare := model.Review{ID: 1, Version: 2, App: "claudio", Title: "T", Attention: "buzz"}
	_, aps := reviewPayload(t, BuildReviewNotification(bare, model.ReviewEventRevised, 0, "t").Payload)
	alert := aps["alert"].(map[string]any)
	if alert["subtitle"] != "claudio · revised" || alert["body"] != "A new version is ready to review." {
		t.Fatalf("revised defaults: %v", alert)
	}
	bare.Version = 1
	_, aps = reviewPayload(t, BuildReviewNotification(bare, model.ReviewEventCreated, 0, "t").Payload)
	if aps["alert"].(map[string]any)["body"] != "Open it to read and annotate." {
		t.Fatalf("created default body: %v", aps["alert"])
	}
	silent := bare
	silent.Attention = "silent"
	if BuildReviewNotification(silent, model.ReviewEventCreated, 1, "t") != nil {
		t.Fatal("silent must not push")
	}
	badge := bare
	badge.Attention = "badge"
	n := BuildReviewNotification(badge, model.ReviewEventCreated, 5, "t")
	_, aps = reviewPayload(t, n.Payload)
	if _, has := aps["alert"]; has || aps["badge"] != float64(5) {
		t.Fatalf("badge attention should be badge only: %v", aps)
	}
	if BuildReviewNotification(bare, "bogus", 0, "t") != nil {
		t.Fatal("unknown event must be nil")
	}
}

func TestBuildReviewNotificationStaysUnderAPNsLimit(t *testing.T) {
	big := strings.Repeat("<&\"é", 5000)
	r := model.Review{ID: 1, Version: 2, App: "claudio", Title: big, Summary: big,
		ChangeSummary: big, DiffSummary: big, Attention: "buzz"}
	for _, ev := range []string{model.ReviewEventCreated, model.ReviewEventRevised} {
		n := BuildReviewNotification(r, ev, 1, "t")
		if len(n.Payload.([]byte)) > 4096 {
			t.Fatalf("%s payload is %d bytes", ev, len(n.Payload.([]byte)))
		}
	}
}

func TestNotifyReviewSendsToEveryDevice(t *testing.T) {
	st := newTestStore(t)
	_ = st.RegisterDevice(model.Device{Token: "prod-1", Environment: "production", Platform: "ios"})
	_ = st.RegisterDevice(model.Device{Token: "dev-1", Environment: "sandbox", Platform: "ios"})
	fake := &fakeSender{}
	svc := &Service{Store: st, Sender: fake, Topic: "com.grillermo.claudio"}
	svc.NotifyReview(context.Background(), model.Review{ID: 7, Version: 1, App: "claudio", Title: "T", Attention: "buzz"},
		model.ReviewEventCreated, 1)
	if len(fake.sent) != 2 {
		t.Fatalf("want 2 pushes, got %d", len(fake.sent))
	}
	var nilSvc *Service
	nilSvc.NotifyReview(context.Background(), model.Review{}, model.ReviewEventCreated, 0) // must not panic
}
