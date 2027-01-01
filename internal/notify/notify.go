// Package notify sends affichaw alerts: desktop, ntfy (phone push) and Telegram.
package notify

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// Message is one alert.
type Message struct {
	Title string
	Body  string
	URL   string // optional link opened on click
}

// Notifier delivers messages somewhere.
type Notifier interface {
	Name() string
	Send(Message) error
}

var httpClient = &http.Client{Timeout: 15 * time.Second}

// Multi sends to every notifier and returns the failures joined.
type Multi []Notifier

// Send delivers m to all notifiers.
func (m Multi) Send(msg Message) error {
	var errs []error
	for _, n := range m {
		if err := n.Send(msg); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", n.Name(), err))
		}
	}
	return errors.Join(errs...)
}

// ---------------------------------------------------------------------------
// Desktop
// ---------------------------------------------------------------------------

// Desktop shows a native notification on macOS, Linux or Windows.
type Desktop struct{}

func (Desktop) Name() string { return "desktop" }

// DesktopAvailable reports whether this machine can show desktop notifications.
func DesktopAvailable() bool {
	switch runtime.GOOS {
	case "darwin":
		_, err := exec.LookPath("osascript")
		return err == nil
	case "linux":
		_, err := exec.LookPath("notify-send")
		return err == nil
	case "windows":
		_, err := exec.LookPath("powershell")
		return err == nil
	}
	return false
}

func (Desktop) Send(m Message) error {
	switch runtime.GOOS {
	case "darwin":
		script := fmt.Sprintf(`display notification %s with title %s sound name "Glass"`,
			appleQuote(m.Body), appleQuote(m.Title))
		return exec.Command("osascript", "-e", script).Run()
	case "linux":
		return exec.Command("notify-send", "-a", "affichaw", "-u", "critical", m.Title, m.Body).Run()
	case "windows":
		ps := `[Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime] > $null
$t = [Windows.UI.Notifications.ToastNotificationManager]::GetTemplateContent([Windows.UI.Notifications.ToastTemplateType]::ToastText02)
$x = $t.GetElementsByTagName('text')
$x.Item(0).AppendChild($t.CreateTextNode($env:AFW_TITLE)) > $null
$x.Item(1).AppendChild($t.CreateTextNode($env:AFW_BODY)) > $null
$n = [Windows.UI.Notifications.ToastNotification]::new($t)
[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier($env:AFW_APPID).Show($n)`
		cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", ps)
		// Windows only shows toasts from registered apps. affichaw is not
		// one, so the toast is sent under PowerShell's own app id.
		cmd.Env = append(cmd.Environ(), "AFW_TITLE="+m.Title, "AFW_BODY="+m.Body, "AFW_APPID="+powershellAppID)
		return cmd.Run()
	}
	return errors.New("unsupported operating system")
}

// powershellAppID is the AppUserModelID of Windows PowerShell, registered on
// every Windows 10 and 11 install.
const powershellAppID = `{1AC14E77-02E7-4E5D-B744-2EB1AE5198B7}\WindowsPowerShell\v1.0\powershell.exe`

// appleQuote makes an AppleScript string literal.
func appleQuote(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return `"` + s + `"`
}

// ---------------------------------------------------------------------------
// ntfy
// ---------------------------------------------------------------------------

// Ntfy publishes to an ntfy topic (https://ntfy.sh): the phone app subscribed
// to the topic gets a push notification. No account needed.
type Ntfy struct {
	Server string // e.g. https://ntfy.sh
	Topic  string
}

func (Ntfy) Name() string { return "ntfy" }

// SubscribeURL is the topic's web address, which the QR code holds.
func (n Ntfy) SubscribeURL() string { return strings.TrimRight(n.Server, "/") + "/" + n.Topic }

func (n Ntfy) Send(m Message) error {
	payload := map[string]any{
		"topic":    n.Topic,
		"title":    m.Title,
		"message":  m.Body,
		"priority": 5,
	}
	if m.URL != "" {
		payload["click"] = m.URL
	}
	body, _ := json.Marshal(payload)
	resp, err := httpClient.Post(strings.TrimRight(n.Server, "/"), "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("ntfy %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return nil
}

// ---------------------------------------------------------------------------
// Telegram
// ---------------------------------------------------------------------------

// Telegram sends messages through a bot the user created with @BotFather.
type Telegram struct {
	Token  string
	ChatID int64
}

func (Telegram) Name() string { return "telegram" }

func (t Telegram) api(method string) string {
	return "https://api.telegram.org/bot" + t.Token + "/" + method
}

func (t Telegram) Send(m Message) error {
	text := "*" + escapeMarkdown(m.Title) + "*\n" + escapeMarkdown(m.Body)
	form := url.Values{
		"chat_id":    {fmt.Sprint(t.ChatID)},
		"text":       {text},
		"parse_mode": {"MarkdownV2"},
	}
	resp, err := httpClient.PostForm(t.api("sendMessage"), form)
	if err != nil {
		return redact(err, t.Token)
	}
	defer resp.Body.Close()
	var r struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&r)
	if !r.OK {
		return fmt.Errorf("telegram: %s", r.Description)
	}
	return nil
}

// BotName checks the token and returns the bot's @username.
func (t Telegram) BotName() (string, error) {
	resp, err := httpClient.Get(t.api("getMe"))
	if err != nil {
		return "", redact(err, t.Token)
	}
	defer resp.Body.Close()
	var r struct {
		OK     bool `json:"ok"`
		Result struct {
			Username string `json:"username"`
		} `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil || !r.OK {
		return "", errors.New("invalid bot token")
	}
	return r.Result.Username, nil
}

// WaitChatID waits until someone sends a message to the bot and returns that
// chat's id.
func (t Telegram) WaitChatID(timeout time.Duration) (int64, error) {
	deadline := time.Now().Add(timeout)
	offset := 0
	for time.Now().Before(deadline) {
		resp, err := httpClient.Get(fmt.Sprintf("%s?timeout=10&offset=%d", t.api("getUpdates"), offset))
		if err != nil {
			time.Sleep(2 * time.Second)
			continue
		}
		var r struct {
			OK     bool `json:"ok"`
			Result []struct {
				UpdateID int `json:"update_id"`
				Message  *struct {
					Chat struct {
						ID int64 `json:"id"`
					} `json:"chat"`
				} `json:"message"`
			} `json:"result"`
		}
		err = json.NewDecoder(resp.Body).Decode(&r)
		resp.Body.Close()
		if err != nil || !r.OK {
			time.Sleep(2 * time.Second)
			continue
		}
		for _, u := range r.Result {
			offset = u.UpdateID + 1
			if u.Message != nil {
				return u.Message.Chat.ID, nil
			}
		}
	}
	return 0, errors.New("the bot received no message")
}

func escapeMarkdown(s string) string {
	var b strings.Builder
	for _, r := range s {
		if strings.ContainsRune(`_*[]()~`+"`"+`>#+-=|{}.!\`, r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// redact removes the bot token from error messages (it is part of the URL).
func redact(err error, token string) error {
	return errors.New(strings.ReplaceAll(err.Error(), token, "<token>"))
}
