// Package setup is the interactive first-run wizard.
package setup

import (
	"bufio"
	"crypto/rand"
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
		fmt.Printf("%s [%s]: ", prompt, def)
	} else {
		fmt.Printf("%s: ", prompt)
	}
	line, _ := in.ReadString('\n')
	line = strings.TrimSpace(line)
	if line == "" {
		return def
	}
	return line
}

func yes(prompt string, def bool) bool {
	d := "Y/n"
	if !def {
		d = "y/N"
	}
	a := strings.ToLower(ask(prompt+" ("+d+")", ""))
	if a == "" {
		return def
	}
	return strings.HasPrefix(a, "y")
}

// AskPassword reads a password without echoing it.
func AskPassword(prompt string) (string, error) {
	fmt.Print(prompt + ": ")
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
	fmt.Println("affichaw setup: watch PROGRES and get notified when a grade is published.")
	cfg := store.Config{IntervalMinutes: 15, ShowGrades: true}

	// 1. Credentials, checked right away.
	var password string
	client := progres.New()
	for {
		cfg.StudentID = ask("\nStudent ID (studentID)", cfg.StudentID)
		var err error
		if password, err = AskPassword("PROGRES password"); err != nil {
			return cfg, "", err
		}
		fmt.Print("Logging in to PROGRES... ")
		err = client.Login(cfg.StudentID, password)
		if err == nil {
			break
		}
		fmt.Println("failed:", err)
		if errors.Is(err, progres.ErrMFA) {
			return cfg, "", err
		}
	}
	if dia, err := client.CurrentEnrollment(); err == nil {
		fmt.Printf("OK. Hello %s %s - %s %s (%s)\n", dia.FirstName, dia.LastName, dia.Level, dia.Specialty, dia.AcademicYear)
	} else {
		fmt.Println("OK")
	}

	fmt.Println("\nThe password is needed to log in again (the PROGRES token expires after 24 hours).")
	if yes("Store it in the system keychain (Keychain / Credential Manager / Secret Service)?", true) {
		if err := store.SavePassword(cfg.StudentID, password); err != nil {
			fmt.Println("Keychain unavailable:", err)
			fmt.Println("It will be asked at every start (or set AFFICHAW_PASSWORD).")
		} else {
			fmt.Println("Saved in the keychain.")
		}
	}

	// 2. Notifications.
	if notify.DesktopAvailable() {
		cfg.Desktop = yes("\nShow notifications on this computer?", true)
	}
	fmt.Println(`
Notifications on your phone:
  1) ntfy      (recommended: no account, free Android/iOS app, 1 minute)
  2) Telegram  (through your own bot, created with @BotFather)
  3) no thanks`)
	switch ask("Choice", "1") {
	case "1":
		setupNtfy(&cfg)
	case "2":
		setupTelegram(&cfg)
	}

	// 3. Preferences.
	cfg.ShowGrades = yes("\nShow the grade in notifications (otherwise only the subject)?", true)
	for {
		n, err := strconv.Atoi(ask("Check every how many minutes (min. 5)", "15"))
		if err == nil && n >= 5 {
			cfg.IntervalMinutes = n
			break
		}
		fmt.Println("Enter a number of at least 5 (to avoid overloading PROGRES).")
	}

	if err := store.SaveConfig(cfg); err != nil {
		return cfg, "", err
	}
	d, _ := store.Dir()
	fmt.Printf("\nConfiguration saved in %s\n", d)
	return cfg, password, nil
}

func setupNtfy(cfg *store.Config) {
	n := notify.Ntfy{Server: "https://ntfy.sh", Topic: NewTopic()}

	fmt.Println(`
1. Install the "ntfy" app on your phone (Play Store / App Store).
2. Scan this QR code with your phone:`)
	if qr, err := qrcode.New(n.SubscribeURL(), qrcode.Low); err == nil {
		// Dark modules on a light background: this is the rendering that
		// phone cameras read reliably, even in a dark terminal.
		fmt.Println(qr.ToSmallString(false))
	}
	fmt.Println("   Or, in the app, tap \"+\" and enter this topic:")
	fmt.Printf("\n     %s\n\n", n.Topic)
	fmt.Println("   Keep it to yourself: anyone who knows it can read your notifications.")
	ask("\nPress Enter once subscribed", "")
	for {
		if err := n.Send(notify.Message{Title: "affichaw", Body: "Test successful. Your grades will arrive here."}); err != nil {
			fmt.Println("sending failed:", err)
		}
		if yes("Did you receive the test notification?", true) {
			break
		}
		fmt.Println("Check the topic name in the app. On Xiaomi, Oppo, Realme or Samsung, also turn off battery optimization for ntfy.")
		if !yes("Try again?", true) {
			break
		}
	}
	cfg.NtfyServer, cfg.NtfyTopic = n.Server, n.Topic
}

// topicAlphabet has no look-alike characters (no 0/o, 1/l/i).
const topicAlphabet = "abcdefghjkmnpqrstuvwxyz23456789"

// NewTopic returns a random ntfy topic that is easy to type, such as
// "affichaw-k7m2-x9qp-4tdw". Its 12 random characters (about 59 bits) make
// it impossible to guess.
func NewTopic() string {
	var b strings.Builder
	b.WriteString("affichaw")
	buf := make([]byte, 1)
	for i := 0; i < 12; {
		_, _ = rand.Read(buf)
		// Reject bytes past the last full multiple of the alphabet size, so
		// every character is equally likely.
		if int(buf[0]) >= 256/len(topicAlphabet)*len(topicAlphabet) {
			continue
		}
		if i%4 == 0 {
			b.WriteByte('-')
		}
		b.WriteByte(topicAlphabet[int(buf[0])%len(topicAlphabet)])
		i++
	}
	return b.String()
}

func setupTelegram(cfg *store.Config) {
	fmt.Println(`
1. On Telegram, open @BotFather, send /newbot and follow the steps.
2. Copy the token it gives you (it looks like 123456:ABC-...).`)
	for {
		tok, _ := AskPassword("Bot token")
		t := notify.Telegram{Token: tok}
		name, err := t.BotName()
		if err != nil {
			fmt.Println("failed:", err)
			if !yes("Try again?", true) {
				return
			}
			continue
		}
		fmt.Printf("\n3. Open https://t.me/%s and send it any message (e.g. /start).\n   Waiting... (2 min max)\n", name)
		id, err := t.WaitChatID(2 * time.Minute)
		if err != nil {
			fmt.Println("failed:", err)
			if !yes("Try again?", true) {
				return
			}
			continue
		}
		t.ChatID = id
		if err := t.Send(notify.Message{Title: "affichaw", Body: "Test successful. Your grades will arrive here."}); err != nil {
			fmt.Println("failed:", err)
		} else {
			fmt.Println("Test message sent on Telegram.")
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
