package processmanager

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"github.com/morfien101/launch/internallogger"

	"github.com/morfien101/launch/configfile"
)

// Process is used to hold config and state of a process
type Process struct {
	pmlogger internallogger.IntLogger
	sync.RWMutex
	config  *configfile.Process
	exited  bool
	ctx     context.Context
	sigChan chan os.Signal
	proc    *exec.Cmd
}

func (p *Process) running() bool {
	p.RLock()
	defer p.RUnlock()
	return !p.exited
}

func (p *Process) processStartDelay() error {
	if p.ctx == nil {
		p.ctx = context.Background()
	}
	if p.config.StartDelay > 0 {
		timer := time.NewTimer(time.Duration(p.config.StartDelay) * time.Second)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-p.ctx.Done():
		}
	}
	return p.ctx.Err()
}

// Only this goroutine owns the termination timer and the final result.
func (p *Process) runProcess(kind string) *processEnd {
	state := &processEnd{Name: p.config.Name, ProcessType: kind, ExitCode: 1}
	defer func() { p.Lock(); p.exited = true; p.Unlock() }()
	if err := p.processStartDelay(); err != nil {
		state.Error = err
		return state
	}
	prepareGroup(p.proc)
	// Descendants may keep the output descriptors open after their parent exits.
	p.proc.WaitDelay = 2 * time.Second
	if err := p.proc.Start(); err != nil {
		state.Error = err
		return state
	}
	done := make(chan error, 1)
	go func() { done <- p.proc.Wait() }()
	stop := p.ctx.Done()
	var deadline <-chan time.Time
	for {
		var sig os.Signal
		select {
		case err := <-done:
			// WaitDelay is only returned on a clean exit with inherited descriptors.
			if errors.Is(err, exec.ErrWaitDelay) {
				err = nil
			}
			state.Error = err
			state.ExitCode = readExitError(err)
			return state
		case <-stop:
			stop = nil
			sig = syscall.SIGTERM
			if context.Cause(p.ctx) == ErrInterrupt {
				sig = syscall.SIGINT
			}
		case sig = <-p.sigChan:
		case <-deadline:
			deadline = nil
			sig = os.Kill
		}
		if err := signalGroup(p.proc, sig); err != nil && !errors.Is(err, os.ErrProcessDone) {
			p.pmlogger.Errorf("Failed to forward %v: %v\n", sig, err)
		}
		if (sig == syscall.SIGTERM || sig == syscall.SIGINT) && deadline == nil {
			timeout := p.config.TermTimeout
			if timeout <= 0 {
				timeout = 30
			}
			timer := time.NewTimer(time.Duration(timeout) * time.Second)
			defer timer.Stop()
			deadline = timer.C
		}
	}
}

// ErrInterrupt distinguishes an operator interrupt from a sibling shutdown.
var ErrInterrupt = errors.New("interrupted")

// ReadExitError attempts to get the correct exit code from the process
func readExitError(e error) int {
	if exiterr, ok := e.(*exec.ExitError); ok {
		// The program has exited with an exit code != 0

		// This works on both Unix and Windows. Although package
		// syscall is generally platform dependent, WaitStatus is
		// defined for both Unix and Windows and in both cases has
		// an ExitStatus() method with the same signature.
		if status, ok := exiterr.Sys().(syscall.WaitStatus); ok {
			exitstatus := status.ExitStatus()
			if exitstatus == -1 {
				exitstatus = 1
			}
			return exitstatus
		} else {
			return 1
		}
	}
	if e != nil {
		return 1
	}
	return 0
}

// RunSecretProcess will execute the secret process and pass back the STDOUT and STDERR.
// Any error will indicate that the process did not complete successfully.
func RunSecretProcess(secretConfig configfile.SecretProcess, logger internallogger.IntLogger) (stdoutOutput, stderrOutout string, err error) {
	return RunSecretProcessContext(context.Background(), secretConfig, logger)
}

// RunSecretProcessContext bounds secret collection by both startup cancellation and provider timeout.
func RunSecretProcessContext(parent context.Context, secretConfig configfile.SecretProcess, logger internallogger.IntLogger) (string, string, error) {
	logger.Printf("Collecting secrets from process %s\n", secretConfig.Name)
	ctx, cancel := context.WithTimeout(
		parent,
		time.Second*time.Duration(secretConfig.TermTimeout),
	)
	defer cancel()
	cmd := exec.CommandContext(ctx, secretConfig.CMD, secretConfig.Args...)

	cmd.Dir = secretConfig.WorkingDirectory
	prepareGroup(cmd)
	cmd.Cancel = func() error { return signalGroup(cmd, os.Kill) }
	cmd.WaitDelay = 2 * time.Second
	stdout, err := cmd.Output()
	if errors.Is(err, exec.ErrWaitDelay) {
		err = ctx.Err()
	}
	if err != nil {
		stdout := []byte{}
		if exitCode := readExitError(err); exitCode != 0 {
			if exitErr, ok := err.(*exec.ExitError); ok {
				stdout = exitErr.Stderr
			}
		}
		return "", string(stdout), err
	}

	return string(stdout), "", nil
}
