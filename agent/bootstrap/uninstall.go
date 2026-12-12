package bootstrap

import (
	"context"
	"fmt"
	"os"
	"os/exec"
)

// UninstallScriptPath and AgentUninstallScriptPath are the uninstallers
// K3s's installer writes for a server and for a worker (agent) --
// official, not something this package constructs itself.
const (
	UninstallScriptPath      = "/usr/local/bin/k3s-uninstall.sh"
	AgentUninstallScriptPath = "/usr/local/bin/k3s-agent-uninstall.sh"
)

// Uninstall runs the official uninstall script k3s's installer
// generates. Returns a clear error if the script doesn't exist rather
// than a confusing exec failure -- the most likely cause is k3s was
// never installed (or was installed as an agent joining another
// cluster, not a server, which generates a differently-named script).
func Uninstall(ctx context.Context) error {
	if _, err := os.Stat(UninstallScriptPath); err != nil {
		return fmt.Errorf("bootstrap: uninstall script not found at %s (was k3s ever installed as a server here?): %w", UninstallScriptPath, err)
	}
	cmd := exec.CommandContext(ctx, UninstallScriptPath)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("bootstrap: run uninstall script: %w", err)
	}
	return nil
}
