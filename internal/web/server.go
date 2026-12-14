// Package web は、参加者・会場の画面・運営の画面を出す。
package web

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	qrcode "github.com/skip2/go-qrcode"

	"github.com/yuki-untitled/deafsmash/internal/bracket"
	"github.com/yuki-untitled/deafsmash/internal/push"
	"github.com/yuki-untitled/deafsmash/internal/store"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static
var staticFS embed.FS

// Stages は、ステージの入力の候補（自由に書いてもよい）。
var Stages = []string{"戦場", "小戦場", "終点", "ポケモンスタジアム2", "すま村", "ホロウバスティオン", "カロスポケモンリーグ", "村と街", "ヨッシーストーリー"}

type Server struct {
	Store         *store.Store
	StaffPassword string // 空なら運営の画面は使えない
	Secret        []byte // 運営のログインの印に使う
	Push          Pusher // 参加者のスマホへの通知。nil なら使わない
	tmpl          *template.Template
}

func New(st *store.Store, staffPassword string, secret []byte) *Server {
	s := &Server{Store: st, StaffPassword: staffPassword, Secret: secret}
	s.tmpl = template.Must(template.New("").Funcs(template.FuncMap{
		"minutes": func(m store.MatchView, now time.Time) int { return m.Minutes(now) },
		"add":     func(a, b int) int { return a + b },
		"seq": func(n int) []int {
			out := make([]int, n)
			for i := range out {
				out[i] = i
			}
			return out
		},
		"stages": func() []string { return Stages },
		"side":   func(s string) bracket.Side { return bracket.Side(s) },
		"other":  func(i int) int { return 1 - i },
		"div":    func(a, b int) int { return a / b },
		"pct": func(a, b int) int {
			if b <= 0 {
				return 0
			}
			return a * 100 / b
		},
		"hasPrefix": strings.HasPrefix,
		// mc は、試合のカード（matchcard）に、試合と今の時刻を渡す
		"mc": func(m store.MatchView, now time.Time) map[string]any { return map[string]any{"M": m, "Now": now} },
	}).ParseFS(templateFS, "templates/*.html"))
	return s
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	static, _ := fs.Sub(staticFS, "static")
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))

	// 誰でも見られる画面
	mux.HandleFunc("GET /{$}", s.page("index.html", ""))
	mux.HandleFunc("GET /home/live", s.page("home_live", ""))
	mux.HandleFunc("GET /status", s.page("status.html", "試合状況"))
	mux.HandleFunc("GET /status/live", s.page("status_live", ""))
	mux.HandleFunc("GET /entry", s.entryForm)
	mux.HandleFunc("POST /entry", s.entry)
	mux.HandleFunc("GET /p/{token}", s.me)
	mux.HandleFunc("GET /p/{token}/live", s.me)
	mux.HandleFunc("GET /p/{token}/manifest.webmanifest", s.manifest)
	mux.HandleFunc("POST /p/{token}/push", s.pushSubscribe)
	mux.HandleFunc("POST /p/{token}/push/delete", s.pushUnsubscribe)
	mux.HandleFunc("POST /p/{token}/push/test", s.pushTest)
	mux.HandleFunc("GET /sw.js", s.serviceWorker)
	mux.HandleFunc("GET /screen", s.page("screen.html", "会場の画面"))
	mux.HandleFunc("GET /screen/live", s.page("screen_live", ""))
	mux.HandleFunc("GET /bracket", s.page("bracket.html", "トーナメント表"))
	mux.HandleFunc("GET /bracket/live", s.page("bracket_live", ""))
	mux.HandleFunc("GET /events", s.events)
	mux.HandleFunc("GET /qr.png", s.qr)

	// 運営
	mux.HandleFunc("GET /staff/login", s.loginForm)
	mux.HandleFunc("POST /staff/login", s.login)
	mux.HandleFunc("POST /staff/logout", s.logout)
	mux.HandleFunc("GET /staff", s.staffOnly(s.staffPage("staff.html", "運営", "home")))
	mux.HandleFunc("GET /staff/live", s.staffOnly(s.page("staff_live", "")))
	mux.HandleFunc("GET /staff/entrants", s.staffOnly(s.staffPage("staff_entrants.html", "参加者", "entrants")))
	mux.HandleFunc("GET /staff/setups", s.staffOnly(s.staffPage("staff_setups.html", "台", "setups")))
	mux.HandleFunc("GET /staff/settings", s.staffOnly(s.staffPage("staff_settings.html", "設定", "settings")))
	mux.HandleFunc("GET /staff/match/{number}", s.staffOnly(s.matchForm))
	mux.HandleFunc("POST /staff/match/{number}", s.staffOnly(s.recordResult))
	mux.HandleFunc("POST /staff/action", s.staffOnly(s.action))
	return sameOrigin(mux)
}

// sameOrigin は、別のサイトのページから送られた書き込みの要求を断る（CSRF 対策）。
func sameOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if o := r.Header.Get("Origin"); o != "" {
				u, err := url.Parse(o)
				if err != nil || u.Host != r.Host {
					http.Error(w, "別のサイトからの要求は受け付けません", http.StatusForbidden)
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

type pageData struct {
	store.View
	Title  string // ページの名前（タブに出す）
	Tab    string // 運営の画面のどのタブか
	Staff  bool
	Error  string
	Notice string
	Extra  map[string]any
}

func (s *Server) data(r *http.Request) pageData {
	return pageData{View: s.Store.View(), Staff: s.isStaff(r), Notice: r.URL.Query().Get("notice"), Extra: map[string]any{}}
}

func (s *Server) render(w http.ResponseWriter, name string, d pageData) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if err := s.tmpl.ExecuteTemplate(w, name, d); err != nil {
		log.Printf("template %s: %v", name, err)
	}
}

func (s *Server) page(name, title string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		d := s.data(r)
		d.Title = title
		s.render(w, name, d)
	}
}

func (s *Server) staffPage(name, title, tab string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		d := s.data(r)
		d.Title, d.Tab = title, tab
		s.render(w, name, d)
	}
}

// --- 参加者 -------------------------------------------------------------

func (s *Server) entryForm(w http.ResponseWriter, r *http.Request) {
	d := s.data(r)
	d.Title = "エントリー"
	s.render(w, "entry.html", d)
}

func (s *Server) entry(w http.ResponseWriter, r *http.Request) {
	e, err := s.Store.AddEntrant(r.FormValue("name"), r.FormValue("character"), false)
	if err != nil {
		d := s.data(r)
		d.Title = "エントリー"
		d.Error = err.Error()
		d.Extra["Name"], d.Extra["Character"] = r.FormValue("name"), r.FormValue("character")
		w.WriteHeader(http.StatusBadRequest)
		s.render(w, "entry.html", d)
		return
	}
	log.Printf("entry: %s", e.Name)
	http.Redirect(w, r, "/p/"+e.Token+"?new=1", http.StatusSeeOther)
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	d := s.data(r)
	e, seed, ok := d.EntrantByToken(r.PathValue("token"))
	if !ok {
		d.Title = "ページが見つかりません"
		w.WriteHeader(http.StatusNotFound)
		s.render(w, "me_missing.html", d)
		return
	}
	d.Title = e.Name
	d.Extra["Me"] = e
	d.Extra["Seed"] = seed
	d.Extra["New"] = r.URL.Query().Has("new")
	d.Extra["Manifest"] = "/p/" + e.Token + "/manifest.webmanifest"
	if s.Push != nil {
		d.Extra["VAPID"] = s.Push.PublicKey()
	}
	if d.Phase != store.PhaseEntry {
		ms := d.MatchesOf(seed)
		d.Extra["Mine"] = ms
		for _, m := range ms {
			if m.State == store.StateCalled || m.State == store.StatePlaying || m.State == store.StateQueued {
				mm := m
				d.Extra["Next"] = &mm
				break
			}
		}
		for _, p := range d.Places {
			if p.Name == e.Name {
				d.Extra["Place"] = p.Rank
			}
		}
	}
	name := "me.html"
	if strings.HasSuffix(r.URL.Path, "/live") {
		name = "me_live"
	}
	s.render(w, name, d)
}

// events は、変わったことを画面に知らせる（Server-Sent Events）。画面は知らせを受けて、表示を取り直す。
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	ch, unsubscribe := s.Store.Subscribe()
	defer unsubscribe()
	tick := time.NewTicker(25 * time.Second)
	defer tick.Stop()
	fmt.Fprint(w, "retry: 3000\n\n")
	flusher.Flush()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ch:
			fmt.Fprint(w, "data: update\n\n")
		case <-tick.C:
			fmt.Fprint(w, ": keepalive\n\n") // 時間の表示も更新したいので、画面側は定期的にも取り直す
		}
		flusher.Flush()
	}
}

// --- ホーム画面のアプリ（PWA）と通知 --------------------------------------

// manifest は、本人のページ用のアプリの情報。ホーム画面に追加すると、本人のページが開くアプリになる
// （iPhone では、ホーム画面に追加したアプリからでないと通知を受けられない）。
func (s *Server) manifest(w http.ResponseWriter, r *http.Request) {
	v := s.Store.View()
	e, _, ok := v.EntrantByToken(r.PathValue("token"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	icons := []map[string]string{
		{"src": "/static/icon-192.png", "sizes": "192x192", "type": "image/png", "purpose": "any"},
		{"src": "/static/icon-512.png", "sizes": "512x512", "type": "image/png", "purpose": "any"},
		{"src": "/static/icon-512.png", "sizes": "512x512", "type": "image/png", "purpose": "maskable"},
	}
	w.Header().Set("Content-Type", "application/manifest+json")
	w.Header().Set("Cache-Control", "no-cache")
	json.NewEncoder(w).Encode(map[string]any{
		"id":               "/p/" + e.Token,
		"name":             v.Name,
		"short_name":       v.Name,
		"description":      e.Name + " さんのページ（呼び出し・次の試合）",
		"lang":             "ja",
		"start_url":        "/p/" + e.Token,
		"scope":            "/",
		"display":          "standalone",
		"background_color": "#14193a",
		"theme_color":      "#14193a",
		"icons":            icons,
	})
}

// serviceWorker は、通知を受けて出すスクリプト。どのページにも効くように、いちばん上の場所から出す。
func (s *Server) serviceWorker(w http.ResponseWriter, r *http.Request) {
	b, err := staticFS.ReadFile("static/sw.js")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Write(b)
}

// pushTarget は、通知の要求の本人を確かめる。本人のページのトークンが、そのまま本人の印。
func (s *Server) pushTarget(w http.ResponseWriter, r *http.Request) (token string, ok bool) {
	if s.Push == nil {
		http.Error(w, "通知は使えません", http.StatusNotFound)
		return "", false
	}
	token = r.PathValue("token")
	if _, _, found := s.Store.View().EntrantByToken(token); !found {
		http.Error(w, "ページが見つかりません", http.StatusNotFound)
		return "", false
	}
	return token, true
}

func (s *Server) pushSubscribe(w http.ResponseWriter, r *http.Request) {
	token, ok := s.pushTarget(w, r)
	if !ok {
		return
	}
	var sub push.Subscription
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&sub); err != nil {
		http.Error(w, "通知の宛先を読めません", http.StatusBadRequest)
		return
	}
	if err := s.Push.Add(token, sub); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) pushUnsubscribe(w http.ResponseWriter, r *http.Request) {
	token, ok := s.pushTarget(w, r)
	if !ok {
		return
	}
	var body struct {
		Endpoint string `json:"endpoint"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&body); err != nil {
		http.Error(w, "読めません", http.StatusBadRequest)
		return
	}
	if err := s.Push.Remove(token, body.Endpoint); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) pushTest(w http.ResponseWriter, r *http.Request) {
	token, ok := s.pushTarget(w, r)
	if !ok {
		return
	}
	n, err := s.Push.Send(token, testMessage(s.Store.View().Name, token))
	if n == 0 {
		msg := "通知を送れませんでした。いったん通知をオフにして、もう一度オンにしてください。"
		if err != nil {
			log.Printf("push test: %v", err)
		}
		http.Error(w, msg, http.StatusBadGateway)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// qr は、このサーバーの中の URL の QR コードを返す（エントリーの案内・本人の画面など）。
func (s *Server) qr(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") || len(path) > 200 {
		http.Error(w, "bad path", http.StatusBadRequest)
		return
	}
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	png, err := qrcode.Encode(scheme+"://"+r.Host+path, qrcode.Medium, 512)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.Write(png)
}

// --- 運営のログイン -----------------------------------------------------

const staffCookie = "deafsmash_staff"

func (s *Server) staffMark() string {
	m := hmac.New(sha256.New, s.Secret)
	m.Write([]byte("staff:" + s.StaffPassword))
	return hex.EncodeToString(m.Sum(nil))
}

func (s *Server) isStaff(r *http.Request) bool {
	if s.StaffPassword == "" {
		return false
	}
	c, err := r.Cookie(staffCookie)
	return err == nil && subtle.ConstantTimeCompare([]byte(c.Value), []byte(s.staffMark())) == 1
}

func (s *Server) staffOnly(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.isStaff(r) {
			if r.Method == http.MethodGet {
				http.Redirect(w, r, "/staff/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
				return
			}
			http.Error(w, "運営としてログインしてください", http.StatusForbidden)
			return
		}
		h(w, r)
	}
}

func (s *Server) loginForm(w http.ResponseWriter, r *http.Request) {
	d := s.data(r)
	d.Title = "運営のログイン"
	d.Extra["Next"] = r.URL.Query().Get("next")
	d.Extra["Disabled"] = s.StaffPassword == ""
	s.render(w, "staff_login.html", d)
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	next := r.FormValue("next")
	if !strings.HasPrefix(next, "/staff") {
		next = "/staff"
	}
	if s.StaffPassword == "" || subtle.ConstantTimeCompare([]byte(r.FormValue("password")), []byte(s.StaffPassword)) != 1 {
		time.Sleep(time.Second) // 総当たりを遅くする
		d := s.data(r)
		d.Title = "運営のログイン"
		d.Error = "パスワードが違います"
		d.Extra["Next"] = next
		d.Extra["Disabled"] = s.StaffPassword == ""
		w.WriteHeader(http.StatusForbidden)
		s.render(w, "staff_login.html", d)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: staffCookie, Value: s.staffMark(), Path: "/", HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
		MaxAge: 7 * 24 * 3600})
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: staffCookie, Value: "", Path: "/", MaxAge: -1})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// --- 運営の操作 ---------------------------------------------------------

func (s *Server) back(w http.ResponseWriter, r *http.Request, err error, notice string) {
	target := "/staff"
	if b := r.FormValue("back"); strings.HasPrefix(b, "/staff") && !strings.Contains(b, "?") && !strings.HasPrefix(b, "//") {
		target = b
	}
	if err != nil {
		target += "?notice=" + url.QueryEscape("⚠ "+err.Error())
	} else if notice != "" {
		target += "?notice=" + url.QueryEscape(notice)
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func atoi(s string) int { n, _ := strconv.Atoi(strings.TrimSpace(s)); return n }

// action は、運営の画面のボタンを受ける（どの操作かは op で決まる）。
func (s *Server) action(w http.ResponseWriter, r *http.Request) {
	st := s.Store
	var err error
	notice := ""
	switch r.FormValue("op") {
	case "add_entrant":
		var e store.Entrant
		e, err = st.AddEntrant(r.FormValue("name"), r.FormValue("character"), true)
		notice = "「" + e.Name + "」を足しました"
	case "remove_entrant":
		err = st.RemoveEntrant(r.FormValue("id"))
	case "move_up":
		err = st.MoveEntrant(r.FormValue("id"), -1)
	case "move_down":
		err = st.MoveEntrant(r.FormValue("id"), 1)
	case "shuffle":
		err = st.Shuffle()
		notice = "シードをシャッフルしました"
	case "entry_open":
		err = st.SetEntryOpen(true)
	case "entry_close":
		err = st.SetEntryOpen(false)
	case "settings":
		err = st.SetSettings(r.FormValue("name"), atoi(r.FormValue("best_of")))
		notice = "設定を保存しました"
	case "start":
		if r.FormValue("confirm") != "yes" {
			err = fmt.Errorf("確認のチェックを入れてください")
			break
		}
		err = st.Start()
		notice = "大会を始めました。空いている台に呼び出しています"
	case "reset":
		if r.FormValue("confirm") != "yes" {
			err = fmt.Errorf("確認のチェックを入れてください")
			break
		}
		err = st.Reset()
		notice = "組み合わせ前に戻しました"
	case "setup_count":
		err = st.SetSetupCount(atoi(r.FormValue("count")))
	case "setup":
		err = st.SetSetup(atoi(r.FormValue("id")), r.FormValue("enabled") == "on", r.FormValue("note"))
	case "start_match":
		err = st.StartMatch(atoi(r.FormValue("number")))
	case "recall":
		err = st.Recall(atoi(r.FormValue("number")))
		notice = "#" + r.FormValue("number") + " を呼び直しました"
	case "move":
		err = st.MoveMatch(atoi(r.FormValue("number")), atoi(r.FormValue("setup")))
	case "clear_result":
		err = st.ClearResult(atoi(r.FormValue("number")))
		notice = "#" + r.FormValue("number") + " の結果を取り消しました"
	case "info":
		err = st.SetInfo(store.Info{Lead: r.FormValue("lead"), Date: r.FormValue("date"), Place: r.FormValue("place"), Rules: r.FormValue("rules"), Contact: r.FormValue("contact")})
		notice = "大会の案内を保存しました"
	case "announcement":
		err = st.SetAnnouncement(r.FormValue("text"))
		notice = "お知らせを更新しました"
	default:
		err = fmt.Errorf("知らない操作です")
	}
	s.back(w, r, err, notice)
}

func (s *Server) matchForm(w http.ResponseWriter, r *http.Request) {
	d := s.data(r)
	d.Title, d.Tab = "結果を入れる", "home"
	n := atoi(r.PathValue("number"))
	for _, m := range d.Matches {
		if m.Number == n {
			mm := m
			d.Extra["Match"] = &mm
		}
	}
	if d.Extra["Match"] == nil {
		s.back(w, r, fmt.Errorf("#%d の試合はありません", n), "")
		return
	}
	s.render(w, "staff_match.html", d)
}

// recordResult は、対戦カードの内容を受ける。1 戦ずつの勝ちが入っていれば、そこから勝者と本数を数える。
func (s *Server) recordResult(w http.ResponseWriter, r *http.Request) {
	n := atoi(r.PathValue("number"))
	res := store.MatchResult{Winner: -1}
	if r.FormValue("forfeit") == "on" {
		res.Forfeit = true
		res.Winner = atoi(r.FormValue("forfeit_winner"))
	} else {
		wins := [2]int{}
		for g := 0; g < 5; g++ {
			win := r.FormValue(fmt.Sprintf("g%d_winner", g))
			if win != "0" && win != "1" {
				continue
			}
			game := store.Game{Stage: strings.TrimSpace(r.FormValue(fmt.Sprintf("g%d_stage", g))), Winner: atoi(win)}
			game.Character[0] = strings.TrimSpace(r.FormValue(fmt.Sprintf("g%d_char0", g)))
			game.Character[1] = strings.TrimSpace(r.FormValue(fmt.Sprintf("g%d_char1", g)))
			res.Games = append(res.Games, game)
			wins[game.Winner]++
		}
		switch {
		case wins[0] > wins[1]:
			res.Winner = 0
		case wins[1] > wins[0]:
			res.Winner = 1
		}
	}
	if err := s.Store.RecordResult(n, res); err != nil {
		d := s.data(r)
		d.Title, d.Tab = "結果を入れる", "home"
		d.Error = err.Error()
		for _, m := range d.Matches {
			if m.Number == n {
				mm := m
				d.Extra["Match"] = &mm
			}
		}
		w.WriteHeader(http.StatusBadRequest)
		s.render(w, "staff_match.html", d)
		return
	}
	log.Printf("result: #%d", n)
	s.back(w, r, nil, fmt.Sprintf("#%d の結果を入れました", n))
}
