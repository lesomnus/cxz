//go:build !linux

package server

func assumeMemoryOwner(string) error { return nil }
