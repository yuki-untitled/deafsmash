// deafsmash の画面の動き（なくても使えるように、足りない分だけ補う）。
// ここを直したら `npm run build` で internal/web/static/app.js を作り直す。
const KEY = "deafsmash:me";
const TAB_KEY = "deafsmash:tab";
const $$ = (sel, root = document) => Array.from(root.querySelectorAll(sel));
function loadMe() {
    try {
        const v = JSON.parse(localStorage.getItem(KEY) ?? "null");
        if (v && typeof v === "object" && typeof v.token === "string" && typeof v.name === "string") {
            return v;
        }
    }
    catch {
        // 壊れた値は、無いものとして扱う
    }
    return null;
}
// 自分のページを、この端末に覚える（URL をなくしても、トップやメニューから開ける）
const save = document.querySelector("[data-save-me]");
if (save?.dataset.token && save.dataset.name) {
    localStorage.setItem(KEY, JSON.stringify({ token: save.dataset.token, name: save.dataset.name }));
}
if (document.querySelector("[data-forget-me]"))
    localStorage.removeItem(KEY);
const me = loadMe();
/** 取り直した部分にも、自分の印やタブを付け直す */
function decorate() {
    if (me) {
        for (const a of $$("[data-mypage]")) {
            a.href = "/p/" + me.token;
            a.hidden = false;
        }
        for (const el of $$("[data-me-name]"))
            el.textContent = me.name;
        for (const el of $$("[data-hide-if-mypage]"))
            el.hidden = true;
        for (const el of $$("[data-already]"))
            el.hidden = false;
        // トーナメント表などで、自分の名前を目立たせる
        let found = false;
        for (const el of $$(".pname")) {
            if (el.dataset.name === me.name) {
                el.classList.add("me");
                found = true;
            }
        }
        for (const el of $$("[data-me-hint]"))
            el.hidden = !found;
    }
    // トーナメント表のタブ（選んだタブは、取り直したあとも保つ）
    const tabs = $$("[data-tab]");
    if (tabs.length > 0) {
        const cur = sessionStorage.getItem(TAB_KEY) ?? "W";
        for (const b of tabs) {
            const on = b.dataset.tab === cur;
            b.classList.toggle("on", on);
            b.setAttribute("aria-selected", String(on));
            b.onclick = () => {
                sessionStorage.setItem(TAB_KEY, b.dataset.tab ?? "W");
                decorate();
            };
        }
        for (const p of $$("[data-panel]"))
            p.hidden = p.dataset.panel !== cur;
    }
}
decorate();
// 結果の入力: 勝った人を押すたびに本数を数え、決着したら残りの戦を閉じる
const form = document.querySelector("[data-result-form]");
if (form) {
    const resultForm = form;
    const need = Number(resultForm.dataset.need);
    const games = $$("[data-game]", resultForm);
    const names = $$(".game:first-of-type .win-btn .pname", resultForm).map((e) => e.textContent ?? "");
    const out = resultForm.querySelector("[data-live-score]");
    const update = () => {
        const wins = [0, 0];
        let decided = false;
        for (const g of games) {
            g.classList.toggle("closed", decided);
            for (const i of $$("input", g))
                i.disabled = decided;
            if (decided)
                continue;
            const c = g.querySelector("input[type=radio]:checked");
            if (c)
                wins[Number(c.value)]++;
            if (wins[0] >= need || wins[1] >= need)
                decided = true;
        }
        if (!out)
            return;
        if (decided) {
            const w = wins[0] > wins[1] ? 0 : 1;
            out.textContent = `${wins[0]} - ${wins[1]}　${names[w] ?? ""} の勝ち`;
        }
        else {
            out.textContent = wins[0] + wins[1] > 0 ? `${wins[0]} - ${wins[1]}（まだ決着していません）` : "";
        }
    };
    resultForm.addEventListener("change", update);
    update();
}
// data-live の場所を、変わったと知らされたとき（と 20 秒ごと）に取り直す
const areas = () => $$("[data-live]");
if (areas().length > 0) {
    const calledNow = () => new Set($$("[data-called]").map((e) => e.dataset.called ?? ""));
    let seen = calledNow();
    const baseTitle = document.title;
    let busy = false;
    const refresh = async () => {
        if (busy)
            return;
        busy = true;
        try {
            for (const el of areas()) {
                const url = el.dataset.live;
                if (!url)
                    continue;
                const res = await fetch(url, { headers: { Accept: "text/html" }, cache: "no-store" });
                if (res.ok)
                    el.innerHTML = await res.text();
            }
            decorate();
            // 自分の試合が新しく呼ばれたら、振動させてタブの名前を変える（音は使わない）
            const now = calledNow();
            const fresh = [...now].some((n) => !seen.has(n));
            seen = now;
            if (fresh) {
                navigator.vibrate?.([400, 150, 400, 150, 400]);
                document.body.classList.add("flash");
                setTimeout(() => document.body.classList.remove("flash"), 6000);
            }
            document.title = now.size > 0 ? "【呼び出し】" + baseTitle : baseTitle;
        }
        catch {
            // 通信が切れても、次の知らせか 20 秒後にまた試す
        }
        finally {
            busy = false;
        }
    };
    const es = new EventSource("/events");
    es.onmessage = () => void refresh();
    setInterval(() => void refresh(), 20000);
    document.addEventListener("visibilitychange", () => {
        if (!document.hidden)
            void refresh();
    });
}
/** VAPID の公開鍵（base64url）を、subscribe に渡す形にする */
function keyBytes(b64url) {
    const b64 = (b64url + "=".repeat((4 - (b64url.length % 4)) % 4)).replace(/-/g, "+").replace(/_/g, "/");
    const raw = atob(b64);
    const out = new Uint8Array(new ArrayBuffer(raw.length));
    for (let i = 0; i < raw.length; i++)
        out[i] = raw.charCodeAt(i);
    return out;
}
async function setupPush(card) {
    const token = card.dataset.token ?? "";
    const key = card.dataset.key ?? "";
    const show = (state) => {
        for (const el of $$("[data-push-state]", card))
            el.hidden = el.dataset.pushState !== state;
    };
    const msgEl = card.querySelector("[data-push-msg]");
    const say = (text, bad = false) => {
        if (!msgEl)
            return;
        msgEl.textContent = text;
        msgEl.classList.toggle("bad-text", bad);
    };
    const post = (path, body) => fetch(`/p/${token}/push${path}`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body),
    });
    const fail = async (res) => say((await res.text()).trim() || "うまくいきませんでした", true);
    const ua = navigator.userAgent;
    const isIOS = /iPad|iPhone|iPod/.test(ua) || (/Macintosh/.test(ua) && navigator.maxTouchPoints > 1);
    const standalone = matchMedia("(display-mode: standalone)").matches || navigator.standalone === true;
    const supported = "serviceWorker" in navigator && "PushManager" in window && "Notification" in window;
    if (!supported) {
        // iPhone の Safari は、ホーム画面に追加したアプリからでないと通知を受けられない
        show(isIOS && !standalone ? "ios" : "unsupported");
        return;
    }
    if (Notification.permission === "denied") {
        show("denied");
        return;
    }
    let reg;
    try {
        await navigator.serviceWorker.register("/sw.js");
        reg = await navigator.serviceWorker.ready;
    }
    catch {
        show("unsupported");
        return;
    }
    let sub = await reg.pushManager.getSubscription();
    if (sub) {
        // サーバーが宛先を忘れていても（データを作り直したなど）、ここで覚え直させる
        const res = await post("", sub.toJSON());
        show(res.ok ? "on" : "off");
    }
    else {
        show("off");
    }
    card.querySelector("[data-push-on]")?.addEventListener("click", async () => {
        say("");
        // 許可を求めるのは、押したすぐあとでないといけない（iPhone）
        const perm = await Notification.requestPermission();
        if (perm !== "granted") {
            show(perm === "denied" ? "denied" : "off");
            return;
        }
        try {
            sub = await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: keyBytes(key) });
        }
        catch {
            say("通知をオンにできませんでした。もう一度押してみてください。", true);
            return;
        }
        const res = await post("", sub.toJSON());
        if (!res.ok)
            return fail(res);
        show("on");
        say("オンにしました。「テストの通知を送る」で、届くか確かめてください。");
    });
    card.querySelector("[data-push-test]")?.addEventListener("click", async () => {
        say("送っています…");
        const res = await post("/test", {});
        if (!res.ok)
            return fail(res);
        say("送りました。届かないときは、端末の設定で、このサイト（アプリ）の通知が許可されているか確かめてください。");
    });
    card.querySelector("[data-push-off]")?.addEventListener("click", async () => {
        if (sub) {
            await post("/delete", { endpoint: sub.endpoint });
            await sub.unsubscribe().catch(() => false);
            sub = null;
        }
        show("off");
        say("オフにしました。");
    });
}
const pushCard = document.querySelector("[data-push]");
if (pushCard)
    void setupPush(pushCard);
export {};
