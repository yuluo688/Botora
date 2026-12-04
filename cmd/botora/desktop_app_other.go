//go:build !darwin || !cgo

package main

func runDesktopApp() bool { return false }
