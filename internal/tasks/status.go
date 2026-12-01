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
