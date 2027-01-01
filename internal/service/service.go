// Package service installs affichaw as a background service that starts at
// login: a launchd agent on macOS, a systemd user unit on Linux.
package service

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/ademboukabes/affichaw/internal/store"
)

const label = "dz.affichaw"

func paths() (unit, logFile string, err error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", "", err
	}
	d, err := store.Dir()
	if err != nil {
		return "", "", err
	}
	logFile = filepath.Join(d, "affichaw.log")
	switch runtime.GOOS {
	case "darwin":
		unit = filepath.Join(home, "Library", "LaunchAgents", label+".plist")
	case "linux":
		unit = filepath.Join(home, ".config", "systemd", "user", "affichaw.service")
	default:
		return "", "", errors.New("automatic install is only available on macOS and Linux. " +
			"On Windows, use Task Scheduler: trigger 'At log on', action 'affichaw.exe run'")
	}
	return unit, logFile, nil
}

// Install writes and starts the service.
func Install() (string, error) {
	unit, logFile, err := paths()
	if err != nil {
		return "", err
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(unit), 0o755); err != nil {
		return "", err
	}

	switch runtime.GOOS {
	case "darwin":
		plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>%s</string>
  <key>ProgramArguments</key><array><string>%s</string><string>run</string></array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>
  <key>ThrottleInterval</key><integer>60</integer>
  <key>StandardOutPath</key><string>%s</string>
  <key>StandardErrorPath</key><string>%s</string>
</dict>
</plist>
`, label, exe, logFile, logFile)
		if err := os.WriteFile(unit, []byte(plist), 0o644); err != nil {
			return "", err
		}
		_ = exec.Command("launchctl", "unload", unit).Run()
		if out, err := exec.Command("launchctl", "load", "-w", unit).CombinedOutput(); err != nil {
			return "", fmt.Errorf("launchctl: %v %s", err, out)
		}
	case "linux":
		svc := fmt.Sprintf(`[Unit]
Description=affichaw - PROGRES grade notifications
After=network-online.target

[Service]
ExecStart=%s run
Restart=on-failure
RestartSec=60
StandardOutput=append:%s
StandardError=append:%s

[Install]
WantedBy=default.target
`, exe, logFile, logFile)
		if err := os.WriteFile(unit, []byte(svc), 0o644); err != nil {
			return "", err
		}
		for _, args := range [][]string{{"daemon-reload"}, {"enable", "--now", "affichaw.service"}} {
			if out, err := exec.Command("systemctl", append([]string{"--user"}, args...)...).CombinedOutput(); err != nil {
				return "", fmt.Errorf("systemctl: %v %s", err, out)
			}
		}
	}
	return logFile, nil
}

// Uninstall stops and removes the service.
func Uninstall() error {
	unit, _, err := paths()
	if err != nil {
		return err
	}
	switch runtime.GOOS {
	case "darwin":
		_ = exec.Command("launchctl", "unload", "-w", unit).Run()
	case "linux":
		_ = exec.Command("systemctl", "--user", "disable", "--now", "affichaw.service").Run()
	}
	if err := os.Remove(unit); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Status describes the background service in a few words, e.g.
// "running (launchd, PID 4242)" or "not installed".
func Status() string {
	unit, _, err := paths()
	if err != nil {
		return "not available on this system"
	}
	if _, err := os.Stat(unit); err != nil {
		return "not installed"
	}
	switch runtime.GOOS {
	case "darwin":
		out, err := exec.Command("launchctl", "list", label).Output()
		if err != nil {
			return "installed, not loaded (run 'affichaw install')"
		}
		if m := pidRe.FindSubmatch(out); m != nil {
			return "running (launchd, PID " + string(m[1]) + ")"
		}
		return "installed, not running"
	case "linux":
		out, _ := exec.Command("systemctl", "--user", "is-active", "affichaw.service").Output()
		switch s := strings.TrimSpace(string(out)); s {
		case "active":
			return "running (systemd)"
		case "":
			return "installed, state unknown"
		default:
			return "installed, " + s
		}
	}
	return "unknown"
}

var pidRe = regexp.MustCompile(`"PID" = (\d+);`)
