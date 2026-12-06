package update

import (
	"errors"
	"sync/atomic"
	"testing"
)

func TestInstallSurvivesReopeningSettings(t *testing.T) {
	const tag = "v1.2.0"
	const running = "dev-5c0d2d1"
	s := NewService(running, func(State) {})
	s.check = func(string) (Info, error) {
		return Info{Supported: true, Available: true, Version: tag}, nil
	}
	var installs atomic.Int32
	progressed := make(chan struct{})
	release := make(chan struct{})
	s.install = func(current, target string, progress func(string, int, int)) error {
		if current != running || target != tag {
			return errors.New("wrong running build or target release")
		}
		if installs.Add(1) != 1 {
			return errors.New("duplicate install")
		}
		progress("Downloading...", 5, 10)
		close(progressed)
		<-release
		return nil
	}

	if s.Check().Status != available {
		t.Fatal("expected an offered release")
	}
	if s.Install("v1.0.0").Status != available {
		t.Fatal("a stale button must not install a different release")
	}
	finished := make(chan State, 1)
	go func() { finished <- s.Install(tag) }()
	select {
	case <-progressed:
	case result := <-finished:
		t.Fatalf("installer never reported progress: %+v", result)
	}
	// A new panel gets the current snapshot even if it missed every event.
	if got := s.GetState(); got.Status != working || got.Current != 5 || got.Total != 10 {
		t.Fatalf("reopened during download: %+v", got)
	}
	if s.Install(tag).Status != working || s.Check().Status != working {
		t.Fatal("an in-flight install was replaced")
	}
	close(release)
	result := <-finished
	if result.Status != done || s.GetState() != result || s.Check() != result || s.Install(tag) != result {
		t.Fatalf("expected a pending restart after reopening: %+v", s.GetState())
	}
	if installs.Load() != 1 {
		t.Fatalf("ran the installer %d times", installs.Load())
	}
}

func TestLatestCheckWinsAndFailedInstallCanRetry(t *testing.T) {
	s := NewService("v1.0.0", func(State) {})
	waiting, release := make(chan struct{}), make(chan struct{})
	var checks atomic.Int32
	s.check = func(string) (Info, error) {
		if checks.Add(1) == 1 {
			close(waiting)
			<-release
			return Info{}, errors.New("late result")
		}
		return Info{Supported: true, Available: true, Version: "v1.2.0-rc.1"}, nil
	}
	first := make(chan State, 1)
	go func() { first <- s.Check() }()
	<-waiting
	newerCheck := s.Check()
	close(release)
	if got := <-first; got != newerCheck || got.Status != available {
		t.Fatalf("late result replaced the new channel: %+v", got)
	}

	s.install = func(string, string, func(string, int, int)) error { return errors.New("offline") }
	if got := s.Install(newerCheck.Version); got.Status != failed || got.Error != "offline" {
		t.Fatalf("failed install: %+v", got)
	}
	offer := s.Check()
	s.install = func(string, string, func(string, int, int)) error { return nil }
	if got := s.Install(offer.Version); got.Status != done || got.Error != "" {
		t.Fatalf("retry failed: %+v", got)
	}
}
