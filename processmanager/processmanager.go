// Package processmanager is responsible for running the processes defined in the configuration.
package processmanager

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"sync"

	"github.com/morfien101/launch/bytepipe"
	"github.com/morfien101/launch/configfile"
	"github.com/morfien101/launch/internallogger"
	"github.com/morfien101/launch/processlogger"
	"github.com/morfien101/launch/signalreplicator"
)

const (
	initProcess = "init"
	mainProcess = "main"
)

// ProcessManager owns one startup sequence and its exit summary.
type ProcessManager struct {
	config   configfile.Processes
	logger   *processlogger.LogManager
	pmlogger internallogger.IntLogger
	ctx      context.Context
	EndList  []*processEnd
	exitCode int
}

// ProcessManger preserves the original exported spelling.
type ProcessManger = ProcessManager

type processEnd struct {
	Name        string `json:"name"`
	ProcessType string `json:"type"`
	Error       error  `json:"runtime_error,omitempty"`
	ExitCode    int    `json:"exit_code"`
}

// New will create a ProcessManager with the supplied config and return it
func New(config configfile.Processes, logManager *processlogger.LogManager, logger internallogger.IntLogger) *ProcessManager {
	return NewWithContext(context.Background(), config, logManager, logger)
}

func NewWithContext(ctx context.Context, config configfile.Processes, logManager *processlogger.LogManager, logger internallogger.IntLogger) *ProcessManager {
	return &ProcessManager{ctx: ctx, config: config, logger: logManager, pmlogger: logger}
}

func (pm *ProcessManager) RunInitProcesses() (string, error) {
	pm.pmlogger.Println("Starting Init Processes")
	for _, cfg := range pm.config.InitProcesses {
		result := pm.run(pm.ctx, cfg, initProcess)
		pm.EndList = append(pm.EndList, result)
		if result.Error != nil {
			return pm.exitStatusFormatter(), fmt.Errorf("init process %s failed (status %d)", cfg.Name, result.ExitCode)
		}
	}
	return "", nil
}

// ExitCode is valid once the RunMainProcesses summary has been received.
func (pm *ProcessManager) ExitCode() int { return pm.exitCode }

// RunMainProcesses preserves the summary channel API. The first result owns
// the exit status; terminating siblings must not overwrite it.
func (pm *ProcessManager) RunMainProcesses() (chan string, error) {
	pm.pmlogger.Println("Starting Main Processes")
	ctx, cancel := context.WithCancel(pm.ctx)
	results := make(chan *processEnd, len(pm.config.MainProcesses))
	for _, cfg := range pm.config.MainProcesses {
		go func(cfg *configfile.Process) { results <- pm.run(ctx, cfg, mainProcess) }(cfg)
	}
	summary := make(chan string, 1)
	go func() {
		defer cancel()
		defer close(summary)
		for i := range pm.config.MainProcesses {
			result := <-results
			if i == 0 {
				pm.exitCode = result.ExitCode
				cancel()
			}
			pm.EndList = append(pm.EndList, result)
		}
		summary <- pm.exitStatusFormatter()
	}()
	return summary, nil
}

func (pm *ProcessManager) exitStatusFormatter() string {
	b, err := json.Marshal(pm.EndList)
	if err != nil {
		pm.pmlogger.Debugf("Error generating end state. Error: %s\n", err)
	}
	return string(b)
}

// Each invocation owns its readers, including on a failed or cancelled start.
func (pm *ProcessManager) run(ctx context.Context, cfg *configfile.Process, kind string) *processEnd {
	cmd := exec.Command(cfg.CMD, cfg.Args...)
	cmd.Dir = cfg.WorkingDirectory
	p := &Process{config: cfg, ctx: ctx, proc: cmd, pmlogger: pm.pmlogger, sigChan: make(chan os.Signal, 1)}
	signalreplicator.Register(p.sigChan)
	defer signalreplicator.Remove(p.sigChan)
	stdout, stderr := bytepipe.New(), bytepipe.New()
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	var readers sync.WaitGroup
	drain := func(pipe *bytepipe.BytePipe, stream processlogger.Pipe) {
		defer readers.Done()
		for line := range pipe.Ready {
			pm.logger.Submit(processlogger.LogMessage{Source: cfg.LoggerConfig.ProcessName, Pipe: stream, Config: cfg.LoggerConfig, Message: line})
		}
	}
	readers.Add(2)
	go drain(stdout, processlogger.STDOUT)
	go drain(stderr, processlogger.STDERR)
	if cfg.CombinedOutput || cfg.CombindOutput {
		cmd.Stderr = stdout
	}
	result := p.runProcess(kind)
	stdout.Close()
	stderr.Close()
	readers.Wait()
	return result
}
