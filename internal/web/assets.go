package web

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"net/http"
	"path"
)

// assetVersions は、static の各ファイルの中身から作った短い印。
// 画面からは /static/style.css?v=<印> の形で読むので、中身が変わると URL も変わる。
// こうしておくと、Cloudflare やブラウザに古い CSS・JS が残っていても、新しいものが読まれる。
var assetVersions = func() map[string]string {
	out := map[string]string{}
	fs.WalkDir(staticFS, "static", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := staticFS.ReadFile(p)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(b)
		out[p[len("static/"):]] = hex.EncodeToString(sum[:])[:10]
		return nil
	})
	return out
}()

// asset は、static のファイルの URL（版の印付き）。テンプレートでは {{asset "style.css"}}。
func asset(name string) string {
	u := "/static/" + path.Clean(name)
	if v, ok := assetVersions[name]; ok {
		u += "?v=" + v
	}
	return u
}

// staticHandler は、static のファイルを返す。版の印が今の中身と合っていれば長く覚えさせ、
// それ以外（印なし・古い印）は毎回確かめさせる（古い印の URL に新しい中身が長く残らないように）。
func staticHandler() http.Handler {
	sub, _ := fs.Sub(staticFS, "static")
	files := http.StripPrefix("/static/", http.FileServerFS(sub))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Path[len("/static/"):]
		if v := r.URL.Query().Get("v"); v != "" && v == assetVersions[name] {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		files.ServeHTTP(w, r)
	})
}
