package main

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/Karmenzind/kd/internal/daemon"
	"github.com/Karmenzind/kd/internal/run"
)

// kd --update stops the daemon before it replaces the binary. A daemon that
// was running as the systemd service is started again afterwards, whether the
// replacement succeeded or not; a fake systemctl stands in for systemd.
func TestReplaceBinaryRestartsTheSystemdService(t *testing.T) {
	unit := daemon.SYSTEMD_UNIT_NAME
	isActive, stop, start := "is-active --user "+unit+"\n", "stop --user "+unit+"\n", "start --user "+unit+"\n"
	failed := errors.New("download failed")
	for _, tt := range []struct {
		name       string
		state      string
		startExit  string
		replaceErr error
		want       string
	}{
		{name: "service running, update succeeds", state: "active", startExit: "0", want: isActive + isActive + stop + start},
		{name: "service running, update fails", state: "active", startExit: "0", replaceErr: failed, want: isActive + isActive + stop + start},
		{name: "service running, start fails", state: "active", startExit: "5", want: isActive + isActive + stop + start},
		{name: "service not running", state: "inactive", startExit: "0", want: isActive + isActive},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			calls := filepath.Join(dir, "calls")
			script := `#!/bin/sh
printf '%s\n' "$*" >> "$KD_FAKE_CALLS"
case "$1" in
is-active) echo "$KD_FAKE_STATE" ;;
start) exit "$KD_FAKE_START_EXIT" ;;
esac
`
			if err := os.WriteFile(filepath.Join(dir, "systemctl"), []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("KD_FAKE_CALLS", calls)
			t.Setenv("KD_FAKE_STATE", tt.state)
			t.Setenv("KD_FAKE_START_EXIT", tt.startExit)

			// Nothing listens on this port, so no real daemon can be reached.
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			_, portText, _ := net.SplitHostPort(listener.Addr().String())
			listener.Close()
			port, _ := strconv.Atoi(portText)
			originalPort := run.SERVER_PORT
			run.SERVER_PORT = port
			t.Cleanup(func() { run.SERVER_PORT = originalPort })

			replaced := false
			err = replaceBinary(func() error {
				replaced = true
				return tt.replaceErr
			})
			if !replaced || !errors.Is(err, tt.replaceErr) || (tt.replaceErr == nil && err != nil) {
				t.Fatalf("replaceBinary() = %v, replaced = %v, want the replacement's result %v", err, replaced, tt.replaceErr)
			}
			body, _ := os.ReadFile(calls)
			if string(body) != tt.want {
				t.Fatalf("systemctl calls = %q, want %q", body, tt.want)
			}
		})
	}
}
