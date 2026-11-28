package main

import (
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestReferenceWindowHandoff(t *testing.T) {
	if outcome := os.Getenv("MIRA_TEST_REFERENCE_CHILD"); outcome != "" {
		switch outcome {
		case "visible":
			_, _ = os.Stdout.WriteString(referenceReady)
			time.Sleep(time.Minute)
		case "silent":
			time.Sleep(time.Minute)
		}
		os.Exit(0)
	}
	for _, outcome := range []string{"visible", "exited", "silent"} {
		t.Run(outcome, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestReferenceWindowHandoff$")
			cmd.Env = append(os.Environ(), "MIRA_TEST_REFERENCE_CHILD="+outcome)
			timeout := 5 * time.Second
			if outcome == "silent" {
				timeout = 100 * time.Millisecond
			}
			err := startReferenceWindow(cmd, timeout)
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			if (err == nil) != (outcome == "visible") {
				t.Fatalf("window %s, got %v", outcome, err)
			}
		})
	}
}
