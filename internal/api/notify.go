package api

import (
	"context"
	"time"

	"claudio/internal/lifecycle"
	"claudio/internal/model"
	"claudio/internal/push"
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

// notifyTrigger records the bell entry and sends the push the trigger calls for, if any,
// without holding up the response, as ask does for new questions.
func (s *Server) notifyTrigger(t lifecycle.Trigger, after model.Task) {
	event := triggerEvent(t, after)
	if event == "" {
		return
	}
	var projectTitle string
	if event == model.TaskEventProjectDone && after.ProjectID != nil {
		if p, err := s.Store.GetProject(*after.ProjectID); err == nil {
			projectTitle = p.Title
		}
	}
	var attached []model.Notification
	if event == model.TaskEventProjectDone {
		if all, err := s.Store.ListNotifications(after.ID); err == nil {
			for _, a := range all {
				if a.Status == model.NotificationAttached {
					attached = append(attached, a)
				}
			}
		}
	}
	var bellID int64
	if alert, ok := push.TaskAlert(after, event, projectTitle, attached...); ok {
		if saved, err := s.recordBell(alert); err == nil {
			bellID = saved.ID
		}
	}
	if s.Notifier == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		s.Notifier.NotifyTask(ctx, after, event, bellID)
	}()
}
