package systemd

import (
	"context"
	"os/exec"
	"strings"
	"time"

	"go.uber.org/zap"
)

// actionTimeout bounds one systemctl call, so a manager that does not answer
// cannot hang kd.
const actionTimeout = 10 * time.Second

func systemdAction(unit string, subcommand string, isUser bool) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
	defer cancel()
	var cmd *exec.Cmd
	if isUser {
		cmd = exec.CommandContext(ctx, "systemctl", subcommand, "--user", unit)
	} else {
		cmd = exec.CommandContext(ctx, "systemctl", subcommand, unit)
	}
	output, err := cmd.CombinedOutput()
	outputStr := strings.Trim(string(output), "\n")
	zap.S().Infof("Executed: `%s` Result: `%s` Error: %v", cmd, outputStr, err)
	return outputStr, err
}

func ServiceIsActive(unit string, isUser bool) (bool, error) {
	out, err := systemdAction(unit, "is-active", isUser)
	if out == "active" || out == "inactive" {
		err = nil
	}
	return out == "active", err
}

// ServiceIsEnabled reports whether the unit is enabled, that is, whether its
// owner asked systemd to start it. A missing systemctl, a missing unit or any
// other state counts as not enabled.
func ServiceIsEnabled(unit string, isUser bool) bool {
	out, _ := systemdAction(unit, "is-enabled", isUser)
	return out == "enabled" || out == "enabled-runtime"
}

func StartService(unit string, isUser bool) (string, error) {
	return systemdAction(unit, "start", isUser)
}

func StopService(unit string, isUser bool) (string, error) {
	return systemdAction(unit, "stop", isUser)
}

func RestartService(unit string, isUser bool) (string, error) {
	return systemdAction(unit, "restart", isUser)
}
