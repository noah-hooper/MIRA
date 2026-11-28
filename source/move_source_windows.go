//go:build windows

package main

import (
	"errors"
	"time"

	"golang.org/x/sys/windows"
)

func moveSourceFile(old, new string) error {
	src, err := windows.UTF16PtrFromString(old)
	if err != nil {
		return err
	}
	dst, err := windows.UTF16PtrFromString(new)
	if err != nil {
		return err
	}
	return windows.MoveFile(src, dst)
}

// Publish a completed folder without replacing a destination created by another window.
func publishDirectory(stage, dest string) error {
	// A Windows file indexer can briefly hold a newly written child without delete sharing.
	deadline := time.Now().Add(3 * time.Second)
	for delay := 25 * time.Millisecond; ; delay = min(2*delay, 250*time.Millisecond) {
		err := moveSourceFile(stage, dest)
		busy := errors.Is(err, windows.ERROR_SHARING_VIOLATION) ||
			errors.Is(err, windows.ERROR_LOCK_VIOLATION) ||
			errors.Is(err, windows.ERROR_ACCESS_DENIED)
		if !busy || time.Now().After(deadline) {
			return err
		}
		time.Sleep(delay)
	}
}
