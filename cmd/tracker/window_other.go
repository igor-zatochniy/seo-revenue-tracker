//go:build !windows

package main

import "errors"

var errNoWindow = errors.New("the program has a window of its own only on Windows")

func openWindow(bool) error { return errNoWindow }

func closeWindows() error { return errNoWindow }

func shown(error) bool { return false }

func useTerminal() {}
