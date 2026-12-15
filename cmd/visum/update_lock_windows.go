// The update lock under Windows: there is no flock there, so a collection pass takes nothing, exactly
// as the Python implementation does.

//go:build windows

package main

import "os"

// holdUpdateLock takes nothing under Windows.
func holdUpdateLock(argv []string) *os.File { return nil }

// releaseUpdateLock takes nothing under Windows.
func releaseUpdateLock(held *os.File) {}
