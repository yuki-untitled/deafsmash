// サービスワーカー: 呼び出しの通知を受けて、スマホに出す。
// ページを閉じていても、画面を消していても届く（ブラウザ・OS が起こしてくれる）。
// ここを直したら `npm run build` で internal/web/static/sw.js を作り直す。

// モジュールにしない（普通のスクリプトとして読み込む。古いブラウザでも動くように）
const sw = self as unknown as ServiceWorkerGlobalScope;

/** サーバー（internal/push.Message）から届く中身 */
interface PushMessage {
  title: string;
  body: string;
  url: string;
  tag?: string;
}

sw.addEventListener("install", () => {
  void sw.skipWaiting();
});
sw.addEventListener("activate", (e) => {
  e.waitUntil(sw.clients.claim());
});

sw.addEventListener("push", (e) => {
  let m: PushMessage = { title: "デフスマ", body: "", url: "/" };
  try {
    m = { ...m, ...(e.data?.json() as Partial<PushMessage>) };
  } catch {
    m.body = e.data?.text() ?? "";
  }
  e.waitUntil(
    sw.registration.showNotification(m.title, {
      body: m.body,
      tag: m.tag,
      icon: "/static/icon-192.png",
      badge: "/static/icon-192.png",
      data: { url: m.url },
      // 呼び出しは、見るまで消えないようにする。振動は Android だけ（iPhone は OS の設定に従う）
      requireInteraction: m.tag === "call",
      renotify: Boolean(m.tag),
      vibrate: [400, 150, 400, 150, 400],
    } as NotificationOptions),
  );
});

// 通知を押したら、自分のページを開く（もう開いていれば、それを前に出す）
sw.addEventListener("notificationclick", (e) => {
  e.notification.close();
  const url = new URL((e.notification.data as { url?: string } | null)?.url ?? "/", sw.location.origin).href;
  e.waitUntil(
    (async () => {
      const wins = await sw.clients.matchAll({ type: "window", includeUncontrolled: true });
      for (const w of wins) {
        if (w.url === url) {
          await w.focus();
          return;
        }
      }
      await sw.clients.openWindow(url);
    })(),
  );
});

