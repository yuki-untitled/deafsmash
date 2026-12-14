package web

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yuki-untitled/deafsmash/internal/push"
	"github.com/yuki-untitled/deafsmash/internal/store"
)

// fakePush は、送った通知を覚えるだけの Pusher。
type fakePush struct {
	mu   sync.Mutex
	subs map[string][]string
	sent []sentMsg
}

type sentMsg struct {
	Token string
	Msg   push.Message
}

func (f *fakePush) PublicKey() string { return "BPUBLICKEY" }
func (f *fakePush) Add(token string, sub push.Subscription) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.subs[token] = append(f.subs[token], sub.Endpoint)
	return nil
}
func (f *fakePush) Remove(token, endpoint string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.subs, token)
	return nil
}
func (f *fakePush) Has(token, endpoint string) bool { return false }
func (f *fakePush) Send(token string, m push.Message) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, sentMsg{token, m})
	return len(f.subs[token]), nil
}
func (f *fakePush) snapshot() []sentMsg {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]sentMsg(nil), f.sent...)
}

// waitSent は、n 件送られるまで待つ（送るのは別の goroutine）。
func waitSent(t *testing.T, f *fakePush, n int) []sentMsg {
	t.Helper()
	for i := 0; i < 200; i++ {
		if s := f.snapshot(); len(s) >= n {
			time.Sleep(20 * time.Millisecond) // 余計に送っていないかも見る
			return f.snapshot()
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("%d 件送られるはず: %+v", n, f.snapshot())
	return nil
}

func TestWatchCallsSendsToBothPlayers(t *testing.T) {
	st, _ := store.Open("")
	fp := &fakePush{subs: map[string][]string{}}
	s := New(st, "pass", []byte("0123456789abcdef0123456789abcdef"))
	s.Push = fp
	for _, n := range []string{"A", "B", "C", "D"} {
		st.AddEntrant(n, "", false)
	}
	st.SetSetupCount(1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.WatchCalls(ctx)
	time.Sleep(20 * time.Millisecond) // 見張りが始まるのを待つ

	st.Start() // 台は 1 つなので、#1 だけ呼ばれる
	sent := waitSent(t, fp, 2)
	if len(sent) != 2 {
		t.Fatalf("2 人に 1 件ずつのはず: %+v", sent)
	}
	v := st.View()
	m := v.Called[0]
	for i, p := range m.Players {
		got := sent[0]
		if sent[1].Token == p.Token {
			got = sent[1]
		}
		if got.Token != p.Token || got.Msg.Title != "呼び出し: 第 1 台" || !strings.Contains(got.Msg.Body, "vs "+m.Players[1-i].Name) || got.Msg.URL != "/p/"+p.Token {
			t.Errorf("%s への通知: %+v", p.Name, got)
		}
	}

	// 始まっただけでは送らない。呼び直すと、また送る
	st.StartMatch(m.Number)
	time.Sleep(30 * time.Millisecond)
	if n := len(fp.snapshot()); n != 2 {
		t.Errorf("始まっただけでは送らないはず: %d", n)
	}
	st.Recall(m.Number)
	waitSent(t, fp, 4)

	// 結果が入ると、次の試合（#2）が呼ばれて送る
	st.RecordResult(m.Number, store.MatchResult{Winner: 0, Score: [2]int{2, 0}})
	sent = waitSent(t, fp, 6)
	if len(sent) != 6 {
		t.Errorf("次の試合の 2 人に送るはず: %d", len(sent))
	}
}

func TestWatchCallsSkipsCallsBeforeStart(t *testing.T) {
	// 起動した時点で、もう呼ばれている試合には送らない（再起動で同じ通知が届かないように）
	st, _ := store.Open("")
	st.AddEntrant("A", "", false)
	st.AddEntrant("B", "", false)
	st.Start()
	fp := &fakePush{subs: map[string][]string{}}
	s := New(st, "pass", []byte("0123456789abcdef0123456789abcdef"))
	s.Push = fp
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.WatchCalls(ctx)
	time.Sleep(20 * time.Millisecond)
	st.SetAnnouncement("お知らせ") // 何か変える
	time.Sleep(30 * time.Millisecond)
	if n := len(fp.snapshot()); n != 0 {
		t.Errorf("送らないはず: %d", n)
	}
}

func TestPushEndpoints(t *testing.T) {
	st, _ := store.Open("")
	fp := &fakePush{subs: map[string][]string{}}
	s := New(st, "pass", []byte("0123456789abcdef0123456789abcdef"))
	s.Push = fp
	h := s.Handler()
	e, _ := st.AddEntrant("A", "", false)
	do := func(method, target, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// 自分のページに、通知の欄と公開鍵・アプリの情報が出る
	page := do("GET", "/p/"+e.Token, "").Body.String()
	for _, want := range []string{`data-push data-key="BPUBLICKEY"`, `rel="manifest" href="/p/` + e.Token + `/manifest.webmanifest"`, "ホーム画面に追加"} {
		if !strings.Contains(page, want) {
			t.Errorf("自分のページに %q が無い", want)
		}
	}
	// トップには、アプリの情報を出さない（本人のページから追加してもらう）
	if strings.Contains(do("GET", "/", "").Body.String(), `rel="manifest"`) {
		t.Error("トップには manifest を出さないはず")
	}

	rec := do("GET", "/p/"+e.Token+"/manifest.webmanifest", "")
	var mf map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &mf); err != nil || mf["start_url"] != "/p/"+e.Token || mf["display"] != "standalone" {
		t.Errorf("manifest: %d %s", rec.Code, rec.Body)
	}
	if rec := do("GET", "/p/nobody/manifest.webmanifest", ""); rec.Code != 404 {
		t.Errorf("無い人は 404: %d", rec.Code)
	}
	if rec := do("GET", "/sw.js", ""); rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/javascript") || !strings.Contains(rec.Body.String(), "showNotification") {
		t.Errorf("sw.js: %d %s", rec.Code, rec.Header())
	}

	sub := `{"endpoint":"https://fcm.googleapis.com/fcm/send/x","keys":{"p256dh":"k","auth":"a"}}`
	if rec := do("POST", "/p/nobody/push", sub); rec.Code != 404 {
		t.Errorf("無い人は 404: %d", rec.Code)
	}
	if rec := do("POST", "/p/"+e.Token+"/push", "{"); rec.Code != 400 {
		t.Errorf("壊れた JSON は 400: %d", rec.Code)
	}
	if rec := do("POST", "/p/"+e.Token+"/push", sub); rec.Code != 204 || len(fp.subs[e.Token]) != 1 {
		t.Errorf("覚えるはず: %d %v", rec.Code, fp.subs)
	}
	if rec := do("POST", "/p/"+e.Token+"/push/test", ""); rec.Code != 204 || len(fp.snapshot()) != 1 {
		t.Errorf("テストの通知: %d", rec.Code)
	}
	if rec := do("POST", "/p/"+e.Token+"/push/delete", `{"endpoint":"https://fcm.googleapis.com/fcm/send/x"}`); rec.Code != 204 || len(fp.subs[e.Token]) != 0 {
		t.Errorf("忘れるはず: %d", rec.Code)
	}
	// 宛先が無いと、テストの通知は届かない（知らせる）
	if rec := do("POST", "/p/"+e.Token+"/push/test", ""); rec.Code != 502 {
		t.Errorf("届かないときは 502: %d", rec.Code)
	}
	// 別のサイトからは受け付けない
	req := httptest.NewRequest("POST", "/p/"+e.Token+"/push", strings.NewReader(sub))
	req.Header.Set("Origin", "https://evil.example")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Errorf("別のサイトからは 403: %d", rec.Code)
	}
}
