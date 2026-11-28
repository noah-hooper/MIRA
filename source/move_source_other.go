//go:build !windows

package main

import "os"

func moveSourceFile(old, new string) error {
	if err := os.Link(old, new); err != nil {
		return err
	}
	if err := os.Remove(old); err != nil {
		_ = os.Remove(new)
		return err
	}
	return nil
}
func publishDirectory(stage, dest string) error { return os.Rename(stage, dest) }
