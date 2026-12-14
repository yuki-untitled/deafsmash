// deafsmash: スマブラのオフライン大会（デフスマ）を運営するための Web アプリ。
package main

import (
	"crypto/rand"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/yuki-untitled/deafsmash/internal/store"
	"github.com/yuki-untitled/deafsmash/internal/web"
)

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// loadSecret は、運営のログインの印に使う鍵を読む。無ければ作って保存する（作り直すと、運営はログインし直し）。
func loadSecret(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if err == nil && len(b) >= 32 {
		return b, nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	b = make([]byte, 32)
	rand.Read(b)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	return b, os.WriteFile(path, b, 0o600)
}

func main() {
	dataDir := env("DATA_DIR", "data")
	addr := env("LISTEN", ":8080")
	password := os.Getenv("STAFF_PASSWORD")

	st, err := store.Open(filepath.Join(dataDir, "tournament.json"))
	if err != nil {
		log.Fatal(err)
	}
	secret, err := loadSecret(filepath.Join(dataDir, "secret.key"))
	if err != nil {
		log.Fatal(err)
	}
	if password == "" {
		log.Print("STAFF_PASSWORD が無いので、運営の画面は使えません")
	}
	srv := web.New(st, password, secret)
	hs := &http.Server{Addr: addr, Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	log.Printf("deafsmash: listen=%s data=%s", addr, dataDir)
	log.Fatal(hs.ListenAndServe())
}
