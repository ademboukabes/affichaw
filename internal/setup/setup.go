// Package setup is the interactive first-run wizard.
package setup

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/skip2/go-qrcode"
	"golang.org/x/term"

	"github.com/ademboukabes/affichaw/internal/notify"
	"github.com/ademboukabes/affichaw/internal/progres"
	"github.com/ademboukabes/affichaw/internal/store"
)

var in = bufio.NewReader(os.Stdin)

func ask(prompt, def string) string {
	if def != "" {
		fmt.Printf("%s [%s] : ", prompt, def)
	} else {
		fmt.Printf("%s : ", prompt)
	}
	line, _ := in.ReadString('\n')
	line = strings.TrimSpace(line)
	if line == "" {
		return def
	}
	return line
}

func yes(prompt string, def bool) bool {
	d := "O/n"
	if !def {
		d = "o/N"
	}
	a := strings.ToLower(ask(prompt+" ("+d+")", ""))
	if a == "" {
		return def
	}
	return strings.HasPrefix(a, "o") || strings.HasPrefix(a, "y")
}

// AskPassword reads a password without echoing it.
func AskPassword(prompt string) (string, error) {
	fmt.Print(prompt + " : ")
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		line, err := in.ReadString('\n')
		return strings.TrimSpace(line), err
	}
	b, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Println()
	return strings.TrimSpace(string(b)), err
}

// Run asks everything and returns the saved config and the password.
func Run() (store.Config, string, error) {
	fmt.Println(`
   ┌─────────────────────────────────────────────┐
   │  affichaw · "ils ont affiché ?"             │
   │  Surveille PROGRES et te notifie dès qu'une │
   │  note est affichée.                         │
   └─────────────────────────────────────────────┘`)
	cfg := store.Config{IntervalMinutes: 15, ShowGrades: true}

	// 1. Credentials, checked right away.
	var password string
	client := progres.New()
	for {
		cfg.Matricule = ask("\nMatricule", cfg.Matricule)
		var err error
		if password, err = AskPassword("Mot de passe PROGRES"); err != nil {
			return cfg, "", err
		}
		fmt.Print("Connexion à PROGRES… ")
		err = client.Login(cfg.Matricule, password)
		if err == nil {
			break
		}
		fmt.Println("❌", err)
		if errors.Is(err, progres.ErrMFA) {
			return cfg, "", err
		}
	}
	if dia, err := client.CurrentDia(); err == nil {
		fmt.Printf("✅ Salut %s %s · %s %s (%s)\n", dia.Prenom, dia.Nom, dia.CodeNiveau, dia.OfLlSpecialite, dia.AnneeAcademiqueCode)
	} else {
		fmt.Println("✅ connecté")
	}

	fmt.Println("\nLe mot de passe est nécessaire pour se reconnecter (le token PROGRES expire après 24 h).")
	if yes("Le garder dans le trousseau sécurisé du système (Keychain / Credential Manager / Secret Service) ?", true) {
		if err := store.SavePassword(cfg.Matricule, password); err != nil {
			fmt.Println("⚠️  Trousseau indisponible :", err)
			fmt.Println("   Il sera demandé à chaque lancement (ou mets-le dans AFFICHAW_PASSWORD).")
		} else {
			fmt.Println("🔐 Enregistré dans le trousseau.")
		}
	}

	// 2. Notifications.
	if notify.DesktopAvailable() {
		cfg.Desktop = yes("\nNotifications sur cet ordinateur ?", true)
	}
	fmt.Println(`
Notifications sur ton téléphone :
  1) ntfy      (recommandé · aucun compte, appli gratuite Android/iOS, 1 minute)
  2) Telegram  (via ton propre bot, créé avec @BotFather)
  3) non merci`)
	switch ask("Choix", "1") {
	case "1":
		setupNtfy(&cfg)
	case "2":
		setupTelegram(&cfg)
	}

	// 3. Preferences.
	cfg.ShowGrades = yes("\nAfficher la note dans la notification (sinon juste la matière) ?", true)
	for {
		n, err := strconv.Atoi(ask("Vérifier toutes les combien de minutes (min. 5)", "15"))
		if err == nil && n >= 5 {
			cfg.IntervalMinutes = n
			break
		}
		fmt.Println("Donne un nombre ≥ 5 (pour ne pas surcharger PROGRES).")
	}

	if err := store.SaveConfig(cfg); err != nil {
		return cfg, "", err
	}
	d, _ := store.Dir()
	fmt.Printf("\n✅ Configuration enregistrée dans %s\n", d)
	return cfg, password, nil
}

func setupNtfy(cfg *store.Config) {
	b := make([]byte, 10)
	_, _ = rand.Read(b)
	n := notify.Ntfy{Server: "https://ntfy.sh", Topic: "affichaw-" + hex.EncodeToString(b)}

	fmt.Println(`
1. Installe l'appli « ntfy » (Play Store / App Store / F-Droid).
2. Appuie sur « + » et abonne-toi à ce sujet (ou scanne le QR code) :`)
	fmt.Printf("\n   %s\n\n", n.SubscribeURL())
	if qr, err := qrcode.New(n.SubscribeURL(), qrcode.Low); err == nil {
		fmt.Println(qr.ToSmallString(false))
	}
	fmt.Println("   Le nom du sujet est aléatoire : garde-le pour toi, c'est ce qui le rend privé.")
	ask("\nAppuie sur Entrée une fois abonné(e)", "")
	for {
		if err := n.Send(notify.Message{Title: "affichaw ✅", Body: "Test réussi ! Tu recevras tes notes ici."}); err != nil {
			fmt.Println("❌ envoi impossible :", err)
		}
		if yes("Tu as reçu la notification de test ?", true) {
			break
		}
		if !yes("Réessayer ?", true) {
			break
		}
	}
	cfg.NtfyServer, cfg.NtfyTopic = n.Server, n.Topic
}

func setupTelegram(cfg *store.Config) {
	fmt.Println(`
1. Sur Telegram, ouvre @BotFather, envoie /newbot et suis les étapes.
2. Copie le token qu'il te donne (ressemble à 123456:ABC-…).`)
	for {
		tok, _ := AskPassword("Token du bot")
		t := notify.Telegram{Token: tok}
		name, err := t.BotName()
		if err != nil {
			fmt.Println("❌", err)
			if !yes("Réessayer ?", true) {
				return
			}
			continue
		}
		fmt.Printf("\n3. Ouvre https://t.me/%s et envoie-lui n'importe quel message (ex. /start).\n   J'attends… (2 min max)\n", name)
		id, err := t.WaitChatID(2 * time.Minute)
		if err != nil {
			fmt.Println("❌", err)
			if !yes("Réessayer ?", true) {
				return
			}
			continue
		}
		t.ChatID = id
		if err := t.Send(notify.Message{Title: "affichaw ✅", Body: "Test réussi ! Tu recevras tes notes ici."}); err != nil {
			fmt.Println("❌", err)
		} else {
			fmt.Println("✅ Message de test envoyé sur Telegram.")
		}
		cfg.TelegramToken, cfg.TelegramChatID = t.Token, t.ChatID
		return
	}
}

// Notifiers builds the notifiers the config enables.
func Notifiers(cfg store.Config) notify.Multi {
	var m notify.Multi
	if cfg.Desktop {
		m = append(m, notify.Desktop{})
	}
	if cfg.NtfyTopic != "" {
		m = append(m, notify.Ntfy{Server: cfg.NtfyServer, Topic: cfg.NtfyTopic})
	}
	if cfg.TelegramToken != "" && cfg.TelegramChatID != 0 {
		m = append(m, notify.Telegram{Token: cfg.TelegramToken, ChatID: cfg.TelegramChatID})
	}
	return m
}
