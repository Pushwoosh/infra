package infrasystem

import (
	"context"
	"errors"
	"os/exec"
	"os/signal"
	"syscall"
	"testing"
	"time"

	infraoperator "github.com/pushwoosh/infra/operator"
)

func TestDefaultSignalsKeepChildProcessesWaitable(t *testing.T) {
	defer signal.Reset()

	NewDefaultSignals(&infraoperator.Operator{})

	if signal.Ignored(syscall.SIGCHLD) {
		t.Fatal("SIGCHLD is ignored")
	}

	if err := exec.Command("true").Run(); err != nil {
		t.Fatalf("child process: %v", err)
	}
}

type failingStopper struct{}

func (failingStopper) Stop(context.Context) error { return errors.New("stop failed") }

func TestShutdownExitsWaitOnStopError(t *testing.T) {
	defer signal.Reset()

	op := &infraoperator.Operator{}
	if err := op.AddService(context.Background(), failingStopper{}); err != nil {
		t.Fatalf("add service: %v", err)
	}

	s := NewSignals(op, WithShutdownGracePeriod(0))
	exited := make(chan struct{})
	go func() { s.Wait(); close(exited) }()

	s.Shutdown()

	select {
	case <-exited:
	case <-time.After(time.Second):
		t.Fatal("Wait did not return after a failed stop")
	}
}
