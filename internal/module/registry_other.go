//go:build !darwin && !linux && !windows

package module

func platform() []Module { return nil }
