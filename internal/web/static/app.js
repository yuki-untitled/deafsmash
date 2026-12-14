// deafsmash の画面の動き（なくても使えるように、足りない分だけ補う）
(() => {
  "use strict";
  const KEY = "deafsmash:me";
  const load = () => { try { return JSON.parse(localStorage.getItem(KEY)) || null; } catch { return null; } };

  // 自分のページを、この端末に覚える（URL をなくしても、トップやメニューから開ける）
  const save = document.querySelector("[data-save-me]");
  if (save) localStorage.setItem(KEY, JSON.stringify({ token: save.dataset.token, name: save.dataset.name }));
  if (document.querySelector("[data-forget-me]")) localStorage.removeItem(KEY);
  const me = load();

  function decorate() {
    if (me) {
      for (const a of document.querySelectorAll("[data-mypage]")) { a.href = "/p/" + me.token; a.hidden = false; }
      for (const el of document.querySelectorAll("[data-hide-if-mypage]")) el.hidden = true;
      for (const el of document.querySelectorAll("[data-already]")) el.hidden = false;
      // トーナメント表などで、自分の名前を目立たせる
      let found = false;
      for (const el of document.querySelectorAll(".pname")) {
        if (el.dataset.name === me.name) { el.classList.add("me"); found = true; }
      }
      for (const el of document.querySelectorAll("[data-me-hint]")) el.hidden = !found;
    }
    // トーナメント表のタブ（選んだタブは、取り直したあとも保つ）
    const tabs = document.querySelectorAll("[data-tab]");
    if (tabs.length) {
      const cur = sessionStorage.getItem("deafsmash:tab") || "W";
      for (const b of tabs) {
        b.classList.toggle("on", b.dataset.tab === cur);
        b.setAttribute("aria-selected", b.dataset.tab === cur);
        b.onclick = () => { sessionStorage.setItem("deafsmash:tab", b.dataset.tab); decorate(); };
      }
      for (const p of document.querySelectorAll("[data-panel]")) p.hidden = p.dataset.panel !== cur;
    }
  }
  decorate();

  // 結果の入力: 勝った人を押すたびに本数を数え、決着したら残りの戦を閉じる
  const form = document.querySelector("[data-result-form]");
  if (form) {
    const need = Number(form.dataset.need);
    const games = Array.from(form.querySelectorAll("[data-game]"));
    const names = Array.from(form.querySelectorAll(".game:first-of-type .win-btn .pname")).map((e) => e.textContent);
    const out = form.querySelector("[data-live-score]");
    const update = () => {
      const wins = [0, 0];
      let decided = false;
      for (const g of games) {
        g.classList.toggle("closed", decided);
        for (const i of g.querySelectorAll("input")) i.disabled = decided;
        if (decided) continue;
        const c = g.querySelector("input[type=radio]:checked");
        if (c) wins[Number(c.value)]++;
        if (wins[0] >= need || wins[1] >= need) decided = true;
      }
      if (decided) {
        const w = wins[0] > wins[1] ? 0 : 1;
        out.textContent = `${wins[0]} - ${wins[1]}　${names[w] || ""} の勝ち`;
      } else {
        out.textContent = wins[0] + wins[1] > 0 ? `${wins[0]} - ${wins[1]}（まだ決着していません）` : "";
      }
    };
    form.addEventListener("change", update);
    update();
  }

  // data-live の場所を、変わったと知らされたとき（と 20 秒ごと）に取り直す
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
      decorate();
      // 自分の試合が新しく呼ばれたら、振動させてタブの名前を変える
      const now = calledNow();
      const fresh = [...now].some((n) => !seen.has(n));
      seen = now;
      if (fresh) {
        if (navigator.vibrate) navigator.vibrate([400, 150, 400, 150, 400]);
        document.body.classList.add("flash");
        setTimeout(() => document.body.classList.remove("flash"), 6000);
      }
      document.title = now.size > 0 ? "【呼び出し】" + baseTitle : baseTitle;
    } catch {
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
