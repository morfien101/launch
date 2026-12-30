//go:build !linux

package main

import "os"

func runInit(chan os.Signal) {}
