package api

import "claudio/internal/model"

// EventAppVersion is the type of the event that carries the latest published iOS version.
const EventAppVersion = "app.version"

// AppVersionEvent is {"type":"app.version","ios_version":"0.47.0"}.
func AppVersionEvent(version string) model.Event {
	return model.Event{Type: EventAppVersion, IOSVersion: version}
}
