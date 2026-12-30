# Launch

A lightweight process manager designed to run as PID 1 in Docker containers.

Launch lets you run multiple processes in a single container with centralized logging, ordered startup hooks, and graceful signal propagation.

## Features

- Run **multiple processes** in one container.
- **Secret collection** runs first and injects output as environment variables for all later processes.
- **Init processes** run sequentially after secrets — any failure aborts startup.
- **Main processes** run in parallel; if one exits, Launch sends SIGTERM to all remaining ones and waits for shutdown.
- Ship logs to **console, file, syslog, or /dev/null** independently per process.
- **Templated YAML config** — inject environment variables and use built-in helper functions.

## How it works

```
Startup sequence:
  1. Read and render config file (first pass — container env vars available)
  2. Run secret processes → capture stdout JSON and inject as env vars
  3. Re-render config file (second pass — secret env vars now available)
  4. Run init processes sequentially — any non-zero exit aborts startup
  5. Start main processes in parallel
  6. Wait — when any main process exits, send SIGTERM to all others and shut down
```

## Processes

Launch supports three types of processes, each with a distinct role.

### Secret processes

Run before anything else. They collect credentials or other secrets and expose them as environment variables. Because full logging is not yet available at this stage, output goes to the console.

### Init processes

Run sequentially after secrets. Use these for setup tasks — running migrations, fetching config, preparing the filesystem. All init processes must succeed before main processes start.

### Main processes

The long-running processes in your container. They start in parallel and are expected to run for the lifetime of the container. If any one of them exits, Launch sends SIGTERM to all the others.

## Shutdown and output contracts

- The first main result determines the container status. A failed start, signal death or supervision error returns 1; an ordinary exit passes through its code. Siblings stopped during shutdown cannot overwrite that result. Init or secret failures return 1. Cancellation before a delayed process starts counts as a failed start if it is the first result. With no main processes, successful initialization returns 0.
- SIGTERM and SIGINT cancel startup delays and request shutdown. The child gets its configured grace period before forced termination. On Linux and macOS signals target the child's process group; a process that creates a separate session can escape that group. SIGHUP is a best-effort reload notification, not a shutdown request.
- On Linux as PID 1, Launch uses a small reaper and runs the supervisor in a second copy of itself via `/proc/self/exe` (requires procfs). This separates adopted descendants from direct children managed with `exec.Cmd.Wait`.
- Partial lines are buffered until newline or EOF. A line reaching 1 MiB is emitted as a separate record to bound memory. `combine_output: true` merges stderr into stdout. Output readers have a two-second grace period for inherited descriptors after a child exits.
- Debug config output is limited to counts. Treat the configuration and all processes as trusted: collected variables are inherited, and applications can still log their own secrets.

## Configuration

The configuration is driven by a YAML file. Run the following to generate an annotated example:

```bash
./launch -example-config
```

Full documentation:

- [Configuration reference](./READMEs/ConfigurationFile.md) — all sections and options
- [Logging engines](./READMEs/Logging.md) — console, file, syslog, `/dev/null`
- [Secrets](./READMEs/Secrets.md) — how secret collection works

## Contributing

This project is still in active development. There is a simple build script for integration testing.

```bash
# Run tests only
./build_and_test.sh

# Rebuild the binary and run tests
./build_and_test.sh gobuild
```
