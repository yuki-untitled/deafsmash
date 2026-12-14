// Package push は、参加者のスマホへの通知（Web Push）を扱う。
//
// 参加者が自分のページで「通知をオンにする」と、ブラウザが通知の宛先（購読）を作り、
// それを本人のページのトークンにひもづけて覚える。試合が呼ばれたら、その宛先に送る。
// 宛先と、送るときの鍵（VAPID）は、データのフォルダに保存する。
package push

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
)

// Message は、通知 1 件の中身。サービスワーカー（sw.ts）がこの形で受け取る。
type Message struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	URL   string `json:"url"`           // 通知を押したときに開くページ
	Tag   string `json:"tag,omitempty"` // 同じタグの通知は、新しいもので置き換わる
}

// Subscription は、ブラウザが作った通知の宛先。
type Subscription = webpush.Subscription

// 1 人が通知を受けられる端末の数の上限
const maxPerToken = 5

// 通知の宛先として受け付けるホスト。宛先の URL はブラウザから送られてくるので、
// 決まったプッシュサービスのほかには送らない（サーバーから内側の機器に要求を出させない）。
var pushHosts = []string{
	"fcm.googleapis.com", // Chrome・Edge（Android・PC）
	".googleapis.com",
	".google.com",                // Chromium など（jmt17.google.com）
	".push.apple.com",            // Safari（iPhone・Mac）
	".push.services.mozilla.com", // Firefox
	".notify.windows.com",        // 古い Edge
}

func allowedEndpoint(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return false
	}
	h := strings.ToLower(u.Hostname())
	for _, p := range pushHosts {
		if h == p || (strings.HasPrefix(p, ".") && strings.HasSuffix(h, p)) {
			return true
		}
	}
	return false
}

type vapidKeys struct {
	Public  string `json:"public"`
	Private string `json:"private"`
}

// Service は、通知の宛先を覚えて、通知を送る。
type Service struct {
	mu      sync.Mutex
	path    string
	subs    map[string][]Subscription // 本人のページのトークン → 宛先
	keys    vapidKeys
	subject string // プッシュサービスに伝える連絡先（https の URL か mailto:）

	// テストで差し替える
	client  webpush.HTTPClient
	allowed func(endpoint string) bool
}

// Open は、dir の vapid.json（無ければ作る）と push.json を読む。
func Open(dir, subject string) (*Service, error) {
	s := &Service{path: filepath.Join(dir, "push.json"), subs: map[string][]Subscription{}, subject: subject,
		client: &http.Client{Timeout: 15 * time.Second}, allowed: allowedEndpoint}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	kp := filepath.Join(dir, "vapid.json")
	if b, err := os.ReadFile(kp); err == nil {
		if err := json.Unmarshal(b, &s.keys); err != nil {
			return nil, fmt.Errorf("%s: %w", kp, err)
		}
	} else if errors.Is(err, os.ErrNotExist) {
		priv, pub, err := webpush.GenerateVAPIDKeys()
		if err != nil {
			return nil, err
		}
		s.keys = vapidKeys{Public: pub, Private: priv}
		b, _ := json.Marshal(s.keys)
		if err := writeFile(kp, b); err != nil {
			return nil, err
		}
	} else {
		return nil, err
	}
	if b, err := os.ReadFile(s.path); err == nil {
		if err := json.Unmarshal(b, &s.subs); err != nil {
			return nil, fmt.Errorf("%s: %w", s.path, err)
		}
		if s.subs == nil {
			s.subs = map[string][]Subscription{}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return s, nil
}

// PublicKey は、ブラウザが宛先を作るときに使う公開鍵。
func (s *Service) PublicKey() string { return s.keys.Public }

// Add は、token の人の宛先を覚える。同じ宛先は 1 つにまとめる。
func (s *Service) Add(token string, sub Subscription) error {
	if !s.allowed(sub.Endpoint) {
		return errors.New("この通知の宛先は使えません")
	}
	if sub.Keys.Auth == "" || sub.Keys.P256dh == "" || len(sub.Endpoint) > 2000 || len(sub.Keys.Auth) > 100 || len(sub.Keys.P256dh) > 200 {
		return errors.New("通知の宛先の形が正しくありません")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.subs[token]
	out := []Subscription{sub}
	for _, x := range list {
		if x.Endpoint != sub.Endpoint {
			out = append(out, x)
		}
	}
	if len(out) > maxPerToken {
		out = out[:maxPerToken] // 古いものから外す
	}
	s.subs[token] = out
	return s.saveLocked()
}

// Remove は、token の人の宛先を 1 つ忘れる。
func (s *Service) Remove(token, endpoint string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.removeLocked(token, endpoint)
	return s.saveLocked()
}

func (s *Service) removeLocked(token, endpoint string) {
	list := s.subs[token]
	out := list[:0]
	for _, x := range list {
		if x.Endpoint != endpoint {
			out = append(out, x)
		}
	}
	if len(out) == 0 {
		delete(s.subs, token)
	} else {
		s.subs[token] = out
	}
}

// Has は、token の人の宛先に endpoint があるか。
func (s *Service) Has(token, endpoint string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, x := range s.subs[token] {
		if x.Endpoint == endpoint {
			return true
		}
	}
	return false
}

// Send は、token の人のすべての端末に送り、届いた数を返す。
// プッシュサービスが「もう無い」と答えた宛先（404・410）は忘れる。
func (s *Service) Send(token string, m Message) (int, error) {
	s.mu.Lock()
	list := append([]Subscription(nil), s.subs[token]...)
	s.mu.Unlock()
	if len(list) == 0 {
		return 0, nil
	}
	body, err := json.Marshal(m)
	if err != nil {
		return 0, err
	}
	sent := 0
	var errs []error
	for _, sub := range list {
		res, err := webpush.SendNotification(body, &sub, &webpush.Options{
			HTTPClient:      s.client,
			Subscriber:      s.subject,
			VAPIDPublicKey:  s.keys.Public,
			VAPIDPrivateKey: s.keys.Private,
			TTL:             600, // 10 分たっても届かなければ、もう意味が無い
			Urgency:         webpush.UrgencyHigh,
		})
		if err != nil {
			errs = append(errs, err)
			continue
		}
		res.Body.Close()
		switch {
		case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusGone:
			s.mu.Lock()
			s.removeLocked(token, sub.Endpoint)
			err := s.saveLocked()
			s.mu.Unlock()
			if err != nil {
				errs = append(errs, err)
			}
		case res.StatusCode >= 200 && res.StatusCode < 300:
			sent++
		default:
			errs = append(errs, fmt.Errorf("%s: %s", hostOf(sub.Endpoint), res.Status))
		}
	}
	return sent, errors.Join(errs...)
}

func hostOf(raw string) string {
	if u, err := url.Parse(raw); err == nil {
		return u.Host
	}
	return "?"
}

func (s *Service) saveLocked() error {
	b, err := json.MarshalIndent(s.subs, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(s.path, b)
}

// writeFile は、一時ファイルに書いてから入れ替える（途中で止まっても壊れない）。
func writeFile(path string, b []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, bytes.TrimSpace(b), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
