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

const usage = `affichaw: notifie dès qu'une note est affichée sur PROGRES.

Usage :
  affichaw              configure au premier lancement, puis surveille
  affichaw run          surveille (sans questions, pour un service)
  affichaw once         vérifie une seule fois puis quitte
  affichaw setup        refaire la configuration
  affichaw test         envoyer une notification de test
  affichaw install      lancer en arrière-plan à chaque démarrage (macOS/Linux)
  affichaw uninstall    retirer le service d'arrière-plan
  affichaw reset        tout effacer (config, historique, mot de passe)
  affichaw version

Sans trousseau (serveur, Docker), donne le mot de passe via AFFICHAW_PASSWORD.
`

func main() {
	flag.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	flag.Parse()
	cmd := flag.Arg(0)
	if err := dispatch(cmd); err != nil {
		fmt.Fprintln(os.Stderr, "❌", err)
		os.Exit(exitCode(cmd, err))
	}
}

// exitCode is 1 for errors, except when the background service ("run") stops
// on bad credentials: it then exits 0, because launchd and systemd restart a
// failed service every minute, which would retry the wrong password until
// PROGRES locks the account.
func exitCode(cmd string, err error) int {
	if cmd == "run" && isFatal(err) {
		fmt.Fprintln(os.Stderr, "affichaw s'arrête sans redémarrer : corrige avec « affichaw setup » puis « affichaw install ».")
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
			return errors.New("aucune notification configurée : lance « affichaw setup »")
		}
		msg := watcher.Message([]watcher.Change{{Kind: "exam", Label: "Théorie des graphes", New: "16"}}, cfg.ShowGrades)
		msg.Title = "[TEST] " + msg.Title
		if err := n.Send(msg); err != nil {
			return err
		}
		fmt.Println("✅ Notification de test envoyée.")
		return nil
	case "install":
		if _, err := mustConfig(); err != nil {
			return err
		}
		logFile, err := service.Install()
		if err != nil {
			return err
		}
		fmt.Println("✅ affichaw tourne maintenant en arrière-plan et redémarrera avec ta session.")
		fmt.Println("   Journal :", logFile)
		return nil
	case "uninstall":
		if err := service.Uninstall(); err != nil {
			return err
		}
		fmt.Println("✅ Service retiré.")
		return nil
	case "reset":
		cfg, _, _ := store.LoadConfig()
		_ = service.Uninstall()
		if err := store.Reset(cfg.Matricule); err != nil {
			return err
		}
		fmt.Println("✅ Tout a été effacé.")
		return nil
	case "version":
		fmt.Println("affichaw", version)
		return nil
	case "help", "-h", "--help":
		fmt.Print(usage)
		return nil
	}
	return fmt.Errorf("commande inconnue %q\n\n%s", cmd, usage)
}

func mustConfig() (store.Config, error) {
	cfg, ok, err := store.LoadConfig()
	if err != nil {
		return cfg, err
	}
	if !ok {
		return cfg, errors.New("pas encore configuré : lance « affichaw » d'abord")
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
			return errors.New("pas encore configuré : lance « affichaw » dans un terminal")
		}
		if cfg, password, err = setup.Run(); err != nil {
			return err
		}
	}
	if password == "" {
		password, err = store.LoadPassword(cfg.Matricule)
		if err != nil {
			if !interactive {
				return errors.New("mot de passe introuvable (trousseau vide) : relance « affichaw setup » ou définis AFFICHAW_PASSWORD")
			}
			if password, err = setup.AskPassword("Mot de passe PROGRES pour " + cfg.Matricule); err != nil {
				return err
			}
		}
	}
	if cfg.IntervalMinutes < 5 {
		cfg.IntervalMinutes = 5
	}

	notifiers := setup.Notifiers(cfg)
	if len(notifiers) == 0 {
		fmt.Println("⚠️  Aucune notification configurée : les nouvelles notes s'afficheront seulement ici.")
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
			fmt.Println("Rien de nouveau.")
		}
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	w.Log.Printf("👀 affichaw surveille PROGRES pour %s toutes les ~%d min (%s). Ctrl+C pour arrêter.",
		cfg.Matricule, cfg.IntervalMinutes, names(notifiers))
	return w.Run(ctx)
}

func names(m notify.Multi) string {
	if len(m) == 0 {
		return "terminal seulement"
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
