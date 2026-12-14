package push

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// testSub は、暗号に使える正しい鍵を持った宛先を作る。
func testSub(t *testing.T, endpoint string) Subscription {
	t.Helper()
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	auth := make([]byte, 16)
	rand.Read(auth)
	var s Subscription
	s.Endpoint = endpoint
	s.Keys.P256dh = base64.RawURLEncoding.EncodeToString(k.PublicKey().Bytes())
	s.Keys.Auth = base64.RawURLEncoding.EncodeToString(auth)
	return s
}

func TestAllowedEndpoint(t *testing.T) {
	for raw, want := range map[string]bool{
		"https://fcm.googleapis.com/fcm/send/abc":           true,
		"https://web.push.apple.com/QGx":                    true,
		"https://jmt17.google.com/fcm/send/x":               true,
		"https://google.com.evil.example/x":                 false,
		"https://updates.push.services.mozilla.com/wpush/x": true,
		"http://fcm.googleapis.com/fcm/send/abc":            false, // https だけ
		"https://127.0.0.1/x":                               false, // 内側の機器には送らない
		"https://evil.example/push.apple.com":               false,
		"https://push.apple.com.evil.example/x":             false,
		"https://fcm.googleapis.com:8443/x":                 false,
		"https://user@fcm.googleapis.com/x":                 false,
	} {
		if got := allowedEndpoint(raw); got != want {
			t.Errorf("%s: %v のはず", raw, want)
		}
	}
}

func TestAddRemovePersist(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir, "https://example.com")
	if err != nil {
		t.Fatal(err)
	}
	if s.PublicKey() == "" {
		t.Fatal("鍵を作るはず")
	}
	if err := s.Add("tok", testSub(t, "https://192.168.1.1/x")); err == nil {
		t.Error("決まったプッシュサービスのほかは断るはず")
	}
	if err := s.Add("tok", Subscription{Endpoint: "https://fcm.googleapis.com/fcm/send/a"}); err == nil {
		t.Error("鍵の無い宛先は断るはず")
	}
	a := testSub(t, "https://fcm.googleapis.com/fcm/send/a")
	s.Add("tok", a)
	s.Add("tok", a) // 同じ宛先は 1 つ
	for i := 0; i < 8; i++ {
		s.Add("tok", testSub(t, "https://fcm.googleapis.com/fcm/send/"+strings.Repeat("b", i+1)))
	}
	if n := len(s.subs["tok"]); n != maxPerToken {
		t.Errorf("上限の %d 件のはず: %d", maxPerToken, n)
	}

	// 読み直しても、鍵と宛先は同じ
	s2, err := Open(dir, "https://example.com")
	if err != nil {
		t.Fatal(err)
	}
	if s2.PublicKey() != s.PublicKey() || len(s2.subs["tok"]) != maxPerToken {
		t.Errorf("読み直しても同じはず")
	}
	last := s2.subs["tok"][0].Endpoint
	if !s2.Has("tok", last) {
		t.Error("あるはず")
	}
	s2.Remove("tok", last)
	if s2.Has("tok", last) {
		t.Error("消えるはず")
	}
}

func TestSend(t *testing.T) {
	var got atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 本物のプッシュサービスと同じく、暗号にした中身と VAPID の印が来る
		if r.Header.Get("Content-Encoding") != "aes128gcm" || !strings.HasPrefix(r.Header.Get("Authorization"), "vapid t=") || r.Header.Get("TTL") != "600" {
			t.Errorf("ヘッダー: %v", r.Header)
		}
		if strings.HasSuffix(r.URL.Path, "/gone") {
			w.WriteHeader(http.StatusGone) // もう無い宛先
			return
		}
		got.Add(1)
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()

	s, _ := Open(t.TempDir(), "https://example.com")
	s.client = srv.Client()
	s.allowed = func(string) bool { return true }
	s.Add("tok", testSub(t, srv.URL+"/ok"))
	s.Add("tok", testSub(t, srv.URL+"/gone"))

	n, err := s.Send("tok", Message{Title: "呼び出し: 第 1 台", Body: "vs B", URL: "/p/tok", Tag: "call"})
	if err != nil || n != 1 || got.Load() != 1 {
		t.Fatalf("1 件届くはず: n=%d err=%v", n, err)
	}
	if s.Has("tok", srv.URL+"/gone") || !s.Has("tok", srv.URL+"/ok") {
		t.Error("410 の宛先だけ忘れるはず")
	}
	if n, err := s.Send("nobody", Message{}); n != 0 || err != nil {
		t.Errorf("宛先が無ければ何もしない: %d %v", n, err)
	}
}
