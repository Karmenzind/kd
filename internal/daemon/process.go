package daemon

import (
	"errors"
	"fmt"
	"net"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/Karmenzind/kd/internal/model"
	"github.com/Karmenzind/kd/pkg"
	d "github.com/Karmenzind/kd/pkg/decorate"
	"github.com/Karmenzind/kd/pkg/systemd"

	"github.com/shirou/gopsutil/v4/process"
	"go.uber.org/zap"
)

var SYSTEMD_UNIT_NAME = "kd-server"

func processNameMatched(n string) bool {
	return n == "kd" || (runtime.GOOS == "windows" && n == "kd.exe")
}

func FindServerProcess() (*process.Process, error) {
	processes, err := process.Processes()
	if err != nil {
		return nil, err
	}
	for _, p := range processes {
		// XXX err
		n, _ := p.Name()
		di, err := GetDaemonInfo()
		if err == nil && p.Pid == int32(di.PID) {
			zap.S().Debugf("Got daemon process %v via daemon info", di.PID)
			cmdslice, _ := p.CmdlineSlice()
			if len(cmdslice) > 1 && cmdslice[1] == "--server" {
				return p, nil
			}
		}

		if processNameMatched(n) {
			cmd, _ := p.Cmdline()
			zap.S().Debugf("Found process kd with PID: %v CMD: %s", p.Pid, cmd)
			// user, _ := p.Username()
			// zap.S().Debugf("Found process kd with PID: %v CMD: %s User: %s", p.Pid, cmd, user)
			// cmdSlice, _ := p.CmdlineSlice()
			// zap.S().Debugf("Found process kd with CMD slice: %s", cmdSlice)
			if strings.Contains(cmd, " --server") {
				zap.S().Debugf("Found deamon process %+v Cmd: `%s`", p, cmd)
				return p, nil
			}
		}
	}
	return nil, nil
}

func StartDaemonProcess() error {
	return startDaemonProcess(true)
}

func startDaemonProcess(announce bool) error {
	viaSystemd := false
	ping, err := startDaemon(DefaultAddress(), daemonStartTimeout, func() (<-chan error, error) {
		// Decided only now, when nothing answers on the port: a query that
		// finds the daemon running never calls systemctl.
		if systemdServiceEnabled() {
			if err := StartSystemdService(); err == nil {
				viaSystemd = true
				return nil, nil
			}
		}
		return launchOwnProcess()
	})
	if viaSystemd && errors.Is(err, ErrDaemonStartTimeout) {
		// systemd accepted the start but no daemon came up (for example the
		// unit points at a kd that is not there): start one ourselves.
		zap.S().Warnf("Daemon did not become ready through systemd (%s); starting it directly", err)
		ping, err = startDaemon(DefaultAddress(), daemonStartTimeout, launchOwnProcess)
	}
	if err != nil {
		return err
	}
	zap.S().Info("Started or reused daemon process")
	if announce {
		d.EchoOkay("守护进程已就绪，PID：%d", ping.PID)
	}
	return nil
}

// startDaemonForQuery starts the daemon for a lookup that found none.
//
// On Linux the start may go through systemd, and asking systemctl takes
// longer than a lookup answered from the local cache: done in this process,
// such a lookup would exit before the daemon was started. So the lookup only
// spawns `kd --daemon`, which outlives it and does the work (StartDaemonProcess),
// and waits for the daemon when it turns out to need it.
func startDaemonForQuery() error {
	if runtime.GOOS != "linux" {
		return startDaemonProcess(false)
	}
	addr := DefaultAddress()
	if _, err := PingDaemon(addr); err == nil {
		return nil
	} else if !errors.Is(err, ErrDaemonNotRunning) {
		if errors.Is(err, ErrNotKDDaemon) || errors.Is(err, ErrDaemonNoResponse) {
			return errors.Join(ErrPortOccupied, err)
		}
		return err
	}
	exited, err := launchStartHelper()
	if err != nil {
		return errors.Join(ErrDaemonInit, err)
	}
	// The helper waits for the daemon itself, and a second time when it
	// falls back from systemd to its own process.
	timer := time.NewTimer(2*daemonStartTimeout + time.Second)
	defer timer.Stop()
	ticker := time.NewTicker(DaemonRetryInterval)
	defer ticker.Stop()
	for {
		_, pingErr := PingDaemon(addr)
		if pingErr == nil {
			return nil
		}
		if errors.Is(pingErr, ErrNotKDDaemon) || errors.Is(pingErr, ErrProtocolIncompatible) {
			return errors.Join(ErrPortOccupied, pingErr)
		}
		select {
		case helperErr, ok := <-exited:
			exited = nil
			if ok && helperErr != nil {
				// The helper gave up: no need to wait for the timeout.
				if _, err := PingDaemon(addr); err == nil {
					return nil
				}
				return errors.Join(ErrDaemonInit, fmt.Errorf("kd --daemon: %w", helperErr), pingErr)
			}
		case <-ticker.C:
		case <-timer.C:
			return errors.Join(ErrDaemonStartTimeout, pingErr)
		}
	}
}

// launchStartHelper runs `kd --daemon` detached from this process's output.
// Tests replace it.
var launchStartHelper daemonLauncher = func() (<-chan error, error) {
	kdpath, err := pkg.GetExecutablePath()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(kdpath, "--daemon")
	if err = cmd.Start(); err != nil {
		zap.S().Errorf("Failed to run kd --daemon: %s", err)
		return nil, err
	}
	exited := make(chan error, 1)
	go func() {
		exited <- cmd.Wait()
		close(exited)
	}()
	return exited, nil
}

type daemonLauncher func() (<-chan error, error)

// Tests replace these to start a stub instead of a kd process and to keep
// the timeout short.
var (
	launchOwnProcess   daemonLauncher = launchDaemonProcess
	daemonStartTimeout                = DaemonStartTimeout
)

// systemdServiceEnabled reports whether the user enabled the kd-server user
// service, in which case the daemon is started through systemd so that it
// stays under its management. Always false outside Linux.
func systemdServiceEnabled() bool {
	return runtime.GOOS == "linux" && systemd.ServiceIsEnabled(SYSTEMD_UNIT_NAME, true)
}

// SystemdServiceActive reports whether the daemon is running as the kd-server
// user service. Always false outside Linux.
func SystemdServiceActive() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	active, _ := systemd.ServiceIsActive(SYSTEMD_UNIT_NAME, true)
	return active
}

// StartSystemdService starts the kd-server user service.
func StartSystemdService() error {
	out, err := systemd.StartService(SYSTEMD_UNIT_NAME, true)
	if err != nil {
		return fmt.Errorf("systemctl start --user %s: %w: %s", SYSTEMD_UNIT_NAME, err, out)
	}
	return nil
}

func launchDaemonProcess() (<-chan error, error) {
	kdpath, err := pkg.GetExecutablePath()
	if err != nil {
		zap.S().Errorf("Failed to get current file path: %s", err)
		return nil, err
	}
	zap.S().Debugf("Got executable path %s", kdpath)

	cmd := exec.Command(kdpath, "--server")
	if err = cmd.Start(); err != nil {
		zap.S().Errorf("Failed to start daemon with system command: %s", err)
		return nil, err
	}
	exited := make(chan error, 1)
	go func() {
		exited <- cmd.Wait()
		close(exited)
	}()
	return exited, nil
}

func startDaemon(addr string, timeout time.Duration, launch daemonLauncher) (*model.DaemonPing, error) {
	ping, err := PingDaemon(addr)
	if err == nil {
		return ping, nil
	}
	if !errors.Is(err, ErrDaemonNotRunning) {
		if errors.Is(err, ErrNotKDDaemon) || errors.Is(err, ErrDaemonNoResponse) {
			return nil, errors.Join(ErrPortOccupied, err)
		}
		return nil, err
	}
	exited, err := launch()
	if err != nil {
		return nil, errors.Join(ErrDaemonInit, err)
	}
	return WaitDaemonReady(addr, timeout, exited)
}

func WaitDaemonReady(addr string, timeout time.Duration, exited <-chan error) (*model.DaemonPing, error) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	ticker := time.NewTicker(DaemonRetryInterval)
	defer ticker.Stop()
	var lastErr error
	var exitErr error
	var processExited bool
	for {
		ping, err := PingDaemon(addr)
		if err == nil {
			return ping, nil
		}
		lastErr = err
		if errors.Is(err, ErrNotKDDaemon) || errors.Is(err, ErrProtocolIncompatible) {
			return nil, errors.Join(ErrPortOccupied, err)
		}
		select {
		case err, ok := <-exited:
			processExited = true
			if ok {
				exitErr = err
			}
			exited = nil
		default:
		}
		select {
		case <-ticker.C:
		case <-timer.C:
			err := errors.Join(ErrDaemonStartTimeout, lastErr)
			if exitErr != nil {
				err = errors.Join(err, fmt.Errorf("daemon process exited: %w", exitErr))
			} else if processExited {
				err = errors.Join(err, errors.New("daemon process exited before becoming ready"))
			}
			return nil, err
		}
	}
}

func KillDaemonIfRunning() error {
	return killDaemonIfRunning(true)
}

func killDaemonIfRunning(announce bool) error {
	if runtime.GOOS == "linux" {
		if yes, _ := systemd.ServiceIsActive(SYSTEMD_UNIT_NAME, true); yes {
			if announce {
				d.EchoWarn("检测到daemon作为systemd unit运行，将使用systemctl停止")
			}
			_, err := systemd.StopService(SYSTEMD_UNIT_NAME, true)
			if err == nil && announce {
				d.EchoOkay("已经通过systemd停止kd-server服务")
			}
			return err
		}
	}
	ping, err := PingDaemon(DefaultAddress())
	if errors.Is(err, ErrDaemonNotRunning) {
		if announce {
			d.EchoOkay("未发现守护进程，无需停止")
		}
		return nil
	}
	if err != nil {
		return err
	}
	if err := requestShutdown(DefaultAddress()); err != nil {
		return err
	}
	deadline := time.Now().Add(DaemonStartTimeout)
	for time.Now().Before(deadline) {
		if _, err := PingDaemon(DefaultAddress()); errors.Is(err, ErrDaemonNotRunning) {
			zap.S().Info("Stopped daemon process")
			if announce {
				d.EchoOkay("守护进程已经停止")
			}
			return nil
		}
		time.Sleep(DaemonRetryInterval)
	}
	return fmt.Errorf("停止守护进程 PID %d 超时", ping.PID)
}

func requestShutdown(addr string) error {
	conn, err := net.DialTimeout("tcp", addr, PingTimeout)
	if err != nil {
		return fmt.Errorf("connect daemon for shutdown: %w", err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(ConnectionTimeout)); err != nil {
		return err
	}
	request := model.TCPQuery{Action: "shutdown", ProtocolVersion: model.DaemonProtocolVersion}
	if err := model.WriteProtocolMessage(conn, request); err != nil {
		return fmt.Errorf("send daemon shutdown request: %w", err)
	}
	var response model.DaemonResponse
	if err := model.NewProtocolReader(conn).Read(&response); err != nil {
		return fmt.Errorf("read daemon shutdown response: %w", err)
	}
	if response.Error != "" {
		return errors.New(response.Error)
	}
	return nil
}

func RestartDaemon() error {
	return restartDaemon(true)
}

func RestartDaemonQuiet() error {
	return restartDaemon(false)
}

func restartDaemon(announce bool) error {
	var err error
	if runtime.GOOS == "linux" {
		if yes, _ := systemd.ServiceIsActive(SYSTEMD_UNIT_NAME, true); yes {
			zap.S().Debugf("Found systemd unit: %s", SYSTEMD_UNIT_NAME)
			if announce {
				d.EchoWarn("检测到daemon存在相应systemd unit，将使用systemctl重启")
			}
			_, err = systemd.RestartService(SYSTEMD_UNIT_NAME, true)
			if err == nil && announce {
				d.EchoOkay("已经通过systemctl重启daemon服务")
			}
			return err
		}
	}
	err = killDaemonIfRunning(announce)
	if err == nil {
		err = startDaemonProcess(announce)
	}
	return err
}
