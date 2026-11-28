//go:build windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
	"unsafe"

	webview "github.com/jchv/go-webview2"
	"github.com/jchv/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

func quietChild(c *exec.Cmd) {
	if c.SysProcAttr == nil {
		c.SysProcAttr = &syscall.SysProcAttr{}
	}
	c.SysProcAttr.HideWindow = true
	c.SysProcAttr.CreationFlags |= windows.CREATE_NO_WINDOW
}
func systemDownloads() (string, error) {
	return windows.KnownFolderPath(windows.FOLDERID_Downloads, 0)
}
func showWindow(address string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if v, err := webviewloader.GetInstalledVersion(); err != nil || v == "" {
		return fmt.Errorf("WebView2 is unavailable")
	}
	options := webview.WindowOptions{Title: "MIЯA", IconId: 1, Width: 1250, Height: 820, Center: true}
	reference := referenceAddress(address)
	if reference {
		options.Title, options.Width, options.Height = "Lean reference · MIЯA", 1000, 720
	}
	w := webview.NewWithOptions(webview.WebViewOptions{AutoFocus: true, WindowOptions: options})
	if w == nil {
		return fmt.Errorf("Microsoft Edge WebView2 could not open the window")
	}
	defer w.Destroy()
	w.SetSize(760, 560, webview.HintMin)
	w.Navigate(address)
	if reference {
		if !windows.IsWindowVisible(windows.HWND(uintptr(w.Window()))) {
			return fmt.Errorf("The Lean reference window is hidden")
		}
		_, _ = os.Stdout.WriteString(referenceReady)
	}
	w.Run()
	return nil
}

// Start the worker inside a kill-on-close job before it can spawn Lean, Lake or Git.
// Only the worker holds the job handle. Killing the worker also stops its descendants.
func configureBuildCancel(cmd *exec.Cmd) {
	self, err := os.Executable()
	if err != nil {
		cmd.Err = err
		return
	}
	bin, err := filepath.Abs(cmd.Path)
	if err != nil {
		cmd.Err = err
		return
	}
	cmd.Args = append([]string{self, "--mira-worker", strconv.Itoa(os.Getpid()), bin}, cmd.Args[1:]...)
	cmd.Path = self
	quietChild(cmd)
}

// Run before flag parsing, including in a Windows test executable re-used as a worker.
func init() {
	if len(os.Args) < 4 || os.Args[1] != "--mira-worker" {
		return
	}
	if err := runWorker(os.Args[2:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		if e, ok := err.(*exec.ExitError); ok {
			os.Exit(e.ExitCode())
		}
		os.Exit(1)
	}
	os.Exit(0)
}
func runWorker(args []string) error {
	pid, e := strconv.ParseUint(args[0], 10, 32)
	if e != nil {
		return e
	}
	parent, e := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if e != nil {
		return e
	}
	defer windows.CloseHandle(parent)
	job, e := windows.CreateJobObject(nil, nil)
	if e != nil {
		return e
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, e = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); e != nil {
		return e
	}
	if e = windows.AssignProcessToJobObject(job, windows.CurrentProcess()); e != nil {
		return e
	}
	// Closing this job handle would terminate the worker itself. Its process owns it until exit.
	go func() {
		if s, _ := windows.WaitForSingleObject(parent, windows.INFINITE); s == windows.WAIT_OBJECT_0 {
			os.Exit(1)
		}
	}()
	child := exec.Command(args[1], args[2:]...)
	child.Stdin = os.Stdin
	child.Stdout = os.Stdout
	child.Stderr = os.Stderr
	// A hidden console gives grandchildren a console to inherit, including Git's helpers.
	child.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NEW_CONSOLE}
	return child.Run()
}

func terminalShell() (string, []string) {
	return "powershell.exe", []string{"-NoLogo", "-NoExit", "-Command", "if ($env:MIRA_TERMINAL_ELAN) { function global:lake { & $env:MIRA_TERMINAL_ELAN run --install $env:MIRA_TERMINAL_PIN lake @args }; function global:lean { & $env:MIRA_TERMINAL_ELAN run --install $env:MIRA_TERMINAL_PIN lean @args } }"}
}
