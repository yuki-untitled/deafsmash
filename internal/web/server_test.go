package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/yuki-untitled/deafsmash/internal/store"
)

type client struct {
	t      *testing.T
	h      http.Handler
	cookie *http.Cookie
}

func (c *client) do(method, target string, form url.Values) *httptest.ResponseRecorder {
	c.t.Helper()
	var body *strings.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	} else {
		body = strings.NewReader("")
	}
	req := httptest.NewRequest(method, target, body)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if c.cookie != nil {
		req.AddCookie(c.cookie)
	}
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, req)
	return rec
}

func setup(t *testing.T) (*client, *store.Store) {
	st, _ := store.Open("")
	s := New(st, "pass", []byte("0123456789abcdef0123456789abcdef"))
	return &client{t: t, h: s.Handler()}, st
}

func (c *client) login() {
	rec := c.do("POST", "/staff/login", url.Values{"password": {"pass"}})
	for _, ck := range rec.Result().Cookies() {
		if ck.Name == staffCookie {
			c.cookie = ck
		}
	}
	if c.cookie == nil {
		c.t.Fatalf("ログインできない: %d", rec.Code)
	}
}

func TestPublicPages(t *testing.T) {
	c, _ := setup(t)
	for _, p := range []string{"/", "/entry", "/status", "/status/live", "/home/live", "/static/logo.svg", "/screen", "/screen/live", "/bracket", "/bracket/live", "/staff/login", "/static/app.js", "/qr.png?path=/entry"} {
		if rec := c.do("GET", p, nil); rec.Code != 200 {
			t.Errorf("%s: %d %s", p, rec.Code, rec.Body.String())
		}
	}
	if rec := c.do("GET", "/qr.png?path=https://evil.example/", nil); rec.Code != 400 {
		t.Errorf("外の URL の QR は作らないはず: %d", rec.Code)
	}
}

func TestStaffRequiresLogin(t *testing.T) {
	c, _ := setup(t)
	if rec := c.do("GET", "/staff", nil); rec.Code != http.StatusSeeOther {
		t.Errorf("ログイン画面へ回すはず: %d", rec.Code)
	}
	if rec := c.do("POST", "/staff/action", url.Values{"op": {"start"}, "confirm": {"yes"}}); rec.Code != http.StatusForbidden {
		t.Errorf("ログインなしの操作は断るはず: %d", rec.Code)
	}
	if rec := c.do("POST", "/staff/login", url.Values{"password": {"wrong"}}); rec.Code != http.StatusForbidden {
		t.Errorf("違うパスワードは断るはず: %d", rec.Code)
	}
}

// エントリー → 開始 → 呼び出し → 結果 → 優勝、を画面の操作で通す
func TestWholeTournamentThroughScreens(t *testing.T) {
	c, st := setup(t)
	var myPage string
	for i, name := range []string{"たろう", "はなこ", "じろう"} {
		rec := c.do("POST", "/entry", url.Values{"name": {name}, "character": {"マリオ"}})
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("エントリー: %d %s", rec.Code, rec.Body.String())
		}
		if i == 0 {
			myPage = strings.TrimSuffix(rec.Header().Get("Location"), "?new=1")
		}
	}
	if rec := c.do("POST", "/entry", url.Values{"name": {"たろう"}}); rec.Code != 400 || !strings.Contains(rec.Body.String(), "もうエントリー") {
		t.Errorf("同じ名前は断るはず: %d", rec.Code)
	}
	if rec := c.do("GET", myPage, nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), "大会が始まるまで") {
		t.Fatalf("本人の画面: %d %s", rec.Code, rec.Body.String())
	}
	c.login()
	if rec := c.do("GET", "/staff/entrants", nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), "たろう") {
		t.Fatalf("運営の画面: %d", rec.Code)
	}
	if rec := c.do("POST", "/staff/action", url.Values{"op": {"start"}}); !strings.Contains(unescape(rec.Header().Get("Location")), "確認") {
		t.Error("確認のチェックが無いと始めないはず")
	}
	c.do("POST", "/staff/action", url.Values{"op": {"start"}, "confirm": {"yes"}})
	if st.View().Phase != store.PhaseRunning {
		t.Fatal("始まるはず")
	}
	for _, p := range []string{"/staff", "/staff/live", "/staff/entrants", "/staff/setups", "/staff/settings", "/", "/home/live", "/status", "/status/live", "/screen/live", "/bracket/live", myPage, myPage + "/live"} {
		if rec := c.do("GET", p, nil); rec.Code != 200 {
			t.Errorf("%s: %d", p, rec.Code)
		}
	}
	// 呼び出し中の試合の結果を、対戦カードのとおりに入れていく
	re := regexp.MustCompile(`#(\d+)`)
	for step := 0; step < 10 && st.View().Phase == store.PhaseRunning; step++ {
		v := st.View()
		if len(v.Called) == 0 {
			t.Fatalf("呼び出しが無い")
		}
		n := v.Called[0].Number
		page := c.do("GET", "/staff/match/"+itoa(n), nil).Body.String()
		if !re.MatchString(page) || !strings.Contains(page, "ステージ") {
			t.Fatalf("結果の画面: %s", page)
		}
		form := url.Values{"g0_stage": {"終点"}, "g0_char0": {"マリオ"}, "g0_char1": {"リンク"}, "g0_winner": {"0"}, "g1_winner": {"1"}, "g2_winner": {"0"}}
		rec := c.do("POST", "/staff/match/"+itoa(n), form)
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("結果: %d %s", rec.Code, rec.Body.String())
		}
	}
	v := st.View()
	if v.Phase != store.PhaseFinished || v.Champion == "" {
		t.Fatalf("終わるはず: %s", v.Phase)
	}
	if rec := c.do("GET", "/screen/live", nil); !strings.Contains(rec.Body.String(), "優勝") {
		t.Error("会場の画面に優勝が出るはず")
	}
	if rec := c.do("GET", myPage+"/live", nil); !strings.Contains(rec.Body.String(), "位") {
		t.Error("本人の画面に順位が出るはず")
	}
	// 本数が足りない結果は断る
	if rec := c.do("POST", "/staff/match/1", url.Values{"g0_winner": {"0"}}); rec.Code != 400 {
		t.Errorf("1 本だけは断るはず: %d", rec.Code)
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

func unescape(s string) string { u, _ := url.QueryUnescape(s); return u }

// どの段階でも、どのページも最後まで描ける（途中でテンプレートが失敗すると </html> が無くなる）
func TestPagesRenderCompletelyInEveryPhase(t *testing.T) {
	c, st := setup(t)
	c.login()
	pages := []string{"/", "/entry", "/status", "/screen", "/bracket", "/staff", "/staff/entrants", "/staff/setups", "/staff/settings", "/staff/login"}
	check := func(phase string) {
		for _, p := range pages {
			rec := c.do("GET", p, nil)
			if rec.Code != 200 || !strings.Contains(rec.Body.String(), "</html>") {
				t.Errorf("%s %s: %d（最後まで描けていない）", phase, p, rec.Code)
			}
		}
	}
	check("参加者なし")
	for _, n := range []string{"A", "B", "C", "D", "E"} {
		st.AddEntrant(n, "", true)
	}
	c.do("POST", "/staff/action", url.Values{"op": {"info"}, "date": {"2027年2月20日"}, "place": {"筑波技術大学"}, "rules": {"BO3\n決勝は BO5"}, "contact": {"Discord"}})
	if body := c.do("GET", "/", nil).Body.String(); !strings.Contains(body, "2027年2月20日") || !strings.Contains(body, "決勝は BO5") {
		t.Error("トップに案内が出るはず")
	}
	check("受付中")
	c.do("POST", "/staff/action", url.Values{"op": {"start"}, "confirm": {"yes"}})
	check("大会中")
	n := st.View().Called[0].Number
	if rec := c.do("GET", "/staff/match/"+itoa(n), nil); !strings.Contains(rec.Body.String(), "</html>") || !strings.Contains(rec.Body.String(), `data-need="2"`) {
		t.Errorf("結果の画面: %s", rec.Body.String())
	}
	for st.View().Phase == store.PhaseRunning {
		c.do("POST", "/staff/match/"+itoa(st.View().Called[0].Number), url.Values{"g0_winner": {"1"}, "g1_winner": {"1"}})
	}
	check("終了")
	if rec := c.do("GET", "/p/nosuchtoken", nil); rec.Code != 404 || !strings.Contains(rec.Body.String(), "data-forget-me") {
		t.Errorf("無いページは、端末の記憶を消す案内を出すはず: %d", rec.Code)
	}
}

// 古い CSS・JS が Cloudflare やブラウザに残っても困らないように、版の印付きの URL で読む。
func TestAssetsAreVersioned(t *testing.T) {
	c, _ := setup(t)
	page := c.do("GET", "/", nil).Body.String()
	m := regexp.MustCompile(`href="(/static/style\.css\?v=([0-9a-f]{10}))"`).FindStringSubmatch(page)
	if m == nil {
		t.Fatalf("style.css に版の印が無い")
	}
	if !regexp.MustCompile(`<script type="module" src="/static/app\.js\?v=[0-9a-f]{10}" data-cfasync="false">`).MatchString(page) {
		t.Error("app.js に版の印と data-cfasync が無い")
	}
	if rec := c.do("GET", m[1], nil); rec.Code != 200 || !strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
		t.Errorf("今の印なら長く覚えさせる: %d %q", rec.Code, rec.Header().Get("Cache-Control"))
	}
	for _, p := range []string{"/static/style.css", "/static/style.css?v=0000000000"} {
		if rec := c.do("GET", p, nil); rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-cache" {
			t.Errorf("%s: 毎回確かめさせる: %q", p, rec.Header().Get("Cache-Control"))
		}
	}
}
