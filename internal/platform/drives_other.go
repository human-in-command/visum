//go:build !windows

package platform

func FixedDrives() []string { return nil }
