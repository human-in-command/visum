// No flock on Windows: a collection pass takes no lock.

//go:build windows

package main

import "os"

func holdUpdateLock(argv []string) *os.File { return nil }

func releaseUpdateLock(held *os.File) {}
