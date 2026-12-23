package api

import (
	"context"
	"time"

	"claudio/internal/lifecycle"
	"claudio/internal/model"
)

// triggerEvent names the push a fired trigger calls for, or "" for none. Only deploys and
// errors reach the phone: a merged deploy task (its project is live), a task that needs
// review and a failed merge. Merging an ordinary task is not pushed, completing one is
// followed within seconds by its merge, and a user's own resolve is never news to them.
func triggerEvent(t lifecycle.Trigger, task model.Task) string {
	switch t {
	case lifecycle.MergeFailed:
		return model.TaskEventMergeFailed
	case lifecycle.SessionLost, lifecycle.LaunchFailed:
		return model.TaskEventNeedsReview
	case lifecycle.Merged:
		if task.Kind == model.TaskKindDeploy {
			return model.TaskEventProjectDone
		}
	}
	return ""
}

// notifyTrigger sends the push the trigger calls for, if any, without holding up the
// response, as ask does for new questions.
func (s *Server) notifyTrigger(t lifecycle.Trigger, after model.Task) {
	event := triggerEvent(t, after)
	if s.Notifier == nil || event == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		s.Notifier.NotifyTask(ctx, after, event)
	}()
}
