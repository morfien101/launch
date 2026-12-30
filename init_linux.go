package main

import (
	"errors"
	"log"
	"os"
	"os/signal"
	"syscall"
)

// Keep wait4(-1) out of the supervisor: it would steal children from
// exec.Cmd.Wait. Only the namespace init adopts and reaps orphans. Its one
// direct worker runs the same binary with a non-1 PID, so it cannot recurse.
func runInit(signals chan os.Signal) {
	if os.Getpid() != 1 {
		return
	}
	deaths := make(chan os.Signal, 1)
	signal.Notify(deaths, syscall.SIGCHLD)
	worker, err := os.StartProcess("/proc/self/exe", os.Args, &os.ProcAttr{Files: []*os.File{os.Stdin, os.Stdout, os.Stderr}})
	if err != nil {
		log.Fatal(err)
	}
	for {
		select {
		case sig := <-signals:
			if err := worker.Signal(sig); err != nil && !errors.Is(err, os.ErrProcessDone) {
				log.Printf("Forwarding %v: %v", sig, err)
			}
		case <-deaths:
			// A single SIGCHLD can cover several exits.
			for {
				var status syscall.WaitStatus
				pid, err := syscall.Wait4(-1, &status, syscall.WNOHANG, nil)
				if err == syscall.EINTR {
					continue
				}
				if err != nil {
					log.Fatal(err)
				}
				if pid == 0 {
					break
				}
				if pid == worker.Pid {
					if status.Signaled() {
						os.Exit(128 + int(status.Signal()))
					}
					os.Exit(status.ExitStatus())
				}
			}
		}
	}
}
