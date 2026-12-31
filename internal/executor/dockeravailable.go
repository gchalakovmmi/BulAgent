package executor

import (
	"context"
	"os/exec"
	"time"
)

// dockerAvailable probes for a reachable Docker daemon.
// Tests gate on this so `make test` never requires Docker.
func dockerAvailable() bool {
	if _, err := exec.LookPath("docker"); err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", "info")
	return cmd.Run() == nil
}

// ProbeDocker is exported for main.go auto-detection.
func ProbeDocker() bool { return dockerAvailable() }
