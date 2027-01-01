// Command affichaw watches PROGRES (WebEtu) and sends a notification as soon
// as a teacher publishes a grade.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/ademboukabes/affichaw/internal/notify"
	"github.com/ademboukabes/affichaw/internal/progres"
	"github.com/ademboukabes/affichaw/internal/service"
	"github.com/ademboukabes/affichaw/internal/setup"
	"github.com/ademboukabes/affichaw/internal/store"
	"github.com/ademboukabes/affichaw/internal/watcher"
	"golang.org/x/term"
)

var version = "dev"

const usage = `affichaw: get notified as soon as a grade is published on PROGRES.

Usage:
  affichaw              set up on first run, then watch
  affichaw run          watch without asking anything (for a service)
  affichaw once         check once and exit
  affichaw status       show whether affichaw is running and its last check
  affichaw setup        redo the setup
  affichaw test         send a test notification
  affichaw install      run in the background at every login (macOS/Linux)
  affichaw uninstall    remove the background service
  affichaw reset        delete everything (config, history, password)
  affichaw version

Without a keychain (server, Docker), pass the password in AFFICHAW_PASSWORD.
`

func main() {
	flag.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	flag.Parse()
	cmd := flag.Arg(0)
	if err := dispatch(cmd); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(exitCode(cmd, err))
	}
}

// exitCode is 1 for errors, except when the background service ("run") stops
// on bad credentials: it then exits 0, because launchd and systemd restart a
// failed service every minute, which would retry the wrong password until
// PROGRES locks the account.
func exitCode(cmd string, err error) int {
	if cmd == "run" && isFatal(err) {
		fmt.Fprintln(os.Stderr, "affichaw stopped and will not restart: fix it with 'affichaw setup', then 'affichaw install'.")
		return 0
	}
	return 1
}

// isFatal reports errors that retrying cannot fix.
func isFatal(err error) bool {
	return errors.Is(err, progres.ErrBadCredentials) || errors.Is(err, progres.ErrMFA)
}

func dispatch(cmd string) error {
	switch cmd {
	case "", "run", "once":
		return watch(cmd)
	case "status":
		return status(os.Stdout)
	case "setup":
		_, _, err := setup.Run()
		return err
	case "test":
		cfg, err := mustConfig()
		if err != nil {
			return err
		}
		n := setup.Notifiers(cfg)
		if len(n) == 0 {
			return errors.New("no notification channel configured: run 'affichaw setup'")
		}
		msg := watcher.Message([]watcher.Change{{Kind: "exam", Label: "Graph Theory", New: "16"}}, cfg.ShowGrades)
		msg.Title = "[TEST] " + msg.Title
		if err := n.Send(msg); err != nil {
			return err
		}
		fmt.Println("Test notification sent.")
		return nil
	case "install":
		if _, err := mustConfig(); err != nil {
			return err
		}
		logFile, err := service.Install()
		if err != nil {
			return err
		}
		fmt.Println("affichaw now runs in the background and starts again at every login.")
		fmt.Println("Log:", logFile)
		return nil
	case "uninstall":
		if err := service.Uninstall(); err != nil {
			return err
		}
		fmt.Println("Service removed.")
		return nil
	case "reset":
		cfg, _, _ := store.LoadConfig()
		_ = service.Uninstall()
		if err := store.Reset(cfg.StudentID); err != nil {
			return err
		}
		fmt.Println("Everything was deleted.")
		return nil
	case "version":
		fmt.Println("affichaw", version)
		return nil
	case "help", "-h", "--help":
		fmt.Print(usage)
		return nil
	}
	return fmt.Errorf("unknown command %q\n\n%s", cmd, usage)
}

func mustConfig() (store.Config, error) {
	cfg, ok, err := store.LoadConfig()
	if err != nil {
		return cfg, err
	}
	if !ok {
		return cfg, errors.New("not set up yet: run 'affichaw' first")
	}
	return cfg, nil
}

func watch(cmd string) error {
	interactive := term.IsTerminal(int(os.Stdin.Fd()))
	cfg, ok, err := store.LoadConfig()
	if err != nil {
		return err
	}
	var password string
	if !ok {
		if !interactive || cmd == "run" {
			return errors.New("not set up yet: run 'affichaw' in a terminal")
		}
		if cfg, password, err = setup.Run(); err != nil {
			return err
		}
	}
	if password == "" {
		password, err = store.LoadPassword(cfg.StudentID)
		if err != nil {
			if !interactive {
				return errors.New("password not found in the keychain: run 'affichaw setup' again or set AFFICHAW_PASSWORD")
			}
			if password, err = setup.AskPassword("PROGRES password for " + cfg.StudentID); err != nil {
				return err
			}
		}
	}
	if cfg.IntervalMinutes < 5 {
		cfg.IntervalMinutes = 5
	}

	notifiers := setup.Notifiers(cfg)
	if len(notifiers) == 0 {
		fmt.Println("warning: no notification channel configured, new grades will only be shown here.")
	}
	w := &watcher.Watcher{
		Cfg:      cfg,
		Password: password,
		Client:   progres.New(),
		Notifier: notifiers,
		Log:      log.New(os.Stdout, "", log.LstdFlags),
	}

	if cmd == "once" {
		changes, err := w.Check()
		if err == nil && len(changes) == 0 {
			fmt.Println("Nothing new.")
		}
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	w.Log.Printf("affichaw is watching PROGRES for %s every ~%d min (%s). Press Ctrl+C to stop.",
		cfg.StudentID, cfg.IntervalMinutes, names(notifiers))
	return w.Run(ctx)
}

func names(m notify.Multi) string {
	if len(m) == 0 {
		return "terminal only"
	}
	s := ""
	for i, n := range m {
		if i > 0 {
			s += " + "
		}
		s += n.Name()
	}
	return s
}
