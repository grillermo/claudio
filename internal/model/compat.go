package model

import "encoding/json"

// The JSON API calls an app `app`. Until M8 ships, it also writes and reads the old
// `project` name: the claudio-runner on the PC and the claudio-proxy of sessions that are
// already open predate the rename. The old name is a real struct field, not something
// MarshalJSON adds to the output, because the MCP SDK validates tool results against a
// schema it infers from the struct's fields and rejects unknown ones.

// adoptLegacyApp fills app from the old name when only that was sent, then clears the old one.
func adoptLegacyApp(app, legacy *string) {
	if *app == "" {
		*app = *legacy
	}
	*legacy = ""
}

func (q Question) MarshalJSON() ([]byte, error) {
	type wire Question
	q.LegacyProject = q.App
	return json.Marshal(wire(q))
}

func (q *Question) UnmarshalJSON(b []byte) error {
	type wire Question
	if err := json.Unmarshal(b, (*wire)(q)); err != nil {
		return err
	}
	adoptLegacyApp(&q.App, &q.LegacyProject)
	return nil
}

func (t Task) MarshalJSON() ([]byte, error) {
	type wire Task
	t.LegacyProject = t.App
	if t.Actions == nil {
		t.Actions = []TaskAction{} // a client reads actions as an array, never null
	}
	return json.Marshal(wire(t))
}

func (t *Task) UnmarshalJSON(b []byte) error {
	type wire Task
	if err := json.Unmarshal(b, (*wire)(t)); err != nil {
		return err
	}
	adoptLegacyApp(&t.App, &t.LegacyProject)
	return nil
}

func (g AppGraph) MarshalJSON() ([]byte, error) {
	type wire AppGraph
	g.LegacyProject = g.App
	return json.Marshal(wire(g))
}

func (g *AppGraph) UnmarshalJSON(b []byte) error {
	type wire AppGraph
	if err := json.Unmarshal(b, (*wire)(g)); err != nil {
		return err
	}
	adoptLegacyApp(&g.App, &g.LegacyProject)
	return nil
}

func (r CreateTaskRequest) MarshalJSON() ([]byte, error) {
	type wire CreateTaskRequest
	r.LegacyProject = r.App
	return json.Marshal(wire(r))
}

func (r *CreateTaskRequest) UnmarshalJSON(b []byte) error {
	type wire CreateTaskRequest
	if err := json.Unmarshal(b, (*wire)(r)); err != nil {
		return err
	}
	adoptLegacyApp(&r.App, &r.LegacyProject)
	return nil
}

func (j OrchestrateJob) MarshalJSON() ([]byte, error) {
	type wire OrchestrateJob
	j.LegacyProject = j.App
	return json.Marshal(wire(j))
}

func (j *OrchestrateJob) UnmarshalJSON(b []byte) error {
	type wire OrchestrateJob
	if err := json.Unmarshal(b, (*wire)(j)); err != nil {
		return err
	}
	adoptLegacyApp(&j.App, &j.LegacyProject)
	return nil
}
