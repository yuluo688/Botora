package tasks

type Usage struct {
	WorkerLimit     int  `json:"worker_limit"`
	ActiveTasks     int  `json:"active_tasks"`
	BrowserLimit    int  `json:"browser_session_limit"`
	BrowserSessions int  `json:"browser_sessions"`
	ModelLimit      int  `json:"model_request_limit"`
	ModelRequests   int  `json:"model_requests"`
	DesktopLimit    int  `json:"desktop_session_limit"`
	DesktopSessions int  `json:"desktop_sessions"`
	Manual          bool `json:"takeover_claimed"`
}

func (s *Service) Usage() Usage {
	if s == nil {
		return Usage{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	workerLimit := 0
	if s.resources != nil {
		s.resources.mu.Lock()
		workerLimit = s.resources.taskLimitLocked()
		s.resources.mu.Unlock()
	}
	return Usage{
		WorkerLimit:     workerLimit,
		ActiveTasks:     len(s.active),
		BrowserLimit:    0,
		BrowserSessions: int(s.browserActive.Load()),
		ModelLimit:      0,
		ModelRequests:   int(s.modelActive.Load()),
		DesktopLimit:    0,
		DesktopSessions: int(s.desktopActive.Load()),
		Manual:          s.lease != nil,
	}
}

// BeginUpdate closes task admission and takeover under the same lock as
// dispatch. The caller releases the pause if it cannot hand off the update.
func (s *Service) BeginUpdate(force bool) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	active, manual := s.updateActivityLocked()
	if s.closing || s.db.TaskAdmissionPaused() || !force && (active != 0 || manual) {
		return false, nil
	}
	return s.db.PauseTaskAdmission(force)
}

func (s *Service) UpdateActivity() (active int, manual bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.updateActivityLocked()
}

func (s *Service) updateActivityLocked() (active int, manual bool) {
	return len(s.active) + s.bg.RunningCount(), s.lease != nil || s.idleControl != nil
}

func (s *Service) AbortUpdate() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.db.ResumeTaskAdmission()
}
