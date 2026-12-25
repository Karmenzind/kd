package daemon

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/Karmenzind/kd/internal/model"
)

// listenAsDaemon answers pings on addr like a kd daemon with the given PID.
func listenAsDaemon(t *testing.T, addr string, pid int) {
	t.Helper()
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		t.Errorf("listen as daemon: %v", err)
		return
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			var request model.TCPQuery
			if model.NewProtocolReader(conn).Read(&request) == nil {
				_ = model.WriteProtocolMessage(conn, model.DaemonResponse{Ping: &model.DaemonPing{
					Available: true, PID: pid, Version: "v-test", ProtocolVersion: model.DaemonProtocolVersion,
				}})
			}
			conn.Close()
		}
	}()
	t.Cleanup(func() {
		listener.Close()
		<-done
	})
}

// ownLauncher replaces the launch of a kd process by a stub daemon with PID
// ownPID, and counts the launches.
const (
	ownPID     = 111
	systemdPID = 222
)

func useOwnLauncher(t *testing.T, addr string) *atomic.Int32 {
	t.Helper()
	var launches atomic.Int32
	replaceForTest(t, &launchOwnProcess, daemonLauncher(func() (<-chan error, error) {
		launches.Add(1)
		listenAsDaemon(t, addr, ownPID)
		return nil, nil
	}))
	return &launches
}

func systemctlCalls(t *testing.T, logPath string) string {
	t.Helper()
	body, err := os.ReadFile(logPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return string(body)
}

// When the user enabled the kd-server service, a daemon that has to be
// started is started through systemd; otherwise, and whenever that fails, kd
// starts its own process as before.
func TestStartDaemonThroughSystemd(t *testing.T) {
	isEnabled := "is-enabled --user " + SYSTEMD_UNIT_NAME + "\n"
	start := "start --user " + SYSTEMD_UNIT_NAME + "\n"

	t.Run("enabled: systemctl start", func(t *testing.T) {
		logPath := fakeSystemctl(t, false, "0")
		t.Setenv("KD_T6_SYSTEMCTL_ENABLED", "enabled")
		addr := unusedAddress(t)
		useDaemonPort(t, addr)
		launches := useOwnLauncher(t, addr)
		// The fake systemctl blocks on this FIFO until the "service" is up.
		fifo := filepath.Join(t.TempDir(), "started")
		if err := syscall.Mkfifo(fifo, 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("KD_T6_SYSTEMCTL_STARTED", fifo)
		go func() {
			if _, err := os.ReadFile(fifo); err == nil {
				listenAsDaemon(t, addr, systemdPID)
			}
		}()
		if err := startDaemonProcess(false); err != nil {
			t.Fatalf("startDaemonProcess() = %v", err)
		}
		ping, err := PingDaemon(addr)
		if err != nil || ping.PID != systemdPID || launches.Load() != 0 {
			t.Fatalf("ping = %+v, err = %v, own launches = %d; want the systemd daemon", ping, err, launches.Load())
		}
		if got := systemctlCalls(t, logPath); got != isEnabled+start {
			t.Fatalf("systemctl calls = %q", got)
		}
	})

	t.Run("enabled but start fails: own process", func(t *testing.T) {
		logPath := fakeSystemctl(t, false, "7")
		t.Setenv("KD_T6_SYSTEMCTL_ENABLED", "enabled")
		addr := unusedAddress(t)
		useDaemonPort(t, addr)
		launches := useOwnLauncher(t, addr)
		if err := startDaemonProcess(false); err != nil {
			t.Fatalf("startDaemonProcess() = %v", err)
		}
		if ping, err := PingDaemon(addr); err != nil || ping.PID != ownPID || launches.Load() != 1 {
			t.Fatalf("ping = %+v, err = %v, own launches = %d", ping, err, launches.Load())
		}
		if got := systemctlCalls(t, logPath); got != isEnabled+start {
			t.Fatalf("systemctl calls = %q", got)
		}
	})

	t.Run("enabled, started, never ready: own process", func(t *testing.T) {
		logPath := fakeSystemctl(t, false, "0")
		t.Setenv("KD_T6_SYSTEMCTL_ENABLED", "enabled")
		replaceForTest(t, &daemonStartTimeout, 3*DaemonRetryInterval)
		addr := unusedAddress(t)
		useDaemonPort(t, addr)
		launches := useOwnLauncher(t, addr)
		if err := startDaemonProcess(false); err != nil {
			t.Fatalf("startDaemonProcess() = %v", err)
		}
		if ping, err := PingDaemon(addr); err != nil || ping.PID != ownPID || launches.Load() != 1 {
			t.Fatalf("ping = %+v, err = %v, own launches = %d", ping, err, launches.Load())
		}
		if got := systemctlCalls(t, logPath); got != isEnabled+start {
			t.Fatalf("systemctl calls = %q", got)
		}
	})

	t.Run("not enabled: own process, no start", func(t *testing.T) {
		logPath := fakeSystemctl(t, false, "0")
		addr := unusedAddress(t)
		useDaemonPort(t, addr)
		launches := useOwnLauncher(t, addr)
		if err := startDaemonProcess(false); err != nil {
			t.Fatalf("startDaemonProcess() = %v", err)
		}
		if launches.Load() != 1 {
			t.Fatalf("own launches = %d", launches.Load())
		}
		if got := systemctlCalls(t, logPath); got != isEnabled {
			t.Fatalf("systemctl calls = %q", got)
		}
	})

	t.Run("no systemctl: own process", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		addr := unusedAddress(t)
		useDaemonPort(t, addr)
		launches := useOwnLauncher(t, addr)
		if err := startDaemonProcess(false); err != nil || launches.Load() != 1 {
			t.Fatalf("startDaemonProcess() = %v, own launches = %d", err, launches.Load())
		}
	})

	t.Run("restart of an enabled, stopped service starts it through systemd", func(t *testing.T) {
		logPath := fakeSystemctl(t, false, "0")
		t.Setenv("KD_T6_SYSTEMCTL_ENABLED", "enabled")
		addr := unusedAddress(t)
		useDaemonPort(t, addr)
		launches := useOwnLauncher(t, addr)
		fifo := filepath.Join(t.TempDir(), "started")
		if err := syscall.Mkfifo(fifo, 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("KD_T6_SYSTEMCTL_STARTED", fifo)
		go func() {
			if _, err := os.ReadFile(fifo); err == nil {
				listenAsDaemon(t, addr, systemdPID)
			}
		}()
		if err := RestartDaemonQuiet(); err != nil {
			t.Fatalf("RestartDaemonQuiet() = %v", err)
		}
		isActive := "is-active --user " + SYSTEMD_UNIT_NAME + "\n"
		if got := systemctlCalls(t, logPath); got != isActive+isActive+isEnabled+start || launches.Load() != 0 {
			t.Fatalf("systemctl calls = %q, own launches = %d", got, launches.Load())
		}
	})
}

// A lookup that finds no daemon hands the start to `kd --daemon` and does not
// call systemctl itself: asking systemd takes longer than a lookup answered
// from the cache, which would exit before the daemon was started.
func TestEnsureReadyStartsThroughTheHelper(t *testing.T) {
	t.Run("helper brings the daemon up", func(t *testing.T) {
		logPath := fakeSystemctl(t, false, "0")
		t.Setenv("KD_T6_SYSTEMCTL_ENABLED", "enabled")
		addr := unusedAddress(t)
		useDaemonPort(t, addr)
		own := useOwnLauncher(t, addr)
		var helpers atomic.Int32
		replaceForTest(t, &launchStartHelper, daemonLauncher(func() (<-chan error, error) {
			helpers.Add(1)
			exited := make(chan error, 1)
			listenAsDaemon(t, addr, systemdPID)
			close(exited) // the helper exits with status 0 once the daemon is up
			return exited, nil
		}))
		starting := false
		if err := EnsureReady(func() { starting = true }); err != nil {
			t.Fatalf("EnsureReady() = %v", err)
		}
		if helpers.Load() != 1 || own.Load() != 0 || !starting {
			t.Fatalf("helper launches = %d, own launches = %d, starting reported = %v", helpers.Load(), own.Load(), starting)
		}
		if got := systemctlCalls(t, logPath); got != "" {
			t.Fatalf("the lookup itself called systemctl: %q", got)
		}
	})

	t.Run("helper fails: the error comes at once, not after the timeout", func(t *testing.T) {
		fakeSystemctl(t, false, "0")
		replaceForTest(t, &daemonStartTimeout, time.Hour)
		useDaemonPort(t, unusedAddress(t))
		replaceForTest(t, &launchStartHelper, daemonLauncher(func() (<-chan error, error) {
			exited := make(chan error, 1)
			exited <- errors.New("exit status 1")
			close(exited)
			return exited, nil
		}))
		done := make(chan error, 1)
		go func() { done <- EnsureReady() }()
		select {
		case err := <-done:
			if !errors.Is(err, ErrDaemonInit) {
				t.Fatalf("EnsureReady() = %v, want ErrDaemonInit", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("EnsureReady() kept waiting after the helper failed")
		}
	})

	t.Run("helper cannot be started", func(t *testing.T) {
		fakeSystemctl(t, false, "0")
		useDaemonPort(t, unusedAddress(t))
		replaceForTest(t, &launchStartHelper, daemonLauncher(func() (<-chan error, error) {
			return nil, errors.New("no such file")
		}))
		if err := EnsureReady(); !errors.Is(err, ErrDaemonInit) {
			t.Fatalf("EnsureReady() = %v, want ErrDaemonInit", err)
		}
	})

	t.Run("port held by another program: no helper", func(t *testing.T) {
		fakeSystemctl(t, false, "0")
		addr, stop := startProtocolStub(t, func(conn net.Conn) { _, _ = conn.Write([]byte("other\n")) })
		defer stop()
		useDaemonPort(t, addr)
		var helpers atomic.Int32
		replaceForTest(t, &launchStartHelper, daemonLauncher(func() (<-chan error, error) {
			helpers.Add(1)
			return nil, nil
		}))
		if err := EnsureReady(); !errors.Is(err, ErrPortOccupied) || helpers.Load() != 0 {
			t.Fatalf("EnsureReady() = %v, helper launches = %d", err, helpers.Load())
		}
	})
}

// A query that finds the daemon running must not pay for a systemctl call.
func TestEnsureReadyWithRunningDaemonSkipsSystemctl(t *testing.T) {
	logPath := fakeSystemctl(t, true, "0")
	t.Setenv("KD_T6_SYSTEMCTL_ENABLED", "enabled")
	addr := unusedAddress(t)
	useDaemonPort(t, addr)
	listenAsDaemon(t, addr, systemdPID)
	launches := useOwnLauncher(t, addr)
	if err := EnsureReady(); err != nil {
		t.Fatalf("EnsureReady() = %v", err)
	}
	if got := systemctlCalls(t, logPath); got != "" || launches.Load() != 0 {
		t.Fatalf("systemctl calls = %q, own launches = %d; want none", got, launches.Load())
	}
}
