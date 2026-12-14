// data-live の場所を、サーバーから変わったと知らされたとき（と 20 秒ごと）に取り直す。
// 自分の試合が呼ばれたら（data-called が新しく出たら）、スマホを振動させ、タブの名前を変える。
(() => {
  "use strict";
  const areas = () => Array.from(document.querySelectorAll("[data-live]"));
  if (areas().length === 0) return;
  const calledNow = () => new Set(Array.from(document.querySelectorAll("[data-called]")).map((e) => e.dataset.called));
  let seen = calledNow();
  const baseTitle = document.title;
  let busy = false;

  async function refresh() {
    if (busy) return;
    busy = true;
    try {
      for (const el of areas()) {
        const res = await fetch(el.dataset.live, { headers: { Accept: "text/html" }, cache: "no-store" });
        if (res.ok) el.innerHTML = await res.text();
      }
      const now = calledNow();
      const fresh = [...now].some((n) => !seen.has(n));
      seen = now;
      if (fresh) {
        if (navigator.vibrate) navigator.vibrate([400, 150, 400, 150, 400]);
        document.body.classList.add("flash");
        setTimeout(() => document.body.classList.remove("flash"), 6000);
      }
      document.title = now.size > 0 ? "【呼び出し】" + baseTitle : baseTitle;
    } catch (e) {
      // 通信が切れても、次の知らせか 20 秒後にまた試す
    } finally {
      busy = false;
    }
  }

  const es = new EventSource("/events");
  es.onmessage = refresh;
  setInterval(refresh, 20000);
  document.addEventListener("visibilitychange", () => { if (!document.hidden) refresh(); });
})();
