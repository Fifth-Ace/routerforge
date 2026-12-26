package lite

type nativeOperation struct {
	ID      uint64 `json:"id"`
	Running bool   `json:"running"`
	Error   string `json:"error,omitempty"`
}

func (m *Manager) beginNativeOperation(run func() error) (uint64, bool) {
	m.mu.Lock()
	if m.nativeJob.Running {
		m.mu.Unlock()
		return 0, false
	}
	id := m.nativeJob.ID + 1
	m.nativeJob = nativeOperation{ID: id, Running: true}
	m.mu.Unlock()
	go func() {
		err := run()
		m.mu.Lock()
		defer m.mu.Unlock()
		m.nativeJob.Running = false
		if err != nil {
			m.nativeJob.Error = err.Error()
		}
	}()
	return id, true
}
