//go:build !windows

package main

import (
	"context"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Execute the real entry point in a child: main uses os.Exit.
func TestLaunchHelper(t *testing.T) {
	if cfg := os.Getenv("LAUNCH_TEST_CONFIG"); cfg != "" {
		flag.CommandLine = flag.NewFlagSet("launch", flag.ExitOnError)
		os.Args = []string{"launch", "-f", cfg}
		main()
		os.Exit(0)
	}
}
func launchTest(t *testing.T, yaml string, want int) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "launch.yaml")
	if err := os.WriteFile(path, []byte(yaml), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestLaunchHelper$")
	cmd.Env = append(os.Environ(), "LAUNCH_TEST_CONFIG="+path, "GORACE=atexit_sleep_ms=0")
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != want {
		t.Fatalf("expected %d; error %v: %s", want, err, out)
	}
	return string(out)
}
func TestSupervisor(t *testing.T) {
	for _, tc := range []struct {
		name, commands string
		code           int
	}{
		{"exit", `- {name: child, command: sh, arguments: [-c, 'exit 7']}`, 7},
		{"signal death", `- {name: child, command: sh, arguments: [-c, 'kill -TERM $$']}`, 1},
		{"missing", `- {name: missing, command: /no-such-launch-binary}`, 1},
		{"delayed sibling", `- {name: first, command: sh, arguments: [-c, 'exit 9']}
  - {name: late, command: echo, arguments: [BAD], start_delay_seconds: 20}`, 9},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := launchTest(t, "processes:\n  main_processes:\n  "+tc.commands, tc.code)
			if strings.Contains(out, "late: BAD") {
				t.Fatal(out)
			}
		})
	}
}
func TestParallelExit(t *testing.T) {
	out := launchTest(t, "processes:\n  main_processes:\n"+strings.Repeat("  - {name: child, command: 'true'}\n", 8), 0)
	if strings.Count(out, `"exit_code"`) != 8 {
		t.Fatal(out)
	}
}
func TestSecretFileOnly(t *testing.T) {
	dir := t.TempDir()
	launchTest(t, `processes:
  secret_processes:
  - name: file
    working_dir: `+dir+`
    command: sh
    arguments: [-c, 'touch marker']
  main_processes:
  - name: check
    working_dir: `+dir+`
    command: sh
    arguments: [-c, 'test -f marker']`, 0)
}
func TestPrivateConfig(t *testing.T) {
	t.Setenv("PRIVATE_TEST_VALUE", "must-not-appear")
	out := launchTest(t, `process_manager:
  debug_logging: true
  debug_options:
    show_generated_config: true
processes:
  main_processes:
  - name: app
    command: 'true'
    arguments: ['{{ env "PRIVATE_TEST_VALUE" }}']`, 0)
	if strings.Contains(out, "must-not-appear") {
		t.Fatal("debug printed sensitive config")
	}
}
func TestInheritedOutput(t *testing.T) {
	for _, phase := range []string{"main", "secret", "init"} {
		phase := phase
		t.Run(phase, func(t *testing.T) {
			t.Parallel()
			launchTest(t, "processes:\n  "+phase+"_processes:\n  - {name: parent, command: sh, arguments: [-c, 'sleep 3 & exit 0']}", 0)
		})
	}
}
