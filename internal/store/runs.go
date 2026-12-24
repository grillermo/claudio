package store

// taskLaunch returns what the runner recorded at claim: the agent, and the model and effort it
// asked for. Empty for a task claimed by a runner that predates run statistics.
func (s *Store) taskLaunch(id int64) (agent, model, effort string, err error) {
	err = s.db.QueryRow(`SELECT agent, model, effort FROM tasks WHERE id=?`, id).Scan(&agent, &model, &effort)
	return
}
