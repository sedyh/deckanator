package update

import "sync"

const (
	StateEvent = "update:state"

	checking  = "checking"
	available = "available"
	upToDate  = "uptodate"
	working   = "working"
	done      = "done"
	failed    = "error"
)

// State is the current update for this running launcher. Revision orders
// binding replies and events, which may reach the webview out of order.
type State struct {
	Revision uint64 `json:"revision"`
	Status   string `json:"status"`
	Resolved bool   `json:"resolved"`
	Version  string `json:"version"`
	Stage    string `json:"stage"`
	Current  int    `json:"current"`
	Total    int    `json:"total"`
	Error    string `json:"error"`
}

// UpdateService owns the update from the first check until launcher exit.
type UpdateService struct {
	mu      sync.Mutex
	state   State
	version string
	emit    func(State)
	check   func(string) (Info, error)
	install func(current, tag string, progress func(string, int, int)) error
}

// NewService publishes changes for the running version through emit.
func NewService(version string, emit func(State)) *UpdateService {
	return &UpdateService{version: version, emit: emit, check: Check, install: Install}
}

func (s *UpdateService) GetState() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

// change publishes a snapshot after releasing the lock. A rejected transition
// returns the current state without emitting a duplicate event.
func (s *UpdateService) change(apply func(*State) bool) (State, bool) {
	s.mu.Lock()
	changed := apply(&s.state)
	if changed {
		s.state.Revision++
	}
	state := s.state
	s.mu.Unlock()
	if changed {
		s.emit(state)
	}
	return state, changed
}

func (s *UpdateService) Check() State {
	request, started := s.change(func(state *State) bool {
		if state.Status == working || state.Status == done {
			return false
		}
		state.Status, state.Error = checking, ""
		return true
	})
	if !started {
		return request
	}

	info, err := s.check(s.version)
	result, _ := s.change(func(state *State) bool {
		// Changing channel can start a newer check while GitHub is responding.
		if state.Revision != request.Revision {
			return false
		}
		state.Resolved, state.Version = true, info.Version
		switch {
		case err != nil:
			state.Status, state.Error = failed, err.Error()
		case info.Supported && info.Available:
			state.Status = available
		default:
			state.Status = upToDate
		}
		return true
	})
	return result
}

func (s *UpdateService) Install(version string) State {
	current, started := s.change(func(state *State) bool {
		if state.Status != available || state.Version != version {
			return false
		}
		state.Status, state.Stage = working, "Preparing..."
		state.Current, state.Total = 0, 0
		return true
	})
	if !started {
		return current
	}

	err := s.install(s.version, version, func(stage string, current, total int) {
		s.change(func(state *State) bool {
			state.Stage, state.Current, state.Total = stage, current, total
			return true
		})
	})
	result, _ := s.change(func(state *State) bool {
		state.Stage, state.Current, state.Total = "", 0, 0
		state.Status = done
		if err != nil {
			state.Status, state.Error = failed, err.Error()
		}
		return true
	})
	return result
}
