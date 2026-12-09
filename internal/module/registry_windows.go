//go:build windows

package module

func platform() []Module { return []Module{Windows()} }
