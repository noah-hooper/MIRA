//go:build !windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
)

func quietChild(c *exec.Cmd) {}
func systemDownloads() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "linux" {
		if config, err := os.UserConfigDir(); err == nil {
			if data, err := os.ReadFile(filepath.Join(config, "user-dirs.dirs")); err == nil {
				if dir := xdgDownloadPath(string(data), home); dir != "" {
					return dir, nil
				}
			}
		}
	}
	return filepath.Join(home, "Downloads"), nil
}
func showWindow(address string) error {
	opener := "xdg-open"
	if runtime.GOOS == "darwin" {
		opener = "open"
	}
	c := exec.Command(opener, address)
	if err := c.Start(); err != nil {
		return err
	}
	go c.Wait()
	waitForExit()
	return nil
}

func configureBuildCancel(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return os.ErrProcessDone
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}

func terminalShell() (string, []string) {
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/sh"
	}
	return shell, []string{"-i"}
}
