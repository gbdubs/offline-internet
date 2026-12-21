"use strict";
// Ark web UI — plain JavaScript, no build step, works offline.

const $ = (sel, el = document) => el.querySelector(sel);
const $$ = (sel, el = document) => [...el.querySelectorAll(sel)];
const main = $("#main");
const state = {
  status: null,
  catalog: null,
  geographicDraft: profileLocal.getItem("ark.presetCoverage"),
  selection: new Set(JSON.parse(profileLocal.getItem("ark.selection") || "[]")),
  openCats: new Set(JSON.parse(profileLocal.getItem("ark.openCats") || '["reference","maps","medical","survival"]')),
  chat: [],
  jobs: [],
};

// ---------- helpers ----------
// Icons come from web/icons.svg; see the standard described at the top of that file.
function ic(name, size = "") { return `<svg class="icon ${size}" aria-hidden="true"><use href="/icons.svg#i-${name}"/></svg>`; }
function esc(s) {
  return String(s ?? "").replace(/[&<>"']/g, c => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
}
function fmtBytes(n) {
  if (!n || n < 0) return "0 MB";
  if (n >= 1e12) return (n / 1e12).toFixed(2) + " TB";
  if (n >= 1e9) return (n / 1e9).toFixed(n >= 1e11 ? 0 : 1) + " GB";
  if (n >= 1e6) return Number((n / 1e6).toFixed(n < 10e6 ? 1 : 0)) + " MB";
  return Math.max(1, Math.round(n / 1e3)) + " KB";
}
// Keep the plain formatter for prose, dialogs and accessible names.
function downloadSize(bytes) {
  const [value, unit] = fmtBytes(bytes).split(" ");
  return `<span class="download-size">${esc(value)} <span class="size-unit ${esc(unit)}">${esc(unit)}</span></span>`;
}
function fmtDuration(s) {
  if (!isFinite(s) || s <= 0) return "";
  if (s < 90) return Math.round(s) + " sec";
  if (s < 5400) return Math.round(s / 60) + " min";
  if (s < 172800) return (s / 3600).toFixed(1) + " hours";
  return Math.round(s / 86400) + " days";
}
function api(path, body) {
  const result = requestJSON(path, body);
  return body === undefined ? result : trackWrite(result);
}
async function requestJSON(path, body, signal) {
  const opts = body === undefined ? {} : { method: "POST", headers: { "Content-Type": "application/json", "X-Ark": "1" }, body: JSON.stringify(body) };
  opts.headers = { ...opts.headers, "X-Ark-Profile": profileID };
  if (signal) opts.signal = signal;
  const r = await fetch(path, opts);
  const data = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(data.error || r.statusText);
  return data;
}
function toast(msg, ms = 2600) {
  const t = $("#toast");
  t.textContent = msg;
  t.classList.add("show");
  clearTimeout(t._h);
  t._h = setTimeout(() => t.classList.remove("show"), ms);
}
function modal({ title, body, ok = "OK", cancel = "Cancel", danger = false, extra = "", extraStyle = "danger", onOk }) {
  return new Promise(resolve => {
    const root = $("#modal-root");
    root.innerHTML = `<div class="modal-bg"><div class="modal" role="dialog" aria-modal="true" aria-labelledby="modal-title"><h3 id="modal-title">${esc(title)}</h3><div class="muted">${body}</div>
      <div class="row wrap">${extra ? `<button class="btn ${extraStyle}" data-a="2">${esc(extra)}</button><span class="spacer"></span>` : ""}${cancel ? `<button class="btn" data-a="0">${esc(cancel)}</button>` : ""}
      <button class="btn ${danger ? "danger" : "primary"}" data-a="1">${esc(ok)}</button></div></div></div>`;
    root.onkeydown = e => {
      if (e.key === "Escape" && cancel) { e.stopPropagation(); $('[data-a="0"]', root).click(); }
    };
    root.onclick = e => {
      const a = e.target.dataset.a;
      if (a === undefined && !e.target.classList.contains("modal-bg")) return;
      if (a === "1" && onOk?.(root) === false) return;
      root.innerHTML = "";
      resolve(a === "1" ? true : a === "2" ? "extra" : false);
    };
  });
}
// Reading aloud works whenever there is a voice; dictation needs a model and a
// microphone the page may use.
const canSpeak = () => !!state.status?.speech?.voices?.length;
const canDictate = () => !!state.status?.speech?.recognizers?.length && arkSpeech.canRecord();
function paintSpeechButton(btn, on, waiting, label, size = "", { iconOnly = false, sample = false } = {}) {
  if (!btn) return;
  const stop = sample ? "Stop sample" : "Stop reading";
  const action = on ? (waiting ? `${waiting} ${stop}` : stop) : label;
  const caption = waiting || (on && !sample ? "Stop" : label);
  btn.classList.toggle("on", on);
  btn.classList.toggle("speech-waiting", !!waiting);
  btn.innerHTML = ic(waiting ? "refresh" : on && !sample ? "stop" : "volume", size) + (iconOnly ? "" : esc(caption));
  btn.setAttribute("aria-label", action);
  if (iconOnly) btn.dataset.tip = waiting || (on ? `${stop} (Escape)` : label);
}
function saveSelection() {
  profileLocal.setItem("ark.selection", JSON.stringify([...state.selection]));
  const draft = JSON.parse(state.geographicDraft || "null");
  if (draft?.regional?.some(id => !state.selection.has(id))) {
    draft.regional = draft.regional?.filter(id => state.selection.has(id));
    saveCoverageDraft(draft);
  }
  if (state.individualKiwix?.length) {
    state.individualKiwix = state.individualKiwix.filter(i => state.selection.has(i.id));
    profileLocal.setItem(individualKiwixKey(), JSON.stringify(state.individualKiwix));
  }
}
function catInfo(id) { return (state.catalog?.categories || []).find(c => c.id === id) || { id, title: id, icon: "folder" }; }

// Keep the mode outside the route hash so it survives navigation and reloads.
const incognito = window.arkIncognito || new URLSearchParams(location.search).get("incognito") === "1";
if (incognito) {
  const brand = $(".brand");
  brand.classList.add("incognito");
  brand.innerHTML = `${ic("incognito")}<span>Incognito</span>`;
  brand.dataset.tip = "Home · Ark won’t save visits or reading positions";
  brand.setAttribute("aria-label", brand.dataset.tip);
}
function pageTitle(title) { document.title = incognito ? "Incognito · " + title : title; }

// ---------- router ----------
const routes = { "": home, welcome, ask, translate: arkTranslate.screen, learn, calculators, library, parts, music, maps, manage, storage, downloads, copy, land, care, saved, documents, manuals: () => goReplace("#/documents"), about, settings, help, read, related, browse, workshop, radio, "weather-radio": weatherRadio, search: home };
// Home shortcuts and their tabs share a name and icon.
const sections = {
  home: ["search", "Search"], library: ["library", "Library"], ask: ["message", "Ask"],
  learn: ["cap", "Learn"], documents: ["file", "Documents"], saved: ["bookmark", "Saved"],
  maps: ["map", "Maps"], calculators: ["calculator", "Calculator"], translate: ["translate", "Translate"],
  radio: ["radio", "Radio"], music: ["music", "Music"]
};
let currentRoute = null;
function parseHash() {
  const h = location.hash.replace(/^#\/?/, "");
  const at = h.indexOf("?");
  const path = at < 0 ? h : h.slice(0, at);
  return { route: path.split("/")[0], params: new URLSearchParams(at < 0 ? "" : h.slice(at + 1)) };
}
// Every screen is one entry in the browser's history, so Back and Forward work
// across the whole app. Entries are numbered to know when either is possible.
let histAt = 0, histMax = +profileSession.getItem("ark.histMax") || 0, replacingEntry = false;
const nativeReplace = history.replaceState.bind(history);
history.replaceState = (s, t, u) => {
  nativeReplace({ ...(history.state || {}), ...(s || {}) }, t, u);
  if (u) toolbar.syncAddress(); // No hashchange for a filter, map or saved draft.
};
function goReplace(hash) { replacingEntry = true; location.replace(hash); }
// Filters update the current entry in place. Keep Back for page changes.
function replaceFilters(route, fields, state = null) {
  const p = new URLSearchParams();
  for (const [key, value] of Object.entries(fields)) if (value) p.set(key, value);
  history.replaceState(state, "", "#/" + route + (p.toString() ? "?" + p : ""));
}
function trackHistory() {
  const known = history.state?.ark;
  if (known) histAt = known;
  else {
    if (!replacingEntry || !histAt) { histAt += 1; histMax = histAt; }
    nativeReplace({ ...(history.state || {}), ark: histAt }, "");
  }
  replacingEntry = false;
  histMax = Math.max(histMax, histAt);
  profileSession.setItem("ark.histMax", histMax);
  $("#h-back").disabled = histAt <= 1;
  $("#h-fwd").disabled = histAt >= histMax;
  return !!known;
}
$("#h-back").onclick = () => history.back();
$("#h-fwd").onclick = () => history.forward();
function historyKeys(e) {
  if (e.defaultPrevented || e.altKey && (e.target.isContentEditable || e.target.closest?.("textarea,input"))) return;
  const back = (e.metaKey && e.key === "[") || (e.altKey && e.key === "ArrowLeft"), fwd = (e.metaKey && e.key === "]") || (e.altKey && e.key === "ArrowRight");
  if (back || fwd) { e.preventDefault(); back ? history.back() : history.forward(); }
}
window.addEventListener("keydown", historyKeys);
const scrollKey = () => "ark.scroll." + histAt;
function rememberScroll() {
  if (!histAt) return;
  let frac = 0;
  try { const d = $("#frame:not([sandbox])")?.contentDocument; if (d?.body) frac = readingPlace(d).fraction; } catch {}
  profileSession.setItem(scrollKey(), JSON.stringify({ y: document.scrollingElement.scrollTop, m: main.scrollTop, frac }));
}
function savedScroll() { try { return JSON.parse(profileSession.getItem(scrollKey())) || {}; } catch { return {}; } }

// ---------- Appearance ----------
const themeChoice = () => localStorage.getItem("ark.theme") || "auto";
const darkQuery = matchMedia("(prefers-color-scheme: dark)");
const isDark = () => themeChoice() === "dark" || (themeChoice() === "auto" && darkQuery.matches);
function themePage(doc, invert = true) {
  doc.getElementById("ark-dark")?.remove();
  doc.documentElement?.style.removeProperty("--ark-visited");
  if (!/html/i.test(doc.contentType || "") || !doc.body) return;
  const win = doc.defaultView, rgb = el => (win.getComputedStyle(el).backgroundColor.match(/[\d.]+/g) || []).map(Number);
  const bg = [doc.body, doc.documentElement].map(rgb).find(c => c.length === 3 || (c.length === 4 && c[3] > 0));
  if (bg && 0.2126 * bg[0] + 0.7152 * bg[1] + 0.0722 * bg[2] < 90) {
    doc.documentElement.style.setProperty("--ark-visited", getComputedStyle(document.documentElement).getPropertyValue("--visited-dark"));
    return; // already dark
  }
  if (!invert || !isDark()) return;
  const style = doc.createElement("style");
  style.id = "ark-dark";
  style.textContent = `html{filter:invert(.9) hue-rotate(180deg)!important;background:#fff!important}
    img:not([src*=".svg"]),picture,video,canvas,embed,object,iframe,[style*="background-image"]{filter:invert(1) hue-rotate(180deg)!important}`;
  (doc.head || doc.documentElement).append(style);
}
function themeMap(frame) {
  const win = frame.contentWindow, map = win?.__openzim_map;
  if (!map || win.matchMedia("(prefers-color-scheme: dark)").matches === isDark() && !frame._themed) return;
  const base = win.location.href.replace(/[#?].*$/, "").replace(/[^/]*$/, "");
  const abs = u => !u || u.includes("://") ? u : base + u.replace(/^\.\//, "");
  frame._themed = true;
  map.setStyle(`${base}assets/kiwix-${isDark() ? "dark" : "light"}`, { validate: false, transformStyle: (_, t) => ({ ...t, glyphs: abs(t.glyphs), sprite: abs(t.sprite),
    sources: Object.fromEntries(Object.entries(t.sources || {}).map(([k, v]) => [k, { ...v, ...(v.url ? { url: abs(v.url) } : {}), ...(v.tiles ? { tiles: v.tiles.map(abs) } : {}) }])) }) });
}
function themeSwitch() {
  const opt = [["auto", "monitor", "Automatic"], ["light", "sun", "Light"], ["dark", "moon", "Dark"]], c = themeChoice();
  return opt.map(([id, i, t]) => `<button data-theme-set="${id}" class="${c === id ? "on" : ""}" title="${t}" aria-label="${t}">${ic(i, "xs")}<span>${t}</span></button>`).join("");
}
function applyTheme() {
  const dark = isDark();
  if (window.arkTabs) window.webkit.messageHandlers.ark.postMessage({ dark });
  document.documentElement.dataset.theme = dark ? "dark" : "light";
  document.documentElement.style.colorScheme = dark ? "dark" : "light";
  $$(".theme-sw").forEach(el => { el.innerHTML = themeSwitch(); });
  try { const d = $("#frame:not([sandbox])")?.contentDocument; if (d) themePage(d); } catch {}
  const m = $("#mapf"); if (m) { try { themeMap(m); } catch {} }
}
darkQuery.addEventListener("change", applyTheme);
window.addEventListener("storage", e => { if (e.key === "ark.theme") applyTheme(); });
document.addEventListener("click", e => { const b = e.target.closest("[data-theme-set]"); if (b) { localStorage.setItem("ark.theme", b.dataset.themeSet); applyTheme(); } });
applyTheme();

// Screens wait for the server before drawing, and a slow answer for a screen
// left behind must not draw over the one the person went to. Each navigation
// is numbered; a screen asks onScreen() when it starts, and stops after each
// wait if another navigation has begun since.
let navSeq = 0;
function onScreen() { const seq = navSeq; return () => seq === navSeq; }

// Rasterize only local artwork. The Mac tab bar and the browser use the same
// favicon, including the installed collection's thumbnail when available.
function localIcon(src) {
  return src?.startsWith("/kiwix/") && new URL(src, location.origin).origin === location.origin ? src : "";
}
let tabSymbols;
async function tabIcon(route, params, symbol, seq, archive) {
  const colors = getComputedStyle(document.documentElement);
  const palette = colors.getPropertyValue("--tab-colors").split(",");
  const extras = { read: params.get("u")?.startsWith("/files/") ? "file" : "book", related: "graph", browse: "list", parts: "nut", land: "drive" };
  const name = extras[route] || symbol;
  const artwork = async url => {
    const image = new Image();
    image.src = url;
    await image.decode();
    return image;
  };
  let image;
  if (archive) {
    const src = (await archive)?.icon;
    if (localIcon(src)) image = await artwork(src).catch(() => null);
  }
  if (!image && name && route) {
    tabSymbols ||= fetch("/icons.svg").then(r => r.text()).then(s => new DOMParser().parseFromString(s, "image/svg+xml"));
    const shape = (await tabSymbols).getElementById("i-" + name);
    if (shape) {
      const tint = { search: 0, map: 1, message: 2, bookmark: 5, library: 3, file: 4, cap: 6, manual: 4, book: 0 };
      const bg = palette[tint[name] ?? name.length % palette.length].trim();
      const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="32" height="32" viewBox="0 0 32 32"><rect width="32" height="32" rx="7" fill="${esc(bg)}"/><g transform="translate(4 4)" fill="none" stroke="${esc(colors.getPropertyValue("--tab-icon").trim())}" stroke-linecap="round" stroke-linejoin="round" stroke-width="2">${shape.innerHTML}</g></svg>`;
      image = await artwork("data:image/svg+xml," + encodeURIComponent(svg));
    }
  }
  image ||= await artwork("/icon.svg");
  if (seq !== navSeq) return;
  const canvas = document.createElement("canvas");
  canvas.width = canvas.height = 32;
  canvas.getContext("2d").drawImage(image, 0, 0, 32, 32);
  const png = canvas.toDataURL();
  $('link[rel="icon"]').href = png;
  if (window.arkTabs) window.webkit.messageHandlers.ark.postMessage({ favicon: png.split(",")[1] });
}

async function render() {
  if (currentRoute === "documents" && fileEditor.current()) {
    try { await fileEditor.flush(); }
    catch (e) {
      if (!await modal({ title:"Leave without saving?", body:esc(e.message) + " Stay to retry or save a copy.", cancel:"Stay", ok:"Discard changes", danger:true })) {
        nativeReplace(null,"",fileURL(fileEditor.current()));
        return;
      }
      fileEditor.discard();
    }
  }
  if (currentRoute === "maps" && await liveTools()?.canLeave() === false) return;
  if (currentRoute === "calculators") {
    try { await calculatorView.flush(true); }
    catch (e) {
      if (!await modal({title:"Leave without saving?",body:esc(e.message) + " Use File to save a copy before leaving.",cancel:"Stay",ok:"Discard changes",danger:true})) {
        nativeReplace(null,"",calculatorView.currentURL());
        return;
      }
      calculatorView.discard();
    }
  }
  $("#setup-colors")?.clearPreview?.();
  refreshUnits();
  const seq = ++navSeq;
  rememberScroll();
  arkReaderZoom.close();
  const gift = state.status?.gift;
  $("#top").inert = !!gift;
  document.body.classList.toggle("gift-setup", !!gift);
  if (gift) {
    const { route, params } = parseHash();
    const step = params.get("setup");
    const allowed = route === "manage" && !params.has("tab") && !params.has("cat") &&
      contentSetupSteps.some(([id]) => id === step);
    if (!allowed && route !== "welcome") nativeReplace(null, "", "#/welcome");
    else if (allowed && !activeProfile?.color && step !== "color") nativeReplace(null, "", "#/manage?setup=color");
  }
  const returning = trackHistory();
  const { route, params } = parseHash();
  if (state.setupEdit && (route !== "manage" || !params.has("setup"))) {
    for (const id of state.setupEdit.removed) state.selection.add(id);
    state.setupEdit = null;
  }
  const fn = Object.prototype.hasOwnProperty.call(routes, route) ? routes[route] : home;
  currentRoute = route;
  const here = route === "search" || !route ? "home" : route === "weather-radio" ? "radio" : route === "manuals" ? "documents" : route;
  $$(".more-links a").forEach(a => a.classList.toggle("active", a.dataset.route === here));
  const nav = $(".more-links a.active");
  const symbol = sections[here]?.[0] || nav?.querySelector("use")?.getAttribute("href")?.split("#i-")[1];
  const label = sections[here]?.[1] || nav?.querySelector("span")?.textContent;
  const titles = { read: "Reader", related: "Related pages", browse: "Browse", land: "Land Ark", parts: "Parts & materials", "weather-radio": "Weather Radio" };
  const detail = route === "read" ? params.get("t") || params.get("u")?.split("/").pop()
    : here === "home" ? params.get("q") : here === "maps" ? params.get("label") || params.get("q") : "";
  pageTitle(detail || titles[route] || label || "Ark");
  const book = ["read", "related"].includes(route) ? /^\/kiwix\/content\/([^/?#]+)/.exec(params.get("u") || "")?.[1]
    : route === "browse" ? params.get("book") : "";
  const resolve = book && book === arkAddress.stem(book);
  const archive = book && api(resolve ? "/api/library?wait=1" : "/api/library").then(lib => arkAddress.archive(lib.books, book));
  tabIcon(route, params, symbol, seq, archive).catch(() => {});
  document.body.classList.toggle("no-tb-search", here === "home" || here === "library" || here === "welcome");
  arkTranslate.close();
  toolbar.setPage();
  toolbar.syncAddress(true);
  showMore(false);
  main.className = "";
  main.onclick = null;
  stopPolling();
  arkSpeech.stop();
  arkSpeech.cancelDictation();
  unwatchChat();
  try {
    // Public addresses omit the release. Resolve it before opening the
    // reader, using the same library lookup as the tab artwork.
    if (resolve) {
      const installed = await archive;
      if (seq !== navSeq) return;
      if (!installed) throw Error("This collection isn’t installed in this Ark.");
      if (book !== installed.name) {
        if (route === "browse") params.set("book", installed.name);
        else params.set("u", installed.link + params.get("u").slice(("/kiwix/content/" + book).length));
        history.replaceState(null, "", "#/" + route + "?" + params);
      }
    }
    await fn(params, returning);
  } catch (e) { if (seq === navSeq) main.innerHTML = `<div class="notice error">${esc(e.message)}</div>`; }
  if (seq !== navSeq) return; // another screen has taken over
  if (route !== "read" && route !== "translate") arkTranslate.bind();
  updatePageContext();
  if (main.className !== "full") {
    main.insertAdjacentHTML("afterbegin", '<div id="ark-notices" aria-live="polite"></div>');
    drawNotices();
  }
  if (returning) { const s = savedScroll(); document.scrollingElement.scrollTop = s.y || 0; main.scrollTop = s.m || 0; }
  else if (!returning) { document.scrollingElement.scrollTop = 0; main.scrollTop = 0; }
  arkLinks.recordOpened();
}
function passageReminder() {
  const s = state.status;
  if (!s?.passagePrompt || incognito || s.gift || !["", "library", "ask"].includes(currentRoute)) return "";
  const floating = s.mode?.state === "floating", resume = s.passagePrompt === "resume";
  return `<div class="notice stack" id="passage-reminder">
    <div><b>${resume ? "Passage indexing is paused" : "Help Ask find passages by meaning"}</b>
      <div class="small">Ark indexes your library on this Mac so Ask can find relevant paragraphs even when the words differ. It uses the graphics processor and disk space while Ark is open. Large libraries can take days. Ark saves progress and pauses for downloads and replies.
      ${floating ? 'Writing the index can wear down this external drive. You can <a href="#/land">copy Ark to this Mac</a> first.' : ""} You can pause or choose collections in <a href="#/care">Care &amp; Updates</a>.</div></div>
    <div class="row wrap">
      <button class="btn primary small" data-passage="start">${resume ? "Resume indexing" : "Start indexing"}</button>
      <button class="btn small" data-passage="day">Remind me in a day</button>
      <button class="btn small" data-passage="week">In a week</button>
      <button class="btn small" data-passage="never">Don’t remind me</button>
    </div>
  </div>`;
}

async function answerPassageReminder(choice) {
  const buttons = $$("#passage-reminder button");
  for (const button of buttons) button.disabled = true;
  try {
    await api("/api/passages/settings", choice === "start" ? { paused: false } : { remind: choice });
    statusChange++;
    state.status.passagePrompt = "";
    drawNotices();
    if (choice === "start") toast("Indexing enabled. See progress in Care & Updates.");
  } catch (e) {
    for (const button of buttons) button.disabled = false;
    toast(e.message);
  }
}

const fileCheck = { running: null, error: "", clear: false };
function drawNotices() {
  const box = $("#ark-notices");
  if (!box) return;
  if (state.status?.driveMissing) { box.innerHTML = ""; return; }
  const notices = state.status?.notices || [];
  const warning = fileCheck.running || notices.find(n => n.action === "check-files");
  const other = notices.filter(n => n.action !== "check-files");
  const welcomeReady = !incognito && state.status && !state.status.gift && currentRoute !== "welcome" && profileLocal.getItem(setupWelcomeKey()) === "ready";
  box.innerHTML = (fileCheck.clear ? `<div class="notice notice-all-clear"><span class="row">${ic("check", "sm")}All clear. Your library files are intact.</span></div>`
    : fileCheck.running ? `<div class="notice warn"><span class="row notice-checking">${ic("refresh", "sm")}Checking your library files…</span></div>`
    : warning ? `<div class="notice notice-row ${fileCheck.error ? "error" : "warn"}"><span>${esc(fileCheck.error || warning.text)}</span><button class="btn small" id="notice-check-files">${esc(fileCheck.error ? "Retry" : warning.label)}</button></div>`
    : "") + other.map(n => `<div class="notice notice-row ${n.level === "error" ? "error" : "warn"}"><span>${esc(n.text)}</span>${n.link ? `<a class="btn small" href="${esc(n.link)}">${esc(n.label)}</a>` : ""}</div>`).join("")
    + (welcomeReady ? '<div class="notice notice-row"><span>Your Ark is ready to explore.</span><a class="btn small" href="#/welcome?ready">Explore Ark</a></div>' : "")
    + (!warning && !welcomeReady ? passageReminder() : "");
  for (const el of $$("[data-passage]", box)) el.onclick = () => answerPassageReminder(el.dataset.passage);
  const button = $("#notice-check-files", box);
  if (button) button.onclick = () => checkFilesFromNotice(warning);
}
window.addEventListener("storage", e => {
  if (state.status && e.key === profileLocal.key(setupWelcomeKey())) drawNotices();
});
async function checkFilesFromNotice(warning) {
  if (fileCheck.running) return;
  fileCheck.running = warning;
  fileCheck.error = "";
  drawNotices();
  try {
    const { jobId } = await api("/api/health/check", {});
    let job;
    do {
      await new Promise(resolve => setTimeout(resolve, 750));
      const { jobs } = await api("/api/jobs");
      job = jobs.find(j => j.id === jobId);
    } while (job?.state === "queued" || job?.state === "running");
    if (job?.state === "canceled") throw new Error("The file check was paused.");
    if (job?.state === "failed") throw new Error(job.error || "The file check failed.");
    if (!job) {
      // Downloads can clear a finished job before the next poll.
      const { report, unclean } = await api("/api/health");
      if (unclean || !report?.full) throw new Error("Ark couldn't confirm the file check.");
    }
    const status = await loadStatus();
    if (!status) throw new Error("Ark couldn't refresh the file check result.");
    if (!status.driveMissing && !status.problems && !status.notices.some(n => n.action === "check-files")) {
      fileCheck.clear = true;
      setTimeout(() => { fileCheck.clear = false; drawNotices(); }, 3000);
    }
  } catch (e) { fileCheck.error = e.message || "The file check failed."; }
  finally { fileCheck.running = null; drawNotices(); }
}
window.addEventListener("hashchange", render);

// ---------- Header ----------
function showMore(open) {
  const m = $("#more-menu"), b = $("#more-btn");
  m.hidden = !open;
  b.setAttribute("aria-expanded", open ? "true" : "false");
  if (open) $$(".theme-sw", m).forEach(el => { el.innerHTML = themeSwitch(); });
}
$("#more-btn").onclick = e => { e.stopPropagation(); if ($("#more-menu").hidden) showActivity(false); showMore($("#more-menu").hidden); };
document.addEventListener("click", e => { if (!e.target.closest(".tb-more") || e.target.closest(".more-links a")) showMore(false); });
document.addEventListener("keydown", e => {
  if (e.defaultPrevented) return;
  if (e.key === "Escape" && !$("#more-menu").hidden) { showMore(false); $("#more-btn").focus(); }
  // "/" or Command-K jumps to search, like most search-first apps. Maps keeps "/" for its own search.
  const typing = /^(INPUT|TEXTAREA|SELECT)$/.test(document.activeElement?.tagName || "") || document.activeElement?.isContentEditable;
  const slash = e.key === "/" && !typing && !e.metaKey && !e.ctrlKey && currentRoute !== "maps", cmdK = e.metaKey && e.key === "k";
  if (e.metaKey && e.key === "l") { e.preventDefault(); toolbar.focusAddress(); return; }
  if (slash || cmdK) { e.preventDefault(); toolbar.focusSearch(); }
});
if (window.arkWindowControls) document.documentElement.classList.add("window-controls");
const bookmarks = setupBookmarks();
const toolbar = setupToolbar();
arkInspect.start();
attachSearch($("#tb-search"));

// ---------- Background work ----------
// Everything Ark is doing in the background — downloads, copies, building the
// search index, loading the AI model, starting up — behind one button in the
// top bar, which spins while anything runs and opens to show progress and how
// long each is expected to take.
const activity = { items: [], timer: 0, doneAt: 0 };
function fmtLeft(a) {
  if (a.seconds > 0) {
    const left = `${a.guess ? "about " : ""}${fmtDuration(a.seconds)} left`;
    if (a.seconds < 600) return left;
    const at = new Date(Date.now() + a.seconds * 1000).toLocaleTimeString([], { hour: "numeric", minute: "2-digit" });
    return `${left} · done around ${at}`;
  }
  if (a.state === "queued") return "Waiting its turn";
  if (a.state === "waiting") return "Paused";
  if (a.fraction != null) return "Estimating time…";
  return a.elapsed > 2 ? `Running for ${fmtDuration(a.elapsed)}` : "Just started";
}
function activityRow(a) {
  const pct = a.fraction != null && (a.state === "running" || a.fraction > 0) ? Math.round(a.fraction * 100) : null;
  const size = a.unit === "bytes" && a.total ? (a.done ? `${fmtBytes(a.done)} of ${fmtBytes(a.total)}` : fmtBytes(a.total)) : "";
  const meta = [pct != null ? `${pct}%` : "", size].filter(Boolean).join(" · ");
  return `<div class="act-item ${esc(a.state)}">
    <div class="act-head"><b>${esc(a.title)}</b><span class="act-time">${esc(fmtLeft(a))}</span></div>
    ${a.detail ? `<div class="act-detail">${esc(a.detail)}</div>` : ""}
    ${pct == null && a.state !== "running" ? "" : `<div class="act-bar ${pct == null ? "indet" : ""}" role="progressbar" aria-label="${esc(a.title)}" ${pct != null ? `aria-valuenow="${pct}" aria-valuemin="0" aria-valuemax="100"` : ""}><span style="width:${pct ?? 0}%"></span></div>`}
    <div class="act-foot"><span>${esc(meta)}</span><span class="act-acts">${a.link ? `<a href="${esc(a.link)}" data-act-open>Open</a>` : ""}${a.cancel ? `<button class="linkish" data-act-stop="${esc(a.cancel)}">Stop</button>` : ""}</span></div>
  </div>`;
}
function drawActivity() {
  const items = activity.items, box = $("#tb-act"), btn = $("#act-btn"), panel = $("#act-panel");
  const finishing = !items.length && Date.now() - activity.doneAt < 4000;
  box.hidden = !items.length && !finishing && panel.hidden;
  box.classList.toggle("busy", items.some(a => a.state === "running"));
  box.classList.toggle("finished", !items.length);
  $("#act-n").textContent = items.length > 1 ? items.length : "";
  const first = items[0];
  btn.dataset.tip = first ? `${first.title}${first.seconds > 0 ? ` · ${fmtLeft(first).split(" · ")[0]}` : ""}${items.length > 1 ? ` (+${items.length - 1} more)` : ""}` : "All done";
  btn.setAttribute("aria-label", first ? `Background work: ${items.length} running` : "Background work: all done");
  if (panel.hidden) return;
  panel.innerHTML = `<div class="act-top"><b>${items.length ? "Working in the background" : "All done"}</b><span class="muted small">${items.length ? `${items.length} ${items.length === 1 ? "task" : "tasks"}` : ""}</span></div>
    ${items.length ? items.map(activityRow).join("") : `<p class="muted small act-empty">Nothing is running right now.</p>`}
    <p class="act-note small muted">Times are estimated from how fast each has gone so far.</p>`;
}
async function pollActivity() {
  clearTimeout(activity.timer);
  try {
    const r = await api("/api/activity");
    if (activity.items.length && !r.items.length) activity.doneAt = Date.now();
    activity.items = r.items || [];
    if (currentRoute !== "ask") $("#ask-dot").hidden = !r.unreadChats; // Ask keeps it up to date itself
    drawActivity();
  } catch (e) {}
  const open = !$("#act-panel").hidden;
  activity.timer = setTimeout(pollActivity, activity.items.length || open ? 1500 : 5000);
}
function showActivity(open) {
  const p = $("#act-panel");
  p.hidden = !open;
  $("#act-btn").setAttribute("aria-expanded", open ? "true" : "false");
  if (open) { showMore(false); drawActivity(); pollActivity(); } else drawActivity();
}
$("#act-btn").onclick = e => { e.stopPropagation(); showActivity($("#act-panel").hidden); };
$("#act-panel").onclick = async e => {
  e.stopPropagation();
  if (e.target.closest("[data-act-open]")) return showActivity(false);
  const stop = e.target.closest("[data-act-stop]")?.dataset.actStop;
  if (stop) { await api(`/api/jobs/${stop}/cancel`, {}).catch(err => toast(err.message)); pollActivity(); }
};
document.addEventListener("click", e => { if (!$("#act-panel").hidden && !e.target.closest(".tb-act")) showActivity(false); });
document.addEventListener("keydown", e => { if (e.key === "Escape" && !$("#act-panel").hidden) { showActivity(false); $("#act-btn").focus(); } });
pollActivity();
arkLinks.watch(document); // links to the web anywhere in Ark open in Ark when they can

// In the Mac app the header also acts as a title bar: drag it to move the window, double-click to zoom.
{
  const native = () => window.webkit?.messageHandlers?.ark;
  const bare = e => !e.target.closest("a, button, input, select, textarea, label, form, .more-menu, .suggest-box, [data-tip]");
  $("#top").addEventListener("mousedown", e => { if (e.button === 0 && bare(e) && native()) native().postMessage("drag"); });
  $("#top").addEventListener("dblclick", e => { if (bare(e) && native()) native().postMessage("zoom"); });
}

let pollTimer = null;
function startPolling(fn, ms = 1000) { stopPolling(); pollTimer = setInterval(fn, ms); }
function stopPolling() { clearInterval(pollTimer); pollTimer = null; }

// Screens use the status Ark refreshes every few seconds, so moving between
// them doesn't wait on the server; only the first screen fetches it.
let statusAt = 0, statusChange = 0;
const offlineMode = $("#offline-mode");
function canDownload() { return !state.status?.offline && navigator.onLine !== false; }
function updateInternetControls() {
  const offline = state.status.offline;
  document.body.classList.toggle("offline", offline);
  $("#more-btn").dataset.tip = offline ? "More · Offline mode" : "More";
  if ($("#wnet")) {
    $("#wnet").disabled = offline;
    $("#wpi").disabled = offline && !$("#wmodel option:not(:disabled):not([value=''])");
    if (offline) $("#wnet").checked = false;
  }
  if ($("#storage") && currentRoute === "manage") { drawStorage(); drawCats(); }
  if ($("#cupd")) { drawUpdates(); drawHealth(); }
  $$(".coverage").forEach(panel => panel.dispatchEvent(new Event("connectivity")));
}
offlineMode.onchange = async () => {
  offlineMode.disabled = true;
  try {
    const { offline } = await api("/api/offline", { offline: offlineMode.checked });
    state.status.offline = offline;
    updateInternetControls();
    toast(offline ? "Offline mode on. Internet downloads paused." : "Offline mode off. Resume paused downloads in Downloads.");
  } catch (e) { toast(e.message, 5000); }
  finally { statusChange++; offlineMode.checked = state.status.offline; offlineMode.disabled = false; }
};
for (const event of ["online", "offline"]) window.addEventListener(event, () => {
  if (state.status) updateInternetControls();
});
async function currentStatus() {
  if (state.status && Date.now() - statusAt < 15000) return;
  await loadStatus();
}
const contentLabel = () => state.status?.hasContent === false ? "Setup" : "Get Content";
async function loadStatus() {
  try {
    const change = statusChange;
    const status = await api("/api/status");
    // Ignore polls that overlapped a local change.
    if (change !== statusChange || state.status && offlineMode.disabled) return;
    if (state.status?.gift && !status.gift && !state.setupEdit?.saving) {
      // Another window completed the library-wide handoff.
      nativeReplace(null, "", "#/library");
      location.reload();
      return;
    }
    const changed = status.offline !== state.status?.offline;
    const noticesChanged = status.passagePrompt !== state.status?.passagePrompt || status.driveMissing !== state.status?.driveMissing || JSON.stringify(status.notices) !== JSON.stringify(state.status?.notices);
    offlineMode.disabled = false;
    state.status = status;
    toolbar.refreshSearchMode($("#tb-search"));
    const label = contentLabel();
    for (const el of $$("[data-content-label]")) {
      if (el.textContent === label) continue;
      el.textContent = label;
      if (currentRoute === "manage" && el.matches("h1")) pageTitle(label);
    }
    if (changed) {
      offlineMode.checked = status.offline;
      updateInternetControls();
    }
    statusAt = Date.now();
    const s = state.status;
    $("#drive-lost").hidden = !s.driveMissing;
    if (s.driveMissing && s.libraryImage) $("#drive-lost").textContent = "The library drive was disconnected. Plug it back in, then quit and reopen Ark.";
    const music = $("#home-music");
    if (music) music.hidden = !s.music;
    const care = (s.problems || 0) + (s.offline ? 0 : s.updates || 0), badge = $("#care-badge");
    badge.hidden = !care; badge.textContent = care;
    $("#more-dot").hidden = !care && $("#jobs-badge").hidden;
    const floating = s.mode?.state === "floating";
    $("#more-status").innerHTML = `<div class="more-library"><b>${esc(s.name)}</b>
      <button class="more-mode${floating ? " floating" : ""}" data-mode title="What does this mean?">${ic(floating ? "sailboat" : "anchor", "sm")}${floating ? "Floating" : "Landed"}</button>
      ${floating ? `<button class="btn small" data-eject>${ic("eject", "sm")}Eject drive</button>` : ""}</div>
      <div>${fmtBytes(s.installedBytes)} of content · ${fmtBytes(s.disk?.free)} free</div>`;
    if (noticesChanged && !fileCheck.running) drawNotices();
    return status;
  } catch (e) { /* server restarting */ }
}
async function loadCatalog(force) {
  if (!state.catalog || force) state.catalog = await api("/api/catalog");
  const draft = JSON.parse(state.geographicDraft || "null");
  if (draft?.majorStreets && state.catalog.items.some(i => i.majorOf === draft.majorStreets)) {
    if (state.selection.delete(draft.majorStreets)) state.selection.add("major-" + draft.majorStreets);
    upgradeMapDraft(draft);
    saveCoverageDraft(draft);
    saveSelection();
  }
  return state.catalog;
}
setInterval(loadStatus, 5000);
setInterval(async () => {
  if (!state.status) return;
  try {
    const { jobs } = await api("/api/jobs");
    state.jobs = jobs;
    const active = jobs.filter(j => j.state === "running" || j.state === "queued").length;
    const b = $("#jobs-badge");
    b.hidden = !active;
    b.textContent = active;
    $("#more-dot").hidden = b.hidden && $("#care-badge").hidden;
    await checkSetupWelcome(jobs);
  } catch (e) {}
}, 2000);

// ---------- Landed / Floating ----------
function floatingBanner() {
  const s = state.status;
  if (s?.mode?.state !== "floating" || profileSession.getItem("ark.floatingDismissed")) return "";
  const m = s.mode;
  const body = m.landedExists
    ? `<b>This Ark is floating, and a landed copy is already on this computer.</b> The landed copy runs much faster.`
    : `<b>This Ark is floating</b> on ${esc(m.volume)}. USB drives are slow, so land it on this computer to speed up search and shorten the wait for answers in Ask. You'll also keep your own backup.`;
  const actions = m.landedExists
    ? `${m.canOpenLanded ? `<button class="btn primary small" data-open-landed>Open landed Ark</button>` : ""}<a class="btn small" href="#/land">Update it from this drive</a>`
    : `<a class="btn primary small" href="#/land">Land this Ark</a>`;
  return `<div class="notice floating-banner"><div>${body}</div><div class="row">${actions}<button class="icon-btn" data-dismiss-floating title="Dismiss">${ic("x", "sm")}</button></div></div>`;
}
async function explainMode() {
  const m = state.status.mode, floating = m.state === "floating";
  const go = await modal(floating ? {
    title: "This Ark is floating",
    body: `<p>It's running directly from <b>${esc(m.volume)}</b>, an external drive. USB drives slow down search and model loading. Unplugging the drive stops Ark.</p>
      <p><b>Landing</b> copies Ark onto this computer. It then runs at full speed without the drive, and you keep your own backup. The drive isn't changed, so you can still pass it on.</p>`,
    ok: m.landedExists ? "Update landed Ark" : "Land this Ark", cancel: "Not now" } : {
    title: "This Ark is landed",
    body: `<p>It lives on this computer's own disk, so it runs at full speed and doesn't need any external drive.</p>
      <p>To back it up or give someone a copy, use <b>Copy to Drive</b>. That copy will be <b>floating</b> until its owner lands it on their computer.</p>`,
    ok: "Got it", cancel: "" });
  if (go === true && floating) location.hash = "#/land";
}
async function ejectThisDrive() {
  const m = state.status.mode;
  const ok = await modal({ title: `Eject ${m.volume}?`, body: "Ark will close and the drive will eject a few seconds later. Wait for it to disappear from Finder before unplugging.", ok: "Close Ark and eject" });
  if (!ok) return;
  try { await api("/api/eject", {}); main.innerHTML = `<h1>Closing…</h1><p class="muted">The drive will eject in a few seconds.</p>`; }
  catch (e) { toast(e.message, 6000); }
}
document.addEventListener("click", async e => {
  if (e.target.closest("[data-mode]")) return explainMode();
  if (e.target.closest("[data-eject]")) return ejectThisDrive();
  if (e.target.closest("[data-dismiss-floating]")) {
    profileSession.setItem("ark.floatingDismissed", "1");
    e.target.closest(".floating-banner").remove();
  }
  if (e.target.closest("[data-open-landed]")) {
    try { await api("/api/land/open", {}); main.innerHTML = `<h1>Opening your landed Ark…</h1><p class="muted">This window will close. You can then eject this drive.</p>`; }
    catch (err) { toast(err.message, 5000); }
  }
});

async function land() {
  const live = onScreen(); // see render()
  await currentStatus();
  if (!live()) return;
  await loadCatalog(true);
  if (!live()) return;
  const s = state.status, m = s.mode;
  if (m.state === "landed") {
    main.innerHTML = `<h1 class="ttl">${ic("anchor", "lg")}This Ark is landed</h1>
      <p class="muted">It lives on this computer's own disk at <code>${esc(s.root)}</code>, so searches run and models load at full speed, and it doesn't need any external drive.</p>
      <h2>Launch a floating copy</h2><p class="muted">A floating Ark is one on a USB stick or external drive. It's how you back up your Ark or pass it to someone else, who can land it on their own computer.</p>
      <a class="btn primary" href="#/copy">Copy to a drive</a>`;
    return;
  }
  landState.sel = null;
  main.innerHTML = `<h1>${m.landedExists ? "Update your landed Ark" : "Land this Ark"}</h1>
    <p class="muted">This Ark is floating on <b>${esc(m.volume)}</b>. Landing copies it to <code>${esc(m.landedRoot)}</code>, where it runs much faster and no longer needs the drive. Pick what to bring; you can land more any time, and the drive isn't changed.</p>
    <div id="lwarn"></div><div class="card" id="lmeter"></div>
    <div class="row wrap" style="margin:14px 0"><span class="muted small">Quick picks:</span>
      <button class="btn small" data-pick="suggested">Suggested</button><button class="btn small" data-pick="all">Everything missing</button><button class="btn small" data-pick="none">Nothing new</button></div>
    <div id="lclean"></div><div id="ljobs"></div><div id="lcats"></div><div class="actionbar" id="actionbar"></div>`;
  main.querySelector(".row.wrap").onclick = e => {
    const pick = e.target.dataset.pick; if (!pick) return;
    const items = landState.plan.items.filter(landable);
    landState.sel = new Set(pick === "none" ? [] : items.filter(i => pick === "all" || i.suggested).map(i => i.id));
    drawLand();
  };
  await refreshLand();
  if (!live()) return;
  startPolling(drawLandJobs, 1000);
}

const landState = { plan: null, landedOpen: false, sel: null, done: "" };
const landable = i => ["new", "partial", "update"].includes(i.status);
async function refreshLand() {
  const r = await api("/api/land/plan");
  landState.plan = r.plan; landState.landedOpen = r.landedOpen;
  const can = new Set(r.plan.items.filter(landable).map(i => i.id));
  landState.sel = landState.sel ? new Set([...landState.sel].filter(id => can.has(id))) : new Set(r.plan.items.filter(i => i.suggested).map(i => i.id));
  await loadStatus();
  drawLand();
  drawLandJobs();
}
function landTotals() {
  const p = landState.plan;
  const copy = p.items.filter(i => landState.sel.has(i.id)).reduce((a, i) => a + i.remaining, 0);
  const total = copy + (p.appNeeded ? p.appBytes : 0);
  return { copy, total, after: p.free - total, fits: total + p.margin <= p.free, comfy: p.free - total >= p.reserve };
}
// Landed items a current choice makes redundant (other flavours, covered shelves).
function replacedItems() {
  const items = landState.plan.items, have = i => landState.sel.has(i.id) || ["landed", "landedNewer"].includes(i.status);
  return items.filter(old => ["landed", "landedNewer", "landedOnly"].includes(old.status)).flatMap(old => {
    const by = items.find(o => o.id !== old.id && have(o) && ((old.group && o.group === old.group && landState.sel.has(o.id)) || (o.covers || []).includes(old.id)));
    return by ? [{ id: old.id, title: old.title, kind: "replaced", size: old.landedSize, onDrive: old.status !== "landedOnly", reason: `Replaced by “${by.title}”.` }] : [];
  });
}
function drawLand() {
  if (currentRoute !== "land" || !$("#lmeter")) return;
  const p = landState.plan, t = landTotals();
  const pct = n => (100 * Math.max(0, n) / p.total).toFixed(2) + "%";
  const other = Math.max(0, p.total - p.free - p.landedBytes);
  $("#lwarn").innerHTML = landState.landedOpen ? `<div class="notice warn">Your landed Ark is open. Close it before landing or removing anything.</div>` : "";
  $("#lmeter").innerHTML = `<div class="row"><b>This computer</b><span class="spacer"></span><span style="${t.fits ? "" : "color:var(--danger);font-weight:600"}">${fmtBytes(p.free)} free</span></div>
    <div class="meter" style="margin-top:10px"><div class="used" style="width:${pct(other)}"></div><div class="ark" style="width:${pct(p.landedBytes)}"></div><div class="${t.fits ? "sel" : "over"}" style="width:${pct(Math.min(t.total, p.free))}"></div></div>
    <div class="legend"><span><i style="background:#9b978c"></i>Other files ${fmtBytes(other)}</span><span><i style="background:var(--accent)"></i>Landed ${fmtBytes(p.landedBytes)}</span><span><i style="background:#d99a2b"></i>To land ${fmtBytes(t.total)}</span></div>`;
  const clean = [...p.cleanup, ...replacedItems()];
  const short = t.fits ? (t.comfy ? 0 : p.reserve - t.after) : t.total + p.margin - p.free;
  const dahlia = state.status.tools?.dahlia;
  $("#lclean").innerHTML = clean.length || short > 0 ? `<h2>Make room</h2><div class="card stack">
    ${short > 0 ? `<div class="${t.fits ? "muted" : ""}">${t.fits ? `This leaves only ${fmtBytes(t.after)} free. Freeing ${fmtBytes(short)} would keep ${fmtBytes(p.reserve)} spare.` : `<b>You need ${fmtBytes(short)} more space</b> for this selection. Bring less, delete something below, or clear other files.`}</div>` : ""}
    ${clean.map(c => `<div class="row split"><div><b>${esc(c.title)}</b> <span class="pill">${fmtBytes(c.size)}</span><div class="small muted">${esc(c.reason)}</div></div>
      <button class="btn small danger" data-clean="${esc(c.id)}" data-kind="${esc(c.kind)}">Delete…</button></div>`).join("")}
    ${short > 0 ? (dahlia ? `<button class="btn" data-dahlia>Find large files with Dahlia</button>` : `<div class="small muted">To find large files, open System Settings → General → Storage.</div>`) : ""}</div>` : "";
  const groups = {};
  for (const i of p.items) (groups[i.category] ||= []).push(i);
  const pills = { new: "", partial: `<span class="pill warn">Partly copied</span>`, update: `<span class="pill warn">Newer on this drive</span>`, landed: `<span class="pill ok">${ic("anchor", "xs")}Landed</span>`, landedNewer: `<span class="pill ok">${ic("anchor", "xs")}Newer version landed</span>`, landedOnly: `<span class="pill ok">${ic("anchor", "xs")}Only on this computer</span>` };
  $("#lcats").innerHTML = !p.items.length ? `<div class="notice">This drive has only the Ark app so far. Land it, then use <b>Get Content</b> to download onto this computer.</div>` :
    state.catalog.categories.filter(c => groups[c.id]).map(c => `<h2 class="ttl">${ic(c.icon)}${esc(c.title)}</h2>` + groups[c.id].map(i => {
      const can = landable(i), there = !can;
      const chosen = new Set([...landState.sel, ...p.items.filter(x => !landable(x)).map(x => x.id)]);
      const by = can ? p.items.find(o => o.id !== i.id && chosen.has(o.id) && (o.covers || []).includes(i.id)) : null;
      const on = landState.sel.has(i.id) && !by;
      return `<label class="item ${on ? "selected" : ""} ${by ? "included" : ""}" ${by ? `data-tip="This is included via ${esc(by.title)}"` : ""}><input type="checkbox" data-id="${esc(i.id)}" ${on || (there && !by) ? "checked" : ""} ${can && !by ? "" : "disabled"} ${by ? "data-half" : ""}>
        <div class="main"><div class="row"><h3>${esc(i.title)}</h3><span class="spacer"></span><span class="sz">${fmtBytes(can ? i.remaining : i.landedSize || i.size)}</span></div>
        ${i.reason ? `<div class="desc">${esc(i.reason)}</div>` : ""}
        <div class="meta">${i.suggested ? `<span class="pill ok">Suggested</span>` : ""}${pills[i.status]}
          ${there ? `<button class="btn small danger" type="button" data-clean="${esc(i.id)}" data-kind="landed">Remove from this computer…</button>` : ""}</div></div></label>`;
    }).join("")).join("");
  markHalfChecked($("#lcats"));
  const n = landState.sel.size, active = landState.active;
  const what = n ? `${n} item${n > 1 ? "s" : ""}${p.appNeeded ? " and the app" : ""}` : (p.appNeeded ? "The Ark app" : "Nothing new");
  $("#actionbar").innerHTML = `<div><b>${esc(what)}${t.total ? ` · ${fmtBytes(t.total)}` : ""}</b>
    <div class="small muted">${!t.total ? "Everything you selected is already here." : t.fits ? `${fmtBytes(t.after)} will be left free.` : `<span style="color:var(--danger)">Doesn't fit yet: ${fmtBytes(t.total + p.margin - p.free)} too much.</span>`}</div></div>
    <span class="spacer"></span>${p.appLanded && !p.appNeeded && !active ? `<button class="btn big" data-open-landed>Open landed Ark</button>` : ""}
    <button class="btn primary big" id="golanding" ${t.total && t.fits && !landState.landedOpen ? "" : "disabled"}>Land</button>`;
  $("#golanding").onclick = async () => {
    try { await api("/api/land", { app: p.appNeeded, ids: [...landState.sel] }); landState.sel = new Set(); toast("Landing started"); drawLand(); drawLandJobs(); }
    catch (e) { toast(e.message, 5000); }
  };
  $("#lcats").onchange = e => {
    const id = e.target.dataset.id; if (!id) return;
    const it = p.items.find(i => i.id === id);
    if (e.target.checked) {
      landState.sel.add(id);
      for (const o of p.items) if (o.id !== id && landable(o) && ((it.group && o.group === it.group) || (it.covers || []).includes(o.id))) landState.sel.delete(o.id);
    } else landState.sel.delete(id);
    drawLand();
  };
  main.onclick = async e => {
    if (e.target.closest("[data-dahlia]")) { e.preventDefault(); api("/api/tools/dahlia", {}).catch(err => toast(err.message, 5000)); return; }
    const b = e.target.closest("[data-clean]"); if (!b) return;
    e.preventDefault();
    const id = b.dataset.clean, kind = b.dataset.kind;
    const c = [...p.cleanup, ...replacedItems()].find(x => x.id === id && x.kind === kind);
    const it = p.items.find(i => i.id === id);
    const title = c?.title || it.title, size = c?.size ?? it.landedSize, onDrive = c ? c.onDrive : it.status !== "landedOnly";
    const ok = await modal({ title: `Delete ${title}?`, ok: "Delete", danger: true,
      body: `This permanently deletes ${fmtBytes(size)} from this computer. ${onDrive ? "It's still on this drive, so you can land it again." : "<b>This is the only copy Ark knows about.</b> You'd need internet or another drive to get it back."}` });
    if (!ok) return;
    try { await api("/api/land/remove", { id, kind: kind === "partial" ? "partial" : "landed" }); toast("Deleted"); await refreshLand(); }
    catch (err) { toast(err.message, 5000); }
  };
}
async function drawLandJobs() {
  if (currentRoute !== "land") return;
  let jobs;
  try { jobs = (await api("/api/jobs")).jobs.filter(j => j.kind === "land"); } catch (e) { return; }
  const box = $("#ljobs"); if (!box) return;
  const live = j => j.state === "running" || j.state === "queued";
  const active = jobs.some(live);
  if (active !== !!landState.active) { landState.active = active; drawLand(); }
  const done = jobs.filter(j => j.state === "done").map(j => j.key).join(",");
  if (done !== landState.done) { landState.done = done; if (done) { await refreshLand(); return; } }
  if (!jobs.length) { box.innerHTML = ""; return; }
  const left = jobs.filter(live).reduce((a, j) => a + Math.max(0, (j.total || 0) - (j.done || 0)), 0);
  const speed = jobs.filter(j => j.state === "running").reduce((a, j) => a + (j.speed || 0), 0);
  box.innerHTML = `<h2>Landing</h2><div class="card"><div class="row split"><span>${active ? `${jobs.filter(live).length} to go${speed > 0 ? ` · ${fmtBytes(speed)}/s · about ${fmtDuration(left / speed)}` : ""}` : "Nothing in progress."}</span><button class="btn small" data-jobclear>Clear finished</button></div>
    ${jobs.map(j => { const pct = j.total ? 100 * j.done / j.total : 0;
      return `<div class="job"><div class="row"><b>${esc(j.title)}</b><span class="pill ${j.state === "done" ? "ok" : j.state === "failed" ? "warn" : ""}">${{ queued: "Waiting", running: "Landing", done: ic("anchor", "xs") + "Landed", failed: "Failed", canceled: "Paused" }[j.state]}</span><span class="spacer"></span>
        <span class="small muted">${j.total ? `${fmtBytes(j.done)} of ${fmtBytes(j.total)}` : ""}</span>
        ${live(j) ? `<button class="btn small" data-jobcancel="${j.id}">Pause</button>` : ""}${j.state === "failed" || j.state === "canceled" ? `<button class="btn small" data-jobretry="${j.id}">${j.state === "failed" ? "Retry" : "Resume"}</button>` : ""}</div>
        ${j.message ? `<div class="small muted">${esc(j.message)}</div>` : ""}${j.error ? `<div class="small" style="color:var(--danger)">${esc(j.error)}</div>` : ""}${live(j) ? `<div class="bar"><div style="width:${pct.toFixed(1)}%"></div></div>` : ""}</div>`; }).join("")}</div>`;
  box.onclick = async e => {
    const d = e.target.dataset;
    if (d.jobcancel) await api(`/api/jobs/${d.jobcancel}/cancel`, {});
    if (d.jobretry) await api(`/api/jobs/${d.jobretry}/retry`, {});
    if ("jobclear" in d) await api("/api/jobs/clear", {});
    drawLandJobs();
  };
}

// ---------- Home / search ----------
const KIND_INFO = {
  document: ["Document", "file"],
  article: ["Article", "book"], place: ["Place", "pin"], pdf: ["PDF", "file"], guide: ["Guide", "cap"],
  collection: ["Collection", "library"], page: ["In Ark", "file"], street: ["Street", "map"],
};
// Recordings are found like documents but shown, and opened, as music.
const kindInfo = r => r.kind === "pdf" && isAudio(r.link) ? ["Recording", "music"] : KIND_INFO[r.kind] || KIND_INFO.article;
const TYPE_CHIPS = [["article", "Articles"], ["place", "Places"], ["street", "Streets"], ["pdf", "PDFs"], ["guide", "Guides"]];
const SORTS = [["best", "Best match"], ["az", "Title A to Z"], ["za", "Title Z to A"], ["source", "Source"], ["newest", "Newest source"], ["longest", "Longest first"]];
const WHY_LABEL = { alias: "Also known by this name", typo: "Similar spelling", begins: "Starts with your search", section: "Matches a section" };
const csv = v => (v || "").split(",").map(x => x.trim()).filter(Boolean);
const searchDefaults = () => { try { return JSON.parse(profileLocal.getItem("ark.search.keep") || "null"); } catch { return null; } };

function searchFromParams(p) {
  const s = { q: p.get("q") || "", in: csv(p.get("in")), not: csv(p.get("not")), type: csv(p.get("type")), xtype: csv(p.get("xtype")),
    sort: p.get("sort") || "", match: p.get("match") || "", scope: p.get("scope") || "", lang: p.has("lang") ? p.get("lang") : preferredLang() };
  if (p.get("item")) s.in.push(p.get("item"));
  return s;
}
function searchQS(s, extra = {}) {
  const u = new URLSearchParams();
  u.set("q", s.q);
  for (const k of ["in", "not", "type", "xtype"]) if (s[k]?.length) u.set(k, s[k].join(","));
  for (const k of ["sort", "match", "scope", "lang"]) if (s[k]) u.set(k, s[k]);
  for (const [k, v] of Object.entries(extra)) u.set(k, v);
  return u.toString();
}
function goSearch(s) { location.hash = "#/search?" + searchQS(s); }
function freshSearch(q) {
  const keep = searchDefaults() || {};
  return { q, in: keep.in || [], not: keep.not || [], type: keep.type || [], xtype: keep.xtype || [], sort: keep.sort || "", match: keep.match || "", scope: keep.scope || "", lang: preferredLang() };
}
function resultHref(r, anchor) {
  if (r.link.startsWith("#")) return r.link;
  if (isAudio(r.link)) return `#/music?play=${encodeURIComponent(r.link)}`;
  return `#/read?u=${encodeURIComponent(r.link + (anchor ? "#" + anchor : ""))}&t=${encodeURIComponent(r.title)}`;
}

function searchForm({ placeholder = "Search Ark", value = "", mic = false, top = false, learn = false } = {}) {
  return `<form class="searchbar${top ? " s-top" : ""}" id="${learn ? "lf" : "sf"}" role="search">
    <div class="sb-field${learn ? "" : " search-field"}">
      ${learn ? "" : '<button type="button" class="search-options" aria-label="Search options" aria-haspopup="menu"></button>'}
      <input type="search" id="${learn ? "lq" : "q"}" placeholder="${esc(placeholder)}" value="${esc(value)}" autocomplete="off" spellcheck="false" aria-label="${learn ? "Learning topic" : "Search Ark"}">
      ${mic ? `<button class="cbox-btn tip-up" type="button" id="qmic" aria-label="Search by speaking">${ic("mic")}</button>` : ""}
      ${learn ? "" : `<button class="cbox-send search-action" aria-label="Search Ark" disabled>${ic("send")}</button>`}
      <div class="suggest-box" id="sg" aria-live="polite" hidden></div>
    </div>
    ${learn ? '<button class="btn primary">Start</button>' : ""}</form>`;
}

// The toolbar and page forms share indexed suggestions and submission.
function attachSearch(form, queryFor = freshSearch) {
  const input = $("input", form), box = $(".suggest-box", form), mic = $("#qmic", form);
  const learn = form.id === "lf", bar = form.id === "tb-search";
  const mode = () => form.dataset.searchMode || "search";
  if (!learn && input.defaultValue) {
    form.dataset.defaultMode = "search";
    if (/^ark:/i.test(input.value.trim())) form.dataset.asText = "true";
  }
  if (!learn) toolbar.refreshSearch();
  let blurTimer, items = [], at = -1, calculation;
  const hide = () => {
    clearTimeout(blurTimer);
    box.hidden = true; box.innerHTML = ""; items = []; at = -1;
  };
  const close = () => { cancel(); hide(); };
  const submit = q => {
    close();
    if (bar && arkSpeech.finishDictation(input, () => submit(input.value.trim()))) return;
    if (mic && arkSpeech.finishDictation(input)) return;
    if (!q) return;
    if (!learn) toolbar.refreshSearchMode(form);
    if (mode() === "page") { input.blur(); return; }
    if (mode() === "address" || (learn && /^ark:/i.test(q))) {
      const hash = arkAddress.hash(q);
      if (!hash) { toast("This Ark address isn’t valid."); input.select(); return; }
      input.blur();
      if (bar) toolbar.resetBar();
      else {
        input.value = input.defaultValue;
        if (!learn) { delete form.dataset.choice; toolbar.refreshSearchMode(form); }
      }
      location.hash = hash;
      return;
    }
    if (mode() === "ask") {
      if (currentRoute === "ask") {
        if (!$("#ci", main)) { toast("Ask needs an available model."); return; }
        if (bar) { input.blur(); toolbar.resetBar(); }
        location.hash = "#/ask?q=" + encodeURIComponent(q);
      } else {
        input.blur();
        openSidebar(q).then(opened => {
          if (opened && bar && mode() === "ask" && input.value.trim() === q) toolbar.resetBar();
        });
      }
      return;
    }
    const calculate = mode() === "calculate";
    if (bar) { input.blur(); toolbar.resetBar(); }
    if (calculate) location.hash = "#/calculators?q=" + encodeURIComponent(q);
    else if (learn) location.hash = "#/learn?topic=" + encodeURIComponent(q);
    else goSearch(queryFor(q));
  };
  if (mic) arkSpeech.dictateInto(mic, input, { onText: () => submit(input.value.trim()) });
  if (!learn) {
    input.addEventListener("input", e => { calculation = toolbar.refreshSearchMode(form, e); });
    // Resume suggestions or the calculation preview when returning to a draft.
    input.addEventListener("focus", () => {
      if (mode() !== "page" && input.value) input.dispatchEvent(new Event("input"));
    });
  }
  const mark = () => $$(".sg", box).forEach((el, i) => el.classList.toggle("on", i === at));
  const cancel = liveSearch(input, box, (q, signal) => {
    const qs = searchQS(queryFor(q), { live: 1, limit: 7, scope: "names" });
    return requestJSON("/api/find?" + qs, undefined, signal);
  }, (r, q) => {
    if (document.activeElement !== input) return;
    items = r.response.results;
    box.innerHTML = (items.map((x, i) => `<a class="sg" data-i="${i}" href="${esc(resultHref(x))}">${ic(kindInfo(x)[1], "sm")}<span class="sg-t">${esc(x.title)}</span><span class="sg-s">${esc(x.kind === "street" ? x.snippet.split(" · ")[0] : x.source)}</span></a>`).join("") ||
      '<div class="muted small sg-empty">No indexed matches.</div>') +
      `<button type="button" class="sg all">${ic("search", "sm")}${learn ? "Build a reading list" : "See results"} for “${esc(q)}”</button>`;
    box.hidden = false;
  }, { delay: 70, reset: hide, submit, enabled: () => mode() === "search" && !(learn && /^ark:/i.test(input.value.trim())) });
  if (!learn) input.addEventListener("input", () => {
    if (!calculation || input.readOnly || document.activeElement !== input) return;
    box.innerHTML = `<button type="button" class="sg all">${ic("calculator", "sm")}<span class="sg-t">${esc(calculation.text)}</span><span class="sg-s">Open in Calculator</span></button>`;
    box.hidden = false;
  });
  input.addEventListener("keydown", e => {
    if (e.key === "Escape") return close();
    if (box.hidden || !items.length) return;
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      const n = items.length;
      at = e.key === "ArrowDown" ? (at + 1 > n - 1 ? -1 : at + 1) : (at < 0 ? n - 1 : at - 1);
      mark();
    } else if (e.key === "Enter" && at >= 0) {
      e.preventDefault(); const x = items[at]; close(); input.blur(); location.hash = resultHref(x);
    }
  });
  input.addEventListener("blur", () => { cancel(); blurTimer = setTimeout(hide, 160); });
  box.addEventListener("mousedown", e => { if (e.target.closest(".all")) e.preventDefault(); });
  box.addEventListener("click", e => { if (e.target.closest(".all")) submit(input.value.trim()); else close(); });
}

async function home(params) {
  const live = onScreen(); // see render()
  await currentStatus();
  if (!live()) return;
  const s = state.status;
  const lib = await api("/api/library").catch(() => ({ books: [], docs: [] }));
  if (!live()) return;
  const collections = lib.books.length + Number(!!lib.parts);
  const empty = !collections && !lib.docs.length;
  await loadCatalog().catch(() => {});
  if (!live()) return;
  const st = searchFromParams(params);
  if (st.q) return searchPage(st, lib);
  main.innerHTML = `${floatingBanner()}
    <h1 class="hero" aria-label="Search Ark">${$("#landscape").innerHTML}</h1>
    ${searchForm({ placeholder: empty ? "Search built-in references and guides…" : `Search ${collections} collections…`, mic: canDictate() })}
    <div id="results"></div>`;
  attachSearch($("#sf"));
  $("#q").focus();
  if (empty) {
    $("#results").innerHTML = `<div class="card" style="max-width:640px;margin:20px auto;text-align:center">
      <h2 style="margin-top:0">No downloads yet</h2>
      <p class="muted">Choose how much space to use and Ark will suggest what to save. You can also pick collections yourself.</p>
      ${s?.mode?.state === "floating" && !s.mode.landedExists
        ? `<p class="muted">Land this Ark first, so the downloads go to this computer's faster disk instead of this drive.</p>
           <div class="row" style="justify-content:center"><a class="btn primary big" href="#/land">Land this Ark</a><a class="btn big" href="#/manage">Download to this drive</a></div>`
        : `<a class="btn primary big choose-content" href="#/manage">Choose content</a>`}</div>`;
  }
  const recent = !empty && !incognito ? (await api("/api/saved/history?limit=25").catch(() => ({ items: [] }))).items.find(v => v.available && v.fraction > 0.03 && v.fraction < 0.97) : null;
  if (!live()) return;
  if (recent) $("#results").insertAdjacentHTML("beforeend", `<a class="card continue" href="${readHref(recent)}">${ic("book")}<div><div class="small muted">Continue reading</div><b>${esc(recent.title)}</b><div class="small muted">${esc(recent.section || recent.book || "")} · ${Math.round(recent.fraction * 100)}% through</div></div></a>`);
  const tile = (route, sub, [icon, title] = sections[route]) =>
    `<a class="card tile" href="#/${esc(route)}"><h3><span class="t-icon">${ic(icon, "sm")}</span>${esc(title)}</h3><div class="muted small">${esc(sub)}</div></a>`;
  $("#results").insertAdjacentHTML("beforeend", `<nav class="tiles home-tiles" aria-label="Main">
    ${tile("ask", s?.llm?.models?.length ? "Get answers with sources from your library" : "Add a model to get started")}
    ${tile("maps", "Explore offline maps and plan routes")}
    ${tile("calculators", "Math with units and variables")}
    ${tile("documents", "Notes, files, calculations and maps")}
    ${tile("translate", "Translate typed or pasted text")}
    ${tile("library", `${collections} collections, ${lib.docs.length} documents`)}
    ${tile("learn?g=first-aid", "What to do in the first minutes", ["medical", "First Aid"])}
    ${tile("radio", "Find stations and frequencies")}
    ${tile("learn", "Follow guided study paths")}
    ${tile("saved", "Bookmarks, history and conversations")}
  </nav>
  <a href="#/music" id="home-music"${s?.music ? "" : " hidden"}>${ic("music", "sm")} Music</a>`);
}

let searchRun = 0;
function librarySources(lib) {
  const m = new Map();
  for (const b of lib.books) if (b.itemId && !m.has(b.itemId)) m.set(b.itemId, { id: b.itemId, title: (state.catalog?.items || []).find(i => i.id === b.itemId)?.title || b.title, category: b.category || "extra" });
  for (const d of lib.docs) if (!m.has(d.itemId)) m.set(d.itemId, { id: d.itemId, title: d.item, category: d.category || "extra" });
  if (lib.parts) m.set("parts", { id: "parts", title: "Parts & materials", category: "practical" });
  m.set("documents",{ id:"documents",title:"Ark Documents",category:"documents" });
  m.set("guides", { id: "guides", title: "Learning guides", category: "guides" });
  return [...m.values()];
}
function titleKey(r) { return r.title.toLowerCase().normalize("NFKD").replace(/[̀-ͯ]/g, "").replace(/[^\p{L}\p{N}]+/gu, " ").trim(); }
function linkKey(r) { if (r.link.startsWith("#")) return r.link; try { return decodeURIComponent(r.link.split("#")[0]).toLowerCase(); } catch { return r.link.toLowerCase(); } }

// Combines fast name matches with full-text matches by rank, which needs no
// common scale between the two. A name match on every word leads.
function mergeSearch(st, run) {
  const sort = st.sort || "best";
  const byLink = new Map(), byTitle = new Map(), out = [];
  const nameWeight = run.partial ? 0.2 : 1.5;
  const add = (r, rank, weight) => {
    const tk = titleKey(r) + "|" + (r.book || r.source);
    const hit = r.why === "text" && (byLink.get(linkKey(r)) || byTitle.get(tk));
    if (hit) { hit._rank += weight / (50 + rank); hit.snippet ||= r.snippet; if (r.why !== "text" && hit.why === "text") hit.why = r.why; return; }
    const x = { ...r, _rank: weight / (50 + rank) };
    byLink.set(linkKey(r), x); byTitle.set(tk, x); out.push(x);
  };
  run.names.forEach((r, i) => add(r, i, nameWeight));
  run.text.forEach((r, i) => add(r, i, 1));
  const cmp = {
    best: (a, b) => b._rank - a._rank,
    az: (a, b) => titleKey(a).localeCompare(titleKey(b)), za: (a, b) => titleKey(b).localeCompare(titleKey(a)),
    source: (a, b) => a.source.localeCompare(b.source) || b._rank - a._rank,
    newest: (a, b) => (b.updated || "").localeCompare(a.updated || "") || b._rank - a._rank,
    longest: (a, b) => (b.size || 0) - (a.size || 0) || b._rank - a._rank,
  }[sort] || ((a, b) => b._rank - a._rank);
  return out.sort(cmp);
}

async function searchPage(st, lib) {
  const live = onScreen(); // see render()
  const id = ++searchRun;
  const sources = librarySources(lib);
  const catTitle = c => c === "guides" ? "Guides" : catInfo(c).title;
  const run = { names: [], text: [], facets: { sources: [], types: [], langs: [] }, textOther: 0, nameTotal: 0, textTotal: 0, nameMore: false, offset: 0, textLoading: false, partial: false, notes: null, millis: 0, panel: false, options: false, filter: "", peeked: new Map() };
  main.innerHTML = `${floatingBanner()}
    ${searchForm({ value: st.q, top: true })}
    ${calculatorView.suggestions(st.q)}
    <div id="stools"></div><div id="spanel"></div><div id="smeta" class="s-meta"></div><div id="results"></div><div id="smore"></div>`;
  attachSearch($("#sf"), q => ({ ...st, q }));
  const change = fn => { fn(); goSearch(st); };

  const toggleIn = (list, v) => { const i = list.indexOf(v); if (i >= 0) list.splice(i, 1); else list.push(v); };
  const srcName = v => sources.find(x => x.id === v)?.title || (catInfo(v).title !== v ? catInfo(v).title : v);

  function langOptions() {
    const counts = Object.fromEntries(run.facets.langs.map(l => [l.id, l])), c = id => counts[id] ? ` (${counts[id].count.toLocaleString()})` : "";
    const cur = st.lang || "en", others = run.facets.langs.filter(l => l.id !== "en");
    if (cur !== "en" && cur !== "all" && !counts[cur]) others.push({ id: cur, title: cur });
    return `<option value="" ${cur === "en" ? "selected" : ""}>English${c("en")}</option><option value="all" ${cur === "all" ? "selected" : ""}>All languages</option>${others.map(l => `<option value="${esc(l.id)}" ${cur === l.id ? "selected" : ""}>${esc(l.title)}${c(l.id)}</option>`).join("")}`;
  }
  const setLang = v => change(() => { st.lang = v; v ? profileLocal.setItem("ark.lang", v) : profileLocal.removeItem("ark.lang"); });
  function drawTools() {
    const tc = Object.fromEntries(run.facets.types.map(t => [t.id, t.count]));
    const all = !st.type.length;
    const scoped = st.in.length + st.not.length;
    const active = [
      ...st.in.map(v => ["in", v, srcName(v), ""]), ...st.not.map(v => ["not", v, srcName(v), "x"]),
      ...st.xtype.map(v => ["xtype", v, (KIND_INFO[v] || [v])[0] + "s", "x"]),
    ];
    if (st.match === "exact") active.push(["match", "", "Exact words", ""]);
    if (st.scope) active.push(["scope", "", st.scope === "names" ? "Names only" : "Full text only", ""]);
    $("#stools").innerHTML = `<div class="s-tools">
      <div class="s-types"><button class="chip ${all ? "active" : ""}" data-type="">All</button>${TYPE_CHIPS.map(([k, t]) =>
        `<button class="chip ${st.type.includes(k) ? "active" : ""}" data-type="${k}" title="Click to show only these. Alt-click to leave them out.">${ic(KIND_INFO[k][1], "sm")}${t}${tc[k] ? `<span class="c">${tc[k].toLocaleString()}</span>` : ""}</button>`).join("")}</div>
      <div class="row wrap"><button class="btn small ${run.panel || scoped ? "on" : ""}" id="s-src">${ic("library", "sm")}Sources${scoped ? ` · ${scoped}` : ""}</button>
      <select class="s-lang" id="s-lang" aria-label="Language">${langOptions()}</select>
      <label class="s-sort">${ic("sort", "sm")}<select id="s-sort" aria-label="Sort by">${SORTS.map(([k, t]) => `<option value="${k}" ${(st.sort || "best") === k ? "selected" : ""}>${t}</option>`).join("")}</select></label>
      <button class="btn small ${run.options ? "on" : ""}" id="s-opt" aria-label="Search options" aria-expanded="${!!run.options}">${ic("filter", "sm")}Options</button></div></div>
      ${active.length ? `<div class="s-active">${active.map(([k, v, t, x]) => `<button class="f-chip ${x ? "out" : ""}" data-del="${k}" data-v="${esc(v)}" title="Remove this filter">${x ? "Not " : ""}${esc(t)}${ic("x", "xs")}</button>`).join("")}<button class="linkish" id="s-clear">Clear all</button></div>` : ""}`;
    $("#s-src").onclick = () => { run.panel = !run.panel; run.options = false; drawTools(); drawPanel(); };
    $("#s-opt").onclick = () => { run.options = !run.options; run.panel = false; drawTools(); drawPanel(); };
    $("#s-lang").onchange = e => setLang(e.target.value);
    $("#s-sort").onchange = e => change(() => st.sort = e.target.value === "best" ? "" : e.target.value);
    $("#s-clear") && ($("#s-clear").onclick = () => change(() => { st.in = []; st.not = []; st.type = []; st.xtype = []; st.match = ""; st.scope = ""; }));
    $("#stools").onclick = e => {
      const t = e.target.closest("[data-type]");
      if (t) return change(() => {
        const k = t.dataset.type;
        if (!k) { st.type = []; st.xtype = []; return; }
        if (e.altKey) { toggleIn(st.xtype, k); st.type = st.type.filter(x => x !== k); return; }
        st.type = st.type.length === 1 && st.type[0] === k ? [] : [k]; st.xtype = st.xtype.filter(x => x !== k);
      });
      const d = e.target.closest("[data-del]");
      if (d) change(() => { const k = d.dataset.del; if (k === "match" || k === "scope") st[k] = ""; else st[k] = st[k].filter(x => x !== d.dataset.v); });
    };
  }

  function drawPanel() {
    const box = $("#spanel");
    if (run.options) {
      const keep = !!searchDefaults();
      box.innerHTML = `<div class="card s-card"><div class="s-opts">
        <div><b>How to match</b>
          <label class="check"><input type="radio" name="m" value="" ${st.match ? "" : "checked"}><span>Smart: forgive typos, try related terms</span></label>
          <label class="check"><input type="radio" name="m" value="exact" ${st.match ? "checked" : ""}><span>Exact: only the words I typed</span></label></div>
        <div><b>Where to look</b>
          <label class="check"><input type="radio" name="sc" value="" ${st.scope ? "" : "checked"}><span>Names and full text</span></label>
          <label class="check"><input type="radio" name="sc" value="names" ${st.scope === "names" ? "checked" : ""}><span>Names only: instant, even on a slow drive</span></label>
          <label class="check"><input type="radio" name="sc" value="text" ${st.scope === "text" ? "checked" : ""}><span>Full text only</span></label></div>
        <div><b>Next time</b><label class="check"><input type="checkbox" id="s-keep" ${keep ? "checked" : ""}><span>Start new searches with these filters</span></label></div></div>
        <details class="s-help"><summary>Type filters directly</summary><table>
          <tr><td><code>"first aid"</code></td><td>exact phrase</td></tr><tr><td><code>bleeding -nose</code></td><td>leave out a word</td></tr>
          <tr><td><code>tourn*</code></td><td>word beginning</td></tr><tr><td><code>=mercury</code></td><td>this exact word</td></tr>
          <tr><td><code>title:compass</code></td><td>only in names</td></tr><tr><td><code>in:medical</code> <code>-in:gutenberg</code></td><td>choose sources or categories</td></tr>
          <tr><td><code>type:pdf</code> <code>-type:place</code></td><td>choose kinds of result</td></tr><tr><td><code>sort:az</code></td><td>best, az, za, source, newest, longest</td></tr>
          <tr><td><code>scope:names</code></td><td>names, text</td></tr><tr><td><code>match:exact</code></td><td>no typo matching</td></tr></table><p class="small muted">Press <kbd>/</kbd> to jump to the search box.</p></details></div>`;
      box.onchange = e => {
        if (e.target.name === "m") change(() => st.match = e.target.value);
        else if (e.target.name === "sc") change(() => st.scope = e.target.value);
        else if (e.target.id === "s-keep") { if (e.target.checked) { const { q, ...f } = st; profileLocal.setItem("ark.search.keep", JSON.stringify(f)); toast("New searches will start with these filters"); } else profileLocal.removeItem("ark.search.keep"); }
      };
      box.oninput = null; box.onclick = null;
      return;
    }
    if (!run.panel) { box.innerHTML = ""; return; }
    const counts = Object.fromEntries(run.facets.sources.map(f => [f.id, f]));
    const stateOf = v => st.in.includes(v) ? "in" : st.not.includes(v) ? "out" : "";
    const row = x => { const c = counts[x.id], s = stateOf(x.id);
      return `<div class="s-row ${s}"><button class="s-pick" data-pick="${esc(x.id)}" title="Search only selected sources"><span class="box">${s === "in" ? ic("check", "xs") : ""}</span><span class="t">${esc(x.title)}</span></button>
        ${c ? `<span class="c">${c.count.toLocaleString()}${c.more ? "+" : ""}</span>` : ""}<button class="s-hide" data-hide="${esc(x.id)}" title="${s === "out" ? "Include this source again" : "Leave this source out"}">${ic(s === "out" ? "undo" : "block", "xs")}</button></div>`; };
    function drawSources() {
      const f = run.filter.trim().toLowerCase();
      const list = sources.filter(x => !f || x.title.toLowerCase().includes(f) || x.id.includes(f));
      const cats = [...new Set(list.map(x => x.category))].sort((a, b) => catTitle(a).localeCompare(catTitle(b)));
      $(".s-groups", box).innerHTML = cats.map(c => { const s = stateOf(c); return `<div class="s-group"><div class="s-ghead ${s}"><button class="linkish" data-pick="${esc(c)}">${esc(catTitle(c))}</button><button class="s-hide" data-hide="${esc(c)}" title="${s === "out" ? "Include this category again" : "Leave this category out"}">${ic(s === "out" ? "undo" : "block", "xs")}</button></div>${list.filter(x => x.category === c).map(row).join("")}</div>`; }).join("") || '<p class="muted small">No matching sources.</p>';
    }
    const had = document.activeElement?.id === "s-filter";
    box.innerHTML = `<div class="card s-card"><div class="row wrap"><input type="search" id="s-filter" autocomplete="off" aria-label="Filter sources" placeholder="Filter sources…" value="${esc(run.filter)}"><span class="small muted">Tick to search only those. <span class="ix">${ic("block", "xs")}</span> leaves one out.</span></div>
      <div class="rz-box s-groups-box" data-resize="bottom" data-resize-key="search-filters" data-resize-min="120" data-resize-max="80vh" data-resize-label="Drag to show more or fewer filters"><div class="s-groups" aria-live="polite"></div></div></div>`;
    drawSources();
    if (had) { const i = $("#s-filter"); i.focus(); i.setSelectionRange(i.value.length, i.value.length); }
    box.onchange = null;
    box.oninput = e => { if (e.target.id === "s-filter") { run.filter = e.target.value; drawSources(); } };
    box.onclick = e => {
      const p = e.target.closest("[data-pick]"), h = e.target.closest("[data-hide]");
      if (p) change(() => { const v = p.dataset.pick; toggleIn(st.in, v); st.not = st.not.filter(x => x !== v); });
      else if (h) change(() => { const v = h.dataset.hide; toggleIn(st.not, v); st.in = st.in.filter(x => x !== v); });
    };
  }

  function drawMeta(index) {
    const n = run.notes || {};
    const fix = (n.corrections || []).map(c => `<b>${esc(c.to)}</b>`).join(", ");
    const total = Math.max(run.nameTotal, 0) + run.textTotal;
    const bits = [];
    if (fix) bits.push(`<div class="s-note">Showing results for ${fix}. <a href="#/search?${searchQS({ ...st, q: st.q, match: "exact" })}">Search only for “${esc(st.q)}”</a></div>`);
    if (n.synonym) bits.push(`<div class="s-note">Also tried <b>${esc(n.synonym)}</b>, which means the same thing.</div>`);
    if (n.didYouMean) bits.push(`<div class="s-note">Did you mean <a href="#/search?${searchQS({ ...st, q: n.didYouMean })}">${esc(n.didYouMean)}</a>?</div>`);
    const hiddenLang = (st.lang || "en") === "en" ? run.facets.langs.filter(l => l.id !== "en").reduce((a, l) => a + l.count, 0) + run.textOther : 0;
    if (hiddenLang) bits.push(`<div class="s-note">${hiddenLang.toLocaleString()} result${hiddenLang > 1 ? "s" : ""} in other languages hidden. <a href="#" id="s-showlang">Show all languages</a></div>`);
    if (n.partial && !run.text.length && !run.textLoading) bits.push(`<div class="s-note">No name has all of those words. These match most of them.</div>`);
    const ready = index && index.archives ? (index.ready < index.archives ? ` · name index ${index.ready} of ${index.archives} collections` : "") : "";
    $("#smeta").innerHTML = bits.join("") + `<div class="row"><p class="muted small">${total ? `${total.toLocaleString()}${run.nameMore ? "+" : ""} matches` : ""}${run.millis ? ` · names in ${run.millis < 1000 ? run.millis + " ms" : (run.millis / 1000).toFixed(1) + " s"}` : ""}${run.textLoading ? ` · <span class="s-busy">searching full text…</span>` : ""}${ready}</p><span class="spacer"></span>
      ${state.status?.llm?.models?.length ? `<button class="btn small" id="ask-results">${ic("message", "sm")}Ask</button>` : ""}</div>`;
    if ($("#ask-results")) $("#ask-results").onclick = () => openSidebar(st.q);
    const sl = $("#s-showlang"); if (sl) sl.onclick = e => { e.preventDefault(); setLang("all"); };
  }

  function drawResults() {
    const box = $("#results");
    // Names matching only some words of a long question are a weak guess, so
    // wait for the full-text results rather than leading with them.
    if (run.partial && run.textLoading && !run.text.length) { box.innerHTML = `<p class="muted">Searching the full text…</p>`; $("#smore").innerHTML = ""; return; }
    const list = mergeSearch(st, run);
    const shown = list.slice(0, 40 + run.offset);
    if (!shown.length) {
      box.innerHTML = run.textLoading ? `<p class="muted">Searching…</p>` : `<div class="s-empty"><p><b>Nothing found.</b></p><p class="muted">Try fewer words${st.in.length + st.not.length + st.type.length ? ", or remove a filter" : ""}.</p></div>`;
      $("#smore").innerHTML = "";
      return;
    }
    box.innerHTML = shown.map((r, i) => {
      const [kindName, icon] = kindInfo(r);
      const p = run.peeked.get(r.link) || {};
      const snip = p.snippet || r.snippet || "";
      const why = p.section ? `In section: ${p.section}` : r.kind === "street" && r.why !== "typo" ? "" : WHY_LABEL[r.why];
      return `<div class="result" data-i="${i}"><a class="title" href="${esc(resultHref(r, p.anchor))}">${ic(icon, "sm")}<span>${esc(r.title)}</span></a>${why ? `<span class="why">${esc(why)}</span>` : ""}
        <div class="src"><span>${esc(r.source)}</span>${r.kind !== "article" ? ` · ${kindName}` : ""}${(r.also || []).length ? ` · also in ${r.also.slice(0, 3).map(a => `<a href="#/read?u=${encodeURIComponent(a.link)}&t=${encodeURIComponent(r.title)}">${esc(a.source)}</a>`).join(", ")}` : ""}
        ${r.lang ? ` · ${esc(r.lang.toUpperCase())}` : ""}${r.item && r.item !== "ark" ? `<span class="r-act">${r.link.startsWith("/kiwix/") && !r.lat ? `<a href="#/related?u=${encodeURIComponent(r.link)}&t=${encodeURIComponent(r.title)}">Related</a>` : ""}<button data-only="${esc(r.item)}">Only this source</button><button data-drop="${esc(r.item)}">Hide this source</button></span>` : ""}</div>
        ${snip ? `<div class="snip">${r.why === "text" && !p.snippet ? esc(snip).slice(0, 320) : esc(snip)}</div>` : ""}</div>`;
    }).join("");
    box.onclick = e => {
      const o = e.target.closest("[data-only]"), d = e.target.closest("[data-drop]");
      if (o) change(() => { st.in = [o.dataset.only]; st.not = st.not.filter(x => x !== o.dataset.only); });
      else if (d) change(() => { st.not = [...new Set([...st.not, d.dataset.drop])]; st.in = st.in.filter(x => x !== d.dataset.drop); });
    };
    const more = list.length > shown.length || run.nameMoreAvail || run.textMoreAvail;
    $("#smore").innerHTML = more ? `<div class="s-morebar"><button class="btn" id="s-more">Show more</button></div>` : "";
    if (more) $("#s-more").onclick = loadMore;
    peekVisible(shown);
  }

  // Previews come from the pages themselves, only for what's on screen.
  async function peekVisible(shown) {
    const todo = shown.slice(0, 12).filter(r => !run.peeked.has(r.link) && r.link.startsWith("/kiwix/") && r.kind !== "street" && (!r.snippet || r.why === "section"));
    let i = 0;
    const worker = async () => {
      while (i < todo.length && id === searchRun) {
        const r = todo[i++];
        run.peeked.set(r.link, {});
        const p = await api(`/api/find/peek?link=${encodeURIComponent(r.link)}&q=${encodeURIComponent(r.why === "section" ? run.text0 || st.q : "")}`).catch(() => ({}));
        if (id !== searchRun) return;
        run.peeked.set(r.link, p);
        const list = mergeSearch(st, run), at = list.findIndex(x => x.link === r.link), el = $(`.result[data-i="${at}"]`);
        if (!el) continue;
        if (p.snippet && !el.querySelector(".snip")) el.insertAdjacentHTML("beforeend", `<div class="snip">${esc(p.snippet)}</div>`);
        if (p.section) { const w = el.querySelector(".why"); if (w) w.textContent = `In section: ${p.section}`; el.querySelector("a.title").href = resultHref(r, p.anchor); }
      }
    };
    await Promise.all([worker(), worker(), worker()]);
  }

  async function fetchNames(offset) {
    if (st.scope === "text") return null;
    return api(`/api/find?${searchQS(st, { limit: 40, offset })}`);
  }
  async function fetchText(offset) {
    if (st.scope === "names") return;
    run.textLoading = true; drawMeta(run.index); if (!run.names.length) drawResults();
    const fixed = run.notes?.rewritten ? { text: run.notes.rewritten } : {};
    const t = await api(`/api/find/text?${searchQS(st, { limit: 30, offset, ...fixed })}`).catch(e => ({ results: [], total: 0, error: e.message }));
    if (id !== searchRun) return;
    run.textLoading = false; run.text.push(...t.results); run.textTotal = t.total || 0; run.textOther += t.otherLanguages || 0;
    run.textMoreAvail = t.more; run.nextText = t.nextOffset;
    drawMeta(run.index); drawResults(); drawTools();
  }
  async function loadMore() {
    run.offset += 40;
    if (run.nameMoreAvail) {
      const r = await fetchNames(run.names.length); if (id !== searchRun || !r) return;
      run.names.push(...r.response.results); run.nameMoreAvail = r.response.results.length >= 40;
    }
    drawResults();
    if (run.textMoreAvail) fetchText(run.nextText);
  }

  drawTools(); drawPanel();
  $("#results").innerHTML = `<p class="muted">Searching…</p>`;
  const r = await fetchNames(0).catch(e => ({ error: e.message }));
  if (!live()) return;
  if (id !== searchRun) return;
  const qi = r?.query || findLocalQuery(st);
  // Filters typed into the box move into the controls, where they can be seen and removed.
  if (OPERATOR_RE.test(st.q)) {
    const text = st.q.replace(new RegExp(OPERATOR_RE, "gi"), (m, sp, neg, key, val) => (key.toLowerCase() === "is" && !/^(articles?|pages?|places?|maps?|pdfs?|docs?|documents?|books?|guides?|collections?)$/i.test(val)) ? m : sp).replace(/\s+/g, " ").trim();
    Object.assign(st, { q: text, in: [...new Set(qi.in || [])], not: [...new Set(qi.not || [])], type: [...new Set(qi.types || [])], xtype: [...new Set(qi.notTypes || [])], sort: qi.sort === "best" ? "" : qi.sort || st.sort, match: qi.match === "smart" ? "" : qi.match || st.match, scope: qi.scope === "all" ? "" : qi.scope || st.scope, lang: qi.lang === "en" ? "" : qi.lang || st.lang });
    history.replaceState(null, "", "#/search?" + searchQS(st));
    const input = $("#q");
    if (input.value === input.defaultValue) input.value = st.q;
    input.defaultValue = st.q;
    toolbar.refreshSearchMode($("#sf"));
    if (!st.q) { drawTools(); $("#results").innerHTML = `<p class="muted">Filters set. Type something to search.</p>`; return; }
  }
  if (r?.response) {
    const x = r.response;
    run.names = x.results; run.nameTotal = x.total; run.nameMore = !!x.more; run.partial = !!x.partial; run.millis = x.millis; run.index = r.index;
    run.nameMoreAvail = x.results.length >= 40; run.text0 = r.query?.text;
    run.facets = { sources: x.sources, types: x.types, langs: x.langs || [] }; run.notes = x;
  }
  drawTools(); drawPanel(); drawMeta(run.index); drawResults();
  fetchText(0);
}
function findLocalQuery(st) { return { in: st.in, not: st.not, types: st.type, notTypes: st.xtype, sort: st.sort, match: st.match, scope: st.scope }; }

// ---------- Reader ----------
function readHref(x) {
  if (x.link.startsWith("ark://")) return arkAddress.hash(x.link);
  let h = `#/read?u=${encodeURIComponent(x.link)}&t=${encodeURIComponent(x.title || "")}`;
  if (x.fraction) h += `&at=${x.fraction.toFixed(4)}`;
  if (x.page) h += `&page=${x.page}`;
  return h;
}
// The address star and the optional reader button edit the same bookmark
// files. Keep the reader's established link, section and PDF page format.
function setupBookmarks() {
  let loaded = -1;
  const keys = new Set();
  function target() {
    const { route, params } = parseHash();
    const link = route === "read" ? params.get("u") : arkAddress.format({ route, params });
    return link || "";
  }
  function key(link) {
    if (link.startsWith("ark://")) return link;
    const url = new URL(link, location.origin);
    return stableLink(url.pathname + url.search);
  }
  function paint() {
    const button = document.body.classList.contains("show-address") ? $("#address-mark") : $("#mark");
    if (!button || button.disabled || !state.status) return;
    if (loaded !== navSeq) {
      loaded = navSeq;
      keys.clear();
      const live = onScreen(), { route, params } = parseHash();
      // Saved already fetches these files to draw the list.
      if (route !== "saved" || (params.get("tab") || "bookmarks") !== "bookmarks") {
        api("/api/saved/bookmarks").then(data => { if (live()) update(data.items); }).catch(() => {});
      }
    }
    const on = keys.has(key(target()));
    button.classList.toggle("on", on);
    button.dataset.tip = on ? "Edit bookmark" : "Bookmark";
    button.setAttribute("aria-label", button.dataset.tip);
    button.onclick = () => edit().catch(documentError);
  }
  function update(items) {
    keys.clear();
    for (const item of items) keys.add(key(item.link));
    loaded = navSeq;
    paint();
  }
  async function edit() {
    const live = onScreen(), link = target();
    const { items, folders = [] } = await api("/api/saved/bookmarks");
    if (!live() || link !== target()) return;
    const current = key(link), existing = items.find(m => key(m.link) === current), { route, params } = parseHash();
    const isDoc = link.startsWith("/files/"), isWeb = link.startsWith("/files/web/");
    const page = route === "read" ? +params.get("page") : 0;
    let place = { fraction: 0, section: "" };
    try { if (route === "read" && !isDoc) place = readingPlace($("#frame").contentDocument); } catch {}
    const title = document.title.replace(/^Incognito · /, "");
    const cur = { link, title: !route ? "Home" : route === "search" ? "Search · " + title :
      route === "saved" ? $(".tabs .active", main)?.textContent || title :
      $("#calc-title")?.value || $("h1", main)?.textContent.trim() || title };
    let note = existing?.note || "", pg = existing?.page || page || "";
    let folder = existing?.folder ?? (profileLocal.getItem("ark.lastFolder") || "");
    if (!folders.some(f => f.id === folder)) folder = "";
    const kids = (id, d) => folders.filter(f => (f.parent || "") === id).map(f => `<option value="${esc(f.id)}" ${f.id === folder ? "selected" : ""}>${"\u00a0\u00a0".repeat(d)}${esc(f.name)}</option>` + kids(f.id, d + 1)).join("");
    const r = await modal({ title: existing ? "Edit bookmark" : "Save bookmark", ok: "Save", extra: existing ? "Remove" : "",
      body: `<p><b>${esc(cur.title)}</b>${place.section ? `<br>${esc(place.section)}` : ""}${place.fraction ? `<br>${Math.round(place.fraction * 100)}% through` : ""}</p>
        ${isDoc && !isWeb ? `<label class="fld">Page you're on<input type="number" min="1" id="bm-page" value="${esc(pg)}"></label>` : ""}
        <label class="fld">Folder<select id="bm-folder"><option value="">Ark Documents</option>${kids("", 0)}</select></label>
        <label class="fld">Note (optional)<textarea id="bm-note" rows="2">${esc(note)}</textarea></label>`,
      onOk: root => { note = $("#bm-note", root).value; pg = +($("#bm-page", root)?.value || 0); folder = $("#bm-folder", root).value; } });
    if (r === "extra") { await api("/api/saved/bookmarks/remove", { id: existing.id }); toast("Bookmark removed"); }
    else if (r === true) {
      await api("/api/saved/bookmarks", { id: existing?.id || "", revision: existing?.revision, link: cur.link, title: cur.title, section: place.section, fraction: place.fraction, page: pg || 0, note, folder });
      profileLocal.setItem("ark.lastFolder", folder);
      toast("Bookmark saved");
    }
    else return;
    if (!live()) return;
    if (route === "saved" || route === "documents" && !params.has("file")) await render();
    else { loaded = -1; paint(); }
  }
  return { paint, update };
}

// Library pages may scroll the window or an inner panel.
function scrollerOf(doc) {
  const root = doc.scrollingElement || doc.documentElement;
  if (root.scrollHeight - root.clientHeight > 40) return root;
  let best = root, room = 0, seen = 0;
  for (const el of doc.querySelectorAll("main,article,section,div")) {
    if (++seen > 3000) break;
    const r = el.scrollHeight - el.clientHeight;
    if (r > room && /(auto|scroll)/.test(doc.defaultView.getComputedStyle(el).overflowY)) { room = r; best = el; }
  }
  return best;
}
function readingPlace(doc) {
  const el = scrollerOf(doc), span = el.scrollHeight - el.clientHeight;
  let section = "";
  for (const h of doc.querySelectorAll("h1,h2,h3")) {
    if (h.getBoundingClientRect().top > 90) break;
    section = h.textContent.trim().slice(0, 100);
  }
  return { fraction: span > 0 ? Math.min(1, el.scrollTop / span) : 0, section };
}
// Adds side margins to pages whose text runs up against the window's edges.
function fitPageMargins(doc) {
  if (!/html/i.test(doc.contentType || "")) return;
  doc.getElementById("ark-margins")?.remove();
  const win = doc.defaultView, width = doc.documentElement.clientWidth;
  if (!win || !width) return;
  for (const el of doc.querySelectorAll("canvas,video,iframe,embed")) { // full-window apps manage their own space
    const r = el.getBoundingClientRect();
    if (r.width > width * 0.8 && r.height > win.innerHeight * 0.6) return;
  }
  const measure = (sel = "p,h1,h2,h3,li,dd,blockquote") => {
    let left = Infinity, right = -Infinity, n = 0;
    for (const el of doc.body.querySelectorAll(sel)) {
      if (n >= 300) break;
      const r = el.getBoundingClientRect();
      if (!r.width || !r.height || !el.textContent.trim() || (sel === "a,div,span" && el.children.length)) continue;
      const s = win.getComputedStyle(el);
      if (s.visibility === "hidden" || s.position === "fixed") continue;
      left = Math.min(left, r.left + parseFloat(s.paddingLeft)); right = Math.max(right, r.right - parseFloat(s.paddingRight)); n++;
    }
    return { left, right, n };
  };
  let m = measure();
  if (m.n < 2) m = measure("a,div,span"); // pages laid out without paragraphs
  if (m.n < 2 || (m.left >= 8 && m.right <= width - 8)) return;
  const style = doc.createElement("style");
  style.id = "ark-margins";
  style.textContent = "html body{box-sizing:border-box!important;padding-left:clamp(14px,2.5vw,28px)!important;padding-right:clamp(14px,2.5vw,28px)!important}";
  doc.head.append(style);
  if (measure().left < 8) style.textContent = "html{box-sizing:border-box!important;padding-left:clamp(14px,2.5vw,28px)!important;padding-right:clamp(14px,2.5vw,28px)!important}";
}
// Links inside a page become ordinary Ark navigation, so Back and Forward treat
// them like everything else. Coordinates open on Ark's own map.
function routeFrameLinks(doc, pageTitle) {
  doc.addEventListener("keydown", historyKeys);
  doc.addEventListener("click", e => {
    const a = e.target.closest?.("a[href]");
    if (!a || e.button || e.metaKey || e.ctrlKey || e.shiftKey || a.hasAttribute("download")) return;
    const g = parseGeo(a.getAttribute("href"));
    if (g) {
      e.preventDefault(); e.stopPropagation();
      if (a.dataset.zoom) g.zoom = +a.dataset.zoom;
      const listing = a.closest(".vcard, .h-card")?.querySelector(".fn, .org, .listing-name, .p-name");
      g.label ||= listing?.textContent.trim() || pageTitle() || "";
      location.hash = geoHash(g);
      return;
    }
    const target = a.getAttribute("target");
    if (target && !/^_(self|top|parent)$/i.test(target)) return;
    let url; try { url = new URL(a.href, doc.baseURI); } catch { return; }
    if (url.origin !== location.origin || !/^\/(kiwix\/content|files)\//.test(url.pathname)) return;
    const here = doc.defaultView.location;
    e.preventDefault();
    if (url.pathname === here.pathname && url.search === here.search) {
      if (url.hash) (doc.getElementById(decodeURIComponent(url.hash.slice(1))) || doc.getElementsByName(decodeURIComponent(url.hash.slice(1)))[0])?.scrollIntoView();
      doc.defaultView.history.replaceState(doc.defaultView.history.state, "", url.href);
      history.replaceState(null, "", "#/read?" + new URLSearchParams({ u: url.pathname + url.search + url.hash, t: pageTitle() }));
      return;
    }
    location.hash = `#/read?u=${encodeURIComponent(url.pathname + url.search + url.hash)}&t=${encodeURIComponent(a.textContent.trim().slice(0, 120))}`;
  }, true);
}
async function read(params, returning) {
  const live = onScreen(); // see render()
  const u = params.get("u");
  if (!u || !(u.startsWith("/kiwix/") || u.startsWith("/files/"))) { location.hash = "#/"; return; }
  const at = parseFloat(params.get("at") || ""), page = +params.get("page") || 0, isDoc = u.startsWith("/files/");
  const trackReading = !incognito;
  const isWeb = u.startsWith("/files/web/");
  const spot = mapSpotFromLink(u);
  if (spot) { goReplace("#/maps?" + new URLSearchParams({ ...spot, label: params.get("t") || "" })); return; }
  main.className = "full";
  const shellLink = (link, title) => `#/read?${new URLSearchParams({ u: link, t: title || "" })}`;
  const pdf = /\.pdf(?:[?#]|$)/i.test(u);
  const translate = !isWeb && (!isDoc || pdf);
  toolbar.setPage({
    ...readerActions(pdf), rel: !isDoc, srcb: !isDoc,
    speak: canSpeak() && !isDoc,
    newtab: { href: shellLink(u, params.get("t")) }
  });
  // Moving from one page of an archive to the next keeps the same frame and
  // swaps its page in place. Rebuilding the frame shows a blank one first, and
  // the new page paints before it has its theme and margins.
  let frame = $("#frame:not([sandbox])"), stale = null;
  try {
    const here = frame?.closest(".reader") === main.firstElementChild && frame?.contentWindow.location;
    if (here && !isDoc && !page && here.pathname.startsWith("/kiwix/")) {
      stale = frame.contentDocument; // still showing the page being left; it is not the new one
      const to = new URL(u, location.origin);
      if (to.pathname + to.search !== here.pathname + here.search) frame.contentWindow.location.replace(to.href);
      else { stale = null; if (here.hash !== to.hash) here.replace(to.href); }
    } else frame = null;
  } catch { frame = null; }
  if (!frame) {
    stale = null;
    main.innerHTML = `<div class="reader"><div class="reader-view">
      <div class="reader-viewport">
        <div class="reader-controls">
          <button class="reader-tools-toggle" type="button" aria-controls="reader-tools" aria-expanded="false" title="Zoom and pan" aria-label="Zoom and pan">${ic("zoom", "sm")}</button>
          <div class="reader-tools" id="reader-tools" role="group" aria-label="Viewer controls" hidden>
            <button type="button" data-zoom="-1" title="Zoom out (Ctrl or Command with −)" aria-label="Zoom out">${ic("minus", "sm")}</button>
            <button type="button" data-zoom="0" title="Reset zoom (Ctrl or Command with 0)" aria-label="Reset zoom">100%</button>
            <button type="button" data-zoom="1" title="Zoom in (Ctrl or Command with +)" aria-label="Zoom in">${ic("plus", "sm")}</button>
            <button type="button" data-pan aria-pressed="false" title="Drag to pan the page">Pan</button>
          </div>
        </div>
        <div class="reader-scroll"><iframe id="frame" title="Page" ${isWeb ? 'sandbox="allow-scripts"' : ""} src="${esc(page ? `${u}#page=${page}` : u)}"></iframe></div>
        <div class="reader-pan" role="region" tabindex="-1" aria-label="Pan the page with the arrow keys" hidden></div>
      </div></div></div>`;
    frame = $("#frame");
  }
  arkReaderZoom.open(frame, stale, pdf);
  const backTo = returning ? savedScroll().frac || 0 : 0;
  const requested = new URL(u, location.origin);
  const cur = { link: u, title: params.get("t") || "" };
  const openTranslation = automatic => {
    if (!live() || !translate) return;
    if (stale && frame.contentDocument === stale) {
      if (!automatic) toast("Wait for the new page to load.");
      return;
    }
    arkTranslate.reader(frame, cur.link, page || +u.match(/#page=(\d+)/)?.[1] || 1, automatic);
  };
  if (translate) arkTranslate.bind(openTranslation);
  bookmarks.paint();
  let first = true, lastSent = 0, seenDoc = null;
  const onFrame = async () => {
    if (!live()) return;
    let doc, destination = u;
    if (!isWeb) try {
      doc = frame.contentDocument;
      const here = frame.contentWindow.location;
      if (here.href === "about:blank") return;
      cur.link = here.pathname + here.search;
      destination = cur.link + (page ? "" : here.hash);
    } catch (e) { doc = null; }
    if (doc && (doc === seenDoc || doc === stale)) return; // this page has already been set up, or is the one being left
    if (seenDoc) { arkSpeech.stop(); arkTranslate.close(); } // a link led to another page
    seenDoc = doc;
    const resume = $("#resume");
    resume.disabled = true;
    resume.onclick = null;
    // Bundled articles opt in. Print just the document inside the reader.
    const printSlot = doc?.querySelector(".crumbs [data-ark-print]");
    if (printSlot) {
      if (window.arkNative) printSlot.textContent = "Use Print above for text. For the original layout, choose View → Open in Web Browser, then Print article.";
      else {
        const button = doc.createElement("button");
        button.textContent = "Print article";
        button.onclick = () => doc.defaultView.print();
        printSlot.replaceChildren(button);
      }
    }
    if (doc?.title) { cur.title = doc.title; pageTitle(cur.title); }
    $("#newtab").href = shellLink(cur.link, cur.title);
    updatePageContext();
    if (translate && arkTranslate.always()) openTranslation(true);
    if (!isDoc) {
      $("#rel").href = `#/related?u=${encodeURIComponent(cur.link)}&t=${encodeURIComponent(cur.title)}`;
      const m = /^\/kiwix\/content\/([^/]+)/.exec(cur.link);
      $("#srcb").href = m ? `#/browse?book=${encodeURIComponent(m[1])}&at=${encodeURIComponent(cur.title)}` : "#/library";
    }
    // A redirect can change the article. Keep anchors in the address and
    // track reading progress against the whole page as before.
    if (!isWeb && /^(\/kiwix\/content|\/files)\//.test(destination) &&
        destination !== requested.pathname + requested.search + requested.hash) {
      history.replaceState(null, "", shellLink(destination, cur.title));
    }
    if (trackReading) api("/api/saved/history", { link: cur.link, title: cur.title }).then(arkLinks.refreshVisited).catch(() => {});
    const textDoc = doc && doc.documentElement && !isDoc;
    if (textDoc) {
      // Some WebKit sessions stall while the archive opens its browser
      // database. Ark also indexes these PDFs directly from the archive.
      const documents = /^\/kiwix\/content\/(zimgit-[^/]+)\/home$/.exec(doc.location.pathname);
      if (documents) setTimeout(() => {
        if (!live() || seenDoc !== doc || doc.querySelector("#doc-list > *")) return;
        const loader = doc.getElementById("loader");
        if (!loader) return;
        const link = doc.createElement("a");
        link.href = "/#/browse?book=" + encodeURIComponent(documents[1]);
        link.textContent = "Browse these documents in Ark";
        link.onclick = e => { e.preventDefault(); location.hash = link.hash; };
        loader.before(link);
      }, 2500);
      if (/^\/kiwix\/content\/ark_en_without-power(?:_[^/]+)?\/noaa-weather-radio(?:\.html)?$/.test(doc.location.pathname)) {
        const link = doc.createElement("a");
        link.href = "/#/radio?kind=weather&same=1";
        link.textContent = "Open NOAA weather alerts and SAME codes in Ark";
        // Kiwix sandboxes its pages, so navigate from Ark's shell.
        link.onclick = e => { e.preventDefault(); location.hash = "#/radio?kind=weather&same=1"; };
        const paragraph = doc.createElement("p");
        paragraph.append(link);
        doc.querySelector("h1")?.after(paragraph);
      }
      const moveTo = f => { const el = scrollerOf(doc); el.scrollTop = f * (el.scrollHeight - el.clientHeight); };
      if (first && (at > 0 || backTo > 0)) setTimeout(() => moveTo(at || backTo), 60);
      else if (trackReading) {
        const p = await api("/api/saved/place?link=" + encodeURIComponent(cur.link)).catch(() => null);
        if (live() && doc === seenDoc && p?.found && p.place.fraction > 0.03 && p.place.fraction < 0.97) {
          resume.disabled = false;
          resume.onclick = () => { moveTo(p.place.fraction); resume.disabled = true; };
        }
      }
      if (trackReading) doc.addEventListener("scroll", () => {
        if (Date.now() - lastSent < 2500) return;
        lastSent = Date.now();
        api("/api/saved/place", { link: cur.link, ...readingPlace(doc) }).catch(() => {});
      }, true);
    }
    first = false;
  };
  // Each page gets margins and map links as soon as it can be read.
  const prepared = new WeakMap();
  const prepare = () => {
    let doc;
    try { doc = frame.contentDocument; } catch { return; }
    if (!doc?.body || doc.URL === "about:blank" || doc === stale) return;
    if (isDoc) {
      if (doc.contentType === "text/html") { themePage(doc, false); arkLinks.watch(doc); arkInspect.watch(doc); }
      return;
    }
    // A page is drawn while it is still loading, so it is prepared then too, once its styles are in.
    if (doc.readyState === "loading" && ![...doc.querySelectorAll('link[rel~="stylesheet"]')].every(l => l.sheet)) return;
    const stage = doc.readyState === "complete" ? 3 : doc.readyState === "loading" ? 1 : 2, was = prepared.get(doc) || 0;
    if (was >= stage) return;
    prepared.set(doc, stage);
    if (!was) { routeFrameLinks(doc, () => cur.title); arkFind.watch(doc); arkLinks.watch(doc); arkInspect.watch(doc); }
    arkLinks.labelMissingMedia(doc);
    fitPageMargins(doc);
    themePage(doc);
  };
  if (isWeb) {
    // A sandboxed collection owns its document. Record the requested page once.
    onFrame();
  } else {
    if (!isDoc) {
      startPolling(prepare, 120);
      // Theme the page before its first paint.
      const until = Date.now() + 4000;
      const tick = () => { if (!live() || Date.now() > until) return; prepare(); requestAnimationFrame(tick); };
      tick();
    }
    frame.onload = () => { prepare(); onFrame(); };
    if (!stale && frame.contentDocument?.readyState === "complete" && frame.contentWindow.location.href !== "about:blank") frame.onload();
  }
  wireReaderActions(frame, cur, page, () => stale);
  const speak = $("#speak");
  if (!speak.disabled) {
    const paint = (on, waiting) => paintSpeechButton(speak, on, waiting, "Read aloud", "", { iconOnly: true });
    paint(false);
    speak.toolSettings = ["Voice and speed…", readingSettings];
    speak.onmousedown = e => e.preventDefault(); // Keep the article selection until readDocument sees it.
    speak.onclick = () => {
      if (speak.classList.contains("on")) return arkSpeech.stop();
      let doc = null;
      try { doc = frame.contentDocument; } catch {}
      if (doc?.body) arkSpeech.readDocument(doc, { onState: paint });
    };
  }
}

// ---------- Related articles and browsing ----------
const preferredLang = () => profileLocal.getItem("ark.lang") || "";
// The icon of the source a result comes from: the collection's own icon, or its category's.
function sourceIcon(r, icons) {
  const tip = esc(r.source || "Ark");
  if (icons[r.book]) return `<img class="src-ic" src="${esc(icons[r.book])}" alt="" title="${tip}" loading="lazy" onerror="this.style.visibility='hidden'">`;
  const name = r.category && r.category !== "ark" ? catInfo(r.category).icon : kindInfo(r)[1];
  return `<span class="src-ic" title="${tip}">${ic(name, "sm")}</span>`;
}
function listRow(r, current, icons) {
  const [kind, icon] = kindInfo(r);
  return `<div class="list-row ${current ? "on" : ""}">${icons ? sourceIcon(r, icons) : ic(icon, "sm")}<div class="grow"><a href="${esc(resultHref(r))}">${esc(r.title)}</a>${r.snippet ? `<div class="small muted clip">${esc(r.snippet)}</div>` : ""}${r.source && r.showSource ? `<div class="small muted">${esc(r.source)}</div>` : ""}</div>${r.link.startsWith("/kiwix/") && !r.lat ? `<a class="list-rel" href="#/related?u=${encodeURIComponent(r.link)}&t=${encodeURIComponent(r.title)}" title="See what's connected to this">${ic("graph", "xs")}</a>` : ""}</div>`;
}
const REL_SORTS = [["", "Most connected first"], ["az", "Title A to Z"], ["za", "Title Z to A"], ["source", "Source"]];
async function related(params) {
  const live = onScreen(); // see render()
  await currentStatus();
  if (!live()) return;
  const u = params.get("u") || "", t = params.get("t") || "", lang = preferredLang();
  const q = new URLSearchParams({ link: u, title: t, lang });
  main.innerHTML = `<a class="backlink" href="#/read?u=${encodeURIComponent(u)}&t=${encodeURIComponent(t)}">${ic("arrow-left", "sm")}Back to the article</a><h1 style="margin-top:8px">${esc(t || "Related")}</h1><div id="relsrc" class="muted"></div>
    <div class="lib-tools rel-tools" hidden><input type="search" id="relq" placeholder="Filter by keyword…" autocomplete="off" aria-label="Filter related pages"><select id="relfrom" aria-label="Source"></select><select id="relsort" aria-label="Sort">${REL_SORTS.map(([v, l]) => `<option value="${v}">${esc(l)}</option>`).join("")}</select><button class="btn" id="reltoggle"></button></div>
    <p class="muted small" id="relnone" hidden>Nothing here matches that.</p><div id="related-results"><p class="muted">Looking for connections…</p></div><div id="relm"></div>`;
  const [r, lib] = await Promise.all([api("/api/related?" + q), api("/api/library").catch(() => ({ books: [] })), loadCatalog().catch(() => {})]);
  const l = r.links, box = $("#related-results");
  if (!live()) return;
  if (!box) return;
  const icons = Object.fromEntries(lib.books.filter(b => b.icon).map(b => [b.name, b.icon]));
  const title = r.title || t;
  $("h1", main).textContent = title;
  if (l.book) $("#relsrc").innerHTML = `From ${sourceIcon({ book: l.book, source: l.source }, icons)} <a href="#/browse?book=${encodeURIComponent(l.book)}&at=${encodeURIComponent(title)}">${esc(l.source)}</a>`;
  const secs = [
    { id: "from", head: "Pages that link here", sub: l.linkedFromTotal > l.linkedFrom.length ? `${l.linkedFromTotal.toLocaleString()} pages link here. These are the most prominent.` : "", items: l.linkedFrom },
    { id: "to", head: "Linked from this page", items: l.linksTo },
    { id: "same", head: "Same topic elsewhere", items: r.sameTopic, showSource: true },
    { id: "near", head: `Next to it in ${l.source}`, items: l.nearby, after: `<a class="btn small" style="margin-top:8px" href="#/browse?book=${encodeURIComponent(l.book)}&at=${encodeURIComponent(title)}">${ic("list", "sm")}Browse all of ${esc(l.source)}</a>` },
  ];
  const notice = l.found && !l.linksKnown ? `<div class="notice" style="margin-top:12px">Links between pages are still being indexed for this collection.</div>` : "";
  const closed = new Set(JSON.parse(profileLocal.getItem("ark.relClosed") || "[]"));
  const saveClosed = () => profileLocal.setItem("ark.relClosed", JSON.stringify([...closed]));
  const kw = $("#relq"), from = $("#relfrom"), sort = $("#relsort"), toggle = $("#reltoggle"), tools = $(".rel-tools");
  // One name per collection: mentions come from the full-text search, which names collections differently.
  const keyOf = x => x.book || x.source || "Ark", names = {};
  const srcOf = x => names[keyOf(x)] ||= x.source || "Ark";
  if (l.book) names[l.book] = l.source;
  const order = { az: (a, b) => a.title.localeCompare(b.title), za: (a, b) => b.title.localeCompare(a.title), source: (a, b) => srcOf(a).localeCompare(srcOf(b)) || a.title.localeCompare(b.title) };
  const words = () => kw.value.toLowerCase().split(/\s+/).filter(Boolean);
  const paintSources = () => {
    const all = [...new Set(secs.flatMap(s => s.items.map(keyOf)))].map(k => [k, srcOf(secs.flatMap(s => s.items).find(x => keyOf(x) === k))]).sort((a, b) => a[1].localeCompare(b[1])), was = from.value;
    from.innerHTML = `<option value="">All sources</option>` + all.map(([k, n]) => `<option value="${esc(k)}" ${k === was ? "selected" : ""}>${esc(n)}</option>`).join("");
    tools.hidden = !all.length;
  };
  const paintToggle = () => { const d = $$(".rel-sec", box); toggle.textContent = d.length && d.every(x => x.open) ? "Collapse all" : "Expand all"; };
  const paint = () => {
    const w = words(), src = from.value, by = order[sort.value];
    let shown = 0;
    box.innerHTML = secs.map(s => {
      let items = s.items.filter(x => (!src || keyOf(x) === src) && w.every(k => `${x.title} ${x.snippet || ""} ${srcOf(x)}`.toLowerCase().includes(k)));
      if (!items.length) return "";
      if (by) items = [...items].sort(by);
      shown += items.length;
      const n = items.length === s.items.length ? items.length : `${items.length} of ${s.items.length}`;
      return `<details class="lib-sec rel-sec" data-sec="${s.id}" ${w.length || !closed.has(s.id) ? "open" : ""}><summary><span class="chev">${ic("chevron", "sm")}</span><span class="lib-t">${esc(s.head)}</span><span class="muted small lib-n">${n}</span></summary>
        ${s.sub ? `<p class="muted small">${esc(s.sub)}</p>` : ""}<div class="card list-card">${items.map(x => listRow({ ...x, source: srcOf(x), showSource: s.showSource }, false, icons)).join("")}</div>${s.after || ""}</details>`;
    }).join("") + notice;
    $("#relnone").hidden = !!shown || !secs.some(s => s.items.length);
    $$(".rel-sec", box).forEach(d => d.addEventListener("toggle", () => {
      if (words().length) return; // opened only to show matches
      d.open ? closed.delete(d.dataset.sec) : closed.add(d.dataset.sec);
      saveClosed(); paintToggle();
    }));
    paintToggle();
  };
  kw.oninput = from.onchange = sort.onchange = paint;
  toggle.onclick = () => {
    const d = $$(".rel-sec", box), open = !d.every(x => x.open);
    for (const x of d) { x.open = open; open ? closed.delete(x.dataset.sec) : closed.add(x.dataset.sec); }
    saveClosed(); paintToggle();
  };
  paintSources(); paint();
  const m = $("#relm"); m.innerHTML = `<p class="muted small">Searching the full text for mentions…</p>`;
  const x = await api("/api/related/mentions?" + q).catch(() => ({ results: [] }));
  if (!live() || $("#relm") !== m) return;
  m.innerHTML = "";
  secs.push({ id: "ment", head: "Mentioned in", sub: x.total > x.results.length ? `About ${x.total.toLocaleString()} pages mention this.` : "", items: x.results, showSource: true });
  paintSources(); paint();
}
async function browse(params) {
  const live = onScreen(); // see render()
  await currentStatus();
  if (!live()) return;
  const lib = await api("/api/library"), book = params.get("book");
  if (!live()) return;
  if (!book) {
    main.innerHTML = `<h1>Browse</h1><div class="card list-card">${lib.books.map(b => `<div class="list-row">${ic("library", "sm")}<a class="grow" href="#/browse?book=${encodeURIComponent(b.name)}">${esc(b.title)}</a></div>`).join("")}</div>`;
    return;
  }
  const at = params.get("at") || "", pos = params.get("pos") || "", lang = preferredLang();
  const load = (at, signal, pos = "") => requestJSON("/api/browse?" + new URLSearchParams({ book, at, pos, lang, limit: 60 }), undefined, signal);
  const p = await load(at, undefined, pos);
  if (!live()) return;
  const info = lib.books.find(b => b.name === book);
  const go = o => `#/browse?` + new URLSearchParams({ book, ...o });
  main.innerHTML = `<h1>${esc(info?.title || p.source || book)}</h1><p class="muted">${info?.link ? `<a href="#/read?u=${encodeURIComponent(info.link + "/")}&t=${encodeURIComponent(info.title)}">Open its home page</a> · ` : ""}${p.total ? `${p.total.toLocaleString()} entries` : ""}</p>
    <form id="bf" class="searchbar s-top"><input type="search" id="bq" placeholder="Jump to a title…" value="${esc(at)}" autocomplete="off" aria-label="Jump to a title"><button class="btn">Jump</button><button class="btn" type="button" id="brs">Search inside</button></form>
    <div class="az">${"#ABCDEFGHIJKLMNOPQRSTUVWXYZ".split("").map(c => `<a href="${go({ at: c === "#" ? "0" : c })}">${c}</a>`).join("")}</div>
    <div id="browse-results" aria-live="polite"></div>`;
  const results = $("#browse-results");
  function draw(p, at) {
    const pager = `<div class="row browse-pager">${p.prev >= 0 ? `<a class="btn small" href="${go({ pos: p.prev })}">${ic("arrow-left", "sm")}Previous</a>` : ""}<span class="spacer"></span>${p.next >= 0 ? `<a class="btn small" href="${go({ pos: p.next })}">Next${ic("arrow-right", "sm")}</a>` : ""}</div>`;
    const wanted = at.toLowerCase();
    results.innerHTML = p.items.length ? pager + `<div class="card list-card">${p.items.map(x => listRow(x, wanted && x.title.toLowerCase() === wanted)).join("")}</div>` + pager : `<div class="notice">${p.total ? at ? "No entries at or after this title in your chosen language." : "Nothing here in your chosen language." : "This collection is still being indexed, or has nothing to list."}</div>`;
  }
  draw(p, at);
  liveSearch($("#bq"), results, (q, signal) => load(q, signal), (page, q) => {
    if (!live()) return;
    draw(page, q);
    history.replaceState(null, "", go({ at: q }));
  }, { allowEmpty: true });
  $("#brs").onclick = () => { const v = $("#bq").value.trim(); if (v) location.hash = "#/search?" + new URLSearchParams({ q: v, in: book }); else $("#bq").focus(); };
}

// ---------- Saved ----------
function whenText(iso) { const d = new Date(iso), t = new Date(); return d.toDateString() === t.toDateString() ? d.toLocaleTimeString(undefined, { hour: "numeric", minute: "2-digit" }) : d.toLocaleDateString(undefined, { month: "short", day: "numeric", year: d.getFullYear() === t.getFullYear() ? undefined : "numeric" }); }
function savedIcon(item) {
  if (item.link.startsWith("ark://")) return `<span class="src-ic saved-icon" title="Ark page">${ic("link", "xs")}</span>`;
  const file = item.link.startsWith("/files/");
  const src = localIcon(item.icon);
  return `<span class="src-ic saved-icon ${file ? "document" : ""}" title="${esc(item.book || (file ? "Document" : "Article"))}">${ic(file ? "file" : "book", "xs")}${src ? `<img src="${esc(src)}" alt="" loading="lazy" draggable="false" onerror="this.remove()">` : ""}</span>`;
}

async function historyLimit(h) {
  let limitMB;
  const done = modal({ title: "History storage", ok: "Save",
    body: `<p>Visits and reading positions use ${esc(h.usedBytes < 1000 ? h.usedBytes + " bytes" : fmtBytes(h.usedBytes))} of ${esc(h.limitMB)} MB.</p>
      <label class="fld">Storage limit (1–1,000 MB)<input type="number" id="h-limit" min="1" max="1000" required value="${esc(h.limitMB)}"></label>
      <p>Ark removes the oldest entries first. Lowering the limit can remove entries immediately.</p>`,
    onOk: () => {
      const input = $("#h-limit");
      if (!input.reportValidity()) return false;
      limitMB = input.valueAsNumber;
    } });
  $("#h-limit").select();
  if (await done && limitMB !== h.limitMB) return { limitMB };
}

async function historyRange() {
  let range;
  const done = modal({ title: "Clear history", ok: "Clear history", danger: true,
    body: `<div class="history-range">
      <label><input type="radio" name="range" id="h-recent" checked> Last</label>
      <input type="number" id="h-count" aria-label="Amount of time" value="1" min="1" required>
      <select id="h-unit" aria-label="Unit of time"><option value="1">minute</option><option value="60" selected>hour</option><option value="1440">day</option></select>
      <label><input type="radio" name="range" id="h-all-time"> All time</label></div>
      <p>This deletes visits and reading positions saved during that time across this profile, even outside the search results. Bookmarks and conversations stay.</p>`,
    onOk: () => {
      if ($("#h-all-time").checked) range = { all: true };
      else {
        if (!count.reportValidity()) return false;
        range = { minutes: count.valueAsNumber * unit.value };
      }
    } });
  const count = $("#h-count"), unit = $("#h-unit");
  const update = () => {
    count.disabled = unit.disabled = $("#h-all-time").checked;
    count.max = 36500 * 1440 / unit.value;
    for (const option of unit.options) option.textContent = option.textContent.replace(/s$/, "") + (count.valueAsNumber === 1 ? "" : "s");
  };
  $(".history-range").oninput = update;
  update();
  count.focus();
  if (await done) return range;
}

async function savedHistory(box, params, place) {
  const live = onScreen(), limit = 100;
  const offset = Math.max(0, parseInt(params.get("offset")) || 0);
  const load = (q, signal, offset = 0) => requestJSON("/api/saved/history?" + new URLSearchParams({ q, limit, offset }), undefined, signal);
  let q = params.get("q") || "", h = await load(q, undefined, offset);
  if (!box.isConnected) return;
  const href = offset => "#/saved?" + new URLSearchParams({ tab: "history", q, offset });
  if (!h.items.length && offset) { goReplace(href(0)); return; }
  const empty = () => q ? "No visits match this search." : $("#hk", box).checked ? "Pages you read in regular tabs will appear here." : "History is off.";
  box.innerHTML = `<div class="row wrap history-tools">
    <form id="hf" class="grow"><input type="search" id="hq" autocomplete="off" aria-label="Search history" placeholder="Search history" value="${esc(q)}"></form>
    <label class="check"><input type="checkbox" id="hk" ${h.keep ? "checked" : ""}>Keep history</label>
    <button class="btn" id="h-storage">${ic("sliders", "sm")}${esc(h.limitMB)} MB limit</button>
    <button class="btn" id="hc">Clear history…</button></div>
    ${incognito ? '<p class="muted small">This window is incognito. Keep history applies to regular tabs.</p>' : ""}
    <div id="history-results" aria-live="polite"></div>`;
  const results = $("#history-results", box);
  const cancel = liveSearch($("#hq", box), results, (query, signal) => load(query, signal), (page, query) => {
    if (!live()) return;
    h = page; q = query;
    params.set("q", q); params.set("offset", "0");
    history.replaceState(null, "", href(0));
    draw(0);
  }, { allowEmpty: true });
  const change = async (action, body) => {
    if (!body || !box.isConnected) return;
    try {
      await api("/api/saved/history/" + action, body);
      arkLinks.refreshVisited();
      if (box.isConnected) { cancel(); await savedHistory(box, params, place); }
    } catch (err) { toast(err.message); }
  };
  $("#hk").onchange = async e => {
    const input = e.target;
    input.disabled = true;
    try {
      await api("/api/saved/history/settings", { keep: input.checked });
      const message = $(".card.muted", results);
      if (message) message.textContent = empty();
    } catch (err) { input.checked = !input.checked; toast(err.message); }
    input.disabled = false;
  };
  $("#h-storage").onclick = async () => change("settings", await historyLimit(h));
  $("#hc").onclick = async () => change("clear", await historyRange());
  draw(offset);

  function draw(offset) {
    const row = v => {
      const title = esc(v.title || v.link);
      const sub = [v.book, ...place(v), whenText(v.at), v.available ? "" : "Not in this library"].filter(Boolean).join(" · ");
      return `<div class="res"><input type="checkbox" value="${esc(v.id)}" aria-label="Select ${title}">${savedIcon(v)}
        <div class="grow">${v.available ? `<a href="${esc(readHref(v))}"><b>${title}</b></a>` : `<b class="muted">${title}</b>`}<div class="small muted">${esc(sub)}</div></div>
        <button class="icon-btn" data-del="${esc(v.id)}" aria-label="Remove ${title}" title="Remove">${ic("trash", "sm")}</button></div>`;
    };
    results.innerHTML = h.items.length ? `<div class="card history-list">
        <div class="row wrap history-actions">
          <label class="row"><input type="checkbox" id="h-select">Select all shown</label>
          <span class="grow small muted" id="h-status" aria-live="polite"></span>
          <button class="btn small danger" id="h-delete" disabled>${ic("trash", "sm")}Delete selected</button>
          ${offset ? `<a class="btn small" href="${esc(href(offset - limit))}">Newer</a>` : ""}
          ${h.more ? `<a class="btn small" href="${esc(href(offset + limit))}">Older</a>` : ""}
        </div>${h.items.map(row).join("")}</div>` : `<div class="card muted">${empty()}</div>`;
    if (!h.items.length) return;

    const checks = $$(".res input", results), all = $("#h-select"), del = $("#h-delete");
    const selected = () => checks.filter(c => c.checked);
    let anchor = -1;
    function update() {
      const n = selected().length;
      all.checked = n === checks.length;
      all.indeterminate = n > 0 && !all.checked;
      del.disabled = !n;
      $("#h-status", results).textContent = n ? `${n} selected` : "Shift-click to select a range";
    }
    all.onclick = () => {
      checks.forEach(c => c.checked = all.checked);
      anchor = -1;
      update();
    };
    checks.forEach((check, i) => {
      check.onclick = e => {
        if (e.shiftKey && anchor >= 0) {
          for (let j = Math.min(anchor, i); j <= Math.max(anchor, i); j++) checks[j].checked = check.checked;
        }
        anchor = i;
        update();
      };
    });
    del.onclick = () => change("remove", { ids: selected().map(c => c.value) });
    $$(".res [data-del]", results).forEach(b => b.onclick = () => change("remove", { id: b.dataset.del }));
    update();
  }
}

async function saved(params) {
  const live = onScreen(); // see render()
  await currentStatus();
  if (!live()) return;
  const tab = params.get("tab") || "bookmarks";
  const tabs = [["bookmarks", "Bookmarks", "bookmark"], ["history", "History", "history"], ["chats", "Conversations", "message"]];
  main.innerHTML = `<h1>Saved</h1><p class="muted">Stored on this Ark only. Copies you make for other people don't include any of this.</p>
    <div class="tabs">${tabs.map(([id, t, i]) => `<a class="chip ${id === tab ? "active" : ""}" href="#/saved?tab=${id}">${ic(i, "sm")}${t}</a>`).join("")}</div><div id="sv"></div>`;
  const box = $("#sv");
  const row = (href, title, sub, id, off) => `<div class="res">${ic("file", "sm")}<div class="grow">${off ? `<b class="muted">${esc(title)}</b>` : `<a href="${esc(href)}"><b>${esc(title)}</b></a>`}<div class="small muted">${esc(sub)}</div></div>
    ${tab === "chats" ? `<button class="btn small" data-reveal-chat="${esc(id)}">Show in Finder</button><button class="btn small" data-save-chat="${esc(id)}">Save as Markdown…</button>` : ""}
    <button class="icon-btn" data-del="${esc(id)}" title="Remove">${ic("trash", "sm")}</button></div>`;
  const place = x => [x.section, x.page ? `page ${x.page}` : "", x.fraction > 0.03 ? `${Math.round(x.fraction * 100)}% through` : ""].filter(Boolean);
  if (tab === "bookmarks") {
    const { items, folders } = await api("/api/saved/bookmarks");
    if (!live()) return;
    bookmarks.update(items);
    for (const b of items) if (b.available && !readHref(b)) b.available = false;
    const cur = params.get("f") || "all", open = folders.find(f => f.id === cur);
    const kids = id => folders.filter(f => (f.parent || "") === id);
    const under = id => [id, ...kids(id).flatMap(f => under(f.id))];
    const count = id => { const s = new Set(under(id)); return items.filter(b => s.has(b.folder || "")).length; };
    const link = (id, label, n, depth = 0, icon = "folder") => `<a class="fold ${cur === id ? "on" : ""}" data-drop="${esc(id)}" style="padding-left:${8 + depth * 14}px" href="#/saved?tab=bookmarks&f=${encodeURIComponent(id)}">${ic(icon, "sm")}<span class="grow">${esc(label)}</span><span class="small muted">${n}</span></a>`;
    const tree = (id, d) => kids(id).map(f => link(f.id, f.name, count(f.id), d) + tree(f.id, d + 1)).join("");
    const opts = (sel, skip = "") => { const walk = (id, d) => kids(id).filter(f => f.id !== skip).map(f => `<option value="${esc(f.id)}" ${f.id === sel ? "selected" : ""}>${"  ".repeat(d)}${esc(f.name)}</option>` + walk(f.id, d + 1)).join(""); return walk("", 0); };
    const shown = cur === "all" ? items : cur === "none" ? items.filter(b => !b.folder) : items.filter(b => new Set(under(cur)).has(b.folder || ""));
    const pathOf = id => { const f = folders.find(x => x.id === id); return f ? [...(f.parent ? pathOf(f.parent) : []), f.name] : []; };
    box.innerHTML = `<div class="marks"><aside class="folds" data-resize="right" data-resize-key="saved-folders" data-resize-min="150" data-resize-max="45%" data-resize-label="Drag to change the width of the folder list">${link("all", "All bookmarks", items.length, 0, "bookmark")}${link("none", "Not in a folder", items.filter(b => !b.folder).length, 0, "file")}${tree("", 0)}<button class="btn small" id="newf">${ic("folder-plus", "sm")}New folder</button></aside>
      <div class="grow marks-main">${open ? `<div class="row split"><h2 class="ttl" style="margin:0">${ic("folder")}${esc(pathOf(open.id).join(" / "))}</h2><div class="row wrap"><button class="btn small" id="subf">New folder inside</button><button class="btn small" id="renf">Rename</button><button class="btn small" id="delf">Delete</button></div></div>` : ""}
      ${shown.length ? `<div class="card">${shown.map(b => `<div class="res mark" draggable="true" data-id="${esc(b.id)}">${savedIcon(b)}<div class="grow">${b.available ? `<a href="${esc(readHref(b))}"><b>${esc(b.title)}</b></a>` : `<b class="muted">${esc(b.title)}</b>`}<div class="small muted">${esc([b.book, ...place(b), whenText(b.at), b.note, b.available ? "" : "Not in this library"].filter(Boolean).join(" · "))}</div></div>
        <button class="btn small" data-finder>Show in Finder</button><select class="mv" aria-label="Move to folder"><option value="">${folders.length ? "No folder" : "No folders yet"}</option>${opts(b.folder || "")}</select><button class="icon-btn" data-del="${esc(b.id)}" title="Remove bookmark" aria-label="Remove bookmark">${ic("trash", "sm")}</button></div>`).join("")}</div>` : `<div class="card muted">${items.length ? "Nothing in this folder yet. Drag a bookmark here, or use the menu beside it." : "Use Bookmark while reading or the star in the address bar to save a page."}</div>`}</div></div>`;
    const handle = fn => (...args) => fn(...args).catch(documentError);
    const addIn = handle(async parent => { const name = await askName("New folder", ""); if (name) { const f = await api("/api/saved/folders", { name, parent }); location.hash = `#/saved?tab=bookmarks&f=${f.id}`; } });
    $("#newf").onclick = () => addIn("");
    if (open) {
      $("#subf").onclick = () => addIn(open.id);
      $("#renf").onclick = handle(async () => { const name = await askName("Rename folder", open.name); if (name) { await api("/api/saved/folders", { ...open, name }); saved(params); } });
      $("#delf").onclick = handle(async () => { if (await modal({ title: `Delete “${open.name}”?`, body: `All files and folders in this Documents folder move up one level, including maps and calculations.`, ok: "Delete", danger: true })) { await api("/api/saved/folders/remove", { id: open.id }); location.hash = `#/saved?tab=bookmarks${open.parent ? "&f=" + open.parent : ""}`; } });
    }
    const move = handle(async (id, folder) => { await api("/api/saved/bookmarks/move", { ids: [id], folder: folder === "none" || folder === "all" ? "" : folder }); saved(params); });
    box.onchange = e => { if (e.target.classList.contains("mv")) move(e.target.closest("[data-id]").dataset.id, e.target.value); };
    box.ondragstart = e => { const r = e.target.closest?.("[data-id]"); if (r) e.dataTransfer.setData("text/ark-mark", r.dataset.id); };
    box.ondragover = e => { const f = e.target.closest(".fold"); if (f) { e.preventDefault(); f.classList.add("over"); } };
    box.ondragleave = e => e.target.closest?.(".fold")?.classList.remove("over");
    box.ondrop = e => { const f = e.target.closest(".fold"), id = e.dataTransfer.getData("text/ark-mark"); if (f && id) { e.preventDefault(); move(id, f.dataset.drop); } };
    box.onclick = handle(async e => { if (e.target.closest("[data-finder]")) return inFinder(e.target.closest("[data-id]").dataset.id); const b = e.target.closest("[data-del]"); if (b) { await api("/api/saved/bookmarks/remove", { id: b.dataset.del }); saved(params); } });
  } else if (tab === "history") {
    await savedHistory(box, params, place);
  } else {
    const { items, folders } = await api("/api/conversations");
    box.innerHTML = items.length ? `<div class="card">${items.map(c => row(fileURL(c.id), c.title, [chatFolderPath(folders, c.folder).join(" / "), chatStateText(c.state), c.unread ? "New answer" : "", whenText(c.updated), `${c.messages} messages`].filter(Boolean).join(" · "), c.id)).join("")}</div>` : `<div class="card muted">Conversations from Ask will appear here.</div>`;
    box.onclick = async e => {
      const reveal = e.target.closest("[data-reveal-chat]");
      if (reveal) return inFinder(reveal.dataset.revealChat);
      const id = e.target.closest("[data-save-chat]")?.dataset.saveChat;
      if (id) return saveConversation(id, items.find(c => c.id === id)?.title).catch(documentError);
      const b = e.target.closest("[data-del]");
      if (b) { await api(`/api/conversations/${b.dataset.del}/delete`, {}); saved(params); }
    };
  }
}

// ---------- Library ----------
async function library() {
  const live = onScreen(); // see render()
  await currentStatus();
  if (!live()) return;
  await loadCatalog().catch(() => {});
  if (!live()) return;
  const lib = await api("/api/library");
  if (!live()) return;
  const groups = lib.parts ? { practical: { books: [], docs: [] } } : {};
  // Older downloads carry the category they had at installation.
  const byId = itemsById();
  const groupFor = entry => groups[byId[entry.itemId]?.category || entry.category || "extra"] ||= { books: [], docs: [] };
  for (const b of lib.books) groupFor(b).books.push(b);
  for (const d of lib.docs) groupFor(d).docs.push(d);
  const order = (lib.categories || []).map(c => c.id);
  const keys = Object.keys(groups).sort((a, b) => order.indexOf(a) - order.indexOf(b));
  const closed = new Set(JSON.parse(profileLocal.getItem("ark.libClosed") || "[]"));
  const saveClosed = () => profileLocal.setItem("ark.libClosed", JSON.stringify([...closed]));
  const st = state.status;
  const bookCard = b => `<div class="book-wrap"><a class="card book" href="#/read?u=${encodeURIComponent(b.link + "/")}&t=${encodeURIComponent(b.title)}">
      <img src="${esc(b.icon)}" alt="" loading="lazy" onerror="this.style.visibility='hidden'"><div><h3>${esc(b.title)}</h3><p>${esc(b.summary)}</p></div></a>
      <a class="book-browse" href="#/browse?book=${encodeURIComponent(b.name)}" title="List everything in this collection">${ic("list", "xs")}Browse</a></div>`;
  const albumCard = a => `<div class="book-wrap"><a class="card book" href="#/music?c=${encodeURIComponent(a.id)}">
      <div class="bi">${ic("music")}</div><div><h3>${esc(a.title)}</h3><p>${a.tracks.length} recordings · ${fmtBytes(a.size)}</p></div></a></div>`;
  const docCards = (k, docs) => k === "music" ? musicAlbums(docs).map(albumCard) : docs.map(docCard);
  const docCard = d => `<div class="book-wrap"><a class="card book" href="#/read?u=${encodeURIComponent(d.link)}&t=${encodeURIComponent(d.title)}">
      <div class="bi">${ic("file")}</div><div><h3>${esc(d.title)}</h3><p>${esc(d.item)} · ${fmtBytes(d.size)}</p></div></a></div>`;
  const recordings = lib.docs.filter(d => isAudio(d.link)).length;
  const collections = lib.books.length + Number(!!lib.parts);
  main.innerHTML = `<div class="row"><h1>Library</h1><span class="spacer"></span><button class="btn" id="libtoggle"></button></div><p class="muted">${collections} collections and ${lib.docs.length - recordings} documents${recordings ? `, with ${recordings} recordings of music,` : ""} on <b>${esc(st?.name)}</b>.</p>
    ${st?.kiwix?.error ? `<div class="notice warn">${esc(st.kiwix.error)}</div>` : ""}
    ${Object.entries(st?.kiwix?.bad || {}).map(([f, m]) => `<div class="notice error"><b>${esc(f)}</b>: ${esc(m)}</div>`).join("")}
    ${searchForm({ placeholder: "Search titles, headings and keywords…", top: true })}
    ${!collections && !lib.docs.length ? `<p><a href="#/manage">Choose content to download ${ic("arrow-right", "xs")}</a></p>` : ""}
    ${keys.map(k => {
      const c = catInfo(k), cards = groups[k].books.map(bookCard).concat(docCards(k, groups[k].docs));
      if (lib.parts && k === "practical") cards.unshift(`<div class="book-wrap"><a class="card book" href="#/parts">
        <div class="bi">${ic("nut")}</div><div><h3>Parts &amp; materials</h3><p>Identify parts by shape and size, compare materials and print a measurement sheet.</p></div></a></div>`);
      const n = cards.length;
      return `<details class="lib-sec" data-cat="${esc(k)}" ${closed.has(k) ? "" : "open"}><summary><span class="chev">${ic("chevron", "sm")}</span>${ic(c.icon)}<span class="lib-t">${esc(c.title)}</span><span class="muted small">${n}</span></summary>
        <div class="grid">${cards.join("")}</div></details>`;
    }).join("")}`;
  attachSearch($("#sf"), q => ({ ...freshSearch(q), scope: "names" }));
  const secs = $$(".lib-sec"), toggle = $("#libtoggle");
  const paintToggle = () => { toggle.textContent = secs.every(s => s.open) ? "Collapse all" : "Expand all"; };
  paintToggle();
  secs.forEach(s => s.addEventListener("toggle", () => {
    s.open ? closed.delete(s.dataset.cat) : closed.add(s.dataset.cat);
    saveClosed(); paintToggle();
  }));
  toggle.onclick = () => {
    const open = !secs.every(s => s.open);
    secs.forEach(s => { s.open = open; open ? closed.delete(s.dataset.cat) : closed.add(s.dataset.cat); });
    saveClosed(); paintToggle();
  };
}

// ---------- Music ----------
// Recordings are documents in the "music" category, saved as
// "Artist - Title (Year).mp3". One audio element plays them, and its bar stays
// at the bottom of the window while you move between screens.
const AUDIO_RE = /\.(mp3|m4a|aac|ogg|oga|opus|wav|flac)$/i;
const isAudio = link => AUDIO_RE.test((link || "").split(/[?#]/)[0]);
function trackInfo(d) {
  const name = d.title || "", cut = name.indexOf(" - ");
  let artist = cut > 0 ? name.slice(0, cut) : "", title = cut > 0 ? name.slice(cut + 3) : name, year = "";
  const m = /\s\((\d{4})\)$/.exec(title);
  if (m) { year = m[1]; title = title.slice(0, m.index); }
  return { link: d.link, title, artist, year, album: d.item, albumId: d.itemId };
}
function musicAlbums(docs) {
  const albums = [];
  for (const d of docs || []) {
    if (d.category !== "music" || !isAudio(d.link)) continue;
    let a = albums.find(x => x.id === d.itemId);
    if (!a) albums.push(a = { id: d.itemId, title: d.item, tracks: [], size: 0 });
    a.tracks.push(trackInfo(d));
    a.size += d.size || 0;
  }
  return albums;
}
const player = (() => {
  const audio = new Audio(), bar = $("#player");
  audio.preload = "metadata";
  let queue = [], order = [], at = -1, shuffle = profileLocal.getItem("ark.shuffle") === "1", dragging = false, errors = 0, savedAt = 0;
  const cur = () => queue[order[at]];
  const clock = s => isFinite(s) && s > 0 ? `${Math.floor(s / 60)}:${String(Math.floor(s % 60)).padStart(2, "0")}` : "0:00";
  const shuffled = (n, first) => {
    const rest = [...Array(n).keys()].filter(i => i !== first);
    for (let i = rest.length - 1; i > 0; i--) { const j = Math.floor(Math.random() * (i + 1)); [rest[i], rest[j]] = [rest[j], rest[i]]; }
    return [first, ...rest];
  };
  bar.innerHTML = `<div class="pl-btns"><button class="icon-btn" data-pl="prev" title="Previous" aria-label="Previous">${ic("prev")}</button>
    <button class="icon-btn pl-play" data-pl="toggle" title="Play" aria-label="Play">${ic("play")}</button>
    <button class="icon-btn" data-pl="next" title="Next" aria-label="Next">${ic("next")}</button></div>
    <a class="pl-now" href="#/music"><b></b><span></span></a>
    <div class="pl-seek"><span class="pl-t">0:00</span><input type="range" min="0" max="1000" value="0" aria-label="Position in recording"><span class="pl-d">0:00</span></div>
    <button class="icon-btn pl-shuffle" data-pl="shuffle" title="Shuffle" aria-label="Shuffle">${ic("shuffle")}</button>
    <button class="icon-btn" data-pl="close" title="Stop and close the player" aria-label="Stop and close the player">${ic("x")}</button>`;
  const seek = $("input", bar);
  const save = () => {
    savedAt = Date.now();
    if (cur()) profileLocal.setItem("ark.player", JSON.stringify({ queue, order, at, t: audio.currentTime || 0 }));
  };
  const drawTime = () => {
    $(".pl-t", bar).textContent = clock(audio.currentTime);
    $(".pl-d", bar).textContent = clock(audio.duration);
    if (!dragging) seek.value = audio.duration ? Math.round(1000 * audio.currentTime / audio.duration) : 0;
  };
  const drawPlaying = () => {
    const b = $(".pl-play", bar), label = audio.paused ? "Play" : "Pause";
    b.innerHTML = ic(audio.paused ? "play" : "pause");
    b.title = label; b.setAttribute("aria-label", label);
  };
  const draw = () => {
    const t = cur();
    bar.hidden = !t;
    document.body.classList.toggle("playing", !!t);
    if (!t) return;
    $(".pl-now b", bar).textContent = t.title;
    $(".pl-now span", bar).textContent = [t.artist, t.year, t.album].filter(Boolean).join(" · ");
    $(".pl-now", bar).title = `${t.title}${t.artist ? " — " + t.artist : ""}`;
    $(".pl-shuffle", bar).classList.toggle("on", shuffle);
    $(".pl-shuffle", bar).setAttribute("aria-pressed", shuffle ? "true" : "false");
    drawPlaying(); drawTime();
    if ("mediaSession" in navigator && window.MediaMetadata) {
      try { navigator.mediaSession.metadata = new MediaMetadata({ title: t.title, artist: t.artist, album: t.album }); } catch {}
    }
    document.dispatchEvent(new CustomEvent("ark-track"));
  };
  const load = (autoplay = true, startAt = 0) => {
    const t = cur();
    if (!t) return;
    audio.src = t.link;
    if (startAt) audio.addEventListener("loadedmetadata", () => { audio.currentTime = Math.min(startAt, Math.max(0, audio.duration - 1)); }, { once: true });
    if (autoplay) audio.play().catch(() => {});
    draw(); save();
  };
  const next = () => { if (at < order.length - 1) { at++; load(); } else { audio.pause(); audio.currentTime = 0; drawPlaying(); } };
  const prev = () => { if (audio.currentTime > 3 || at <= 0) audio.currentTime = 0; else { at--; load(); } };
  const toggle = () => { if (!cur()) return; audio.paused ? audio.play().catch(() => {}) : audio.pause(); };
  const setShuffle = on => {
    shuffle = on;
    profileLocal.setItem("ark.shuffle", on ? "1" : "0");
    if (cur()) { const i = order[at]; order = on ? shuffled(queue.length, i) : [...queue.keys()]; at = order.indexOf(i); }
    draw(); save();
  };
  const close = () => {
    audio.pause(); audio.removeAttribute("src"); audio.load();
    queue = []; order = []; at = -1;
    profileLocal.removeItem("ark.player");
    draw();
  };
  bar.addEventListener("click", e => {
    const b = e.target.closest("[data-pl]");
    if (!b) return;
    ({ prev, next, toggle, close, shuffle: () => setShuffle(!shuffle) })[b.dataset.pl]();
  });
  seek.addEventListener("input", () => { dragging = true; $(".pl-t", bar).textContent = clock(seek.value / 1000 * audio.duration); });
  seek.addEventListener("change", () => { dragging = false; if (audio.duration) audio.currentTime = seek.value / 1000 * audio.duration; });
  audio.addEventListener("timeupdate", () => { drawTime(); if (Date.now() - savedAt > 5000) save(); });
  audio.addEventListener("loadedmetadata", drawTime);
  audio.addEventListener("playing", () => { errors = 0; });
  audio.addEventListener("play", drawPlaying);
  audio.addEventListener("pause", () => { drawPlaying(); save(); });
  audio.addEventListener("ended", next);
  audio.addEventListener("error", () => {
    if (!cur() || !audio.getAttribute("src")) return;
    toast(`Couldn't play “${cur().title}”.`);
    if (++errors < 3) next(); else { errors = 0; audio.pause(); drawPlaying(); }
  });
  if ("mediaSession" in navigator) {
    const on = (a, f) => { try { navigator.mediaSession.setActionHandler(a, f); } catch {} };
    on("play", toggle); on("pause", toggle); on("previoustrack", prev); on("nexttrack", next);
    on("seekto", d => { if (d.seekTime != null) audio.currentTime = d.seekTime; });
  }
  try { // pick up where the last visit stopped, paused
    const s = JSON.parse(profileLocal.getItem("ark.player") || "null");
    if (s?.queue?.length && s.order?.[s.at] != null) { queue = s.queue; order = s.order; at = s.at; load(false, s.t); }
  } catch {}
  return {
    play(tracks, start = 0, opts = {}) {
      if (opts.shuffle != null) { shuffle = opts.shuffle; profileLocal.setItem("ark.shuffle", shuffle ? "1" : "0"); }
      queue = tracks.slice(); order = shuffle ? shuffled(queue.length, start) : [...queue.keys()]; at = shuffle ? 0 : start;
      load();
    },
    current: cur,
    toggle,
    get playing() { return !!cur() && !audio.paused; },
  };
})();
// Music pauses while Ark reads aloud or plays a voice sample, then carries on.
let musicHeldForSpeech = false;
document.addEventListener("ark-speech", e => {
  if (e.detail.on) { if (player.playing) { player.toggle(); musicHeldForSpeech = true; } }
  else if (musicHeldForSpeech) { musicHeldForSpeech = false; if (!player.playing) player.toggle(); }
});
function markTracks() {
  const link = player.current()?.link;
  $$(".track").forEach(b => b.classList.toggle("on", b.dataset.link === link));
}
document.addEventListener("ark-track", markTracks);

async function music(params) {
  const alive = onScreen();
  const lib = await api("/api/library");
  if (!alive()) return;
  const albums = musicAlbums(lib.docs), n = albums.reduce((s, a) => s + a.tracks.length, 0);
  if (!albums.length) {
    main.innerHTML = `<h1>Music</h1><div class="notice">No music yet. <a href="#/manage?cat=music">Choose recordings to download ${ic("arrow-right", "xs")}</a></div>`;
    return;
  }
  main.innerHTML = `<h1>Music</h1><p class="muted">${n.toLocaleString()} recordings in ${albums.length} ${albums.length === 1 ? "collection" : "collections"}. Music keeps playing while you use the rest of Ark.</p>
    <div class="lib-tools"><input type="search" id="musq" placeholder="Find a recording, artist or year…" autocomplete="off" aria-label="Find a recording"></div>
    <p class="muted small" id="musnone" hidden>No recordings match that.</p>
    ${albums.map((a, ai) => `<section class="album" data-album="${esc(a.id)}"><div class="music-head"><h2>${esc(a.title)}</h2><span class="muted small">${a.tracks.length} recordings · ${fmtBytes(a.size)}</span>
      <button class="btn small" data-playall="${ai}">${ic("play", "sm")}Play</button><button class="btn small" data-shuffle="${ai}">${ic("shuffle", "sm")}Shuffle</button></div>
      <div class="tracks">${a.tracks.map((t, i) => `<button class="track" data-a="${ai}" data-t="${i}" data-link="${esc(t.link)}" data-find="${esc(`${t.title} ${t.artist} ${t.year}`.toLowerCase())}">
        <span class="tn">${i + 1}</span><span class="tt"><b>${esc(t.title)}</b>${t.artist ? `<span>${esc(t.artist)}</span>` : ""}</span><span class="ty">${esc(t.year)}</span></button>`).join("")}</div></section>`).join("")}`;
  markTracks();
  main.onclick = e => {
    const t = e.target.closest(".track"), all = e.target.closest("[data-playall]"), sh = e.target.closest("[data-shuffle]");
    if (t) {
      if (player.current()?.link === t.dataset.link) return player.toggle();
      const a = albums[+t.dataset.a];
      return player.play(a.tracks, +t.dataset.t);
    }
    if (all) player.play(albums[+all.dataset.playall].tracks, 0, { shuffle: false });
    if (sh) { const a = albums[+sh.dataset.shuffle]; player.play(a.tracks, Math.floor(Math.random() * a.tracks.length), { shuffle: true }); }
  };
  const want = params.get("play");
  const focus = params.get("c") || (want && albums.find(a => a.tracks.some(t => t.link === want))?.id);
  const q = $("#musq");
  q.value = params.get("q") || "";
  q.oninput = () => {
    replaceFilters("music", { c: focus, q: q.value });
    const words = q.value.toLowerCase().split(/\s+/).filter(Boolean);
    let any = false;
    for (const s of $$(".album")) {
      const whole = words.length && words.every(w => $("h2", s).textContent.toLowerCase().includes(w));
      let shown = 0;
      for (const t of $$(".track", s)) { const on = !words.length || whole || words.every(w => t.dataset.find.includes(w)); t.hidden = !on; shown += on; }
      s.hidden = !shown; any ||= !!shown;
    }
    $("#musnone").hidden = any;
  };
  if (q.value || want) q.oninput();
  if (want) {
    for (const a of albums) {
      const i = a.tracks.findIndex(t => t.link === want);
      if (i >= 0) { if (player.current()?.link !== want) player.play(a.tracks, i); break; }
    }
  }
  if (focus) $$(".album").find(s => s.dataset.album === focus)?.scrollIntoView({ block: "start" });
}

// Unit defaults are per profile. Keep a screen's controls and their input
// conversions together if another tab changes the defaults mid-edit.
function unitPreferences() {
  const region = new Intl.Locale(navigator.language || "en").region;
  function imperial(key, fallback) {
    const value = profileLocal.getItem("ark.units." + key);
    return value === "imperial" || (value !== "metric" && fallback);
  }
  return {
    temperature: imperial("temperature", region === "US"),
    distance: imperial("distance", ["US", "GB", "LR", "MM"].includes(region)),
    other: imperial("other", ["US", "LR", "MM"].includes(region)),
  };
}
let imperialUnits = unitPreferences(), usesMiles = imperialUnits.distance;
function refreshUnits() {
  imperialUnits = unitPreferences();
  usesMiles = imperialUnits.distance;
  for (const input of $$("#unit-defaults input")) {
    input.checked = imperialUnits[input.name] === (input.value === "imperial");
  }
}
function unitSettings() {
  const rows = [
    ["temperature", "Temperature", "Readings and changes", "20 °C", "68 °F"],
    ["distance", "Distance", "Travel, speed and elevation", "5 km", "3.11 mi"],
    ["other", "Other", "Weight, volume, area and part sizes", "1 kg", "2.20 lb"],
  ];
  return `<h2>Units</h2><section id="unit-defaults" class="card">
    ${rows.map(([key, title, hint, metric, imperial]) => `<div class="unit-row" role="radiogroup" aria-labelledby="unit-${esc(key)}">
      <div id="unit-${esc(key)}"><b>${esc(title)}</b><div class="small muted">${esc(hint)}</div></div>
      <div class="unit-pair">${["Metric", "Imperial"].map((label, i) => `<label>
        <input type="radio" name="${esc(key)}" value="${esc(label.toLowerCase())}" ${imperialUnits[key] === !!i ? "checked" : ""}>
        <span>${ic("check", "sm")}<b>${esc(i ? imperial : metric)}</b><small>${esc(label)}</small></span></label>`).join("")}</div>
    </div>`).join("")}
    <div class="row wrap"><span class="small muted spacer">Saved for this profile. Articles and explicit conversions keep their units.</span>
      <button class="btn small" id="unit-reset">Use regional defaults</button></div></section>`;
}
document.addEventListener("change", e => {
  if (!e.target.matches("#unit-defaults input")) return;
  profileLocal.setItem("ark.units." + e.target.name, e.target.value);
  refreshUnits();
});
document.addEventListener("click", e => {
  if (!e.target.closest("#unit-reset")) return;
  for (const key of Object.keys(imperialUnits)) profileLocal.removeItem("ark.units." + key);
  refreshUnits();
});
window.addEventListener("storage", e => {
  if (e.key?.startsWith(profileLocal.key("ark.units.")) && $("#unit-defaults")) refreshUnits();
});

// ---------- Maps ----------
const PIN_COLORS = ["#c62f25", "#1f6fd1"];
function mapSpotFromLink(u) {
  const m = /^\/kiwix\/content\/(maps_[^/]+)\/index\.html#(.*)$/.exec(u || "");
  if (!m) return null;
  const h = new URLSearchParams(m[2]);
  return h.has("lat") && h.has("lon") ? { book: m[1], lat: h.get("lat"), lon: h.get("lon"), zoom: h.get("zoom") || 14 } : null;
}
function kmBetween(a, b) {
  const r = Math.PI / 180, dLat = (b.lat - a.lat) * r, dLon = (b.lon - a.lon) * r;
  const h = Math.sin(dLat / 2) ** 2 + Math.cos(a.lat * r) * Math.cos(b.lat * r) * Math.sin(dLon / 2) ** 2;
  return 12742 * Math.asin(Math.min(1, Math.sqrt(h)));
}
function fmtCoords(p) { return `${(+p.lat).toFixed(5)}, ${(+p.lon).toFixed(5)}`; }
const boxHas = (b, lat, lon) => b && lat >= b[0][1] && lat <= b[1][1] && (b[0][0] <= b[1][0] ? lon >= b[0][0] && lon <= b[1][0] : lon >= b[0][0] || lon <= b[1][0]);
const boxArea = b => ((b[1][0] - b[0][0] + 360) % 360 || 360) * (b[1][1] - b[0][1]);

// Frame the highest-ranked cluster without zooming out for distant matches.
function mapResultGroup(pins) {
  const first = pins.slice(0, 12), top = first[0];
  const group = first.filter(p => kmBetween(top, p) < 80);
  return group.length >= 2 || kmBetween(top, first[1] || top) > 400 ? group : first;
}

// Draws Ark's pins on the map inside the viewer's frame.
function mapPins(frame, onPick, onMoved) {
  let tripPins = null, onResults;
  let map = null, win = null, layer = null, pins = [], spot = null, picked = -1, els = [], spotEl = null, inset = 0;
  const styleFns = [];
  const ready = new Promise(done => {
    const started = Date.now();
    const wait = () => {
      if (!frame.isConnected) return;
      try { win = frame.contentWindow; map = win.__openzim_map; } catch { map = null; }
      if (!map) { if (Date.now() - started < 30000) setTimeout(wait, 100); return; }
      mapScale(frame, map);
      const doc = frame.contentDocument, style = doc.createElement("style");
      style.textContent = `.maplibregl-ctrl-scale{display:none}
        .ark-layer{position:absolute;inset:0;pointer-events:none;overflow:hidden;z-index:2}
        .ark-pin{position:absolute;left:0;top:0;width:30px;height:40px;margin:-40px 0 0 -15px;pointer-events:auto;cursor:pointer;transform-origin:50% 100%;filter:drop-shadow(0 1px 2px rgba(0,0,0,.45))}
        .ark-pin svg{position:absolute;inset:0;width:30px;height:40px}.ark-pin b{position:absolute;left:0;right:0;top:6px;text-align:center;color:#fff;font:700 13px/18px -apple-system,system-ui,sans-serif}
        .ark-pin i{display:none;position:absolute;bottom:43px;left:50%;transform:translateX(-50%);white-space:nowrap;max-width:260px;overflow:hidden;text-overflow:ellipsis;background:#fff;color:#1d1c1a;border-radius:6px;padding:3px 8px;font:600 12px/16px -apple-system,system-ui,sans-serif;box-shadow:0 1px 4px rgba(0,0,0,.35)}
        .button-container{left:auto!important;right:10px!important}.ark-pin:is(:hover,.on,.spot,.peek) i{display:block}
        .ark-pin:is(:hover,.on,.peek){z-index:900!important}
        .ark-pin.small:not(.on,.peek){box-sizing:border-box;width:22px;height:22px;margin:-11px;translate:var(--nudge);border:2px solid white;border-radius:50%;background:var(--pin)}
        .ark-pin.small:not(.on,.peek) svg{display:none}
        .ark-pin.small:not(.on,.peek) b{top:0;font-size:11px}
        .ark-pin.move{cursor:grab;touch-action:none;user-select:none;-webkit-user-select:none}
        .ark-pin.move:active{cursor:grabbing;z-index:901!important}
        .ark-pin.move:active i{display:none}
        .ark-pin.triple b{font-size:10px}
        .ark-pin.triple.small:not(.on,.peek) b{font-size:9px}
        .ark-pin.small:not(.on,.peek) i{bottom:26px}`;
      doc.head.append(style);
      layer = doc.createElement("div"); layer.className = "ark-layer";
      map.getCanvasContainer().append(layer);
      map.on("move", place); map.on("resize", place);
      map.on("moveend", e => { if (e.originalEvent) onMoved?.(); });
      map.on("style.load", () => styleFns.forEach(f => { try { f(); } catch (err) { console.error(err); } }));
      try { themeMap(frame); } catch {}
      arkFind.watch(doc);
      arkInspect.watch(doc);
      let settled = false;
      const go = () => { if (!settled) { settled = true; setTimeout(done, 1150); } }; // the viewer repositions itself just after loading
      map.once("load", go);
      if (map.loaded()) go();
      setTimeout(go, 9000);
    };
    frame.addEventListener("load", wait, { once: true });
  });
  function pinEl(color, number, label, cls) {
    const el = layer.ownerDocument.createElement("div");
    el.className = "ark-pin " + cls + (number >= 100 ? " triple" : "");
    el.style.setProperty("--pin", color);
    el.innerHTML = `<svg viewBox="0 0 30 40"><path class="p" fill="var(--pin)" stroke="#fff" stroke-width="2" d="M15 39S3 25.5 3 15a12 12 0 0 1 24 0c0 10.500-12 24-12 24z"/>${number ? "" : `<circle cx="15" cy="15" r="4.500" fill="#fff"/>`}</svg>${number ? `<b>${number}</b>` : ""}<i>${esc(label)}</i>`;
    layer.append(el);
    return el;
  }
  // A compact badge can shift within its radius and still cover its location.
  const nudges = [[0,0], [0,10], [10,0], [-10,0], [0,-10], [7,7], [-7,7], [7,-7], [-7,-7]];
  function place() {
    // Keep the higher-ranked pin at full size where search results collide.
    // A small pin still opens its card and expands on list hover or focus.
    const occupied = [];
    const clear = (x, y, radius) => !occupied.some(o => (o.x - x) ** 2 + (o.y - y) ** 2 < (o.radius + radius) ** 2);
    const at = (el, p, scale) => {
      const q = map.project([p.lon, p.lat]);
      if ((!tripPins || p.result) && el !== spotEl) {
        const small = !clear(q.x, q.y - 25, 15);
        el.classList.toggle("small", small);
        if (small) {
          const [dx, dy] = nudges.find(([x, y]) => clear(q.x + x, q.y + y, 11)) || nudges[0];
          el.style.setProperty("--nudge", `${dx}px ${dy}px`);
          occupied.push({ x: q.x + dx, y: q.y + dy, radius: 11 });
        } else occupied.push({ x: q.x, y: q.y - 25, radius: 15 });
      }
      el.style.transform = `translate(${q.x}px,${q.y}px) scale(${scale})`;
    };
    els.forEach((el, i) => at(el, el._pin, !tripPins && i === picked ? 1.22 : 1));
    if (spotEl && spot) at(spotEl, spot, 1.1);
  }
  function draw() {
    if (!layer) return;
    onResults?.(tripPins ? !!tripPins[0]?.result : pins.length > 0);
    const red = getComputedStyle(frame).getPropertyValue("--pin-red");
    layer.textContent = "";
    els = (tripPins || pins).map((p, i) => {
      const el = pinEl(tripPins ? p.color : red, p.number || i + 1, p.title, tripPins ? (p.active ? "peek" : "") : i === picked ? "on" : "");
      el._pin = p;
      el.style.zIndex = 500 - i;
      if (p.move) tripPinDrag(el, p, map, place);
      else el.onclick = () => p.pick ? p.pick() : onPick?.(i, false);
      return el;
    });
    spotEl = spot && !tripPins ? pinEl("#c62f25", 0, spot.title, "spot") : null;
    if (spotEl) { spotEl.style.zIndex = 800; spotEl.style.pointerEvents = "none"; }
    place();
  }
  return {
    ready,
    view() {
      if (!map) return null;
      const c = map.getCenter(), b = map.getBounds();
      return { lat: c.lat, lon: c.wrap().lng, zoom: map.getZoom(), bbox: [b.getSouth(), b.getWest(), b.getNorth(), b.getEast()].join(",") };
    },
    onResults(fn) { onResults = fn; },
    setTripPins(list) { tripPins = list; ready.then(draw); },
    setSpot(p) { spot = p; ready.then(draw); },
    highlight(i, trip = false) {
      if (trip === !!tripPins) els.forEach((el, k) => el.classList.toggle("peek", k === i));
    },
    setPins(list, append = false) { pins = list; if (!append) picked = -1; ready.then(draw); },
    setInset(px) { inset = px; }, // how much of the map's left side the results cover
    map: () => map,
    onStyle(fn) { // layers must be added again whenever the style changes
      styleFns.push(fn);
      const run = () => { try { fn(); } catch (err) { console.error("map layers:", err); } };
      ready.then(() => { if (map?.isStyleLoaded()) run(); else map?.once("idle", run); });
    },
    pick(i, fly, offsetY = 0) {
      picked = i;
      els.forEach((el, k) => { el.classList.toggle("on", k === i); el.style.zIndex = k === i ? 900 : 500 - k; });
      place();
      if (fly && pins[i]) map?.flyTo({ center: [pins[i].lon, pins[i].lat], offset: [inset / 2, offsetY], zoom: Math.max(map.getZoom(), Math.min(pins[i].zoom || 14, 14)), duration: 700 });
    },
    fit(topInset = 0) {
      if (!map || !pins.length) return;
      const offset = [inset / 2, topInset / 2];
      const top = pins[0], b = map.getBounds();
      // Results already around the current view stay in place; otherwise show
      // the closest group, or everything when they're spread out.
      if (map.getZoom() >= 8 && b.contains([top.lon, top.lat])) {
        const pos = map.project([top.lon, top.lat]);
        if (pos.x < inset + 16 || pos.y < topInset + 44)
          map.easeTo({ center: [top.lon, top.lat], offset, duration: 350 });
        return;
      }
      const shown = mapResultGroup(pins);
      if (shown.length === 1) { map.flyTo({ center: [top.lon, top.lat], offset, zoom: Math.min(top.zoom || 14, 14), duration: 800 }); return; }
      const lons = shown.map(p => p.lon), lats = shown.map(p => p.lat);
      map.fitBounds([[Math.min(...lons), Math.min(...lats)], [Math.max(...lons), Math.max(...lats)]], { padding: { top: Math.max(90, topInset + 44), bottom: 70, right: 70, left: inset + 70 }, maxZoom: 14, duration: 800 });
    },
  };
}

async function maps(params) {
  const live = onScreen(); // see render()
  await currentStatus();
  if (!live()) return;
  const lib = await api(params.has("book") ? "/api/library?wait=1" : "/api/library");
  if (!live()) return;
  const archives = lib.books.filter(b => /^maps_/.test(b.name));
  // Keep the underlying book names for saved links and search. Compatible
  // coverage downloads share one viewer, including links to older editions.
  const layers = (lib.streetMaps || []).map(name => archives.find(b => b.name === name)).filter(Boolean);
  const combined = layers.length > 1 && { ...layers[0], viewer: "/kiwix/streets", title: "Offline street map" };
  const books = combined ? [combined, ...archives.filter(b => !layers.includes(b))] : archives;
  const resolveMap = name => {
    const found = arkAddress.archive(archives, name);
    return combined && layers.includes(found) ? combined : found;
  };
  if (!books.length) {
    if (params.has("edit") || params.has("show") || params.has("view")) toast("Install a street map to view this file in Ark. You can still use it in Finder.", 6000);
    main.className = "full";
    main.innerHTML = '<div class="mapview atlas"></div>';
    return routeAtlas($(".mapview"), params);
  }
  await Promise.all(books.map(async b => { b.box = (await fetch(`${b.viewer || b.link}/content/config.json`).then(r => r.json()).catch(() => ({}))).boundingBox; }));
  if (!live()) return;
  const lat = parseFloat(params.get("lat")), lon = parseFloat(params.get("lon")), hasSpot = isFinite(lat) && isFinite(lon);
  const covering = hasSpot ? books.filter(b => boxHas(b.box, lat, lon)).sort((a, b) => boxArea(a.box) - boxArea(b.box)) : [];
  const saved = profileLocal.getItem("ark.map");
  const book = resolveMap(params.get("book")) || covering[0] || resolveMap(saved) || books[0];
  profileLocal.setItem("ark.map", book.name);
  const covered = hasSpot && boxHas(book.box, lat, lon) !== false;
  const zoom = Math.min(+params.get("zoom") || 13, 14);
  const spot = hasSpot && covered ? { lat, lon, zoom, title: params.get("label") || fmtCoords({ lat, lon }), link: `${book.link}/index.html#lat=${lat}&lon=${lon}&zoom=${zoom}` } : null;
  main.className = "full";
  main.innerHTML = `<div class="mapview"><div class="map-stage"><iframe id="mapf" title="Map" src="${esc(book.viewer || book.link)}/index.html${spot ? `#lat=${lat}&lon=${lon}&zoom=${zoom}` : ""}"></iframe></div>
    <button class="map-open" id="mopen" title="Search the map (/)" aria-label="Search the map" hidden>${ic("search")}</button>
    <div class="map-float" id="mfloat">
      <form class="map-search" id="mf">${ic("search", "sm")}<input type="search" id="mq" placeholder="Search the map" value="${esc(params.get("q") || "")}" autocomplete="off" spellcheck="false" aria-label="Search the map">
        <button type="button" class="btn small primary" id="mdirections">${ic("directions", "sm")}Directions</button>
        <button type="button" class="map-x" id="mhide" title="Hide search (Esc)" aria-label="Hide search">${ic("x", "sm")}</button></form>
      ${books.length > 1 ? `<select id="mbook" aria-label="Map">${books.map(b => `<option value="${esc(b.name)}" ${b === book ? "selected" : ""}>${esc(b.title)}</option>`).join("")}</select>` : ""}
      <div class="map-near" id="mnear">${["Gas", "Coffee", "Groceries", "Pharmacy"].map(q => `<button class="chip" data-near="${esc(q)}">${ic(mapCategoryIcon(q),"sm")}${esc(q)}</button>`).join("")}</div>
      <div class="map-panel" id="mpanel" data-resize="right" data-resize-target=".map-float" data-resize-key="map-results" data-resize-min="260" data-resize-max="70%" data-resize-label="Drag to change the width of the results" hidden><div class="map-head"><b id="mcount" aria-live="polite"></b><button class="linkish small" id="mfold"></button></div>
        <button class="btn small" id="marea" hidden>${ic("refresh", "sm")}Search this area</button>
        <div class="map-body" id="mbody"><div id="mnote"></div><div id="mres"></div><div id="mmore"></div></div>
        <button class="btn small" id="mload" aria-controls="mres" hidden></button></div>
    </div></div>`;
  const input = $("#mq"), box = $("#mres"), note = $("#mnote"), area = $("#marea"), float = $("#mfloat"), panel = $("#mpanel"), body = $("#mbody"), more = $("#mmore"), opener = $("#mopen"), count = $("#mcount"), fold = $("#mfold");
  const load = $("#mload"), pageSize = 30;
  let pins = [], run = 0, timer, ctl, folded = false;
  const libraryLink = q => `#/search?${new URLSearchParams({ q })}`;
  $("#mapf").addEventListener("load", e => arkLinks.watch(e.target.contentDocument));
  const view = mapPins($("#mapf"), (i, fly) => pick(i, fly), () => { if (input.value.trim() && !panel.hidden) area.hidden = false; });
  const tools = mapTools({ view, book: book.name, host: $(".mapview"), nearby });
  $("#mdirections").onclick = () => tools.routeTo();
  $("#mnear").onclick = e => { const q = e.target.closest("[data-near]")?.dataset.near; if (q) nearby(q); };
  function nearby(q, center) {
    showBar(true);
    input.value = q;
    clearTimeout(timer);
    search({ center, useMap: true });
  }
  // The search bar floats over the map. Results open beneath it only once there is something to show.
  function layout() {
    body.hidden = folded;
    panel.classList.toggle("folded", folded);
    fold.textContent = folded ? "Show" : "Hide";
    const open = !float.hidden && !panel.hidden && !folded;
    view.setInset(open && innerWidth > 760 ? float.offsetWidth + 12 : 0);
  }
  function showPanel(on) { panel.hidden = !on; if (on) folded = false; layout(); }
  function showBar(on, focus) {
    float.hidden = !on; opener.hidden = on;
    profileLocal.setItem("ark.mapBar", on ? "" : "hidden");
    layout();
    if (on && focus) input.focus();
  }
  if (hasSpot && !covered) { note.innerHTML = `<div class="notice warn">${esc(params.get("label") || "This location")} (${esc(fmtCoords({ lat, lon }))}) is outside your installed maps. <a href="#/manage?tab=coverage&amp;item=maps-usa">Add a larger map</a></div>`; count.textContent = "Location"; showPanel(true); }
  if (spot) {
    tools.place(spot);
    if (!incognito) api("/api/saved/history", { link: spot.link, title: spot.title }).catch(() => {});
  }
  function pick(i, fly) {
    const pin = pins[i];
    if (!pin) return;
    if (folded) { folded = false; layout(); }
    $$(".map-row", box).forEach((r, k) => {
      r.classList.toggle("on", k === i);
      if (k === i) r.scrollIntoView({ block: "nearest" });
    });
    tools.place({ ...pin, type: kindText(pin) }, true);
    view.pick(i, fly, innerWidth <= 760 ? float.offsetHeight / 2 + 26 : 0);
  }
  const kindText = p => p.type || (({ place: "Place", landmark: (p.source || "").split(" (")[0], intersection: "Intersection", street: "Street", trail: "Trail", coordinates: "" })[p.kind] ?? p.source);
  function nothingFound(r, q, live) {
    if (r.drinkingWater === "install") return `<p class="map-tip">Add <a href="#/manage?tab=coverage&amp;item=places-drinking-water">US drinking water</a> to search for taps and fountains offline.</p>`;
    if (r.drinkingWater === "indexing") return `<p class="map-tip">Ark is preparing the US drinking water collection. Search again when indexing finishes.</p>`;
    if (r.drinkingWater === "location") return `<p class="map-tip">Zoom into an area on your map or include a nearby town in your search.</p>`;
    if (r.drinkingWater === "empty") return `<p class="map-tip">The US collection has no matching points within ${esc(fmtDistance(40))}. OpenStreetMap coverage varies by area.</p>`;
    if (live) return `<p class="muted map-tip">Nothing yet. Press Return to look further.</p>`;
    const e = r.elsewhere || {}, out = r.outside || [], maps = e.maps || [], lib = e.library || [];
    return `<p class="map-tip"><b>Nothing on this map for “${esc(q)}”.</b></p>
      ${out.length ? `<h4 class="map-h">Outside this map</h4>${out.map(p => `<a class="map-link" href="${esc(resultHref({ link: p.article, title: p.title }))}">${ic("book", "sm")}<span>${esc(p.title)}<small class="muted">${esc(p.source)}</small></span></a>`).join("")}<a class="small" href="#/manage?tab=coverage&amp;item=maps-usa">Add a larger map</a>` : ""}
      ${maps.length ? `<h4 class="map-h">On your other maps</h4>${maps.map(m => `<a class="map-link" href="#/maps?${esc(new URLSearchParams({ q, book: m.book }).toString())}">${ic("map", "sm")}<span>${esc(m.title)}<small class="muted">${m.count.toLocaleString()} found, such as ${esc(m.first)}</small></span></a>`).join("")}` : ""}
      ${lib.length ? `<h4 class="map-h">In your library</h4>${lib.map(x => `<a class="map-link" href="${esc(resultHref(x))}">${ic(kindInfo(x)[1], "sm")}<span>${esc(x.title)}<small class="muted">${esc(x.source)}</small></span></a>`).join("")}` : ""}
      <a class="btn small map-all" href="${esc(libraryLink(q))}">${ic("search", "sm")}Search the whole library${e.libraryTotal > lib.length ? ` (${e.libraryTotal.toLocaleString()})` : ""}</a>`;
  }
  function show(r, q, live, origin) {
    const center = origin || view.view(), u = r.understood || {};
    const top = r.pins[0], notes = [], fix = (r.corrections || []).map(c => `<b>${esc(c.to)}</b>`).join(", ");
    if (r.drinkingWater && /\b(?:near|around) me$/i.test(q) && !tools.hasFix()) notes.push(`<div class="s-note">Using the center of the map. Connect a GPS receiver and open Where am I? to use your location.</div>`);
    if (fix) notes.push(`<div class="s-note">Showing results for ${fix}.</div>`);
    if (r.relaxed === "place") notes.push(`<div class="s-note">Not found in that place. Showing matches elsewhere.</div>`);
    if (r.relaxed === "words") notes.push(`<div class="s-note">No exact match. These fit some of your words.</div>`);
    if (u.house && top && (top.kind === "street" || top.kind === "intersection")) notes.push(`<div class="s-note">This map has street names but not house numbers, so the pin is on <b>${esc(top.title)}</b>, not at number ${esc(u.house)}.</div>`);
    if (!r.streets) notes.push(`<div class="notice">Street names are still being added to the search index. Places are searchable now.</div>`);
    note.innerHTML = notes.join("");
    // Page the same ranked snapshot even if the map has moved since the search.
    pins = [];
    box.innerHTML = r.pins.length ? "" : nothingFound(r, q, live);
    body.scrollTop = 0;
    function nextPage() {
      const start = pins.length;
      const size = start ? pageSize : Math.min(pageSize, r.initialCount || pageSize);
      const batch = r.pins.slice(start, start + size);
      pins.push(...batch);
      view.setPins(pins, start > 0);
      box.insertAdjacentHTML("beforeend", batch.map((p, j) => {
        const i = start + j;
        return `<div class="map-row" data-i="${i}"><button class="map-hit"><span class="map-num">${i + 1}</span><span class="map-t"><b>${esc(p.title)}</b><span class="small muted">${esc([p.near, kindText(p), p.water || p.type === "Mapped drinking water" ? waterAccessText(p.water) : "", center ? fmtDistance(kmBetween(center, p)) : ""].filter(Boolean).join(" · "))}</span></span></button>
      <button class="map-x map-go" title="Directions" aria-label="Directions to ${esc(p.title)}">${ic("directions")}</button></div>`;
      }).join(""));
      count.textContent = pins.length === 1 ? "1 result" : pins.length ? pins.length + " results" : "No results";
      const left = r.pins.length - pins.length;
      load.hidden = !left;
      load.textContent = "Show " + Math.min(pageSize, left) + " more";
      if (start) {
        const first = box.children[start].querySelector(".map-hit");
        first.focus({ preventScroll: true });
        first.scrollIntoView({ block: "start" });
      }
    }
    load.onclick = nextPage;
    nextPage();
    more.innerHTML = pins.length && !live ? `${(r.outside || []).length ? `<h4 class="map-h">Outside this map</h4>${r.outside.map(p => `<a class="map-link" href="${esc(resultHref({ link: p.article, title: p.title }))}">${ic("book", "sm")}<span>${esc(p.title)}<small class="muted">${esc(p.source)}</small></span></a>`).join("")}` : ""}<a class="small map-all" href="${esc(libraryLink(q))}">Search the whole library for “${esc(q)}”</a>` : "";
    showPanel(true);
  }
  function reset() {
    run++; ctl?.abort(); clearTimeout(timer); pins = []; view.setPins([]); box.innerHTML = ""; more.innerHTML = ""; area.hidden = true;
    if (covered || !hasSpot) note.innerHTML = "";
    if (hasSpot && !covered) count.textContent = "Location";
    showPanel(hasSpot && !covered);
  }
  async function search({ live = false, fit = true, useMap = false, center } = {}) {
    tools.closePlace();
    const q = input.value.trim(), id = ++run;
    ctl?.abort();
    area.hidden = load.hidden = true;
    load.onclick = null;
    const destination = parseHash().params;
    destination.set("book", book.name);
    for (const k of ["lat", "lon", "zoom", "label", "mode", "stops"]) destination.delete(k);
    if (q) destination.set("q", q); else destination.delete("q");
    history.replaceState(null, "", "#/maps?" + destination);
    if (!q) { reset(); return; }
    ctl = new AbortController();
    const fix = !useMap && /\b(?:near|around) me$/i.test(q) && tools.location();
    const c = fix ? { lat: fix.lat, lon: fix.lon, zoom: 14 } : center || view.view() || (spot ? { lat, lon, zoom } : null);
    const qs = new URLSearchParams({ q, book: book.name, limit: 120, ...c, ...(live ? { live: 1 } : {}) });
    let r;
    try { r = await requestJSON("/api/find/map?" + qs, undefined, ctl.signal); }
    catch (err) {
      if (id !== run || !input.isConnected) return;
      reset();
      count.textContent = "Search failed";
      box.textContent = err.message;
      showPanel(true);
      return;
    }
    if (id !== run || !input.isConnected || !r.pins) return;
    show(r, q, live, c);
    if (fit && pins.length) { await view.ready; if (id === run && area.hidden && !tools.planning()) view.fit(innerWidth <= 760 ? float.offsetHeight + 12 : 0); }
  }
  for (const event of ["mouseover", "focusin"]) box.addEventListener(event, e => view.highlight(Number(e.target.closest(".map-row")?.dataset.i)));
  for (const event of ["mouseleave", "focusout"]) box.addEventListener(event, () => view.highlight(-1));
  box.onclick = e => {
    const row = e.target.closest(".map-row");
    if (!row) return;
    view.highlight(-1);
    if (e.target.closest(".map-go")) return tools.routeTo(pins[+row.dataset.i]);
    pick(+row.dataset.i, true);
  };
  fold.onclick = () => { folded = !folded; layout(); };
  $("#mhide").onclick = () => showBar(false);
  opener.onclick = () => showBar(true, true);
  $("#mf").onsubmit = e => { e.preventDefault(); clearTimeout(timer); search(); };
  input.oninput = () => {
    clearTimeout(timer); ctl?.abort(); run++; load.hidden = true;
    if (!input.value.trim()) return search();
    timer = setTimeout(() => { if (input.isConnected) search({ live: true, fit: false }); }, 220);
  };
  input.onkeydown = e => { if (e.key === "Escape") { e.preventDefault(); if (input.value) { input.value = ""; search(); } else showBar(false); } };
  area.onclick = () => search({ fit: false, useMap: true });
  const onKey = e => {
    if (!input.isConnected) { document.removeEventListener("keydown", onKey); return; }
    if (e.key === "/" && !tools.planning() && !e.metaKey && !e.ctrlKey && !/^(INPUT|TEXTAREA|SELECT)$/.test(document.activeElement?.tagName || "")) { e.preventDefault(); showBar(true, true); }
  };
  document.addEventListener("keydown", onKey);
  if ($("#mbook")) $("#mbook").onchange = e => { profileLocal.setItem("ark.map", e.target.value); location.hash = "#/maps?" + new URLSearchParams({ book: e.target.value, ...(input.value.trim() ? { q: input.value.trim() } : {}) }); };
  const wanted = input.value.trim();
  showBar(!!wanted || !!spot || profileLocal.getItem("ark.mapBar") !== "hidden", !wanted && !hasSpot);
  if (wanted) { count.textContent = "Searching…"; showPanel(true); await view.ready; if ($("#mq") === input) search(); }
  const linked = linkedTrip(params);
  if (linked) tools.openTrip(linked);
  else if (params.has("coverage")) tools.coverage(params.get("coverage"));
  else if (params.has("view")) tools.showView(params.get("view"));
  else if (params.get("edit")) tools.edit(params.get("edit"));
  else if (params.get("show")) tools.showMap(params.get("show"));
}

// ---------- Ask ----------
// The server answers in the background, one question at a time
// across all conversations (internal/server/chats.go): the screen only watches
// a conversation, so answers carry on when the person leaves, and questions
// sent meanwhile wait their turn.
let chatEvents = null, sidebarEvents = null;
function newConversationId() { return `c-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 8)}`; }
function watchChat(id, on, sidebar = false) {
  const stream = new EventSource("/api/conversations/events?" + new URLSearchParams({ profile: profileID, c: id || "" }));
  stream.onmessage = e => on(JSON.parse(e.data));
  if (sidebar) { sidebarEvents?.close(); sidebarEvents = stream; }
  else { unwatchChat(); chatEvents = stream; }
}
function unwatchChat() { chatEvents?.close(); chatEvents = null; }
let chatMarking = false;
function markChatRead() {
  if (!state.chatUnread || !state.convId || document.hidden || (currentRoute !== "ask" && askPanel.hidden) || chatMarking) return;
  chatMarking = true;
  api(`/api/conversations/${state.convId}/read`, {}).catch(() => {}).finally(() => { chatMarking = false; });
}
document.addEventListener("visibilitychange", markChatRead);

async function copyText(text) {
  try { await navigator.clipboard.writeText(text); return true; } catch {}
  const t = document.createElement("textarea"); // for older web views
  t.value = text; t.style.cssText = "position:fixed;opacity:0"; document.body.append(t); t.select();
  let ok = false; try { ok = document.execCommand("copy"); } catch {}
  t.remove();
  if (!ok) toast("Couldn't copy. Select the text and copy it instead.");
  return ok;
}
function flashCopied(btn) {
  btn._html ??= btn.innerHTML;
  btn.innerHTML = `${ic("check", "xs")}Copied`;
  clearTimeout(btn._t); btn._t = setTimeout(() => { btn.innerHTML = btn._html; }, 1400);
}
const plainQuestion = t => (t || "").replace(/^\(I'm reading[^\n]*\n+/, "");
function messageText(m) {
  if (m.role === "user") return plainQuestion(m.text) + (m.files?.length ? `\n\n(Attached: ${m.files.map(f => f.name).join(", ")})` : "");
  const cited = (m.sources || []).filter(s => s.created || m.text?.includes(`[${s.n}]`));
  const sheet = m.sheet ? `\n\nCalculator “${m.sheet.title}”:\n\n\`\`\`\n${m.sheet.text.trimEnd()}\n\`\`\`` : "";
  return (m.text || "") + sheet + (cited.length ? "\n\nSources:\n" + cited.map(s => `[${s.n}] ${s.title}${s.book ? ` (${s.book})` : ""}`).join("\n") : "");
}
const conversationText = chat => chat.filter(m => m.text).map(m => `**${m.role === "user" ? "You" : "Ark"}**\n\n${messageText(m)}`).join("\n\n---\n\n");

async function saveConversation(id, title, chat) {
  if (!chat) chat = (await api(`/api/conversations/${encodeURIComponent(id)}`)).chat || [];
  const text = conversationText(chat);
  if (!text) return toast("The conversation is empty.");
  return saveTextFile(title || "Conversation", text, ".md");
}

// A warning leaves the request stopped until someone chooses how to retry.
function memoryNotice(w) {
  return `<div class="notice warn small" role="alert">${esc(w.message)}
    <div class="row wrap" style="margin-top:10px">
      <button type="button" class="btn small" data-load-model="${esc(w.model)}">Try again</button>
      ${w.smaller ? `<button type="button" class="btn small primary" data-load-model="${esc(w.smaller)}">Use ${esc(w.smallerTitle)}</button>` : ""}
      <button type="button" class="btn small" data-load-model="${esc(w.model)}" data-anyway>Load anyway</button>
    </div></div>`;
}
function memoryChoice(e) {
  const b = e.target.closest("[data-load-model]");
  return b && { model: b.dataset.loadModel, loadAnyway: b.hasAttribute("data-anyway") };
}

function msgHTML(m, i) {
  const last = i === state.chat.length - 1;
  const canRetry = last && m.role === "assistant" && !m.pending && !state.chatState;
  const retry = canRetry && !m.memory && (m.error || !m.text) ? `<button class="msg-copy" data-retry>${ic("refresh", "xs")}Ask again</button>` : "";
  const copy = i === undefined || !m.text || m.pending ? "" : `<button class="msg-copy" data-copy-msg="${i}">${ic("copy", "xs")}Copy</button>`;
  const listen = copy && m.role === "assistant" && canSpeak() ? `<button class="msg-copy" data-say-msg="${i}">${ic("volume", "xs")}Listen</button>` : "";
  const acts = copy || retry ? `<div class="msg-actions">${copy}${listen}${retry}</div>` : "";
  if (m.role === "user") {
    const wait = m.queued ? `<div class="msg-queued small muted">${ic("clock", "xs")}Waiting to be answered<button class="msg-copy" data-unqueue="${i}">${ic("x", "xs")}Remove</button></div>` : "";
    const calc = m.calc ? `<span class="file-chip" title="Sent from the calculator">${ic("calculator", "xs")}<span>${esc(m.calc.title || "Calculator")}</span></span>` : "";
    const question = plainQuestion(m.text);
    const note = m.text?.slice(0, m.text.length - question.length).trim();
    const context = note ? `<div class="small muted msg-context" title="${esc(note)}">${ic("book", "xs")} ${esc(note.match(/“(.*?)”(?: at library path| in Ark)/)?.[1] || "Page context")}</div>` : "";
    return `<div class="msg user${m.queued ? " queued" : ""}"><div class="bubble">${context}${esc(question)}${(m.images || []).filter(i => /^data:image\/(png|jpeg|webp|gif);base64,/i.test(i)).map(i => `<img src="${esc(i)}">`).join("")}${(m.files || []).map(fileChip).join("")}${calc}</div>${wait || acts}</div>`;
  }
  const steps = (m.steps || []).map(s => `<div>${esc(s)}</div>`).join("");
  const think = m.thinking ? `<details class="think" ${m.pending && !m.text ? "open" : ""}><summary>Reasoning</summary><div class="thinking">${esc(m.thinking)}</div></details>` : "";
  // Show the cited sources; if the model didn't cite any, show what it consulted.
  const saved = (m.sources || []).filter(s => s.created && s.link?.startsWith("#/documents?file="));
  const other = (m.sources || []).filter(s => !saved.includes(s));
  let srcs = other.filter(s => m.text && m.text.includes(`[${s.n}]`));
  const consulted = !srcs.length && !m.pending;
  if (consulted) srcs = other.slice(0, 5);
  return `<div class="msg assistant">${steps ? `<div class="steps">${steps}</div>` : ""}${think}
    <div class="bubble">${m.text ? renderMarkdown(m.text, m.sources) : (m.pending ? `<span class="muted">…</span>` : "")}</div>
    ${saved.length ? `<div class="sources"><span class="muted small">Saved in Ark Documents</span>${saved.map(s => `<a href="${esc(s.link)}">[${esc(s.n)}] ${esc(s.title)}</a>`).join("")}</div>` : ""}
    ${m.sheet ? calculatorView.draftCard(m.sheet, i, m.pending) : ""}
    ${(m.notices || []).map(n => `<div class="notice warn small">${ic("info", "xs")} ${esc(n)}</div>`).join("")}
    ${m.memory && canRetry ? memoryNotice(m.memory) : m.error ? `<div class="notice ${m.memory ? "warn" : "error"}">${esc(m.error)}</div>` : ""}${acts}
    ${srcs.length ? `<div class="sources">${consulted ? `<span class="muted small">Consulted:</span>` : ""}${srcs.map(s => s.link ? `<a href="${esc(resultHref(s))}" title="${esc(s.book)}">[${s.n}] ${esc(s.title)}</a>` : `<span title="${esc(s.book)}">[${s.n}] ${esc(s.title)}</span>`).join("")}</div>` : ""}</div>`;
}

// A calculator the assistant wrote opens as a draft in the calculator, linked
// to its conversation so later changes can be asked for there too.
document.addEventListener("click", e => {
  const b = e.target.closest("[data-open-sheet]");
  const sheet = b && state.chat?.[+b.dataset.openSheet]?.sheet;
  if (sheet) calculatorView.openDraft(sheet, state.convId);
});

// The note about generated answers can be hidden for a few days at a time.
const AI_NOTE_DAYS = 3;
function aiNoteHTML(where) {
  if (Date.now() - (+profileLocal.getItem("ark.aiNoteHidden") || 0) < AI_NOTE_DAYS * 864e5) return "";
  return `<div class="disclaimer ${where}">A local AI model generates answers and can make mistakes. Check the cited sources, especially for medical decisions.<button type="button" class="icon-btn" data-ainote-x aria-label="Hide this note for ${AI_NOTE_DAYS} days" title="Hide for ${AI_NOTE_DAYS} days">${ic("x", "xs")}</button></div>`;
}
document.addEventListener("click", e => { if (e.target.closest("[data-ainote-x]")) { profileLocal.setItem("ark.aiNoteHidden", Date.now()); $$(".disclaimer").forEach(d => d.remove()); } });

// popMenu shows a small menu below a button: items are [label, action].
function popMenu(anchor, items, point) {
  const toggle = anchor.matches(".search-options");
  const expanded = toggle && anchor.getAttribute("aria-expanded") === "true";
  $(".pop-menu")?.close();
  if (expanded) return;
  if (toggle) anchor.setAttribute("aria-expanded", "true");
  const m = document.createElement("div");
  m.className = "ctx-menu pop-menu"; m.setAttribute("role", "menu");
  m.innerHTML = items.map(([label, , checked], i) => `<button type="button" ${checked == null ? 'role="menuitem"' : `role="menuitemradio" aria-checked="${!!checked}"`} data-i="${i}">${checked ? ic("check", "xs") : ""}${esc(label)}</button>`).join("");
  document.body.append(m);
  const a = point ? { left:point.x, top:point.y, bottom:point.y } : anchor.getBoundingClientRect(), r = m.getBoundingClientRect();
  m.style.left = `${Math.max(6, Math.min(a.left, innerWidth - r.width - 6))}px`;
  m.style.top = `${a.bottom + 4 + r.height > innerHeight - 6 ? Math.max(6, a.top - r.height - 4) : a.bottom + 4}px`;
  const close = m.close = () => {
    if (toggle) anchor.setAttribute("aria-expanded", "false");
    m.remove();
    document.removeEventListener("mousedown", away, true);
    document.removeEventListener("keydown", key, true);
  };
  const away = e => { if (!m.contains(e.target) && !(toggle && anchor.contains(e.target))) close(); };
  const key = e => {
    if (e.key === "Escape") { e.stopPropagation(); close(); anchor.focus(); }
    if (!m.contains(e.target)) return;
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      const next = e.key === "ArrowDown" ? e.target.nextElementSibling || m.firstElementChild : e.target.previousElementSibling || m.lastElementChild;
      next.focus();
    }
    if (e.key === "Tab" && toggle) { close(); anchor.focus(); }
  };
  document.addEventListener("mousedown", away, true);
  document.addEventListener("keydown", key, true);
  m.onclick = e => { const b = e.target.closest("[data-i]"); if (b) { close(); items[+b.dataset.i][1](); } };
  (m.querySelector('[aria-checked="true"]') || m.querySelector("button"))?.focus();
}
// askName asks for a name in a dialog; it returns "" if cancelled.
async function askName(title, value = "") {
  let name = "";
  const done = modal({ title, ok: "Save", body: `<label class="fld">Name<input id="fn" value="${esc(value)}"></label>`, onOk: r => { name = $("#fn", r).value; } });
  const input = $("#modal-root #fn");
  input.focus(); input.select();
  input.onkeydown = e => { if (e.key === "Enter") { e.preventDefault(); $('#modal-root [data-a="1"]').click(); } };
  return (await done) === true ? name.trim() : "";
}
// chooseFolder asks which folder to move something to: "" for none, null if
// cancelled. A folder being moved (skip) can't go inside itself.
async function chooseFolder(title, folders, current = "", skip = "") {
  const kids = id => folders.filter(f => (f.parent || "") === id && f.id !== skip);
  const walk = (id, d) => kids(id).map(f => `<option value="${esc(f.id)}" ${f.id === current ? "selected" : ""}>${"\u00a0\u00a0\u00a0".repeat(d)}${esc(f.name)}</option>` + walk(f.id, d + 1)).join("");
  let to = null;
  const ok = await modal({ title, ok: "Move", body: `<label class="fld">Folder<select id="fm"><option value="">Not in a folder</option>${walk("", 0)}</select></label>`, onOk: r => { to = $("#fm", r).value; } });
  return ok === true ? to : null;
}
function chatFolderPath(folders, id) { const f = folders.find(x => x.id === id); return f ? [...chatFolderPath(folders, f.parent), f.name] : []; }

function chatStateText(st) { return st === "answering" ? "Answering…" : st === "queued" ? "Waiting its turn" : ""; }

// The sidebar and full Ask share one conversation view per tab. Keep the
// sidebar mounted while following sources, without changing the page URL.
let sidebarView = null;
const askPanel = $("#ask-panel"), sideChat = $("#side-chat");
new ResizeObserver(() => {
  $("#app").style.setProperty("--ask-width", askPanel.offsetWidth + "px");
}).observe(askPanel);
$("#ask-side").onclick = () => askPanel.hidden ? openSidebar() : closeSidebar();
$("#side-close").onclick = () => closeSidebar();
// In a narrow window the sidebar covers the source the reader just opened.
sideChat.addEventListener("click", e => {
  if (innerWidth <= 760 && !e.metaKey && !e.ctrlKey && e.target.closest('a[href^="#/"], [data-open-sheet]')) closeSidebar();
});

function closeSidebar(discard = false) {
  askPanel.hidden = true;
  $("#ask-side").setAttribute("aria-expanded", "false");
  sidebarEvents?.close();
  sidebarEvents = null;
  if (discard) {
    sidebarView = null;
    $("#side-new").onclick = null;
    sideChat.replaceChildren();
  } else ($("#ask-side").hidden ? $("#more-btn") : $("#ask-side")).focus();
}

async function openSidebar(question = "") {
  askPanel.hidden = false;
  $("#ask-side").setAttribute("aria-expanded", "true");
  if (!question && $("#ci", askPanel)) {
    updatePageContext(true);
    if (!sidebarEvents) sidebarView?.subscribe();
    markChatRead();
    $("#ci", askPanel).focus();
    return;
  }
  sidebarEvents?.close();
  sidebarView = null;
  const view = document.createElement("div");
  view.textContent = "Opening Ask…";
  sideChat.replaceChildren(view);
  $("#side-new").hidden = true;
  try {
    await ask(new URLSearchParams(question ? { q: question } : {}), false, view);
    return view.isConnected && !!$("#ci", view);
  } catch (e) {
    view.textContent = e.message;
  }
}

// Give the model a reference it can open through read_article. Never scrape
// the whole app, which can contain private edits and other conversations.
function pageContext() {
  const { route, params } = parseHash();
  if (!route || route === "ask") return null;
  if (route === "read") {
    const link = $("#newtab")?.hash;
    const page = link ? new URLSearchParams(link.split("?")[1]) : params;
    return { title: page.get("t") || page.get("u"), path: page.get("u") };
  }
  if (route === "help" && params.get("p")) return { title: $("h1", main)?.textContent || "Help", path: "#/help?p=" + encodeURIComponent(params.get("p")) };
  if (route === "documents" && params.get("file")) return { title: $(".editor-actions h1", main)?.textContent || $("h1", main)?.textContent || "Current document", path: fileURL(params.get("file")) };
  if (route === "search") return { title: "Search results for “" + params.get("q") + "”" };
  return { title: $("h1", main)?.textContent || document.title };
}
function updatePageContext(reopened = false) {
  const label = $(".side-context", askPanel);
  if (!label) return;
  const context = pageContext();
  label.hidden = !context?.title;
  $("span", label).textContent = context?.title || "";
  label.title = context?.path ? "Include this title and library path with your question" : "Include this page title with your question";
  const check = $("input", label);
  check.checked = profileSession.getItem("ark.usePage") === "1";
  check.onchange = () => {
    profileSession.setItem("ark.usePage", check.checked ? "1" : "0");
    sidebarView?.refreshIdeas();
  };
  if (!askPanel.hidden) sidebarView?.refreshIdeas(reopened);
}
function withPageContext(text) {
  const context = pageContext();
  if (!context?.title || !$(".side-context input", askPanel)?.checked) return text;
  const path = context.path ? " at library path " + context.path + " — read it with read_article using that path" : " in Ark";
  const note = `(I'm reading “${context.title}”${path}.)`.replace(/[\r\n]+/g, " ");
  return note + "\n\n" + text;
}

async function ask(params, returning, side = null) {
  const target = side || main, live = side ? () => side.isConnected : onScreen();
  const draft = !side && !params.toString() ? sidebarView?.draft() : null;
  if (!side) closeSidebar(true);
  await currentStatus();
  if (!live()) return;
  const llm = await api("/api/llm");
  if (!live()) return;
  target.className = "full";
  const models = llm.models || [];
  if (side) $("#side-new").hidden = !models.length || !!llm.unsupported;
  if (llm.unsupported) {
    target.className = "";
    target.innerHTML = `<h1>Ask</h1><div class="notice warn">${esc(llm.unsupported)}</div>
      <a class="btn" href="#/">Search the library</a>`;
    return;
  }
  if (!models.length) {
    target.className = "";
    target.innerHTML = `<h1>Ask</h1><div class="card" style="max-width:640px"><h2 style="margin-top:0">Add a model to use Ask</h2>
      <p class="muted">Ask uses an AI model that runs on this Mac. It searches your library and cites the articles it uses.</p>
      <p class="muted">Your Mac has <b>${llm.ramGB} GB</b> of memory. ${llm.ramGB >= 32 ? "A Large model will run well." : llm.ramGB >= 16 ? "A Medium model is a good fit." : "Choose the Small model."}</p>
      <a class="btn primary" href="#/manage?cat=ai">Choose a model</a></div>`;
    return;
  }
  const chosen = profileLocal.getItem("ark.model") || llm.default;
  const wanted = params.get("c") || (params.get("q") || params.get("ctx") ? "" : profileSession.getItem("ark.convId") || "");
  state.chat = []; state.convId = ""; state.chatState = ""; state.chatUnread = false; state.newFolder = "";
  if (wanted) {
    const c = await api(`/api/conversations/${encodeURIComponent(wanted)}`).catch(() => null);
    if (!live()) return;
    if (c) { state.chat = c.chat || []; state.convId = c.id; state.chatState = c.state; }
  }
  profileSession.setItem("ark.convId", state.convId);
  if (!side && state.convId && !params.has("c")) history.replaceState(null, "", "#/ask?c=" + encodeURIComponent(state.convId));
  const list = !side;
  target.innerHTML = `<div class="chat-wrap${list ? " has-list" : ""}">${list ? `<aside class="convs" data-resize="right" data-resize-key="chat-list" data-resize-min="160" data-resize-max="40%" data-resize-label="Drag to change the width of the conversation list"><div class="convs-top"><button class="btn small" id="newchat2">${ic("plus", "sm")}New conversation</button><button class="icon-btn" id="newfold" title="New folder" aria-label="New folder">${ic("folder-plus")}</button></div><div id="convlist"></div>${aiNoteHTML("in-list")}</aside>` : ""}<div class="chat">
    <div class="msgs" id="msgs"></div>
    <div class="composer">
      ${side ? `<label class="side-context" hidden><input type="checkbox">Use page <span></span></label>` : ""}
      <form class="cbox" id="cf" data-resize="top" data-resize-key="chat-input" data-resize-min="76" data-resize-max="65vh" data-resize-label="Drag to change the height of the message box">
        <div class="attach-preview" id="ap"></div>
        <textarea id="ci" rows="1" aria-label="Message" placeholder="Ask a question…"></textarea>
        <div class="cbox-bar">
          <label class="cbox-btn tip-up" data-tip="Attach a photo or file" aria-label="Attach a photo, such as a plant, a rash or a part, or a file, such as a PDF, Word document or spreadsheet">${ic("paperclip")}<input type="file" id="img" multiple hidden></label>
          ${canDictate() ? `<button class="cbox-btn tip-up" type="button" id="dictate" aria-label="Dictate: speak instead of typing">${ic("mic")}</button>` : ""}
          ${canSpeak() ? `<button class="cbox-btn tip-up" type="button" id="autosay" aria-pressed="false">${ic("volume")}</button>` : ""}
          <select id="model" class="cbox-model" aria-label="Answer model" title="Answer model">${models.map(m => `<option value="${esc(m.id)}" ${m.id === chosen ? "selected" : ""}>${esc(m.title)}${m.fits ? "" : " — needs " + m.minRamGB + " GB"}</option>`).join("")}</select>
          <span class="cbox-hint" id="chint"></span>
          <button type="button" class="cbox-btn tip-up cbox-more" id="chatmore" data-tip="More" aria-label="More: new conversation, copy conversation">${ic("more")}</button>
          <button type="button" class="cbox-btn tip-up" id="stop" data-tip="Stop this answer" aria-label="Stop this answer" hidden>${ic("stop")}</button>
          <button class="cbox-send tip-up" id="send" data-tip="Send" aria-label="Send">${ic("send")}</button>
        </div>
      </form>
      ${aiNoteHTML(list ? "in-composer has-list" : "in-composer")}
    </div></div></div>`;
  // The conversation list: folders, which open and close, then conversations.
  let convData = { items: [], folders: [] };
  const openFolds = new Set(JSON.parse(profileLocal.getItem("ark.chatFolds") || "[]"));
  const saveFolds = () => profileLocal.setItem("ark.chatFolds", JSON.stringify([...openFolds]));
  const drawConvs = async () => {
    const box = $("#convlist"); if (!box) return;
    const data = await api("/api/conversations").catch(() => null);
    if (!box.isConnected || !data) return;
    convData = { items: data.items || [], folders: data.folders || [] };
    renderConvs();
  };
  const renderConvs = () => {
    const box = $("#convlist"), { items, folders } = convData;
    if (!box) return;
    const known = new Set(folders.map(f => f.id)), home = c => known.has(c.folder) ? c.folder : "";
    const kids = id => folders.filter(f => (f.parent || "") === id);
    const under = id => [id, ...kids(id).flatMap(f => under(f.id))];
    const cur = items.find(c => c.id === state.convId);
    pageTitle(cur?.title || "Ask");
    for (let f = cur && folders.find(x => x.id === home(cur)); f; f = folders.find(x => x.id === f.parent)) openFolds.add(f.id); // keep the open conversation in view
    const pad = d => `style="padding-left:${9 + d * 14}px"`;
    const conv = (c, d) => `<a class="conv${c.id === state.convId ? " on" : ""}${c.unread ? " unread" : ""}" draggable="true" data-conv="${esc(c.id)}" ${pad(d)} href="#/ask?c=${esc(c.id)}" title="${esc(c.title)}">${esc(c.title)}<span class="small ${c.state ? "conv-busy" : "muted"}">${esc(chatStateText(c.state) || (c.unread ? "New answer · " : "") + whenText(c.updated))}</span><button type="button" class="conv-more" data-more-conv="${esc(c.id)}" aria-label="More actions for this conversation">${ic("more", "sm")}</button></a>`;
    const folder = (f, d) => {
      const ids = new Set(under(f.id)), inside = items.filter(c => ids.has(home(c))), open = openFolds.has(f.id);
      return `<div class="cfold${open ? " open" : ""}${inside.some(c => c.unread) ? " unread" : ""}" draggable="true" data-fold="${esc(f.id)}" ${pad(d)} role="button" tabindex="0" aria-expanded="${open}" title="${esc(f.name)}">${ic("chevron", "xs")}${ic("folder", "sm")}<span class="grow">${esc(f.name)}</span><span class="small muted">${inside.length || ""}</span><button type="button" class="conv-more" data-more-fold="${esc(f.id)}" aria-label="More actions for this folder">${ic("more", "sm")}</button></div>`
        + (open ? level(f.id, d + 1) || `<div class="small muted conv-empty" ${pad(d + 1)}>Empty</div>` : "");
    };
    const level = (id, d) => kids(id).map(f => folder(f, d)).join("") + items.filter(c => home(c) === id).map(c => conv(c, d)).join("");
    box.innerHTML = level("", 0) || `<p class="small muted conv-empty">Your conversations will appear here.</p>`;
    $("#ask-dot").hidden = !items.some(c => c.unread && c.id !== state.convId);
  };
  const findConv = id => convData.items.find(c => c.id === id), findFold = id => convData.folders.find(f => f.id === id);
  const act = p => p.catch(e => toast(e.message)).then(drawConvs);
  const moveConv = (id, folder) => { if ((findConv(id)?.folder || "") !== folder) act(api(`/api/conversations/${id}/move`, { folder })); };
  const moveFold = (id, parent) => { const f = findFold(id); if (f && id !== parent && (f.parent || "") !== parent) act(api("/api/conversations/folders", { ...f, parent })); };
  const toggleFold = id => { if (!openFolds.delete(id)) openFolds.add(id); saveFolds(); renderConvs(); };
  const newFolder = async (parent = "") => {
    const name = await askName("New folder");
    if (!name) return;
    if (parent) { openFolds.add(parent); saveFolds(); }
    act(api("/api/conversations/folders", { name, parent }));
  };
  const chatFileActions = c => c ? [
    ["Show in Finder", () => inFinder(c.id)],
    ["Save a copy…", () => act(saveFileAs("Save a conversation copy", c.title + " copy", ".chat.json",
      to => api(documentsAPI,{ action:"copy", id:c.id, ...to }), c.folder))],
  ] : [];
  const convMenu = (btn, id) => { const c = findConv(id); if (c) popMenu(btn, [
    ["Rename…", async () => { const title = await askName("Rename conversation", c.title); if (title) act(api(`/api/conversations/${id}/rename`, { title })); }],
    ["Copy conversation", () => copyChat(id)],
    ...chatFileActions(c),
    ["Save as Markdown…", () => saveChat(id)],
    ["Move to folder…", async () => { const to = await chooseFolder("Move conversation", convData.folders, c.folder || ""); if (to !== null) moveConv(id, to); }],
    ["Delete…", async () => {
      if (!await modal({ title: `Delete “${c.title}”?`, body: "The conversation is removed from this Ark. This can't be undone.", ok: "Delete", danger: true })) return;
      await act(api(`/api/conversations/${id}/delete`, {}));
      if (id === state.convId) startNew();
    }]]); };
  const foldMenu = (btn, id) => { const f = findFold(id); if (f) popMenu(btn, [
    ["New conversation here", () => startNew(id)],
    ["New folder inside…", () => newFolder(id)],
    ["Rename…", async () => { const name = await askName("Rename folder", f.name); if (name) act(api("/api/conversations/folders", { ...f, name })); }],
    ["Move to folder…", async () => { const to = await chooseFolder(`Move “${f.name}”`, convData.folders, f.parent || "", id); if (to !== null) moveFold(id, to); }],
    ["Delete folder…", async () => { if (await modal({ title: `Delete “${f.name}”?`, body: "All files and folders inside move up one level in Ark Documents.", ok: "Delete", danger: true })) act(api("/api/conversations/folders/remove", { id })); }]]); };
  const convBox = $("#convlist");
  if (convBox) {
    convBox.onclick = e => {
      const more = e.target.closest(".conv-more");
      if (more) { e.preventDefault(); return more.dataset.moreConv ? convMenu(more, more.dataset.moreConv) : foldMenu(more, more.dataset.moreFold); }
      const f = e.target.closest("[data-fold]"); if (f) toggleFold(f.dataset.fold);
    };
    convBox.onkeydown = e => { if (e.target.dataset?.fold && (e.key === "Enter" || e.key === " ")) { e.preventDefault(); toggleFold(e.target.dataset.fold); } };
    // Drag a conversation or folder onto a folder to file it there, or onto the list to take it out.
    const target = e => e.target.closest?.(".cfold") || convBox;
    const clear = () => $$(".over", convBox.parentNode).forEach(x => x.classList.remove("over"));
    convBox.ondragstart = e => { const c = e.target.closest?.("[data-conv]"), f = e.target.closest?.("[data-fold]"); if (c) e.dataTransfer.setData("text/ark-conv", c.dataset.conv); else if (f) e.dataTransfer.setData("text/ark-cfold", f.dataset.fold); };
    convBox.ondragover = e => { if (![...e.dataTransfer.types].some(t => t.startsWith("text/ark-c"))) return; e.preventDefault(); clear(); target(e).classList.add("over"); };
    convBox.ondragleave = e => { if (!convBox.contains(e.relatedTarget)) clear(); };
    convBox.ondragend = clear;
    convBox.ondrop = e => {
      clear();
      const to = target(e).dataset.fold || "", c = e.dataTransfer.getData("text/ark-conv"), f = e.dataTransfer.getData("text/ark-cfold");
      if (!c && !f) return;
      e.preventDefault();
      if (to) { openFolds.add(to); saveFolds(); }
      if (c) moveConv(c, to); else moveFold(f, to);
    };
    $("#newfold").onclick = () => newFolder();
  }
  const msgs = $("#msgs", target), ci = $("#ci", target);
  if (side) updatePageContext();
  let images = [], files = [], reading = 0, drawn = -1; // drawn: how many messages are showing, -1 for the welcome
  let answerSpeech = null;
  const paintAnswerSpeech = (i, on, waiting) => paintSpeechButton(msgs.querySelector(`[data-say-msg="${i}"]`), on, waiting, "Listen", "xs");
  // answered runs when an answer finishes (set up below, for reading aloud).
  let answered = null, wasBusy = !!state.chatState;
  const showState = () => {
    const st = state.chatState;
    if (wasBusy && !st) setTimeout(() => answered?.()); // after the finished answer is drawn
    wasBusy = !!st;
    $("#stop").hidden = st !== "answering";
    $("#chint").textContent = st ? `${chatStateText(st)} · Enter queues a follow-up` : "Enter to send · Shift-Enter for a new line";
  };
  let ideaSource;
  function refreshIdeas(force = false) {
    const box = $(".suggest", msgs);
    if (!box || !msgs.isConnected) return;
    const shared = side && $(".side-context input", target).checked && pageContext()?.path;
    const path = params.get("ctx") || shared;
    const photo = images.length && models.find(m => m.id === $("#model", target).value)?.vision;
    const pool = files.length ? "file" : photo ? "photo" : path ? "page" : "ask";
    const source = pool === "page" ? path : pool;
    if (!force && source === ideaSource) return;
    ideaSource = source;
    const context = params.get("ctx");
    const examples = arkIdeas.pick(pool, context ? 4 : side ? 3 : 5);
    ci.placeholder = context ? `Ask about “${params.get("ctxt")}”…` : examples.pop();
    box.innerHTML = examples.map(q => `<button class="chip" data-q="${esc(q)}">${esc(q)}</button>`).join("");
  }
  // Redraws from message `from` on, since earlier ones haven't changed.
  const draw = (from = 0) => {
    if (!msgs.isConnected) return;
    if (!state.chat.length) {
      drawn = -1;
      const inFolder = state.newFolder && chatFolderPath(convData.folders, state.newFolder).join(" / ");
      msgs.innerHTML = `<div class="${side ? "side-welcome" : "msg"}"><h2 style="text-align:center">What would you like to know?</h2>
        ${side ? "<p>Ask a question or search your offline library. Open a source to read it alongside the answer.</p>" : ""}
        ${inFolder ? `<p class="muted small" style="text-align:center">${ic("folder", "xs")} This conversation will be kept in ${esc(inFolder)}</p>` : ""}
        <div class="suggest" aria-live="polite"></div>
        <div style="text-align:center;margin-top:10px"><button class="btn small" data-more-ideas>${ic("shuffle", "sm")}More ideas</button></div></div>`;
      refreshIdeas(true);
      showState();
      return;
    }
    if (drawn < 0) ci.placeholder = "Ask a follow-up…";
    const atEnd = msgs.scrollHeight - msgs.scrollTop - msgs.clientHeight < 80;
    if (drawn < 0 || from === 0 || from > drawn) msgs.innerHTML = state.chat.map(msgHTML).join("");
    else {
      const start = from - 1; // the one before, which may lose its Ask again button
      while (msgs.children.length > start) msgs.lastElementChild.remove();
      msgs.insertAdjacentHTML("beforeend", state.chat.slice(start).map((m, k) => msgHTML(m, start + k)).join(""));
    }
    if (answerSpeech) paintAnswerSpeech(answerSpeech.i, true, answerSpeech.waiting);
    if (atEnd || drawn < 0 || from === 0) msgs.scrollTop = msgs.scrollHeight;
    drawn = state.chat.length;
    arkLinks.mark(msgs);
    showState();
  };
  // A link that sends a question immediately skips the welcome examples.
  if (params.get("q")?.trim()) showState();
  else draw();
  const onEvent = ev => {
    if (!msgs.isConnected) return;
    if (ev.type === "list") { drawConvs(); return; }
    if (ev.type !== "chat" || ev.id !== state.convId) return;
    state.chat = state.chat.slice(0, ev.from).concat(ev.chat || []);
    state.chatState = ev.state; state.chatUnread = ev.unread;
    draw(ev.from);
    markChatRead();
  };
  const subscribe = () => {
    if (side && (!state.convId || askPanel.hidden)) {
      sidebarEvents?.close();
      sidebarEvents = null;
      return;
    }
    watchChat(state.convId, onEvent, !!side);
  };
  if (side) sidebarView = { subscribe, refreshIdeas, draft: () => ({ text: ci.value, images, files }) };
  subscribe();
  msgs.onclick = async e => {
    if (e.target.closest("[data-more-ideas]")) { refreshIdeas(true); return; }
    const q = e.target.dataset?.q; if (q) { arkSpeech.cancelDictation(); ci.value = q; send(); return; }
    const say = e.target.closest("[data-say-msg]");
    if (say) { readAnswer(+say.dataset.sayMsg, say); return; }
    const code = e.target.closest("[data-copy-code]"), one = e.target.closest("[data-copy-msg]");
    if (code && await copyText(code.closest(".code-block").querySelector("code").textContent)) flashCopied(code);
    if (one && await copyText(messageText(state.chat[+one.dataset.copyMsg]))) flashCopied(one);
    const un = e.target.closest("[data-unqueue]");
    if (un) api(`/api/conversations/${state.convId}/unqueue`, { index: +un.dataset.unqueue }).catch(err => toast(err.message));
    const choice = memoryChoice(e);
    if (choice || e.target.closest("[data-retry]")) {
      const menu = $("#model", target);
      if (choice && choice.model === state.chat.at(-1)?.memory?.smaller && models.some(m => m.id === choice.model)) {
        menu.value = choice.model;
        menu.dispatchEvent(new Event("change"));
      }
      api(`/api/conversations/${state.convId}/retry`, choice || { model: menu.value }).catch(err => toast(err.message));
    }
  };
  const saveChat = id => saveConversation(id, findConv(id)?.title, id === state.convId ? state.chat : null).catch(documentError);
  const copyChat = async id => {
    // The open conversation is copied at once, while the click still allows it.
    const chat = !id || id === state.convId ? state.chat : (await api(`/api/conversations/${encodeURIComponent(id)}`).catch(() => null))?.chat || [];
    const text = conversationText(chat);
    if (!text) return toast("The conversation is empty.");
    if (await copyText(text)) toast("Copied the conversation");
  };
  // Without the conversation list (in a narrow window), these are here.
  $("#chatmore").onclick = e => popMenu(e.currentTarget, [["New conversation", () => startNew()], ["Copy conversation", () => copyChat()],
    ...chatFileActions(findConv(state.convId)), ["Save as Markdown…", () => saveChat(state.convId)]]);
  $("#model").onchange = e => { profileLocal.setItem("ark.model", e.target.value); refreshIdeas(); };
  $("#stop").onclick = () => api(`/api/conversations/${state.convId}/stop`, {}).catch(() => {});
  // A new conversation leaves any answer being written to finish on its own.
  const startNew = (folder = "") => {
    arkSpeech.cancelDictation();
    if (answerSpeech) arkSpeech.stop();
    state.chat = []; state.convId = ""; state.chatState = ""; state.chatUnread = false; state.newFolder = folder;
    profileSession.setItem("ark.convId", ""); if (!side) history.replaceState(null, "", "#/ask");
    subscribe();
    draw(); renderConvs(); ci.focus();
  };
  if (side) $("#side-new").onclick = () => startNew();
  if ($("#newchat2")) $("#newchat2").onclick = () => startNew();
  // Read an answer aloud and keep its button current when messages redraw.
  function readAnswer(i, btn) {
    const bubble = msgs.children[i]?.querySelector(".bubble");
    if (!bubble) return;
    if (btn?.classList.contains("on")) { arkSpeech.stop(); return; }
    const paint = (on, waiting) => {
      answerSpeech = on ? { i, waiting } : null;
      paintAnswerSpeech(i, on, waiting);
    };
    arkSpeech.readElement(bubble, { onState: paint });
  }
  // Read answers aloud: each answer is read when it finishes, while Ask is showing.
  const autosay = $("#autosay"), speakAnswers = () => profileLocal.getItem("ark.speakAnswers") === "1";
  const paintAutosay = () => {
    if (!autosay) return;
    const on = speakAnswers();
    autosay.classList.toggle("on", on); autosay.setAttribute("aria-pressed", on ? "true" : "false");
    autosay.dataset.tip = on ? "Reading answers aloud: on" : "Read answers aloud"; autosay.setAttribute("aria-label", autosay.dataset.tip);
  };
  if (autosay) autosay.onclick = () => { profileLocal.setItem("ark.speakAnswers", speakAnswers() ? "0" : "1"); paintAutosay(); if (!speakAnswers()) arkSpeech.stop(); };
  paintAutosay();
  answered = () => {
    const i = state.chat.length - 1, m = state.chat[i];
    if ((!side || !askPanel.hidden) && speakAnswers() && canSpeak() && m?.role === "assistant" && m.text && !m.error && !m.pending && msgs.isConnected) readAnswer(i);
  };
  if ($("#dictate")) arkSpeech.dictateInto($("#dictate"), ci);
  const drawAttached = (refresh = true) => {
    if (!ci.isConnected) return;
    if (refresh && !reading) refreshIdeas();
    $("#ap").innerHTML = images.map(i => `<img src="${i}">`).join("") + files.map(fileChip).join("")
      + (reading ? `<span class="muted small">Reading ${reading === 1 ? "the file" : reading + " files"}…</span>` : "")
      + (images.length || files.length ? ` <button type="button" class="icon-btn" id="clrimg" aria-label="Remove attachments">${ic("x", "sm")}</button>` : "");
    const c = $("#clrimg"); if (c) c.onclick = () => { images = []; files = []; drawAttached(); };
  };
  // Photos go to the model as pictures; other files are read into text on the Mac.
  $("#img").onchange = async e => {
    const picked = [...e.target.files];
    e.target.value = "";
    for (const f of picked) { // one at a time, so files keep the order they were picked in
      if (f.type.startsWith("image/") && !/svg/.test(f.type)) { images.push(await resizeImage(f, 1024)); drawAttached(); continue; }
      reading++; drawAttached();
      try {
        const r = await fetch(`/api/chat/attachment?name=${encodeURIComponent(f.name)}`, { method: "POST", headers: { "X-Ark": "1" }, body: f });
        const d = await r.json().catch(() => ({}));
        if (!r.ok) throw new Error(d.error || r.statusText);
        files.push({ name: d.name, text: d.text });
        if (d.truncated) toast(`${d.name} is very long, so only its beginning was kept`, 4000);
      } catch (err) { toast(err.message, 5000); }
      reading--; drawAttached();
    }
  };
  // The box grows with what's typed, until its height is set by dragging its top edge.
  const cbox = $("#cf");
  ci.oninput = () => { if (cbox.classList.contains("rz-sized")) { ci.style.height = ""; return; } ci.style.height = "auto"; ci.style.height = Math.min(240, ci.scrollHeight) + "px"; };
  cbox.addEventListener("ark-resize", () => ci.oninput());
  cbox.addEventListener("click", e => { if (!e.target.closest("button, label, textarea, img")) ci.focus(); });
  ci.onkeydown = e => { if (e.key === "Enter" && !e.shiftKey) { e.preventDefault(); send(); } };
  $("#cf").onsubmit = e => { e.preventDefault(); send(); };
  if (draft) {
    ci.value = draft.text;
    images = draft.images; files = draft.files;
    drawAttached(); ci.oninput();
  }

  async function send() {
    if (arkSpeech.finishDictation(ci, send)) return;
    const text = ci.value.trim();
    if (reading) return toast("Still reading the attached file…");
    if (!text && !images.length && !files.length) return;
    let full = text || (files.length ? `Summarize ${files.length > 1 ? "these files" : "this file"}.` : "What is in this photo?");
    if (side) full = withPageContext(full);
    if (params.get("ctx")) {
      full = `(I'm reading “${params.get("ctxt")}” at library path ${params.get("ctx")} — read it with read_article using that path.)\n\n` + full;
      if (!side) history.replaceState(null, "", "#/ask");
      params.delete("ctx");
    }
    const sent = images, sentFiles = files;
    ci.value = ""; images = []; files = []; drawAttached(false); ci.oninput();
    if (!state.convId) {
      state.convId = newConversationId();
      profileSession.setItem("ark.convId", state.convId);
      if (!side) history.replaceState(null, "", `#/ask?c=${state.convId}`);
      subscribe();
    }
    try { await api(`/api/conversations/${state.convId}/send`, { model: $("#model").value, text: full, imperial: unitPreferences(), images: sent, files: sentFiles, folder: state.newFolder || "" }); state.newFolder = ""; }
    catch (e) {
      toast(e.message);
      if (!ci.value) ci.value = text;
      if (!msgs.hasChildNodes()) draw();
      else refreshIdeas();
    }
  }
  if (params.get("q")) { ci.value = params.get("q"); if (!side) history.replaceState(null, "", "#/ask"); send(); }
  else if (params.get("ctx")) ci.focus();
  else if (!side || !askPanel.hidden) ci.focus();
}

// Translate streams JSON events over a cancellable POST.
async function* modelEvents(path, body, signal) {
  const r = await fetch(path, { method: "POST", signal, headers: { "Content-Type": "application/json", "X-Ark": "1" },
    body: JSON.stringify(body) });
  if (!r.ok) throw new Error((await r.json().catch(() => ({}))).error || r.statusText);
  const reader = r.body.getReader(), dec = new TextDecoder();
  let buf = "";
  for (;;) {
    const { value, done } = await reader.read();
    if (done) return;
    buf += dec.decode(value, { stream: true });
    let i;
    while ((i = buf.indexOf("\n\n")) >= 0) {
      const line = buf.slice(0, i); buf = buf.slice(i + 2);
      if (line.startsWith("data:")) yield JSON.parse(line.slice(5));
    }
  }
}

const fileChip = f => `<span class="file-chip" title="${esc(f.name)}">${ic("file", "xs")}<span>${esc(f.name)}</span></span>`;

function resizeImage(file, max) {
  return new Promise((resolve, reject) => {
    const img = new Image();
    img.onload = () => {
      const s = Math.min(1, max / Math.max(img.width, img.height));
      const c = document.createElement("canvas");
      c.width = Math.round(img.width * s); c.height = Math.round(img.height * s);
      c.getContext("2d").drawImage(img, 0, 0, c.width, c.height);
      resolve(c.toDataURL("image/jpeg", 0.85));
      URL.revokeObjectURL(img.src);
    };
    img.onerror = reject;
    img.src = URL.createObjectURL(file);
  });
}

// ---------- Manage ----------
const individualKiwixKey = () => "ark.individualKiwix:" + state.status.root;
function itemsById() {
  return Object.fromEntries([...(state.individualKiwix || []), ...(state.catalog?.items || [])].map(i => [i.id, i]));
}
function selectionInfo() {
  const byId = itemsById();
  const sel = [...state.selection].filter(id => byId[id]);
  const covered = new Set(sel.flatMap(id => byId[id].covers || []));
  // Anything already queued has its own progress row and space set aside.
  const pending = new Set(state.status?.downloads?.pending || []);
  const toInstall = sel.filter(id => !byId[id].installed && !covered.has(id) && !pending.has(id));
  const selected = toInstall.map(id => byId[id]);
  return { sel, download: presetBytes(selected) - sharedMapBytes(selected), selected, toInstall, pending };
}

// The item that already provides this one's content, among those chosen.
function includedBy(item, chosen) {
  return state.catalog.items.find(o => o.id !== item.id && chosen.has(o.id) && (o.covers || []).includes(item.id));
}
const markHalfChecked = box => $$("input[data-half]", box).forEach(x => { x.indeterminate = true; });
const manageChosen = () => state.setupEdit ? new Set(state.selection) : new Set([...state.selection, ...state.catalog.items.filter(i => i.installed).map(i => i.id)]);
function toggleItem(id, on) {
  if (id === passageFinderID) profileLocal.removeItem(setupPassagesKey());
  const byId = itemsById();
  const it = byId[id];
  if (state.setupEdit && it.installed && !it.required) {
    if (on) state.setupEdit.removed.delete(id);
    else state.setupEdit.removed.add(id);
  }
  if (on) {
    state.selection.add(id);
    // Picking one flavour of a group (e.g. Wikipedia with/without images) drops the others,
    // unless they're already downloaded.
    if (it.group) for (const o of state.catalog.items) if (o.group === it.group && o.id !== id && !o.installed) state.selection.delete(o.id);
    for (const c of it.covers || []) if (!byId[c]?.installed) state.selection.delete(c);
    for (const o of state.catalog.items) if (!o.installed && (o.covers || []).includes(id)) state.selection.delete(o.id);
  } else state.selection.delete(id);
  saveSelection();
}

function welcome(params) {
  pageTitle("Welcome to Ark");
  const ready = state.status?.hasContent;
  if (state.status?.gift) {
    main.innerHTML = `<section class="welcome">
      ${$("#landscape").innerHTML}
      <h1 tabindex="-1">Someone made this Ark for you</h1>
      <p>Your offline library already has ${esc(fmtBytes(state.status.installedBytes))} of content. You can use it without an internet connection.</p>
      <div class="welcome-next">Choose your color, then see what’s inside. Keep everything or make a few changes.</div>
      <a class="btn primary big" href="#/manage?setup=color">Make it yours ${ic("arrow-right", "sm")}</a>
    </section>`;
    $(".welcome h1").focus({ preventScroll: true });
    return;
  }
  if (params.has("ready")) return welcomeReady();
  main.innerHTML = `<section class="welcome">
    ${$("#landscape").innerHTML}
    <h1 tabindex="-1">Welcome to Ark</h1>
    <p>Ark is your personal offline library. Save books, articles, guides and maps now, then use them without an internet connection.</p>
    <p class="muted">Find a trail far from home, look up a repair during an outage, or settle in with a good book.</p>
    <div class="welcome-next">
      ${ready ? "This Ark already has a library to explore." : "Start by choosing a color for Ark, then decide where to save your library."}
    </div>
    <a class="btn primary big" href="${ready ? "#/library" : "#/manage?setup=color"}">${ready ? "Explore your library" : "Get started"} ${ic("arrow-right", "sm")}</a>
  </section>`;
  $(".welcome h1").focus({ preventScroll: true });
}

async function welcomeReady() {
  const live = onScreen();
  await loadStatus();
  if (!live()) return;
  if (state.status?.gift) return welcome(new URLSearchParams());
  if (!incognito && state.status && profileLocal.getItem(setupWelcomeKey()) === "ready") profileLocal.removeItem(setupWelcomeKey());
  const llm = state.status?.llm;
  const model = !llm?.unsupported && llm?.models?.some(m => m.fits);
  const features = [
    ["library", "Browse books, articles, and practical guides."],
    ["maps", "Explore places and plan routes offline."],
    ["ask", model ? "Get answers with sources from your library." : "Add an AI model to ask questions offline."],
    ["learn", "Follow step-by-step guides and study paths."],
    ["documents", "Keep notes, files, and maps together."],
    ["translate", model ? "Translate text on this Mac." : "Add an AI model to translate text offline."],
  ];
  main.innerHTML = `<section class="welcome welcome-ready" aria-labelledby="welcome-title">
    ${$("#landscape").innerHTML}
    <h1 id="welcome-title" tabindex="-1">Welcome to Ark</h1>
    <p>Your offline library is ready. Take a look around and find something you’ll want to come back to.</p>
    <a class="btn primary big" href="#/">Search Ark ${ic("arrow-right", "sm")}</a>
    <nav class="welcome-features" aria-label="Explore Ark">
      ${features.map(([route, description]) => {
        const [icon, label] = sections[route];
        return `<a class="card tile" href="#/${esc(route)}"><span class="t-icon">${ic(icon)}</span>
          <div><h2>${esc(label)}</h2><div class="muted small">${esc(description)}</div></div>${ic("arrow-right", "sm")}</a>`;
      }).join("")}
    </nav>
  </section>`;
  $("#welcome-title").focus({ preventScroll: true });
}

async function checkSetupWelcome(jobs) {
  if (incognito || state.status.gift || state.status.driveMissing) return;
  const key = setupWelcomeKey(), plan = profileLocal.getItem(key);
  if (!plan) return;
  if (plan !== "ready") {
    // A shared map download can install two collections. Keep the most recent
    // job for each item so a successful retry can supersede an older failure.
    const installs = new Map();
    for (const job of jobs) {
      if (job.kind !== "install") continue;
      for (const id of [job.key, ...(job.also || [])]) installs.set(id, job.state);
    }
    const ids = JSON.parse(plan);
    if (ids.some(id => installs.has(id) && installs.get(id) !== "done")) return;
    const missing = ids.filter(id => !installs.has(id));
    if (missing.length) {
      // The queue can be cleared or lost on restart. Check what reached disk.
      if (Date.now() < (state.setupWelcomeCatalogAt || 0)) return;
      state.setupWelcomeCatalogAt = Date.now() + 15000;
      const { items } = await api("/api/catalog");
      if (state.status.gift || state.status.driveMissing || setupWelcomeKey() !== key || profileLocal.getItem(key) !== plan) return;
      const installed = new Set(items.filter(item => item.installed).map(item => item.id));
      if (missing.some(id => !installed.has(id))) return;
    }
    profileLocal.setItem(key, "ready");
    drawNotices();
  }
  if (currentRoute === "downloads" && parseHash().route === "downloads") goReplace("#/welcome?ready");
}

async function manage(params, returning) {
  const live = onScreen(); // see render()
  if (params.has("setup")) await loadStatus();
  else await currentStatus();
  if (!live()) return;
  const coverage = params.get("tab") === "coverage";
  await loadCatalog(true);
  if (!live()) return;
  const cat = state.catalog;
  state.individualKiwix = JSON.parse(profileLocal.getItem(individualKiwixKey()) || "[]");
  // Only explicit choices in this Setup session can schedule a deletion.
  if (state.status.gift || params.get("setup") === "overview") {
    state.setupEdit ??= { removed: new Set(), tiles: new Set() };
  }
  const edit = state.setupEdit;
  for (const it of cat.items) if (it.installed && !it.required && !edit?.removed.has(it.id)) state.selection.add(it.id);
  state.presetPlaces = JSON.parse(profileLocal.getItem("ark.presetPlaces") || "[]");
  const empty = !cat.items.some(i => !i.required && (i.installed || state.status.downloads?.pending?.includes(i.id)));
  let setup = coverage ? null : params.get("setup");
  if (setup === "overview") setup = "review";
  if (setup === "places") setup = "maps";
  if (setup === "review" && params.has("customize")) {
    setup = "individual";
    history.replaceState(null, "", "#/manage?setup=individual");
  }
  const setupDone = !edit && profileLocal.getItem(contentSetupDoneKey());
  if (!contentSetupSteps.some(([id]) => id === setup) || params.has("cat") || setupDone) {
    setup = null;
  }
  if (!coverage && !setup && empty && !params.has("cat") && !setupDone) {
    setup = "color";
    history.replaceState(null, "", "#/manage?setup=color");
  }
  pageTitle(setup ? "Setup" : contentLabel());
  const heading = () => `<h1 data-content-label>${esc(contentLabel())}</h1><nav class="tabs content-tabs" aria-label="Content views">
    <a class="chip ${coverage ? "" : "active"}" ${coverage ? "" : 'aria-current="page"'} href="#/manage">${ic("library", "sm")}Catalog</a>
    <a class="chip ${coverage ? "active" : ""}" ${coverage ? 'aria-current="page"' : ""} href="#/manage?tab=coverage">${ic("map", "sm")}Offline map coverage</a>
    ${!empty || setupDone ? '<a class="chip" href="#/manage?setup=overview">Run Setup Again</a>' : ""}</nav>`;
  if (setup === "color") return chooseSetupColor();
  if (setup === "storage") return chooseContentStorage();
  if (setup && setup !== "model") checkSetupModels();
  // A saved empty selection is an explicit choice to skip the defaults.
  if (!edit && empty && setup !== "preset" && !profileLocal.getItem("ark.selection") && itemsById().papergames?.size) {
    state.selection.add("papergames");
  }
  if (coverage || setup === "maps") {
    const wizard = setup === "maps";
    const layout = `<div class="coverage-layout">
      <div class="atlas"></div>
      <section class="coverage small" aria-label="Offline coverage"></section>
    </div>`;
    const grid = `<section class="geography" aria-label="Geographic data" ${wizard ? "data-setup" : ""}></section>`;
    const regions = params.has("coverage") || params.has("regions") || params.get("setup") === "places";
    main.innerHTML = wizard ? `${contentSetupHeading(setup)}
      <h2 class="content-step-title" tabindex="-1">Offline maps &amp; places</h2>
      <p class="muted">For neighborhood streets, add a town or ZIP code under My regions. Click a size to choose coverage or click it again to clear it.</p>
      ${edit ? '<div id="setup-tiles"></div>' : ""}
      ${grid}
      <section id="setup-regions" ${regions ? "" : "hidden"}>
        ${presetPlacesHTML(true)}
        ${layout}
      </section>
      <div class="actionbar setup-pick-actions" id="actionbar"></div>`
      : heading() + floatingBanner() + `<p class="muted">Draw regions for offline routes, street maps, elevation and places.</p>${layout}${grid}`;
    if (wizard) {
      const title = $(".content-step-title");
      title.focus({ preventScroll: true });
      $(".content-steps").onclick = $("#actionbar").onclick = offerStreetDetail;
      if ($(".setup-return")) $(".setup-return").onclick = offerStreetDetail;
      $("#map-choices").onclick = () => {
        title.focus({ preventScroll: true });
        title.scrollIntoView({ block: "start" });
      };
      drawStorage();
    }
    await routeAtlas($(".coverage-layout .atlas"), params, $(".coverage-layout .coverage"));
    if (live() && edit) setupTileChoices(edit);
    if (!returning && params.has("item")) requestAnimationFrame(() => {
      if (live()) $$(".geo-packs [data-geo]").find(b => b.dataset.geo === params.get("item"))?.scrollIntoView({ block: "center" });
    });
    return;
  }
  state.coverageData = await api("/api/map/coverage", {}).catch(() => null);
  if (!live()) return;
  if (setup === "model") return chooseSetupModel();
  if (setup === "preset") {
    main.innerHTML = `${contentSetupHeading(setup)}
      <h2 class="content-step-title" tabindex="-1">Choose a preset</h2>
      <p class="muted">Adjust the storage target to see which collections Ark suggests. You can add or remove collections before downloading.</p>
      <div id="presets"></div>`;
    drawPresets(() => { location.hash = edit ? "#/manage?setup=review" : "#/manage?setup=maps"; });
    $(".content-step-title").focus({ preventScroll: true });
    return;
  }
  if (params.get("cat")) state.openCats.add(params.get("cat"));
  const review = setup === "review", individual = setup === "individual";
  if (!review) state.samples ??= await fetch("/samples/samples.json").then(r => r.json()).catch(() => ({}));
  if (!live()) return;
  const catalogChoices = !review && `<div class="row split preset-heading"><h2>${individual ? "Catalog" : "Choose individually"}</h2>
      <div class="row wrap"><button class="btn small" id="expand">Expand all</button>
      <button class="btn small" id="refresh">Check for updates</button></div></div>
    <div id="cats"></div>
    <h2 class="ttl">${ic("library")}Browse the full Kiwix library</h2>
    <p class="muted small">Thousands more archives in many languages: other Wikipedias, Stack Exchange sites, TED talks, textbooks, and more.</p>
    <input type="search" id="kq" aria-label="Search the Kiwix library" autocomplete="off" placeholder="Search the Kiwix library (e.g. ${esc(arkIdeas.pick("kiwix", 3).join(", "))})">
    <div id="kres" aria-live="polite"></div>`;
  main.innerHTML = `${setup ? contentSetupHeading(setup) : heading()}
    ${setup ? `<h2 class="content-step-title" tabindex="-1">${review ? (edit ? (state.status.gift ? "Your library is ready" : "Your current setup") : "Review your downloads") : "What would you like to read or use offline?"}</h2>` : `<p class="muted">Pick what you want on <b>${esc(state.status.name)}</b>. Start with a preset, then add or remove anything. <span class="internet-only">Downloads resume automatically if your connection drops.</span></p>`}
    ${review && edit ? '<p class="muted">Keep these choices or open a step to make changes. Installed content is ready offline.</p><section class="card setup-overview" id="overview"></section>' : ""}
    ${individual ? '<p class="muted">Check the collections you want to keep. You’ll review everything before downloading.</p>' : ""}
    ${setup ? "" : floatingBanner()}${individual ? "" : '<div id="online"></div>'}
    ${review ? '<div class="review-plan"><section class="card" id="storage"></section><section class="card" id="setup-selection"></section></div>'
      : individual ? "" : `<div class="card" id="storage"></div><div class="row split preset-heading"><h2>Choose how much to store</h2>
      <button class="btn small" id="edit-places">${ic("pin", "sm")}${state.presetPlaces.length ? "Change places" : "Personalize by place"}</button></div>
      <div id="presets"></div>`}
    <div id="preset-routing" class="small"></div>
    <div id="jobs"></div>
    ${catalogChoices || ""}
    <div class="actionbar${individual ? " setup-pick-actions" : review ? " review-download-actions" : ""}" id="actionbar"></div>`;
  if (setup) $(".content-step-title").focus({ preventScroll: true });
  else $("#edit-places").onclick = () => {
    stopPolling();
    main.innerHTML = heading() + floatingBanner() + presetPlacesHTML(false);
    choosePresetPlaces();
  };
  drawPresets();
  drawCats();
  drawStorage();
  drawJobs();
  startPolling(drawJobs, 1000);
  if (review) return;
  if (!returning && params.has("cat")) requestAnimationFrame(() => {
    if (live()) $$(".cat").find(c => c.dataset.cat === params.get("cat"))?.scrollIntoView({ block: "start" });
  });
  $("#expand").onclick = () => { const all = $$(".cat").every(c => c.classList.contains("open")); $$(".cat").forEach(c => { c.classList.toggle("open", !all); all ? state.openCats.delete(c.dataset.cat) : state.openCats.add(c.dataset.cat); }); profileLocal.setItem("ark.openCats", JSON.stringify([...state.openCats])); };
  $("#refresh").onclick = async e => {
    e.target.disabled = true; e.target.textContent = "Checking…";
    try { state.catalog = await api("/api/catalog/refresh", {}); drawPresets(); drawCats(); drawStorage(); const n = state.catalog.items.filter(i => i.updateAvailable).length; toast(n ? `${n} update${n > 1 ? "s" : ""} available` : "Everything is up to date"); }
    catch (err) { toast(err.message, 5000); }
    e.target.disabled = false; e.target.textContent = "Check for updates";
  };
  const results = $("#kres");
  liveSearch($("#kq"), results, (q, signal) => requestJSON("/api/kiwix-library?" + new URLSearchParams({ q, lang: "all" }), undefined, signal),
    r => drawKiwixResults(results, r, individual), { delay: 200 });
}

function drawPresets(onChoose) {
  const box = $("#presets");
  if (!box) return;
  const live = onScreen();
  const cat = state.catalog;
  const byId = itemsById();
  const { active: installed, ids } = selectedCoverage();
  const coverage = state.coverageData || {};
  const free = contentSpaceAvailable(state.status);
  const position = presetPosition(savedPresetBudget());
  const hasSelection = selectionInfo().toInstall.length || ids.size;
  box.innerHTML = `<section class="card stack preset-planner">
    <div class="row split wrap"><label for="preset-size"><b>Storage target</b></label>
      <output id="preset-limit" for="preset-size"></output></div>
    <div class="preset-scale">
      <input id="preset-size" type="range" min="0" max="${presetTargets.length - 1}" step="any" value="${position}" aria-describedby="preset-space">
      <div class="preset-marks" role="group" aria-label="Storage targets">
        ${presetTargets.map((bytes, i) => `<button data-size="${i}" type="button">${esc(presetLabel(bytes))}</button>`).join("")}
      </div>
    </div>
    <p class="small muted" id="preset-space">${esc(fmtBytes(free))} available for new downloads.${onChoose ? "" : " Installed and queued content counts toward the target."}</p>
    <div id="preset-preview"></div>
    <div class="row wrap"><button class="btn primary" id="apply-preset"></button>
      ${onChoose ? `<a class="btn" href="#/manage?setup=${state.setupEdit ? "review" : "maps"}">${state.setupEdit || hasSelection ? "Keep my choices" : "Skip preset"}</a>` : ""}
    </div>
  </section>`;
  const slider = $("#preset-size", box), preview = $("#preset-preview", box), button = $("#apply-preset", box);
  let plan;
  function update() {
    const budget = presetBudget(+slider.value);
    const limit = presetLabel(budget);
    $("#preset-limit", box).textContent = limit;
    slider.setAttribute("aria-valuetext", limit);
    slider.parentElement.style.setProperty("--progress", (100 * slider.value / slider.max) + "%");
    for (const mark of $$("[data-size]", box)) {
      mark.setAttribute("aria-pressed", presetTargets[+mark.dataset.size] === budget);
      // Leave the thumb draggable even when it almost covers a mark.
      mark.classList.toggle("near-thumb", Math.abs(mark.dataset.size - slider.value) < .15);
    }

    plan = onChoose ? setupPresetPlan(state.presetPlaces, coverage, budget)
      : recommendContent(cat, state.presetPlaces, coverage, state.status, budget);
    const over = onChoose && setupModelPicks().length && plan.used + plan.bytes + plan.indexBytes + plan.overheadBytes > plan.target;
    const open = $("details", preview)?.open;
    const count = plan.items.length;
    const { draft, files, missing } = selectedCoverage();
    const current = new Set(selectionInfo().toInstall);
    const currentFiles = new Set(files.map(t => t.id));
    const newFiles = plan.files.filter(t => !installed.has(t.id));
    const applied = plan.bytes && !missing && count === current.size && plan.items.every(id => current.has(id)) &&
      plan.regional.length === (draft?.regional?.length || 0) && plan.regional.every(id => draft.regional.includes(id)) &&
      (!plan.regional.length || JSON.stringify(plan.zones) === JSON.stringify(draft.zones)) &&
      newFiles.length === currentFiles.size && newFiles.every(t => currentFiles.has(t.id));
    button.disabled = !plan.bytes || over || (applied && !onChoose);
    button.textContent = onChoose ? "Use this preset" : applied ? "Recommendation selected" : "Use this recommendation";
    const estimate = plan.bytes + plan.indexBytes + plan.overheadBytes;
    const forPicks = Math.max(0, plan.target - plan.used - estimate - plan.assistantBytes);
    const details = onChoose ? `<div class="row split wrap"><b>Included in this preset</b><strong>About ${esc(fmtBytes(estimate))}</strong></div>
        ${forPicks ? `<p class="small muted">${esc(fmtBytes(forPicks))} left for your own picks.</p>` : ""}`
      : `<div class="row split wrap"><b>Recommended downloads</b><strong>${downloadSize(plan.download)}</strong></div>
        ${plan.indexBytes ? `<div class="row split wrap"><span>Estimated search index space</span><b>${downloadSize(plan.indexBytes)}</b></div>` : ""}
        ${plan.overheadBytes ? `<div class="row split wrap"><span>Estimated filesystem overhead</span><b>${downloadSize(plan.overheadBytes)}</b></div>` : ""}
        <div class="row split wrap"><span>Room for your picks</span><b>${downloadSize(forPicks)}</b></div>
        ${plan.bytes ? `<p class="small muted">In total, this uses ${Math.round(100 * (plan.used + estimate) / plan.target)}% of ${budget > plan.target ? "what fits on this drive" : "your target"}.</p>` : ""}`;
    preview.innerHTML = `${plan.bytes ? details : ""}
      ${plan.download > plan.bytes ? `<p class="small muted">Includes trimmed maps. Allow space for ${esc(fmtBytes(plan.download))} of downloads before trimming.</p>` : ""}
      ${plan.assistant ? `<p class="small muted">${esc(fmtBytes(plan.assistantBytes))} set aside for ${esc(plan.assistant.title)}. You’ll choose an assistant in the AI model step.</p>` : ""}
      ${onChoose && plan.items.includes(passageFinderID) ? '<p class="small muted">Includes Passage finder so the assistant can search inside books and manuals.</p>' : ""}
      ${plan.used ? `<p class="small muted">${esc(fmtBytes(plan.used))} already used or set aside for your library.</p>` : ""}
      ${budget > plan.target && plan.target >= plan.used ? `<p class="small muted">Ark adjusted the preset to fit the ${esc(fmtBytes(plan.target))} available for your library.</p>` : ""}
      ${over ? `<p class="notice warn">Your model selection exceeds the space left in this target. Increase the target or <a href="#/manage?setup=model">change your AI model</a>.</p>` : ""}
      ${presetContents(plan.items, byId, open, plan.retained)}
      ${plan.zones.length ? `<ul class="preset-zones small muted">
        ${plan.zones.map(zone => `<li>${esc(zone.name)} · ${esc(coverageLabel(zone.km))} ${plan.regional.length ? "of detailed streets" : "radius"}</li>`).join("")}</ul>` : ""}
      ${state.presetPlaces.some(place => !plan.zones.some(zone => zone.name === place.name && (plan.regional.length || coverageTiles([zone], plan.files).length))) ?
        '<p class="small muted">Local maps for some places didn’t fit or aren’t available.</p>' : ""}
      ${!plan.bytes ? '<p class="small muted">No preset fits here. Choose more space or pick collections yourself.</p>' : ""}`;
  }
  function change() {
    profileSession.setItem(presetSizeKey(), presetBudget(+slider.value));
    profileLocal.setItem(presetSizeKey(), presetBudget(+slider.value));
    update();
  }
  slider.oninput = change;
  slider.onkeydown = e => {
    const delta = { ArrowLeft: -1, ArrowDown: -1, ArrowRight: 1, ArrowUp: 1 }[e.key];
    if (!delta) return;
    e.preventDefault();
    const next = presetBudget(+slider.value) + delta * presetGB;
    if (next < presetTargets[0] || next > presetTargets.at(-1)) return;
    slider.value = presetPosition(next);
    change();
  };
  for (const shortcut of $$("[data-size]", box)) shortcut.onclick = () => {
    slider.value = shortcut.dataset.size;
    change();
  };
  button.onclick = async () => {
    const { items, files } = plan;
    const { draft } = selectedCoverage();
    const filesToAdd = files.filter(t => !installed.has(t.id)).map(t => t.id);
    const current = selectionInfo().toInstall;
    const extra = current.some(id => !items.includes(id));
    const priorFiles = draft?.catalogTiles?.filter(id => !installed.has(id)) || [];
    const replace = draft && !draft.example && (files.length || draft.catalogTiles || draft.regional?.length) &&
      (draft.planFile || draft.zones.some(z => !z.suggested) || priorFiles.some(id => !filesToAdd.includes(id)) || !draft.catalogTiles);
    if ((extra || replace) && !(await modal({ title: onChoose ? "Use this preset?" : "Use these recommended downloads?",
      body: `This replaces your current download choices${replace ? " and map coverage draft" : ""}. Installed content and saved plans are kept.`, ok: onChoose ? "Use this preset" : "Use recommendation" }))) return;
    if (!live()) return;
    if (files.length || plan.regional.length || draft?.catalogTiles || draft?.regional?.length) {
      saveCoverageDraft(files.length || plan.regional.length ? presetCoverage(plan) : null);
    }
    const pending = new Set(state.status.downloads?.pending);
    state.selection = new Set([...state.selection].filter(id => byId[id]?.installed || pending.has(id)).concat(items));
    if (onChoose) markSetupPresetPassages(plan);
    saveSelection();
    if (onChoose) return onChoose();
    drawCats(); drawStorage(); update();
  };
  update();
}

// Voice and dictation samples (web/samples, made by `ark speech-samples`), so
// people can hear the difference before downloading.
function speechSamplesHTML(item) {
  const sm = state.samples || {}, play = (file, label) => `<button type="button" class="chip sample" data-sample="/samples/${esc(file)}">${ic("volume", "xs")}${label}</button>`;
  if (item.speech.task === "tts") {
    const files = Object.fromEntries((sm.voices?.[item.id] || []).map(v => [v.sid, v.file]));
    const langs = [];
    for (const v of item.speech.voices || []) {
      if (!files[v.sid]) continue;
      let g = langs.find(l => l.lang === v.lang);
      if (!g) langs.push(g = { lang: v.lang, voices: [] });
      g.voices.push(v);
    }
    if (!langs.length) return "";
    const name = tag => { try { return new Intl.DisplayNames([navigator.language || "en"], { type: "language" }).of(tag); } catch { return tag; } };
    return `<div class="samples"><div class="small muted">Hear each voice read the same passage:</div>${langs.map(g => `<div class="sample-row"><span class="small sample-lang">${esc(name(g.lang))}</span>${g.voices.map(v => play(files[v.sid], esc(v.name))).join("")}</div>`).join("")}</div>`;
  }
  const wrote = sm.wrote?.[item.id];
  if (!wrote || !sm.clips?.length) return "";
  return `<div class="samples"><div class="small muted">Real recordings, and what this model wrote (words it got wrong are marked):</div>${sm.clips.map((c, n) => wrote[n] ? `<div class="sample-stt">${play(c.file, esc(c.label))}
    <div class="small"><span class="muted">Said:</span> ${esc(c.said)}</div>
    <div class="small"><span class="muted">Wrote:</span> ${markMisheard(c.said, wrote[n].text)} <span class="muted">· ${wrote[n].seconds.toFixed(1)} s on the Mac that made these samples</span></div></div>` : "").join("")}</div>`;
}
// markMisheard marks written words that weren't said, ignoring case,
// punctuation, and words split or joined differently ("for ever", "forever").
function markMisheard(said, wrote) {
  const norm = w => w.toLowerCase().replace(/[^\p{L}\p{N}']/gu, "");
  const sw = said.split(/\s+/).map(norm), heard = new Set(sw);
  sw.forEach((w, i) => { if (i) heard.add(sw[i - 1] + w); });
  const ws = wrote.split(/\s+/), ok = ws.map(w => heard.has(norm(w)) || !norm(w));
  ws.forEach((w, i) => { if (!ok[i] && i && heard.has(norm(ws[i - 1]) + norm(w))) ok[i] = ok[i - 1] = true; });
  return ws.map((w, i) => ok[i] ? esc(w) : `<mark class="misheard">${esc(w)}</mark>`).join(" ");
}

// Group matching scopes across formats, keeping the catalog order. An
// edition without a matching format (e.g. a dictionary) gets its own column.
function editionLayout(options) {
  const singleRow = () => ({ columns: options.map(i => i.edition), rows: [["", options]] });
  const rows = new Map(), columns = new Set();
  for (const item of options) {
    let [scope, format] = item.edition.split(" · ");
    if (item.group.startsWith("gutenberg-")) {
      scope = item.edition.replace(/ minus illustrations$/, "");
      format = item.edition === scope ? "With images where possible" : "Text only";
    }
    if (!format) return singleRow();
    if (!rows.has(scope)) rows.set(scope, new Map());
    rows.get(scope).set(format, item);
    columns.add(format);
  }
  if (rows.size === 1 || columns.size === 1) return singleRow();
  return {
    columns: [...columns].map(s => s[0].toUpperCase() + s.slice(1)),
    rows: [...rows].map(([scope, choices]) => [scope, [...columns].map(format => choices.get(format))]),
  };
}

// One row per collection. Existing copies stay removable when planning an upgrade.
function editionRow(full, items, chosen, pending, individual) {
  // Keep the catalog order. Without pictures a complete subject can be smaller than Large.
  const options = items.filter(i => i.edition && i.group === full.id && i !== full).concat(full);
  const installed = options.filter(i => i.installed);
  const queued = options.find(i => pending.has(i.id));
  const by = includedBy(full, chosen);
  const current = queued || options.find(i => !i.installed && state.selection.has(i.id)) || installed.filter(i => chosen.has(i.id)).at(-1);
  const title = full.id === "gutenberg-all" ? "Gutenberg: English library" : full.editionTitle || full.title;
  const desc = current?.description || (full.id === "gutenberg-all" ? "Choose from all subjects together." : full.description);
  const otherGroups = new Set(items.filter(i => i.group !== full.id && chosen.has(i.id)).flatMap(i => i.covers || []));
  const countLabel = i => i.bookCount ? `${i.bookCount.toLocaleString()} book${i.bookCount === 1 ? "" : "s"}` : "";
  const { columns, rows } = editionLayout(options);
  const option = (i, scope, format) => {
    if (!i) return "<span></span>";
    const included = by || otherGroups.has(i.id) || installed.some(o => chosen.has(o.id) && o.covers?.includes(i.id));
    const unavailable = !i.size && !i.installed && i !== queued;
    const disabled = queued || included || unavailable;
    const size = i.size || i.installedSize;
    const detail = included ? "Included" : unavailable ? "Unavailable" : countLabel(i);
    const label = [scope, format, size && fmtBytes(size), detail].filter(Boolean).join(", ");
    return `<label class="edition-choice">
      <input type="radio" name="edition-${esc(full.id)}" data-edition="${esc(full.id)}" value="${esc(i.id)}"
        ${individual && current === i && !i.installed && !disabled ? `data-clear-edition="${esc(i.id)}"` : ""}
        aria-label="${esc(label)}" ${!by && current === i ? "checked" : ""} ${disabled ? "disabled" : ""}>
      <span>${size ? downloadSize(size) : ""}${detail ? `<small>${esc(detail)}</small>` : ""}</span>
    </label>`;
  };
  const clear = !individual && current && !current.installed && !queued && !by;
  return `<div class="item edition ${by ? "included" : current ? "selected" : ""}">
    <div class="main"><div class="row"><h3>${esc(title)}</h3>
      ${clear ? `<button type="button" class="edition-clear" data-clear-edition="${esc(current.id)}" aria-label="Clear ${esc(title)} selection">Clear</button>` : ""}</div>
      <div class="desc">${esc(desc)}</div>
      <div class="meta">
        ${by ? `<span class="pill ok">${ic("check", "xs")}Included in ${esc(by.title)}</span>` : ""}
        ${queued ? `<span class="pill">${ic("download", "xs")}${state.status.offline ? "In queue" : "Downloading"} ${esc(queued.edition)}</span>` : ""}
        ${(full.tags || []).includes("essential") ? `<span class="pill">essential</span>` : ""}
        ${full.license ? `<span class="pill">${esc(full.license)}</span>` : ""}
      </div>
      ${installed.map(i => `<div class="meta">
        <span class="pill ok">${ic("check", "xs")}${esc(i.edition)} on this drive · ${downloadSize(i.installedSize || i.size)} ${esc(i.installedVersion)}</span>
        ${individual && state.setupEdit ? `<label class="check"><input data-id="${esc(i.id)}" type="checkbox" ${chosen.has(i.id) ? "checked" : ""}>Keep ${esc(i.edition)}</label>` : ""}
        ${individual ? "" : `<button class="btn small danger" type="button" data-remove="${esc(i.id)}">Remove</button>`}
        ${!individual && i.updateAvailable ? `<button class="btn small" type="button" data-update="${esc(i.id)}">Update to ${esc(i.updated)}</button>` : ""}
      </div>`).join("")}
    </div>
    <div class="edition-grid ${rows.length > 1 ? "matrix" : ""}" role="radiogroup" aria-label="${esc(title)} download size" style="--formats:${columns.length}">
      ${rows.length > 1 ? '<span class="edition-corner"></span>' : ""}
      ${columns.map(c => `<span class="edition-format">${esc(c)}</span>`).join("")}
      ${rows.map(([scope, choices]) => `${scope ? `<span class="edition-scope">${esc(scope)}</span>` : ""}${choices.map((item, j) => option(item, scope, columns[j])).join("")}`).join("")}
    </div>
  </div>`;
}

function refreshCollection(anchor, selector) {
  // Keep the control in place as edition descriptions and category totals change.
  const top = $(".setup-pick-actions") ? anchor.getBoundingClientRect().top : null;
  const focused = document.activeElement === anchor || anchor.matches("[data-edition], [data-clear-edition]");
  drawCats(); drawStorage(); drawPresets();
  const input = selector ? $(selector) : anchor;
  if (!input) return;
  if (focused && input !== anchor) input.focus({ preventScroll: true });
  if (top !== null) document.scrollingElement.scrollTop += input.getBoundingClientRect().top - top;
}

function drawCats() {
  const cat = state.catalog;
  const box = $("#cats");
  if (!box) return;
  const individual = !!$(".setup-pick-actions");
  const byId = itemsById();
  const choices = Object.values(byId);
  const chosen = manageChosen();
  const draft = JSON.parse(state.geographicDraft || "null");
  const regionalIDs = new Set(draft?.regional);
  const pending = new Set(state.status.downloads?.pending || []);
  box.innerHTML = cat.categories.filter(c => c.id !== "system" && !(individual && c.id === "maps")).map(c => {
    const items = choices.filter(i => i.category === c.id && !i.required && !(individual && isAssistant(i)));
    if (!items.length) return "";
    const selected = items.filter(i => state.selection.has(i.id) && !includedBy(i, chosen));
    const selN = selected.length;
    const selSize = selected.reduce((a, i) => a + (i.installedSize || i.size), 0)
      - sharedMapBytes(selected.filter(i => !i.installed && !pending.has(i.id)));
    return `<div class="cat ${state.openCats.has(c.id) ? "open" : ""}" data-cat="${esc(c.id)}">
      <div class="cat-head"><span class="chev">${ic("chevron", "sm")}</span>${ic(c.icon)}<span class="ct">${esc(c.title)}</span>
        <span class="muted small">${esc(c.description)}</span><span class="spacer"></span>
        ${selN ? `<span class="pill ok">${selN} · ${downloadSize(selSize)}</span>` : ""}</div>
      <div class="cat-body">
        ${c.id === "maps" ? `<a class="item" href="#/manage?tab=coverage">${ic("map")}
          <div class="main"><b>Offline map coverage</b><div class="desc">Plan street maps, terrain, routing and places together.</div></div>${ic("chevron", "sm")}</a>` : ""}
        ${items.some(i => i.id === "gutenberg-all") ? `<p class="muted small">Gutenberg sizes from XSmall through Large have the same books in both formats. Some books omit images to fit, so the sizes can match. The two Full editions use different catalogs and may have different titles.</p>` : ""}
        ${items.map(i => {
        if (i.edition) return i.id === i.group ? editionRow(i, items, chosen, pending, individual) : "";
        const by = i.installed ? null : includedBy(i, chosen);
        const major = i.majorOf || i.majorStreets;
        const regional = i.regional || (!i.installed && regionalIDs.has(i.id));
        const sel = state.selection.has(i.id) && !by;
        const shared = sel && i.majorOf && state.selection.has(i.majorOf) && !byId[i.majorOf]?.installed && !pending.has(i.majorOf);
        const samples = i.speech ? speechSamplesHTML(i) : "";
        const noAI = i.model && state.status.llm?.unsupported;
        const ram = noAI ? `<span class="pill warn">won't run on this version of macOS</span>` : i.model ? `<span class="pill ${state.status.ramGB >= i.model.minRamGB ? "ok" : "warn"}">needs ${i.model.minRamGB} GB memory${state.status.ramGB >= i.model.minRamGB ? "" : ` (this Mac has ${state.status.ramGB})`}</span>` : "";
        return `<label class="item ${sel ? "selected" : ""} ${i.installed ? "installed" : ""} ${by ? "included" : ""}" ${by ? `data-tip="This is included via ${esc(by.title)}"` : ""}>
          <input type="checkbox" data-id="${esc(i.id)}" ${sel || individual && pending.has(i.id) ? "checked" : ""} ${by ? "disabled data-half" : individual && (i.installed && !state.setupEdit || pending.has(i.id)) ? "disabled" : ""}>
          <div class="main"><div class="row"><h3>${esc(i.title)}</h3><span class="spacer"></span><span class="sz">${by ? "Included" : i.installed ? downloadSize(i.installedSize || i.size) : shared ? "Shared download" : downloadSize(i.size) + (major || regional ? " download" : "")}</span></div>
            <div class="desc">${major ? "<strong>Major streets</strong> · Highways, connecting roads and towns" + (regional ? " in My regions." : ".") : regional ? "<strong>Regional copy</strong> · " + (i.installed ? "Covers the regions chosen at installation." : "Limited to My regions in Offline map coverage.") : esc(i.description)}</div>${samples}
            <div class="meta">${pending.has(i.id) ? `<span class="pill">${ic("download", "xs")}${state.status.offline ? "In queue" : "Downloading"}</span>` : ""}${i.installed ? `<span class="pill ok">${ic("check", "xs")}On this drive${i.installedVersion ? " · " + esc(i.installedVersion) : ""}</span>` : ""}
              ${i.updateAvailable ? `<span class="pill warn">Update available (${esc(i.updated)})</span>` : ""}
              ${by ? `<span class="pill ok">${ic("check", "xs")}Included in ${esc(by.title)}</span>` : ""}
              ${(i.tags || []).includes("essential") ? `<span class="pill">essential</span>` : ""}
              ${ram}${i.license ? `<span class="pill">${esc(i.license)}</span>` : ""}
              ${!individual && i.installed ? `<button class="btn small danger" data-remove="${esc(i.id)}" type="button">Remove</button>` : ""}
              ${!individual && i.updateAvailable ? `<button class="btn small" data-update="${esc(i.id)}" type="button">Update</button>` : ""}</div></div></label>`;
      }).join("")}</div></div>`;
  }).join("");
  markHalfChecked(box);
  for (const pick of $$("#kres [data-pick]")) pick.checked = state.selection.has(pick.dataset.pick);
  box.onclick = async e => {
    const clear = e.target.dataset.clearEdition;
    if (clear) {
      toggleItem(clear, false);
      refreshCollection(e.target, `#cats input[data-edition][value="${CSS.escape(clear)}"]`);
      return;
    }
    const head = e.target.closest(".cat-head");
    if (head) {
      const c = head.parentElement; c.classList.toggle("open");
      c.classList.contains("open") ? state.openCats.add(c.dataset.cat) : state.openCats.delete(c.dataset.cat);
      profileLocal.setItem("ark.openCats", JSON.stringify([...state.openCats]));
      return;
    }
    const sample = e.target.closest("[data-sample]");
    if (sample) {
      e.preventDefault();
      if (sample.classList.contains("on")) return arkSpeech.stop();
      const label = sample.textContent;
      arkSpeech.play(sample.dataset.sample, { onState: (on, waiting) => paintSpeechButton(sample, on, waiting, label, "xs", { sample: true }) });
      return;
    }
    const rm = e.target.dataset.remove;
    if (rm) {
      e.preventDefault();
      const it = itemsById()[rm];
      const addAgain = it.sources?.every(s => s.bundled) ? "You can add it again from Ark while offline." : "You'll need internet to download it again.";
      if (!(await modal({ title: `Remove ${it.title}?`, body: `This deletes ${fmtBytes(it.installedSize)} from this drive. ${addAgain}`, ok: "Remove", danger: true }))) return;
      try { await api("/api/remove", { id: rm }); state.selection.delete(rm); saveSelection(); toast("Removed"); await loadCatalog(true); drawCats(); drawStorage(); drawPresets(); }
      catch (err) { toast(err.message, 5000); }
      return;
    }
    const up = e.target.dataset.update;
    if (up) { e.preventDefault(); await api("/api/install", { ids: [up] }); toast("Update queued"); drawJobs(); }
  };
  box.onchange = e => {
    if (e.target.dataset.edition) {
      toggleItem(e.target.value, true);
      refreshCollection(e.target, `#cats input[data-edition][value="${CSS.escape(e.target.value)}"]`);
      return;
    }
    const id = e.target.dataset.id; if (!id) return;
    const it = itemsById()[id];
    if (!e.target.checked && it.installed && !state.setupEdit) {
      e.target.checked = true;
      toast("Already on this drive — use Remove to delete it.");
      return;
    }
    toggleItem(id, e.target.checked);
    refreshCollection(e.target, `#cats input[data-id="${CSS.escape(id)}"]`);
  };
}

// The drive needs room for the source download. The storage target counts
// both copies of a shared map at their estimated sizes after trimming.
function selectionSpace(items, files, pending, draft, includeTools = items.length > 0) {
  const tools = !includeTools || state.catalog.bundledRuntime ? [] : state.catalog.items.filter(i => i.required && !i.installed && !pending.has(i.id));
  const all = [...items, ...files, ...tools];
  const indexBytes = presetIndexBytes(items);
  const overhead = presetOverhead(all, state.status.disk?.allocationBlockSize);
  const trimmed = items.filter(i => draft?.regional?.includes(i.id));
  const projection = trimmed.length ? regionalProjection(draft.zones, geographicItems()) : null;
  const areaWarning = regionalWarning(trimmed, projection);
  const download = presetBytes(all) - sharedMapBytes(items) - cachedMapSavings(trimmed, draft?.regional, projection);
  const retained = new Map(items.map(i => [i.id, retainedBytes(i, !areaWarning && trimmed.includes(i) ? projection : null)]));
  const toolBytes = presetBytes(tools);
  const kept = [...retained.values()].reduce((sum, bytes) => sum + bytes, presetBytes(files) + toolBytes);
  return { download, indexBytes, overhead, needed: download + indexBytes + overhead,
    stored: kept + indexBytes + overhead, trimmed, areaWarning, toolBytes, retained };
}

function reviewAllocation(items, files, space) {
  const { stored, indexBytes, overhead, toolBytes, retained } = space;
  const mapBytes = items.filter(i => i.category === "maps").reduce((sum, i) => sum + retained.get(i.id), presetBytes(files));
  const ai = presetBytes(items.filter(i => isAssistant(i) || i.id === passageFinderID));
  return [
    ["Collections", stored - indexBytes - overhead - mapBytes - ai - toolBytes], ["Maps and routing", mapBytes],
    ["AI models and Passage finder", ai], ["Required tools", toolBytes],
    ["Search index", indexBytes], ["Filesystem overhead", overhead],
  ].filter(([, bytes]) => bytes > 0);
}

function drawStorage(mapPreview) {
  const bar = $("#actionbar"), storage = $("#storage");
  const choosing = bar?.classList.contains("setup-pick-actions");
  if (!storage && !choosing) return;
  const live = onScreen();
  const s = state.status;
  const disk = s.disk || {};
  const { sel, toInstall, pending, selected } = selectionInfo();
  const { draft, ids, files, missing } = selectedCoverage();
  const byId = itemsById();
  const space = selectionSpace(selected, mapPreview || files, pending, draft);
  const { download, indexBytes, overhead, needed, stored, trimmed, areaWarning, retained } = space;
  if (choosing) {
    const [back, next, nextLabel] = state.setupEdit ? ["", "review", "Back to review"]
      : $(".geography[data-setup]") ? ["preset", "individual", "Continue"]
      : $("#model-options") ? ["individual", "review", setupHasModel() ? "Review downloads" : "Skip AI"]
      : ["maps", "model", "Continue"];
    const budget = savedPresetBudget();
    const { used, available, target } = setupTargetSpace(budget);
    const planned = used + stored;
    const remaining = target - planned;
    const driveLimited = target < budget;
    const driveError = disk.readOnly || needed > available;
    const summary = disk.readOnly ? "This drive is read-only"
      : needed > available ? `${fmtBytes(needed - available)} more than fits on this drive`
      : remaining < 0 ? `${fmtBytes(-remaining)} over your ${driveLimited ? "drive limit" : "target"}`
      : remaining ? `${fmtBytes(remaining)} left to use`
      : driveLimited ? "No space left for more downloads" : "Storage target reached";
    const limit = driveLimited ? `${fmtBytes(target)} drive limit` : `${presetLabel(budget)} target`;
    const scale = Math.max(target, planned, 1);
    const fill = Math.max(0, 100 * Math.min(planned, target) / scale);
    bar.innerHTML = `<div class="setup-pick-summary" aria-live="polite">
      <div class="setup-pick-labels"><b class="${driveError ? "setup-drive-error" : remaining < 0 ? "setup-over-target" : ""}">${esc(summary)}</b>
        <span class="small muted">${esc(fmtBytes(planned))} planned / ${esc(limit)}</span></div>
      <div class="meter setup-capacity" aria-hidden="true"><span class="setup-capacity-fill" style="width:${esc(fill)}%"></span>${remaining < 0 ? '<span class="setup-capacity-over"></span>' : ""}</div>
    </div>
      <span class="spacer"></span>${back ? `<a class="btn" href="#/manage?setup=${esc(back)}">${ic("arrow-left", "sm")}Back</a>` : ""}
      <a class="btn${nextLabel === "Skip AI" ? "" : " primary"}" href="#/manage?setup=${esc(next)}">${esc(nextLabel)} ${ic("arrow-right", "sm")}</a>`;
    return;
  }
  const review = $("#setup-selection");
  const edit = review && state.setupEdit;
  const removals = edit ? setupRemovals(edit) : [];
  const reclaim = removalBytes(removals);
  if (edit) $("#overview").innerHTML = setupOverview(edit, removals, reclaim);
  const routing = $("#preset-routing");
  if (ids.size) {
    const regions = draft.zones.filter(z => !z.exclude).map(z => z.name).filter(Boolean).join(" · ");
    const description = missing ? "Some map files are unavailable. Check your maps before downloading." : state.installingTiles ? "Adding local maps…"
      : files.length ? `${esc(files.length)} local map file${files.length === 1 ? "" : "s"} to add · ${downloadSize(presetBytes(files))}` : "No new local map files";
    routing.innerHTML = `<div class="row wrap">${ic("map")}<div><b>${description}</b><div>${esc(regions)}</div></div>
      <a href="#/manage?${review ? "setup=maps" : "tab=coverage"}">Check maps</a><span class="spacer"></span>
      <button class="btn small" ${state.installingTiles ? "disabled" : ""}>Remove from selection</button></div>`;
    $("button", routing).onclick = () => {
      if (review) {
        draft.plan.scopes = {};
        draft.catalogTiles = [];
      } else delete draft.catalogTiles;
      saveCoverageDraft(draft);
      drawPresets(); drawStorage();
    };
  } else routing.innerHTML = "";
  if (review && !hasStreetDetail()) routing.insertAdjacentHTML("beforeend", `<div class="notice warn">No detailed street maps selected. Major streets and routing files won’t show neighborhood streets or buildings.
    <a href="#/manage?setup=maps&regions">Choose a location</a></div>`);
  if (trimmed.length || toInstall.some(id => byId[id].majorOf)) routing.insertAdjacentHTML("beforeend", `<div class="notice">${esc(areaWarning || (trimmed.some(i => i.cachedDetail) ? "Ark will build local streets directly from the cached map. Keep the cache drive connected." : "Storage checks use full source sizes. Trimming a street map needs extra room for the smaller copy."))}
    <a href="#/manage?${review ? "setup=maps&regions" : "tab=coverage"}">Review regions</a></div>`);
  const total = disk.total || 1;
  const dl = s.downloads || { held: 0, promised: 0, available: disk.free };
  const ark = (s.installedBytes || 0) + (dl.indexBytes || 0);
  const reserved = (dl.indexReserve || 0) + (dl.overheadReserve || 0);
  const queued = (dl.promised || 0) + reserved;
  const other = Math.max(0, total - (disk.free || 0) - ark - (dl.held || 0));
  const available = contentSpaceAvailable(s) + reclaim;
  const fits = needed <= available;
  const pct = n => (100 * Math.max(0, n) / total).toFixed(2) + "%";
  const storageNote = s.libraryImage ? '<div class="small muted">Ark stores large files in Ark Library.sparsebundle on this drive. Eject the drive in Ark before unplugging it.</div>'
    : disk.maxFileSize ? `<div class="notice warn">Individual files on this drive must be smaller than ${fmtBytes(disk.maxFileSize)}.</div>` : "";
  const budget = review && savedPresetBudget();
  const overBudget = review && contentTargetSpace(s, state.coverageData || {}, budget, state.catalog).used + stored - reclaim > budget;
  const plannedSpace = review ? stored : needed;
  const meter = `<div class="meter" aria-hidden="true"><div class="used" style="width:${pct(other)}"></div><div class="ark" style="width:${pct(ark - reclaim)}"></div>
      <div class="dling" style="width:${pct(queued)}"></div><div class="${fits ? "sel" : "over"}" style="width:${pct(Math.min(plannedSpace, available))}"></div></div>
    <div class="legend">${!review || other ? `<span><i style="background:#9b978c"></i>Other files ${downloadSize(other)}</span>` : ""}
      ${!review || ark ? `<span><i style="background:var(--accent)"></i>Ark content ${downloadSize(ark - reclaim)}</span>` : ""}
      ${queued ? `<span><i class="dling"></i>Pending space ${downloadSize(queued)}</span>` : ""}
      ${!review || plannedSpace ? `<span><i style="background:${fits ? "#d99a2b" : "var(--danger)"}"></i>Selected space on disk ${downloadSize(plannedSpace)}</span>` : ""}
      ${review ? `<span><i style="background:var(--panel-2)"></i>Free after plan ${downloadSize(Math.max(0, (dl.available ?? disk.free ?? 0) - reserved - stored + reclaim))}</span>`
      : ark ? `<span class="spacer"></span><a href="#/storage">See what's using space ${ic("arrow-right", "xs")}</a>` : ""}</div>`;
  storage.innerHTML = review ? `<h3 class="ttl">${ic("drive")}Storage on ${esc(s.mode?.state === "floating" ? s.mode.volume || s.name : "this Mac")}</h3>
    <p class="small muted">${esc(driveSummary(disk))} · ${esc(presetLabel(budget))} library target</p>
    ${meter}
    ${stored ? `<dl class="review-allocation">${reviewAllocation(selected, mapPreview || files, space).map(([label, bytes]) =>
      `<div><dt>${esc(label)}</dt><dd>${downloadSize(bytes)}</dd></div>`).join("")}
      <div class="review-total"><dt>Total new space on disk</dt><dd>${downloadSize(stored)}</dd></div></dl>` : ""}
    ${needed > stored ? `<p class="small muted">Allow ${esc(fmtBytes(needed))} while downloading the full source files.</p>` : ""}
    ${overBudget ? `<p class="notice warn">This plan exceeds your ${esc(presetLabel(budget))} library target.</p>` : ""}
    ${s.libraryImage ? '<p class="small muted">Eject the drive in Ark before unplugging it.</p>' : storageNote}`
    : `<div class="row"><b>${esc(s.name)}</b><span class="muted small">${esc(disk.fsType || "")} · ${fmtBytes(disk.total)}</span>
      <span class="spacer"></span><span class="${fits ? "muted" : ""}" style="${fits ? "" : "color:var(--danger);font-weight:600"}">${fmtBytes(available)} available</span></div>
    ${meter}
    ${storageNote}`;
  const online = canDownload();
  $("#online").innerHTML = online ? "" : `<div class="notice">${s.offline ? "Offline mode is on. Turn it off in More to download or check for updates." : "No internet connection."} You can still browse the saved catalog and add collections included with Ark.</div>`;
  if (review) {
    const picks = state.catalog.items.filter(i => isAssistant(i) && (i.installed && !edit?.removed.has(i.id) || pending.has(i.id) || toInstall.includes(i.id)));
    const passages = byId[passageFinderID]?.installed && !edit?.removed.has(passageFinderID) || pending.has(passageFinderID) || toInstall.includes(passageFinderID);
    const open = $("details", review)?.open;
    const row = i => {
      const regional = trimmed.includes(i);
      const bytes = retained.get(i.id);
      const label = i.majorOf || regional ? `${regional ? " · My regions" : ""}${regional && areaWarning ? "" : ` · ≈ ${downloadSize(bytes)} to keep`}` : "";
      const source = regional && i.cachedDetail ? "cached source" : i.majorOf && toInstall.includes(i.majorOf) ? "shared download" : (label ? "source " : "") + downloadSize(i.size);
      return `<li><span>${esc(i.title)}</span><span class="small muted">${source}${label}</span></li>`;
    };
    review.closest(".review-plan").hidden = !!edit && !toInstall.length && !files.length;
    review.innerHTML = `<h3 class="ttl">${ic("library")}Your downloads</h3>
      <div class="review-edit"><div><b>AI assistant</b><div class="small muted">${esc(picks.map(i => i.title).join(", ") || "No assistant selected")}
        ${passages ? "<br>Passage finder included" : ""}</div></div>
        <a href="#/manage?setup=model">Edit AI</a></div>
      <div class="review-edit"><div><b>Collections and maps</b>
        <div class="small muted">${toInstall.filter(id => id !== passageFinderID && !isAssistant(byId[id])).length} selected${files.length ? ` · ${files.length} local map files` : ""}</div></div>
        <a href="#/manage?setup=individual">Edit selection</a></div>
      ${toInstall.length ? `<details class="setup-selection" ${open ? "open" : ""}>
        <summary>View ${toInstall.length} selected source${toInstall.length === 1 ? "" : "s"}</summary>
        <ul>${toInstall.map(id => row(byId[id])).join("")}</ul></details>` : ""}`;
  }
  const requiredTools = state.catalog.bundledRuntime ? [] : state.catalog.items.filter(i => i.required && !i.installed).map(i => i.id);
  const ready = online ? toInstall : requiredTools.length ? [] : toInstall.filter(id =>
    (byId[id].cachedDetail && draft?.regional?.includes(id)) || byId[id].sources?.length && byId[id].sources.every(s => s.bundled));
  const tiles = files.filter(t => online || t.layer !== "rd5");
  const nReady = ready.length + tiles.length;
  const bytes = online ? download : selectionSpace(ready.map(id => byId[id]), tiles, pending, draft, false).download;
  const readyIndex = online ? indexBytes : presetIndexBytes(ready.map(id => byId[id]));
  const readyOverhead = online ? overhead : presetOverhead([...ready.map(id => byId[id]), ...tiles], disk.allocationBlockSize);
  const fitsNow = !disk.readOnly && bytes + readyIndex + readyOverhead <= available;
  const freeAfter = (dl.available ?? disk.free) + reclaim - reserved - (review && online ? stored : bytes + readyIndex + readyOverhead);
  const waiting = toInstall.length + files.length - nReady;
  const count = n => `${n} item${n === 1 ? "" : "s"}`;
  bar.innerHTML = `<div><b>${nReady ? `${count(nReady)} ${online ? "to download" : "available offline"} · ${downloadSize(bytes)}` : waiting ? `${count(waiting)} require${waiting === 1 ? "s" : ""} internet` : pending.size ? `${count(pending.size)} in queue` : "Nothing new selected"}</b>
      <div class="small muted">${nReady ? (fitsNow ? `${fmtBytes(freeAfter)} free after ${online ? "downloading" : "adding these items"}.` : disk.readOnly ? "This drive is read-only." : "There isn’t enough free space for these choices.") : waiting ? "Your selection is saved." : pending.size ? `Their space is set aside, with ${fmtBytes(available)} left over.` : review ? "Use Edit selection to add something." : "Choose items above or pick a preset."}
        ${nReady && waiting ? ` ${count(waiting)} require${waiting === 1 ? "s" : ""} internet.` : ""}</div></div>
    <span class="spacer"></span>
    <button class="btn primary big" id="dl" ${nReady && fitsNow && !state.installingTiles && !missing && !areaWarning ? "" : "disabled"}>${online ? "Download" : nReady ? "Add offline" : "Offline"}</button>`;
  if (edit) {
    const finish = $("#dl");
    finish.textContent = edit.land ? "Finish and set up on this Mac" : nReady ? "Finish and add content" : "Finish setup";
    finish.disabled = disk.readOnly || (nReady && !fitsNow) || !!missing || !!areaWarning || !!edit.saving || !!state.installingTiles;
    if (!nReady && !waiting) $("div", bar).innerHTML = `<b>${removals.length ? "Review removals before finishing" : "Ready to use offline"}</b>`;
  }
  $("#dl").onclick = async e => {
    const button = e.currentTarget, gift = s.gift;
    if (edit?.saving) return;
    if (removals.length && !(await modal({ title: "Delete unchecked content?",
      body: `<p>This permanently removes ${esc(fmtBytes(reclaim))} from this Ark for all profiles. You’ll need to add it again to use it offline.</p>${setupRemovalList(removals)}`,
      ok: "Delete and continue", danger: true }))) return;
    if (online && bytes > 20e9 && !(await modal({ title: `Download ${fmtBytes(bytes)}?`, body: `On a typical home connection this can take many hours. You can keep using Ark meanwhile, and if the connection drops it picks up where it left off.`, ok: "Start download" }))) return;
    if (!live() || state.installingTiles) return;
    button.disabled = true;
    state.installingTiles = !!tiles.length;
    if (edit) edit.saving = true;
    try {
      if (edit && gift && (await api("/api/status")).gift !== gift) throw Error("Gift setup has already finished. Reopen Ark.");
      if (removals.length) {
        for (const item of removals.filter(i => i.installed)) {
          await api("/api/remove", { id: item.id });
          edit.removed.delete(item.id);
          state.selection.delete(item.id);
        }
        if (edit.tiles.size) {
          await api("/api/map/coverage", { action: "remove", ids: [...edit.tiles], confirm: true });
          if (draft?.catalogTiles) {
            draft.catalogTiles = draft.catalogTiles.filter(id => !edit.tiles.has(id));
            saveCoverageDraft(draft);
          }
          edit.tiles.clear();
          state.coverageData = await api("/api/map/coverage", {});
        }
        saveSelection();
        await loadCatalog(true);
      }
      if (ready.length) {
        await api("/api/install", collectionRequest(ready, draft));
        toast(online ? "Added to the Download Manager" : "Adding from Ark");
      }
      if (tiles.length) {
        drawStorage();
        await api("/api/map/coverage", {
          action: "install", ids: tiles.map(t => t.id), selection: [...state.selection],
          budget: draft.budget == null ? Number.MAX_SAFE_INTEGER : Math.floor(draft.budget * 1e6), preset: draft.preset,
        });
        toast("Routing files installed");
        state.coverageData = await api("/api/map/coverage", {});
      }
      if (review) {
        if (gift) {
          await api("/api/setup/finish", { gift });
          statusChange++;
          state.status.gift = "";
          profileLocal.setItem("ark.opened", "1");
        }
        profileLocal.setItem(contentSetupDoneKey(), "1");
        let next = edit?.land ? "#/land" : nReady ? "#/downloads" : waiting ? "#/manage" : "#/library";
        if (!incognito && (!edit || gift) && !edit?.land) {
          const setupDownloads = [...ready, ...sel.filter(id => pending.has(id)), ...requiredTools.filter(id => ready.length || pending.has(id))];
          if (setupDownloads.length || !waiting) {
            profileLocal.setItem(setupWelcomeKey(), setupDownloads.length ? JSON.stringify(setupDownloads) : "ready");
            next = setupDownloads.length ? "#/downloads" : "#/welcome?ready";
          }
        }
        state.setupEdit = null;
        if (live()) goReplace(next);
      }
    } catch (e) {
      toast(e.message, 5000);
      if (edit && live()) await loadCatalog(true).catch(() => {});
    } finally {
      state.installingTiles = false;
      if (edit) edit.saving = false;
      await loadStatus();
      if (live()) { drawStorage(); drawCats(); drawPresets(); drawJobs(); }
    }
  };
}

async function drawJobs() {
  if (currentRoute !== "manage") return;
  let jobs;
  try { jobs = (await api("/api/jobs")).jobs; } catch (e) { return; }
  const box = $("#jobs");
  if (!box) return;
  const visible = jobs.filter(j => j.kind === "install");
  const unfinished = visible.filter(j => j.state !== "done").map(j => j.key).sort().join(",");
  if (unfinished !== drawJobs._unfinished) { drawJobs._unfinished = unfinished; await loadStatus(); if ($("#storage, .setup-pick-actions")) { drawStorage(); drawCats(); drawPresets(); } }
  if (!visible.length) { box.innerHTML = ""; return; }
  const active = visible.filter(j => j.state === "running" || j.state === "queued");
  const remain = active.reduce((a, j) => a + Math.max(0, (j.total || 0) - (j.done || 0)), 0);
  const speed = visible.filter(j => j.state === "running").reduce((a, j) => a + (j.speed || 0), 0);
  const failed = visible.filter(j => j.state === "failed").length;
  box.innerHTML = `<div class="card" style="margin-top:14px"><div class="row wrap"><b>${active.length ? `${active.length} download${active.length > 1 ? "s" : ""} in the queue` : "No downloads running"}</b>
    <span class="muted small">${active.length ? `${downloadSize(remain)} left${speed > 0 ? ` · about ${fmtDuration(remain / speed)}` : ""}` : ""}${failed ? ` · ${failed} need attention` : ""}</span><span class="spacer"></span><a class="btn small" href="#/downloads">Open Download Manager</a></div></div>`;
  // Refresh installed state when downloads finish.
  const doneIds = visible.filter(j => j.state === "done").map(j => j.key).join(",");
  if (doneIds !== drawJobs._done) {
    drawJobs._done = doneIds;
    await loadStatus(); await loadCatalog(true); drawCats(); drawStorage(); drawPresets();
  }
}

function drawKiwixResults(box, r, individual) {
  const live = onScreen();
  const pending = new Set(state.status.downloads?.pending);
  box.innerHTML = r.entries?.length ? r.entries.slice(0, 60).map(e => `<div class="item"><div class="main"><div class="row"><h3>${esc(e.title)} ${e.flavour ? `<span class="pill">${esc(e.flavour)}</span>` : ""}</h3>
      <span class="spacer"></span><span class="sz">${downloadSize(e.size)}</span>
      ${e.installed ? `<span class="pill ok">${ic("check", "xs")}Installed</span>` :
        pending.has(e.id) ? '<span class="pill">Queued</span>' :
        individual ? `<label class="row"><input type="checkbox" data-pick="${esc(e.id)}" ${state.selection.has(e.id) ? "checked" : ""} aria-label="Select ${esc(e.title)}">Select</label>` :
          `<button class="btn small internet-only" data-add="${esc(e.id)}">Download</button>`}</div>
      <div class="desc">${esc(e.summary)} <span class="pill">${esc(e.lang)}</span> <span class="pill">${esc(e.date)}</span></div></div></div>`).join("")
    : `<p class="muted">No matches.</p>`;
  if (individual) {
    box.onchange = e => {
      const id = e.target.dataset.pick;
      const entry = r.entries.find(item => item.id === id);
      if (!entry || !live()) return;
      if (e.target.checked && !itemsById()[id]) {
        state.individualKiwix.push({ id, title: entry.title, description: entry.summary, size: entry.size, indexBytes: entry.indexBytes, category: "extra" });
      }
      toggleItem(id, e.target.checked);
      refreshCollection(e.target);
    };
    return;
  }
  box.onclick = async e => {
    const id = e.target.dataset.add; if (!id) return;
    try { await api("/api/install", { ids: [id] }); e.target.outerHTML = `<span class="pill">Queued</span>`; drawJobs(); }
    catch (err) { toast(err.message, 5000); }
  };
}

// ---------- Download Manager ----------
function fmtRate(n) {
  if (!n || n < 1) return "0 KB/s";
  return n < 1e6 ? Math.round(n / 1e3).toLocaleString() + " KB/s" : (n / 1e6).toFixed(n < 1e8 ? 1 : 0) + " MB/s";
}
function fmtSpan(s) {
  if (!isFinite(s) || s <= 0) return "";
  if (s < 90) return "under 2 min";
  const m = Math.round(s / 60);
  if (m < 60) return m + " min";
  const h = Math.floor(m / 60);
  return h < 48 ? `${h} hr ${m % 60} min` : `${Math.round(h / 24)} days`;
}
function fmtClock(iso) {
  const d = new Date(iso), today = new Date(), sameDay = d.toDateString() === today.toDateString();
  const time = d.toLocaleTimeString(undefined, { hour: "numeric", minute: "2-digit" });
  return sameDay ? time : `${d.toLocaleDateString(undefined, { weekday: "short", month: "short", day: "numeric" })}, ${time}`;
}
async function downloads() {
  const live = onScreen(); // see render()
  main.innerHTML = `<h1>Download Manager</h1><p class="muted">What's in the queue, how fast it's moving, and when it should finish.</p>
    <div class="notice offline-only">Internet downloads are paused. Turn off offline mode in More to resume them.</div>
    <div id="dm"></div>`;
  await drawDownloads();
  if (!live()) return;
  startPolling(drawDownloads, 2000);
}
async function drawDownloads() {
  if (currentRoute !== "downloads") return;
  let d; try { d = await api("/api/downloads"); } catch (e) { return; }
  const box = $("#dm"); if (!box) return;
  if (!d.queue.length) { box.innerHTML = `<div class="card"><h3>Nothing in the queue</h3><p class="muted">Choose sources to download and they'll appear here.</p><a class="btn primary" href="#/manage" data-content-label>${esc(contentLabel())}</a></div>`; return; }
  const p = d.projection, n = d.now, pct = d.totalBytes ? 100 * d.doneBytes / d.totalBytes : 0;
  const paused = d.queue.filter(q => q.state === "canceled" || q.state === "failed").length;
  const why = { drive: `The drive is the limit: data arrives faster than it can be written.`, network: `The network is the limit: the drive is keeping up.`, waiting: `Waiting for data to arrive.` }[n.limitedBy];
  const tile = (label, value, sub) => `<div class="card stat"><div class="small muted">${label}</div><div class="stat-v">${value}</div><div class="small muted">${sub}</div></div>`;
  const remain = !d.active ? (paused ? "Paused" : "Done") : p.ready ? fmtSpan(p.seconds) : "Estimating";
  box.innerHTML = `<div class="stats">
      ${tile("Time left", esc(remain), d.active ? (p.ready ? `Around ${esc(fmtClock(p.finishAt))} · likely ${esc(fmtSpan(p.fastest))} to ${esc(fmtSpan(p.slowest))}` : "Needs about 20 seconds of data") : "")}
      ${tile("From the network", fmtRate(d.active ? n.net : 0), (d.active && n.net >= 1e6) ? `${Math.round(n.net / 1e3).toLocaleString()} KB/s received` : "Received by Ark")}
      ${tile("Written to the drive", fmtRate(d.active ? n.drive : 0), n.driveMeasured ? "Measured at the drive" : "As reported by Ark")}
      ${tile("Progress", pct.toFixed(pct < 10 ? 1 : 0) + "%", `${fmtBytes(d.doneBytes)} of ${fmtBytes(d.totalBytes)}`)}
    </div>
    <div class="bar" style="margin:12px 0"><div style="width:${pct.toFixed(1)}%"></div></div>
    ${d.active ? `<p class="row small muted">${ic("info", "sm")}${why}</p>` : ""}
    <div class="card viz"><div class="row split"><h3>Speed, last 10 minutes</h3>
      <span class="legend" style="margin:0"><span><i class="key net"></i>Network</span><span><i class="key drive"></i>Drive writes</span></span></div>
      <div id="dmchart"></div>
      <details class="small"><summary class="muted">Show as a table</summary><div id="dmtable"></div></details></div>
    <div class="row split" style="margin-top:20px"><h2 style="margin:0">Queue</h2>
      <div class="row wrap">${d.active ? `<button class="btn small" data-all="pause">Pause all</button>` : ""}${paused ? `<button class="btn small" data-all="resume">Resume all</button>` : ""}<button class="btn small" data-clear>Clear finished</button></div></div>
    <div class="card" style="margin-top:8px">${d.queue.map((q, i) => queueRow(q, i, p)).join("")}</div>`;
  drawRateChart(d.history);
  box.onclick = async e => {
    const t = e.target.closest("[data-all],[data-clear],[data-c],[data-r]"); if (!t) return;
    if (t.dataset.all) await api(`/api/downloads/${t.dataset.all}`, {});
    if ("clear" in t.dataset) await api("/api/jobs/clear", {});
    if (t.dataset.c) await api(`/api/jobs/${t.dataset.c}/cancel`, {});
    if (t.dataset.r) await api(`/api/jobs/${t.dataset.r}/retry`, {});
    drawDownloads();
  };
}
function queueRow(q, i, p) {
  const live = q.state === "running" || q.state === "queued", pct = q.size ? 100 * q.done / q.size : 0;
  const label = { queued: "Waiting", running: q.phase === "verifying" ? "Checking" : q.phase === "unpacking" ? "Unpacking" : "Downloading", done: "Done", failed: "Failed", canceled: "Paused" }[q.state];
  const when = q.state === "done" ? (q.finished ? "Finished " + fmtClock(q.finished) : "") : live && p.ready && q.seconds ? "Done around " + fmtClock(new Date(Date.now() + q.seconds * 1000).toISOString()) : "";
  return `<div class="job"><div class="row"><span class="q-n">${i + 1}</span><b>${esc(q.title)}</b><span class="pill ${q.state === "done" ? "ok" : q.state === "failed" ? "warn" : ""}">${label}</span><span class="spacer"></span>
    <span class="small muted">${q.state === "running" && !["verifying", "unpacking"].includes(q.phase) && q.speed > 0 ? fmtRate(q.speed) + " · " : ""}${fmtBytes(q.done)} of ${fmtBytes(q.size)}</span>
    ${live ? `<button class="btn small" data-c="${q.id}">Pause</button>` : ""}${q.state === "failed" || q.state === "canceled" ? `<button class="btn small ${q.internet ? "internet-only" : ""}" data-r="${q.id}">${q.state === "failed" ? "Retry" : "Resume"}</button>` : ""}</div>
    ${when ? `<div class="small muted q-sub">${esc(when)}</div>` : ""}${q.message ? `<div class="small muted q-sub">${esc(q.message)}</div>` : ""}${q.error ? `<div class="small q-sub" style="color:var(--danger)">${esc(q.error)}</div>` : ""}
    ${q.state === "running" ? `<div class="bar q-sub"><div style="width:${pct.toFixed(1)}%"></div></div>` : ""}</div>`;
}
function drawRateChart(points) {
  const box = $("#dmchart"), table = $("#dmtable");
  if (!box) return;
  if (points.length < 2) { box.innerHTML = `<p class="muted small" style="padding:30px 0;text-align:center">The chart starts once a few seconds of data arrive.</p>`; table.textContent = ""; return; }
  const W = Math.max(320, box.clientWidth), H = 190, L = 58, R = 12, T = 10, B = 24;
  const peak = Math.max(1e5, ...points.flatMap(p => [p.net, p.drive]));
  const mag = 10 ** Math.floor(Math.log10(peak)), top = [1, 2, 5, 10].map(m => m * mag).find(v => v >= peak);
  const x = at => L + (W - L - R) * (1 - Math.min(600, points.at(-1).at - at) / 600), y = v => T + (H - T - B) * (1 - v / top);
  const line = key => points.map((p, i) => `${i ? "L" : "M"}${x(p.at).toFixed(1)} ${y(p[key]).toFixed(1)}`).join("");
  const grid = [0, .25, .5, .75, 1].map(f => `<line class="grid" x1="${L}" x2="${W - R}" y1="${y(top * f)}" y2="${y(top * f)}"/><text class="tick" x="${L - 8}" y="${y(top * f) + 4}" text-anchor="end">${fmtRate(top * f).replace(".0 ", " ")}</text>`).join("");
  const xs = [600, 300, 0].map(a => `<text class="tick" x="${L + (W - L - R) * (1 - a / 600)}" y="${H - 6}" text-anchor="${a === 600 ? "start" : a ? "middle" : "end"}">${a ? a / 60 + " min ago" : "now"}</text>`).join("");
  box.innerHTML = `<div class="chart-wrap"><svg width="${W}" height="${H}" role="img" aria-label="Network and drive write speed over the last ten minutes">${grid}${xs}
    <path class="ln net" d="${line("net")}"/><path class="ln drive" d="${line("drive")}"/><line class="cross" y1="${T}" y2="${H - B}" hidden/><circle class="pt net" r="4" hidden/><circle class="pt drive" r="4" hidden/></svg><div class="tip" hidden></div></div>`;
  const svg = $("svg", box), cross = $(".cross", svg), tip = $(".tip", box), pn = $(".pt.net", svg), pd = $(".pt.drive", svg);
  svg.onpointerleave = () => { cross.setAttribute("hidden", ""); pn.setAttribute("hidden", ""); pd.setAttribute("hidden", ""); tip.hidden = true; };
  svg.onpointermove = e => {
    const px = e.clientX - svg.getBoundingClientRect().left;
    const p = points.reduce((a, b) => Math.abs(x(b.at) - px) < Math.abs(x(a.at) - px) ? b : a), cx = x(p.at);
    cross.setAttribute("x1", cx); cross.setAttribute("x2", cx); cross.removeAttribute("hidden");
    for (const [c, k] of [[pn, "net"], [pd, "drive"]]) { c.setAttribute("cx", cx); c.setAttribute("cy", y(p[k])); c.removeAttribute("hidden"); }
    tip.replaceChildren();
    const head = document.createElement("div"); head.className = "muted"; head.textContent = new Date(p.at * 1000).toLocaleTimeString(); tip.append(head);
    for (const [k, name] of [["net", "Network"], ["drive", "Drive writes"]]) { const r = document.createElement("div"), key = document.createElement("i"), v = document.createElement("b"); key.className = "key " + k; v.textContent = fmtRate(p[k]); r.append(key, v, " " + name); tip.append(r); }
    tip.hidden = false; tip.style.left = Math.min(cx + 12, W - 170) + "px";
  };
  table.innerHTML = `<table class="simple"><tr><th>Time</th><th>Network</th><th>Drive writes</th></tr>${points.slice(-30).reverse().map(p => `<tr><td>${esc(new Date(p.at * 1000).toLocaleTimeString())}</td><td>${fmtRate(p.net)}</td><td>${fmtRate(p.drive)}</td></tr>`).join("")}</table>`;
}

// ---------- Storage ----------
// What each installed source costs, on the drive and in the search index: two
// donuts (by category and by source) over a table to prune from.
const usageView = { measure: "size", cat: "", safe: false, sort: "", data: null, colors: {} };
const USAGE_MEASURES = [["size", "Space on drive"], ["index", "Search index"], ["docs", "Names in search"]];
const usageVal = (u, m = usageView.measure) => Math.max(0, (m === "size" ? u.size : m === "index" ? u.indexBytes : u.indexDocs) || 0);
const usageFmt = (n, m = usageView.measure) => m === "docs" ? `${n.toLocaleString()} names` : fmtBytes(n);
const usagePct = (n, total) => !total || !n ? "0%" : n / total < .001 ? "<0.1%" : `${(100 * n / total).toFixed(n / total < .1 ? 1 : 0)}%`;
const usageSafe = u => !u.required && (u.includedIn || []).length > 0;
const usageCatOf = u => usageView.colors[u.category] ? u.category : "other"; // the key its category has in the donut
function usageCatTitle(id) {
  if (id === "other") return "Other categories";
  return (usageView.data.categories || []).find(c => c.id === id)?.title || id;
}
// Categories by size for a measure. Past eight, the smallest share "Other".
function usageCats(m = usageView.measure, raw = false) {
  const by = {};
  for (const u of usageView.data.items) {
    const k = raw ? u.category : usageCatOf(u);
    (by[k] ||= { id: k, value: 0, items: [] }).value += usageVal(u, m);
    by[k].items.push(u);
  }
  return Object.values(by).sort((a, b) => (a.id === "other") - (b.id === "other") || b.value - a.value);
}

async function storage(params) {
  const live = onScreen(); // see render()
  await currentStatus();
  if (!live()) return;
  const data = await api("/api/usage");
  if (!live()) return;
  usageView.data = data;
  usageView.cat = params.get("cat") || "";
  usageView.measure = USAGE_MEASURES.some(([k]) => k === params.get("m")) ? params.get("m") : "size";
  usageView.safe = params.get("safe") === "1";
  usageView.sort = ["title", "size", "index", "docs"].includes(params.get("sort")) ? params.get("sort") : "";
  // A category keeps its color whatever is measured: the seven largest on the
  // drive have their own, and any more share gray as "Other".
  const bySize = usageCats("size", true);
  usageView.colors = Object.fromEntries(bySize.map((c, i) => [c.id, bySize.length <= 8 || i < 7 ? i + 1 : 0]));
  const total = data.items.reduce((a, u) => a + u.size, 0), dup = data.items.filter(usageSafe).reduce((a, u) => a + u.size, 0);
  const tile = (label, value, sub) => `<div class="card stat"><div class="small muted">${label}</div><div class="stat-v">${value}</div><div class="small muted">${sub}</div></div>`;
  const ix = data.index || {};
  main.innerHTML = `<div class="usage"><div class="row split"><h1>Storage</h1><a class="btn small" href="#/manage" data-content-label>${esc(contentLabel())}</a></div>
    <p class="muted">What each source takes on <b>${esc(state.status.name)}</b> and adds to search, so you can see what to remove.</p>
    <div class="stats">${tile("Ark content", fmtBytes(total), `${data.items.length} source${data.items.length === 1 ? "" : "s"}`)}
      ${tile("Search index", fmtBytes(ix.bytes), `${(ix.docs || 0).toLocaleString()} names · ${ix.ready || 0} of ${ix.archives || 0} collections ready`)}
      ${tile("Free on this drive", fmtBytes(state.status.disk?.free), `of ${fmtBytes(state.status.disk?.total)}`)}
      ${dup ? tile("Already inside other sources", fmtBytes(dup), `<button class="btn small" id="u-dup">Show what's safe to remove</button>`) : ""}</div>
    <div class="row wrap u-filters"><div class="tabs" id="u-measure" role="group" aria-label="Measure">${USAGE_MEASURES.map(([k, t]) => `<button class="chip" data-m="${k}">${t}</button>`).join("")}</div>
      <span id="u-filter"></span></div>
    <div class="u-charts"><div class="card"><h3>By category</h3><div class="u-chart" id="u-cat"></div></div>
      <div class="card"><h3>By source</h3><div class="u-chart" id="u-src"></div></div></div>
    <div class="card" style="margin-top:12px"><div id="u-table"></div></div></div>`;
  $("#u-measure").onclick = e => { const m = e.target.closest("[data-m]")?.dataset.m; if (m) { usageView.measure = m; usageView.sort = ""; drawUsage(); } };
  if ($("#u-dup")) $("#u-dup").onclick = () => { usageView.safe = true; usageView.cat = ""; drawUsage(); $("#u-table").scrollIntoView({ behavior: "smooth", block: "start" }); };
  drawUsage();
}

function drawUsage() {
  const m = usageView.measure;
  $$("#u-measure [data-m]").forEach(b => { b.classList.toggle("active", b.dataset.m === m); b.setAttribute("aria-pressed", b.dataset.m === m); });
  const c = usageView.cat;
  $("#u-filter").innerHTML = c || usageView.safe ? `<button class="chip active" id="u-clear">${esc(usageView.safe ? "Safe to remove" : usageCatTitle(c))} ${ic("x", "xs")}</button>` : "";
  if ($("#u-clear")) $("#u-clear").onclick = () => { usageView.cat = ""; usageView.safe = false; drawUsage(); };
  const cats = usageCats(), total = cats.reduce((a, x) => a + x.value, 0);
  const catSlices = cats.filter(x => x.value > 0).map(x => ({ c: x.id, k: "", label: usageCatTitle(x.id), value: x.value, color: usageView.colors[x.id] || 0 }));
  // Sources follow the category ring's order. Slivers under half a percent
  // join one "more" slice per category so the ring stays readable.
  const srcSlices = [];
  for (const x of cats) {
    const items = x.items.filter(u => usageVal(u) > 0).sort((a, b) => usageVal(b) - usageVal(a));
    const big = items.filter(u => usageVal(u) >= total * .005), rest = items.filter(u => usageVal(u) < total * .005);
    for (const u of big) srcSlices.push({ c: x.id, k: u.id, label: u.title, value: usageVal(u), color: usageView.colors[x.id] || 0 });
    if (rest.length) srcSlices.push({ c: x.id, k: "more:" + x.id, label: `${rest.length} smaller in ${usageCatTitle(x.id)}`, value: rest.reduce((a, u) => a + usageVal(u), 0), color: usageView.colors[x.id] || 0 });
  }
  const none = total ? "" : `<p class="muted small" style="padding:24px 0">${m === "size" ? "Nothing is installed yet." : "The search index is still being built, or nothing installed is searchable."}</p>`;
  $("#u-cat").innerHTML = none || usageDonut(catSlices, total, "All categories") + `<div class="u-legend">${catSlices.map(s => `<button data-c="${esc(s.c)}"><i class="sw" style="background:var(--cat-${s.color})"></i><span title="${esc(s.label)}">${esc(s.label)}</span><span class="v">${usageFmt(s.value)} · ${usagePct(s.value, total)}</span></button>`).join("")}</div>`;
  const safeIds = new Set(usageView.data.items.filter(usageSafe).map(u => u.id));
  const safeCats = new Set(usageView.data.items.filter(usageSafe).map(usageCatOf));
  const top = srcSlices.filter(s => !s.k.startsWith("more:") && (!c || s.c === c) && (!usageView.safe || safeIds.has(s.k))).sort((a, b) => b.value - a.value).slice(0, 6);
  $("#u-src").innerHTML = none || usageDonut(srcSlices, total, "All sources") + `<div class="u-legend">${top.map(s => `<button data-k="${esc(s.k)}" data-c="${esc(s.c)}"><i class="sw" style="background:var(--cat-${s.color})"></i><span title="${esc(s.label)}">${esc(s.label)}</span><span class="v">${usageFmt(s.value)} · ${usagePct(s.value, total)}</span></button>`).join("")}
    <span class="small muted" style="padding:4px 6px">Each source wears its category's color. All ${usageView.data.items.length} are in the table below.</span></div>`;
  const slices = { cat: catSlices, src: srcSlices };
  const highlight = (hc, hk) => {
    for (const [id, list] of [["#u-cat", slices.cat], ["#u-src", slices.src]]) {
      const box = $(id); if (!box || none) continue;
      const safeOnly = !hk && !hc && usageView.safe;
      $$("path[data-c]", box).forEach(p => p.classList.toggle("dim", hk ? p.dataset.k !== hk : safeOnly ? !(p.dataset.k ? safeIds.has(p.dataset.k) : safeCats.has(p.dataset.c)) : !!hc && p.dataset.c !== hc));
      $$(".u-legend button", box).forEach(b => b.classList.toggle("on", hk ? b.dataset.k === hk : !!hc && b.dataset.c === hc && !b.dataset.k));
      const s = hk && id === "#u-src" ? list.find(x => x.k === hk) : hc ? { label: usageCatTitle(hc), value: list.filter(x => x.c === hc).reduce((a, x) => a + x.value, 0) } : null;
      $(".dn-c", box).innerHTML = s ? `<b>${usageFmt(s.value)}</b><span>${usagePct(s.value, total)}</span><span class="muted">${esc(s.label)}</span>` : `<b>${usageFmt(total)}</b><span class="muted">${id === "#u-cat" ? "All categories" : "All sources"}</span>`;
    }
  };
  const rest = () => highlight(usageView.cat, "");
  for (const id of ["#u-cat", "#u-src"]) {
    const box = $(id);
    box.onpointerover = e => { const t = e.target.closest("[data-c]"); if (t) highlight(t.dataset.c, t.dataset.k || ""); };
    box.onpointerleave = rest;
    box.onfocusin = box.onpointerover;
    box.onclick = e => {
      const t = e.target.closest("[data-c]"); if (!t) return;
      const k = t.dataset.k || "";
      if (k && !k.startsWith("more:")) {
        if (!$(`#u-table tr[data-id="${CSS.escape(k)}"]`)) { usageView.cat = ""; usageView.safe = false; drawUsage(); }
        const r = $(`#u-table tr[data-id="${CSS.escape(k)}"]`);
        r?.scrollIntoView({ behavior: "smooth", block: "center" }); r?.classList.add("hl"); setTimeout(() => r?.classList.remove("hl"), 1600);
        return;
      }
      usageView.cat = usageView.cat === t.dataset.c ? "" : t.dataset.c; usageView.safe = false;
      drawUsage();
    };
  }
  rest();
  drawUsageTable(total);
}

// One donut: slices clockwise from the top, 2px of surface between them.
function usageDonut(slices, total, name) {
  const C = 100, R1 = 96, R0 = 60, pt = (r, a) => `${(C + r * Math.sin(a)).toFixed(2)} ${(C - r * Math.cos(a)).toFixed(2)}`;
  let a = 0;
  const paths = slices.map(s => {
    const a0 = a, a1 = a + Math.min(2 * Math.PI - 1e-4, 2 * Math.PI * s.value / total); a += 2 * Math.PI * s.value / total;
    const big = a1 - a0 > Math.PI ? 1 : 0;
    return `<path data-c="${esc(s.c)}" ${s.k ? `data-k="${esc(s.k)}"` : ""} tabindex="0" fill="var(--cat-${s.color})" d="M${pt(R1, a0)}A${R1} ${R1} 0 ${big} 1 ${pt(R1, a1)}L${pt(R0, a1)}A${R0} ${R0} 0 ${big} 0 ${pt(R0, a0)}Z"><title>${esc(s.label)}: ${usageFmt(s.value)} (${usagePct(s.value, total)})</title></path>`;
  }).join("");
  return `<div class="dn"><svg viewBox="0 0 200 200" role="img" aria-label="${esc(name)}: ${usageFmt(total)}">${paths}</svg><div class="dn-c"></div></div>`;
}

function drawUsageTable(total) {
  const m = usageView.measure, sort = usageView.sort || m;
  replaceFilters("storage", { cat: usageView.cat, m: m !== "size" && m, safe: usageView.safe && "1", sort: sort !== m && sort });
  const items = usageView.data.items.filter(u => (!usageView.cat || usageCatOf(u) === usageView.cat) && (!usageView.safe || usageSafe(u)));
  const key = { size: u => u.size, index: u => u.indexBytes, docs: u => u.indexDocs };
  items.sort(sort === "title" ? (a, b) => a.title.localeCompare(b.title) : (a, b) => key[sort](b) - key[sort](a));
  const sum = items.reduce((a, u) => a + usageVal(u), 0);
  const searchable = u => u.kind === "zim" || u.kind === "places";
  const head = (k, t, cls = "") => `<th class="${cls}"><button data-sort="${k}" ${sort === k ? `aria-sort="${k === "title" ? "ascending" : "descending"}" class="on"` : ""}>${t}${sort === k ? `<span class="sort-dir ${k === "title" ? "up" : ""}">${ic("chevron", "xs")}</span>` : ""}</button></th>`;
  $("#u-table").innerHTML = `<div class="row"><b>${items.length} source${items.length === 1 ? "" : "s"}${usageView.cat ? ` in ${esc(usageCatTitle(usageView.cat))}` : usageView.safe ? " already inside others" : ""}</b>
      <span class="muted small">${usageFmt(sum)}${total && sum !== total ? ` · ${usagePct(sum, total)} of the total` : ""}</span></div>
    <div class="table-wide"><table class="simple usage-t"><thead><tr>${head("title", "Source")}<th>Category</th>${head("size", "On drive", "num")}${head("index", "Search index", "num")}${head("docs", "Names", "num")}<th></th></tr></thead><tbody>
    ${items.map(u => `<tr data-id="${esc(u.id)}"><td><div class="row" style="gap:8px;flex-wrap:nowrap"><i class="sw" style="background:var(--cat-${usageView.colors[usageCatOf(u)] || 0})"></i><b>${esc(u.title)}</b></div><div class="u-notes">${usageNotes(u)}</div></td>
      <td class="muted">${esc(usageCatTitle(u.category))}</td>
      <td class="num">${fmtBytes(u.size)}${m === "size" ? `<div class="small muted">${usagePct(u.size, total)}</div>` : ""}</td>
      <td class="num">${searchable(u) ? (u.indexBytes ? fmtBytes(u.indexBytes) : `<span class="muted">Not yet</span>`) : `<span class="muted">—</span>`}${m === "index" && u.indexBytes ? `<div class="small muted">${usagePct(u.indexBytes, total)}</div>` : ""}</td>
      <td class="num">${u.indexDocs ? u.indexDocs.toLocaleString() : `<span class="muted">—</span>`}${m === "docs" && u.indexDocs ? `<div class="small muted">${usagePct(u.indexDocs, total)}</div>` : ""}</td>
      <td class="num">${u.required ? "" : `<button class="btn small danger" data-remove="${esc(u.id)}">Remove</button>`}</td></tr>`).join("") || `<tr><td colspan="6" class="muted">Nothing here.</td></tr>`}</tbody></table></div>`;
  $("#u-table").onclick = async e => {
    const s = e.target.closest("[data-sort]")?.dataset.sort;
    if (s) { usageView.sort = s; return drawUsageTable(total); }
    const id = e.target.dataset.remove; if (!id) return;
    const u = usageView.data.items.find(x => x.id === id);
    const loses = [
      (u.includedIn || []).length ? `Its content stays available in ${esc(u.includedIn.join(", "))}.` : "",
      (u.includes || []).length ? `It also holds ${esc(u.includes.join(", "))}, which you have separately.` : "",
      (u.onlyFor || []).length ? `<b>Some readings in ${esc(u.onlyFor.join(", "))} will have nothing to open.</b>` : "",
      u.onlyModel ? `<b>The assistant will have no model until you add one.</b>` : "",
      u.indexBytes ? `Its ${u.indexDocs.toLocaleString()} names leave search, freeing ${fmtBytes(u.indexBytes)} more.` : "",
    ].filter(Boolean).map(x => `<p>${x}</p>`).join("");
    if (!(await modal({ title: `Remove ${u.title}?`, body: `<p>This deletes ${fmtBytes(u.size)} from this drive. You'll need internet, or another Ark, to get it back.</p>${loses}`, ok: "Remove", danger: true }))) return;
    try {
      await api("/api/remove", { id });
      state.selection.delete(id); saveSelection();
      toast(`Removed ${u.title}`);
      await loadStatus();
      if (currentRoute === "storage") await storage(parseHash().params);
    } catch (err) { toast(err.message, 5000); }
  };
}

// What removing a source would cost, or that it wouldn't.
function usageNotes(u) {
  const list = xs => esc(xs.slice(0, 3).join(", ") + (xs.length > 3 ? ` and ${xs.length - 3} more` : ""));
  return [
    u.required ? `<span class="pill">Needed by Ark</span>` : "",
    (u.includedIn || []).length && !u.required ? `<span class="pill ok">${ic("check", "xs")}Also inside ${list(u.includedIn)}: safe to remove</span>` : "",
    (u.includes || []).length ? `<span class="pill">Contains ${list(u.includes)}</span>` : "",
    (u.onlyFor || []).length ? `<span class="pill warn">${ic("alert", "xs")}Only source for readings in ${list(u.onlyFor)}</span>`
      : (u.guides || []).length ? `<span class="pill">Used by ${u.guides.length} guide${u.guides.length === 1 ? "" : "s"}, also covered elsewhere</span>` : "",
    u.onlyModel ? `<span class="pill warn">${ic("alert", "xs")}The assistant's only model</span>` : "",
  ].join("");
}

// ---------- Copy to drive ----------
const copyState = { dest: null, items: null, plan: null, step: 1 };
async function copy() {
  const live = onScreen(); // see render()
  await currentStatus();
  if (!live()) return;
  await loadCatalog(true);
  if (!live()) return;
  main.innerHTML = `<h1>Copy to Another Drive</h1>
    <p class="muted">Launch a floating copy of this Ark, app included, on a USB stick or external drive. Choose how much to include to fit the space available.</p>
    <div class="steps-nav" id="sn"></div><div id="cstep"></div>`;
  drawCopy();
}
function drawCopy() {
  const labels = [[1, "1 · Destination"], [2, "2 · What to include"], [3, "3 · Copy"]];
  $("#sn").innerHTML = labels.map(([n, t]) => `<span class="${copyState.step === n ? "on" : ""}">${t}</span>`).join("");
  ({ 1: copyStep1, 2: copyStep2, 3: copyStep3 })[copyState.step]();
}
async function copyStep1() {
  const box = $("#cstep");
  box.innerHTML = `<p class="muted">Looking for drives…</p>`;
  const { volumes } = await api("/api/volumes");
  box.innerHTML = `<div class="grid">${volumes.map((v, i) => {
      const d = v.disk;
      const dis = v.current || d.readOnly;
      return `<div class="card vol ${dis ? "disabled" : ""} ${copyState.dest === d.path ? "sel" : ""}" data-i="${i}">
        <div class="row">${ic(d.name.startsWith("This Mac") ? "laptop" : "drive", "lg")}<h3>${esc(d.name)}</h3></div>
        <div class="muted small">${fmtBytes(d.free)} free of ${fmtBytes(d.total)} · ${esc(d.fsType)}</div>
        ${v.current ? `<div class="small">This is the drive you're using now</div>` : ""}${d.readOnly ? `<div class="small" style="color:var(--warn)">Read-only</div>` : ""}
        ${v.largeFiles ? '<div class="small muted">Ark uses a Mac disk image for large files.</div>'
          : d.maxFileSize && !d.readOnly ? `<div class="small muted">File limit · ${fmtBytes(d.maxFileSize)}</div>` : ""}
        ${d.name.startsWith("This Mac") ? `<div class="small muted">Copies into ${esc(v.target)}</div>` : ""}</div>`;
    }).join("")}</div>
    <div class="row split" style="margin-top:16px"><span class="muted small">Plug in a drive, then refresh. On FAT32, keep Ark Library.sparsebundle beside Ark.app.</span><button class="btn" id="rescan">${ic("refresh", "sm")}Refresh</button></div>`;
  box.onclick = e => {
    const v = e.target.closest(".vol");
    if (v && !v.classList.contains("disabled") && volumes[+v.dataset.i].disk.name.startsWith("This Mac") && state.status.mode?.state === "floating") { location.hash = "#/land"; return; }
    if (v && !v.classList.contains("disabled")) { copyState.dest = volumes[+v.dataset.i].disk.path; copyState.step = 2; copyState.items = null; drawCopy(); }
    if (e.target.id === "rescan") copyStep1();
  };
}
async function copyStep2() {
  const box = $("#cstep");
  const installed = state.catalog.items.filter(i => i.installed && !i.required);
  const budget = free => free - 512e6;
  if (!installed.length) { box.innerHTML = `<div class="notice">Nothing is installed on this drive yet, so there's nothing to copy. <a href="#/manage">Get content first ${ic("arrow-right", "xs")}</a></div>`; return; }
  const disk = (await api("/api/volumes")).volumes.find(v => v.disk.path === copyState.dest)?.disk;
  if (!copyState.items) copyState.items = new Set(fillToFit(installed, budget(disk.free)));
  const presets = state.catalog.presets.map(p => ({ ...p, ids: p.items.filter(id => installed.some(i => i.id === id)) })).filter(p => p.ids.length);
  const draw = async () => {
    let plan;
    try {
      plan = await api("/api/clone/plan", { dest: copyState.dest, items: [...copyState.items] });
    } catch (err) {
      box.innerHTML = `<div class="notice error">${esc(err.message)}</div><button class="btn" id="back1">Back</button>`;
      return;
    }
    copyState.plan = plan;
    const pctUsed = Math.min(100, 100 * plan.bytes / Math.max(1, plan.free));
    box.innerHTML = `<div class="card"><div class="row split"><b>${esc(disk.name)}</b>
        <span>${fmtBytes(plan.bytes)} of ${fmtBytes(plan.free)} free</span></div>
      <div class="meter" style="margin-top:8px"><div class="${plan.fits ? "ark" : "over"}" style="width:${pctUsed}%"></div></div>
      ${plan.blockers.map(b => `<div class="notice error">${esc(b)}</div>`).join("")}
      ${plan.warnings.map(w => `<div class="notice warn">${esc(w)}</div>`).join("")}</div>
      <div class="row wrap" style="margin:14px 0"><span class="muted small">Quick picks:</span>
        <button class="btn small" data-q="fit">Fill to fit</button><button class="btn small" data-q="all">Everything</button><button class="btn small" data-q="none">Nothing</button>
        ${presets.map(p => `<button class="btn small" data-preset="${esc(p.id)}">${esc(p.title)} preset</button>`).join("")}</div>
      ${installed.map(i => { const by = includedBy(i, copyState.items), on = copyState.items.has(i.id) && !by;
        return `<label class="item ${on ? "selected" : ""} ${by ? "included" : ""}" ${by ? `data-tip="This is included via ${esc(by.title)}"` : ""}><input type="checkbox" data-id="${esc(i.id)}" ${on ? "checked" : ""} ${by ? "disabled data-half" : ""}>
        <div class="main"><div class="row"><h3 class="ttl">${ic(catInfo(i.category).icon, "sm")}${esc(i.title)}</h3><span class="spacer"></span><span class="sz">${by ? "Included" : fmtBytes(i.installedSize)}</span></div></div></label>`; }).join("")}
      <div class="row" style="margin-top:16px"><button class="btn" id="back1">${ic("arrow-left", "sm")}Back</button><span class="spacer"></span>
        <button class="btn primary big" id="next" ${plan.blockers.length ? "disabled" : ""}>Continue</button></div>`;
  };
  const redraw = async () => { await draw(); markHalfChecked(box); };
  await redraw();
  box.onchange = e => { const id = e.target.dataset.id; if (!id) return; if (e.target.checked) { copyState.items.add(id); for (const c of state.catalog.items.find(x => x.id === id)?.covers || []) copyState.items.delete(c); } else copyState.items.delete(id); redraw(); };
  box.onclick = e => {
    const q = e.target.dataset.q, p = e.target.dataset.preset;
    if (q === "fit") copyState.items = new Set(fillToFit(installed, budget(disk.free)));
    if (q === "all") copyState.items = new Set(installed.map(i => i.id));
    if (q === "none") copyState.items = new Set();
    if (p) copyState.items = new Set(presets.find(x => x.id === p).ids);
    if (q || p) redraw();
    if (e.target.id === "back1") { copyState.step = 1; drawCopy(); }
    if (e.target.id === "next") { copyState.step = 3; drawCopy(); }
  };
}
// Greedy fill: essentials first, then smaller items, so the copy is as useful as possible.
function fillToFit(items, budget) {
  const pri = i => ((i.tags || []).includes("essential") ? 0 : 1);
  const order = { ai: 1, medical: 0, survival: 0, maps: 0, reference: 0 };
  const sorted = [...items].sort((a, b) => pri(a) - pri(b) || (order[a.category] ?? 2) - (order[b.category] ?? 2) || a.installedSize - b.installedSize);
  const out = [];
  let used = 0;
  const groups = new Set();
  for (const i of sorted) {
    if (i.group && groups.has(i.group)) continue;
    if (used + i.installedSize <= budget) { out.push(i.id); used += i.installedSize; if (i.group) groups.add(i.group); }
  }
  return out;
}
async function copyStep3() {
  const box = $("#cstep");
  const plan = copyState.plan;
  box.innerHTML = `<div class="card stack"><div><b>${copyState.items.size} items</b> and the Ark app · ${fmtBytes(plan.bytes)} to copy to <code>${esc(plan.target)}</code></div>
    <label>Name for the new library<input type="text" id="cname" value="${esc(state.status.name)}"></label>
    <label class="check"><input type="checkbox" id="gift-copy" ${copyState.items.size ? "" : "disabled"}>Prepare as gift</label>
    <div class="small muted">The recipient will choose a color and review your selections. Use a drive without personal Ark data. Your original Ark stays unchanged.</div>
    <label class="row"><input type="checkbox" id="verify"> <span>Verify every file after copying (slower; recommended for cheap USB sticks)</span></label>
    <div class="row wrap"><button class="btn" id="back2">${ic("arrow-left", "sm")}Back</button><span class="spacer"></span><button class="btn primary big" id="go">Start copying</button></div></div>
    <div id="cprog"></div>`;
  $("#back2").onclick = () => { copyState.step = 2; drawCopy(); };
  $("#go").onclick = async () => {
    $("#go").disabled = true;
    $("#back2").hidden = true;
    try {
      const gift = $("#gift-copy").checked;
      const { job } = await api("/api/clone", { gift, dest: copyState.dest, items: [...copyState.items], name: $("#cname").value, verify: $("#verify").checked });
      startPolling(async () => {
        const j = (await api("/api/jobs")).jobs.find(x => x.id === job);
        if (!j) return;
        const pct = j.total ? 100 * j.done / j.total : 0;
        $("#cprog").innerHTML = `<div class="card" style="margin-top:12px"><div class="row wrap"><b>${{ queued: "Waiting…", running: "Copying…", done: ic("check", "sm") + "Copy complete", failed: "Copy failed", canceled: "Stopped" }[j.state]}</b>
          <span class="spacer"></span><span class="muted small">${fmtBytes(j.done)} of ${fmtBytes(j.total)}${j.speed > 0 ? ` · ${fmtBytes(j.speed)}/s · about ${fmtDuration((j.total - j.done) / j.speed)} left` : ""}</span>
          ${j.state === "running" ? `<button class="btn small" id="stopc">Stop</button>` : ""}${j.state === "failed" || j.state === "canceled" ? `<button class="btn small" id="retryc">Try again</button>` : ""}</div>
          <div class="bar"><div style="width:${pct.toFixed(1)}%"></div></div><div class="small muted">${esc(j.message || "")}</div>
          ${j.error ? `<div class="notice error">${esc(j.error)}</div>` : ""}
          ${j.state === "done" ? `<div class="notice">${gift ? "Your gift is ready. Open Ark.app on the drive to begin the recipient’s setup." : "Done! This floating copy is ready. On another Mac, double-click <b>Ark.app</b> on the drive and land it."}</div>${plan.target.startsWith("/Volumes/") ? `<button class="btn primary" id="ejectc">Eject this drive safely</button>` : ""}` : ""}</div>`;
        const ej = $("#ejectc"); if (ej) ej.onclick = async () => { try { await api("/api/eject", { path: "/Volumes/" + plan.target.split("/")[2] }); stopPolling(); ej.outerHTML = `<div class="notice">Ejected. You can unplug the drive.</div>`; } catch (e) { toast(e.message, 6000); } };
        const s = $("#stopc"); if (s) s.onclick = () => api(`/api/jobs/${job}/cancel`, {});
        const r = $("#retryc"); if (r) r.onclick = () => api(`/api/jobs/${job}/retry`, {});
        if (j.state === "done") stopPolling();
      }, 1000);
    } catch (e) { toast(e.message, 6000); $("#go").disabled = false; }
  };
}

// ---------- Workshop ----------
async function workshop(params) {
  const live = onScreen(); // see render()
  await currentStatus();
  if (!live()) return;
  const id = params.get("p");
  return id ? workshopProject(id) : workshopHome();
}
async function workshopHome() {
  const live = onScreen(); // see render()
  const w = await api("/api/workshop");
  if (!live()) return;
  main.innerHTML = `<h1>Workshop</h1><p class="muted">Change a private copy of Ark, or work on any project, with no internet. The Ark you're using stays as it is.</p>
    ${w.available ? "" : `<div class="notice warn">${esc(w.reason)}</div>`}
    <div class="row wrap" style="margin:12px 0">${w.available ? `<button class="btn primary" id="wnew">${ic("copy", "sm")}Make a copy of Ark</button><button class="btn" id="wfold">${ic("folder", "sm")}Open another folder</button>` : ""}
      <a class="btn" href="#/learn?g=change-ark">${ic("compass", "sm")}How to change Ark</a><a class="btn" href="#/learn?g=local-coding">${ic("terminal", "sm")}Coding with Pi</a></div>
    ${w.projects.length ? `<div class="card list-card">${w.projects.map(x => `<div class="list-row">${ic(x.project.kind === "ark" ? "sailboat" : "folder", "sm")}<div class="grow"><a href="#/workshop?p=${esc(x.project.id)}"><b>${esc(x.project.name)}</b></a><div class="small muted clip">${x.project.missing ? "Not available · " : ""}${x.project.kind === "ark" ? "Copy of Ark" : esc(x.project.path)}</div></div></div>`).join("")}</div>`
      : `<div class="card"><h3 style="margin-top:0">What's included</h3><ul><li><b>Ark's complete source code</b>, free to change and share with no conditions.</li><li><b>Vim</b>, the code editor that comes with macOS, with syntax highlighting.</li><li><b>Pi</b>, a coding agent that runs in Terminal and can use the models installed on this Mac.</li><li><b>Go</b>, so changes to Ark's server can be built offline.</li></ul></div>`}`;
  if (!w.available) return;
  $("#wnew").onclick = async () => {
    let name = "My Ark";
    if (await modal({ title: "Make a copy of Ark", ok: "Create", body: `<label class="fld">Name<input id="wn" value="My Ark"></label>`, onOk: r => { name = $("#wn", r).value; } }) !== true) return;
    toast("Copying Ark…");
    const p = await api("/api/workshop/projects", { name }).catch(e => toast(e.message, 5000));
    if (p?.id) location.hash = `#/workshop?p=${p.id}`;
  };
  $("#wfold").onclick = async () => { const p = await api("/api/workshop/folders", {}).catch(e => toast(e.message, 5000)); if (p?.id) location.hash = `#/workshop?p=${p.id}`; };
}
async function workshopProject(id) {
  const live = onScreen(); // see render()
  const act = (name, body = {}) => api(`/api/workshop/projects/${id}/${name}`, body);
  const [w, first] = await Promise.all([api("/api/workshop"), api(`/api/workshop/projects/${id}`)]);
  if (!live()) return;
  const p = first.project, isArk = p.kind === "ark", usable = w.models.filter(m => m.fits);
  const removeProject = async () => { if (await modal({ title: isArk ? `Delete “${p.name}”?` : `Remove “${p.name}”?`, body: isArk ? "This deletes the copy and its checkpoints. Your Ark isn't affected." : "The folder and its files stay where they are.", ok: isArk ? "Delete" : "Remove", danger: true }) === true) { await act("remove"); location.hash = "#/workshop"; } };
  if (p.missing) {
    main.innerHTML = `<a class="backlink" href="#/workshop">${ic("arrow-left", "sm")}Workshop</a><h1 style="margin-top:8px">${esc(p.name)}</h1><p class="muted small clip">${esc(p.path)}</p>
      <div class="card stack"><p>This project's folder isn't available. If it's on a drive, connect the drive and open this page again.</p><div class="row"><button class="btn danger" id="wrm">${isArk ? "Delete this copy" : "Remove from Workshop"}</button></div></div>`;
    $("#wrm").onclick = removeProject;
    return;
  }
  let base = first.base, shown = "", d = first;
  const best = profileLocal.getItem("ark.piModel") || ["llm-medium", "llm-large", "llm-small"].find(id => usable.some(m => m.id === id)); // the best coders in our tests
  main.innerHTML = `<a class="backlink" href="#/workshop">${ic("arrow-left", "sm")}Workshop</a><h1 style="margin-top:8px">${esc(p.name)}</h1><p class="muted small clip">${esc(p.path)}</p>
    <div class="card stack"><div class="row wrap"><button class="btn" id="wed">${ic("pencil", "sm")}Open in editor</button>${isArk ? `<button class="btn" id="wprev">${ic("eye", "sm")}Preview interface</button><button class="btn" id="wchk">${ic("check", "sm")}Run checks</button><button class="btn" id="wbuild">${ic("wrench", "sm")}Build and run</button>` : ""}<button class="btn" id="wsave">${ic("bookmark", "sm")}Save checkpoint</button><button class="btn" id="wstop" hidden>${ic("stop", "sm")}Stop</button></div>
      <p class="small muted">The editor is Vim, in Terminal. Pick a file and press Return. Press <b>i</b> to type, <b>Esc</b> to stop typing, then <b>:w</b> to save and <b>:q</b> to quit, each followed by Return.</p>
      <div class="ws-pi"><b>${ic("terminal", "sm")}Pi coding agent</b><select id="wmodel" aria-label="Coding model">${w.models.map(m => `<option value="${esc(m.id)}" ${m.id === best ? "selected" : ""} ${m.fits ? "" : "disabled"}>${esc(m.title)}${m.fits ? "" : " (needs more memory)"}</option>`).join("") || `<option value="">No local model installed</option>`}</select>
        <label class="check"><input type="checkbox" id="wnet" ${state.status.offline ? "disabled" : ""}><span>Allow internet</span></label><button class="btn primary" id="wpi" ${!usable.length && state.status.offline ? "disabled" : ""}>Open Pi</button></div>
      <p class="small muted">Pi opens in Terminal and can change files only in this project. It can't reach the internet unless you allow it.${isArk ? " Ark saves a checkpoint first." : ""}${usable.length ? "" : ` <a href="#/manage?cat=ai">Get a model</a>`}</p></div>
    <div id="wtask"></div><div id="wframe"></div>
    <h2>Changes</h2><div class="row"><label class="small muted">Compared with</label><select id="wbase" class="s-lang"></select></div><div id="wchg"></div><div id="wdiff"></div>
    <h2>Checkpoints</h2><div id="wcp"></div>
    <div class="row" style="margin-top:22px"><button class="btn danger" id="wrm">${isArk ? "Delete this copy" : "Remove from Workshop"}</button></div>`;
  const frame = url => { $("#wframe").innerHTML = url ? `<div class="ws-frame" data-resize="bottom" data-resize-key="workshop-preview" data-resize-min="240" data-resize-max="90vh" data-resize-label="Drag to change the height of the preview"><div class="row small"><b>Your version</b><span class="muted clip grow">${esc(url)}</span><button class="btn small" id="wrel">${ic("refresh", "sm")}Reload</button></div><iframe id="wf" title="Your version" src="${esc(url)}"></iframe></div>` : ""; const r = $("#wrel"); if (r) r.onclick = () => { $("#wf").src = url; }; };
  let lastTask = "", lastURL = "";
  function drawTask() {
    const t = d.task, sig = JSON.stringify(t);
    if (sig !== lastTask) {
      lastTask = sig;
      const names = { check: "Checks", build: "Build" };
      $("#wtask").innerHTML = t ? `<div class="card ws-log" data-resize="bottom" data-resize-key="workshop-log" data-resize-min="120" data-resize-max="85vh" data-resize-label="Drag to show more or less of the log"><b>${names[t.kind] || "Task"}: ${t.state === "running" ? "working…" : t.state === "done" ? "finished" : "failed"}</b><pre>${esc(t.log || "")}</pre></div>` : "";
      const pre = $("#wtask pre"); if (pre) pre.scrollTop = pre.scrollHeight;
    }
    const busy = t?.state === "running";
    for (const b of ["#wchk", "#wbuild"]) if ($(b)) $(b).disabled = busy;
    const url = d.run || d.preview || "";
    $("#wstop").hidden = !url;
    if (url !== lastURL) { lastURL = url; frame(url); }
  }
  function drawLists() {
    $("#wbase").innerHTML = d.checkpoints.map(c => `<option value="${c.id}" ${c.id === d.base ? "selected" : ""}>${esc(c.label)} · ${esc(whenText(c.at))}</option>`).join("");
    $("#wchg").innerHTML = d.changes.length ? `<div class="card list-card">${d.changes.map(c => `<div class="list-row"><span class="ws-st ${c.state}">${c.state}</span><button class="linkish grow" style="text-align:left" data-file="${esc(c.path)}">${esc(c.path)}</button></div>`).join("")}</div>` : `<p class="muted">${d.checkpoints.length ? "No changes." : "Save a checkpoint to track changes."}</p>`;
    $("#wcp").innerHTML = d.checkpoints.length ? `<div class="card list-card">${d.checkpoints.map(c => `<div class="list-row"><div class="grow"><b>${esc(c.label)}</b><div class="small muted">${esc(whenText(c.at))} · ${fmtBytes(c.size)}</div></div><button class="btn small" data-restore="${c.id}">Restore</button></div>`).join("")}</div>` : `<p class="muted">None yet.</p>`;
  }
  const refresh = async full => {
    const n = await api(`/api/workshop/projects/${id}${base ? `?base=${base}` : ""}`).catch(() => null); if (!n || !$("#wtask")) return;
    const keep = JSON.stringify([d.changes, d.checkpoints]) === JSON.stringify([n.changes, n.checkpoints]);
    d = n; base = n.base; drawTask(); if (full || !keep) drawLists();
  };
  drawTask(); drawLists();
  startPolling(() => refresh(false), 1500);
  const run = (sel, fn) => { const b = $(sel); if (b) b.onclick = async () => { try { await fn(b); await refresh(true); } catch (e) { toast(e.message, 6000); } }; };
  if (!live()) return;
  run("#wed", () => act("editor"));
  run("#wprev", () => act("preview"));
  run("#wchk", () => act("check"));
  run("#wbuild", () => act("build"));
  run("#wstop", () => act("stop"));
  run("#wpi", async () => {
    const internet = $("#wnet").checked;
    let model = $("#wmodel").value, loadAnyway = false;
    while (live()) {
      const { memory } = await act("pi", { model, internet, loadAnyway });
      if (!memory) {
        profileLocal.setItem("ark.piModel", model);
        return toast("Pi is opening in Terminal");
      }
      const answer = await modal({ title: "Low memory", body: esc(memory.message), ok: "Load anyway", danger: true,
        extra: memory.smaller ? "Use " + memory.smallerTitle : "", extraStyle: "primary" });
      if (!answer || !live()) return;
      loadAnyway = answer === true;
      if (!loadAnyway) $("#wmodel").value = model = memory.smaller;
    }
  });
  if (!live()) return;
  run("#wsave", async () => { let label = ""; if (await modal({ title: "Save checkpoint", ok: "Save", body: `<label class="fld">Name<input id="wl" placeholder="What works now?"></label>`, onOk: r => { label = $("#wl", r).value; } }) === true) await act("checkpoint", { label }); });
  if (!live()) return;
  $("#wbase").onchange = e => { base = e.target.value; $("#wdiff").innerHTML = ""; refresh(true); };
  $("#wrm").onclick = removeProject;
  main.onclick = async e => {
    const f = e.target.closest("[data-file]"), r = e.target.closest("[data-restore]");
    if (f) {
      if (shown === f.dataset.file) { shown = ""; $("#wdiff").innerHTML = ""; return; }
      shown = f.dataset.file;
      const x = await api(`/api/workshop/projects/${id}/diff?` + new URLSearchParams({ base, file: shown }));
      $("#wdiff").innerHTML = `<div class="card ws-diff" data-resize="bottom" data-resize-key="workshop-diff" data-resize-min="120" data-resize-max="85vh" data-resize-label="Drag to show more or less of the changes"><b>${esc(shown)}</b><pre>${x.lines.map(l => `<span class="d${l.op === "+" ? "a" : l.op === "-" ? "r" : ""}">${esc(l.op + " " + l.text)}</span>`).join("\n")}</pre></div>`;
    } else if (r && await modal({ title: "Restore this checkpoint?", body: "The project's files go back to that point. Ark saves the current state first, so you can return to it.", ok: "Restore" }) === true) {
      await act("restore", { checkpoint: r.dataset.restore }); await refresh(true); toast("Restored");
    }
  };
}

// Name the approach before the click, since these links send immediately.
function askOptions(label, options, prompt) {
  return `<div class="row wrap small" style="margin-top:10px">${ic("message", "sm")}${esc(label)}
    ${options.map(([title, request]) => {
      const q = prompt + " " + request;
      return `<a class="chip" title="${esc(q)}" href="#/ask?q=${esc(encodeURIComponent(q))}">${esc(title)}</a>`;
    }).join("")}</div>`;
}

// ---------- About ----------
async function help(params) {
  const live = onScreen(); // see render()
  await currentStatus();
  if (!live()) return;
  const { pages } = await api("/api/help"), id = params.get("p"), p = pages.find(x => x.id === id);
  if (!live()) return;
  const action = (href, label, primary) => href ? `<a class="btn ${primary ? "primary" : ""}" href="${esc(href)}">${esc(label)}</a>` : "";
  if (p) {
    main.innerHTML = `<a class="backlink" href="#/help">${ic("arrow-left", "sm")}Help</a><h1 style="margin-top:8px">${esc(p.title)}</h1><p class="muted">${esc(p.summary)}</p>
      <div class="card stack">${p.text.map(t => `<p>${esc(t)}</p>`).join("")}<div class="row wrap">${action(p.link, p.linkLabel, true)}${action(p.guide, p.guideLabel)}</div></div>
      ${askOptions("Ask about this", arkIdeas.pick("help", 2), `Use the Ark handbook page “${p.title}”.`)}`;
    return;
  }
  main.innerHTML = `<h1>Help</h1><p class="muted">How Ark works and how to use it.</p>
    <input type="search" id="hq" placeholder="Search help…" aria-label="Search help" style="width:100%;margin-bottom:12px">
    <p class="muted" id="help-none" role="status" hidden>No matching help pages.</p>
    <div class="card list-card" id="hl">${pages.map(x => `<div class="list-row" data-find="${esc(`${x.title} ${x.summary} ${x.keywords}`.toLowerCase())}">${ic("help", "sm")}<div class="grow"><a href="#/help?p=${esc(x.id)}"><b>${esc(x.title)}</b></a><div class="small muted">${esc(x.summary)}</div></div></div>`).join("")}</div>`;
  const filter = $("#hq");
  filter.value = params.get("q") || "";
  filter.oninput = () => {
    replaceFilters("help", { q: filter.value });
    const words = filter.value.toLowerCase().trim().split(/\s+/);
    let found = false;
    $$("#hl .list-row").forEach(r => {
      const match = words.every(x => r.dataset.find.includes(x));
      r.style.display = match ? "" : "none";
      found ||= match;
    });
    $("#hl").hidden = !found;
    $("#help-none").hidden = found;
  };
  if (filter.value) filter.oninput();
}

function settingsHTML() {
  return `<h2>Appearance</h2><div class="theme-sw">${themeSwitch()}</div>
    ${unitSettings()}
    <h2>Translation</h2><div class="card stack" id="translationset"><span class="muted">Loading…</span></div>
    <h2 id="speech">Reading aloud and dictation</h2><div class="card" id="speechset"><span class="muted">Loading…</span></div>`;
}
function settings() {
  main.innerHTML = `<h1>Settings</h1>
    <h2>Toolbar</h2>
    <div class="card stack">
      <label class="check"><input type="checkbox" id="show-address" ${toolbar.showsAddress ? "checked" : ""}>Show the Ark address in the search bar with a bookmark star</label>
      <div class="small muted">Paste an address like <a href="ark://help">ark://help</a> into search and press Return to open it. <a href="#/help?p=addresses">Learn about Ark addresses</a></div>
      <div><button class="btn small" id="settings-customize">${ic("sliders","sm")}Customize toolbar…</button></div>
    </div>
    ${settingsHTML()}
    <h2>Prepare as gift</h2>
    <section class="card stack">
      <p>Give someone this Ark with its downloaded content and a fresh profile. Use <a href="#/manage">Get Content</a> to choose what’s installed, or <a href="#/copy">Copy to Drive</a> to keep your own Ark.</p>
      <div><button class="btn danger" id="prepare-gift">Prepare as gift…</button></div>
    </section>`;
  $("#prepare-gift").onclick = prepareGift;
  $("#show-address").onchange = e => toolbar.showAddress(e.target.checked);
  $("#settings-customize").onclick = () => toolbar.customize();
  arkTranslate.drawSettings($("#translationset"));
  drawSpeechSettings();
}

async function about() {
  const live = onScreen(); // see render()
  await currentStatus();
  if (!live()) return;
  await loadCatalog().catch(() => {});
  if (!live()) return;
  const s = state.status;
  const inst = (state.catalog?.items || []).filter(i => i.installed);
  main.innerHTML = `<h1>About Ark</h1>
    <p>Ark is an offline library: a copy of the most useful parts of the internet that runs from a drive with no connection.</p>
    <p>Ark's own code is free to use, change, sell and share with no conditions, under the BSD Zero Clause License. Its source is included, and you can <a href="#/workshop">change it in the Workshop</a>.</p>
    ${settingsHTML()}<h2>This Ark</h2>
    <div class="card"><table class="simple">
      <tr><th>Version</th><td>${esc(s.version)}</td></tr>
      <tr><th>Mode</th><td>${s.mode?.state === "floating" ? "Floating" : "Landed"}</td></tr>
      <tr><th>Library</th><td>${esc(s.name)} — <code>${esc(s.root)}</code></td></tr>
      <tr><th>This computer</th><td>${esc(s.platform)} · ${s.ramGB} GB memory</td></tr>
      <tr><th>Content</th><td>${s.installedCount} items · ${fmtBytes(s.installedBytes)}</td></tr>
      <tr><th>Search engine</th><td>${s.kiwix.running ? `Running (${s.kiwix.books} archives)` : "Not running"}</td></tr>
      <tr><th>Answer model</th><td>${s.llm.running ? "Running " + esc(s.llm.model) : ((s.llm.models || []).length ? "Loads into memory when needed" : "No model installed")}</td></tr>
      <tr><th>Voices and dictation</th><td>${(s.speech?.voices || []).filter(v => v.model !== "system").length ? "Ark's voices" : "This Mac's voices"}${(s.speech?.recognizers || []).length ? " · dictation" : " · no dictation model"}</td></tr>
    </table></div>
    <h2>Sources & licenses</h2><p class="muted small">All content is public domain or freely licensed. Wikipedia and Stack Exchange are CC BY-SA; map data © OpenStreetMap contributors (ODbL).</p>
    <div class="card"><table class="simple"><tr><th>Item</th><th>License</th><th>Version</th></tr>
      ${inst.map(i => `<tr><td>${esc(i.title)}</td><td>${esc(i.license || "")}</td><td>${esc(i.installedVersion || "")}</td></tr>`).join("") || `<tr><td colspan=3 class="muted">Nothing installed yet.</td></tr>`}</table></div>
    <h2>Built on</h2><p class="muted small"><a href="https://kiwix.org" target="_blank">Kiwix</a> (archives and search), <a href="https://github.com/ggml-org/llama.cpp" target="_blank">llama.cpp</a> (local model runtime), <a href="https://github.com/k2-fsa/sherpa-onnx" target="_blank">sherpa-onnx</a> (voices and dictation),
      Project Gutenberg, Wikipedia, OpenStreetMap, Stack Exchange, and many public-domain government publications.</p>`;
  arkTranslate.drawSettings($("#translationset"));
  drawSpeechSettings();
}

function speedLabel(rate) { return rate.toFixed(2).replace(/0$/, "") + "×"; }
function readingFields(sp) {
  const { voice, rate } = arkSpeech.preferences(sp);
  const langName = tag => { try { return new Intl.DisplayNames([navigator.language || "en"], { type: "language" }).of(tag); } catch { return tag; } };
  const groups = [];
  for (const v of sp.voices) { let g = groups.find(x => x.name === v.group); if (!g) groups.push(g = { name: v.group, voices: [] }); g.voices.push(v); }
  for (const g of groups) if (g.voices[0]?.model === "system") g.voices.sort((a, b) => !a.lang - !b.lang || langName(a.lang || "").localeCompare(langName(b.lang || "")) || a.name.localeCompare(b.name));
  const opt = v => `<option value="${esc(v.id)}" ${v.id === voice ? "selected" : ""}>${esc(v.name)}${v.lang ? " — " + esc(langName(v.lang)) : ""}</option>`;
  return `<p class="small muted">Voice and speed apply to this profile the next time reading starts.</p>
    <label class="fld">Voice for reading aloud<select id="sp-voice">${groups.map(g => `<optgroup label="${esc(g.name)}">${g.voices.map(opt).join("")}</optgroup>`).join("")}</select></label>
    <label class="fld"><span>Speed: <b id="sp-rate-v">${speedLabel(rate)}</b></span><input type="range" id="sp-rate" min="0.5" max="2" step="0.05" value="${rate}"></label>
    <div class="row"><button class="btn small" id="sp-try">${ic("volume", "sm")}Listen to this voice</button></div>`;
}
function wireReadingFields(dialog) {
  const preview = $("#sp-try");
  const stopPreview = () => { if (preview.classList.contains("on")) arkSpeech.stop(); };
  if (dialog) dialog.then(stopPreview);
  $("#sp-voice").onchange = $("#sp-rate").onchange = () => {
    stopPreview();
    if (!dialog) saveReadingFields();
  };
  $("#sp-rate").oninput = e => { $("#sp-rate-v").textContent = speedLabel(+e.target.value); };
  preview.onclick = e => {
    const b = e.currentTarget;
    if (b.classList.contains("on")) return arkSpeech.stop();
    arkSpeech.read([{ text: "Hello. This is how Ark sounds when it reads to you. Boil water for at least one minute before drinking it." }],
      { voice: $("#sp-voice").value, rate: +$("#sp-rate").value, onState: (on, waiting) => paintSpeechButton(b, on, waiting, "Listen to this voice", "sm") });
  };
}
function saveReadingFields() {
  profileLocal.setItem("ark.voice", $("#sp-voice").value);
  profileLocal.setItem("ark.speechRate", $("#sp-rate").value);
}
function readingSettings() {
  const done = modal({ title: "Read aloud", body: `<div id="speechset">${readingFields(state.status.speech)}</div>`,
    ok: "Save", onOk: saveReadingFields });
  wireReadingFields(done);
  $("#sp-voice").focus();
}

async function drawSpeechSettings() {
  const box = $("#speechset");
  if (!box) return;
  const sp = await api("/api/speech").catch(() => null);
  if (!box.isConnected) return;
  if (!sp) { box.textContent = "Couldn’t load speech settings."; return; }
  const hasArkVoices = sp.voices.some(v => v.model !== "system");
  box.innerHTML = `${!sp.runtime ? `<div class="notice warn">This copy of Ark doesn't include its speech programs, so only this Mac's own voices can read aloud, and dictation is unavailable.</div>` : ""}
    ${readingFields(sp)}
    <label class="fld">Dictation${sp.recognizers.length ? `<select id="sp-stt">${sp.recognizers.map(r => `<option value="${esc(r.id)}" ${r.id === sp.dictation ? "selected" : ""}>${esc(r.title)}</option>`).join("")}</select>` : `<span class="muted small">No dictation model is installed.</span>`}</label>
    ${sp.recognizers.length && !arkSpeech.canRecord() ? `<p class="muted small">Dictation needs microphone access. Try opening Ark in the Mac app.</p>` : ""}
    ${(!hasArkVoices || !sp.recognizers.length) && sp.runtime ? `<p class="muted small"><a href="#/manage?cat=speech">Add ${!hasArkVoices ? "natural voices" : ""}${!hasArkVoices && !sp.recognizers.length ? " and " : ""}${!sp.recognizers.length ? "a dictation model" : ""}</a> — they run entirely on this Mac.</p>` : ""}
    <p class="muted small">Look for ${ic("volume", "xs")} on articles and answers to hear them, and ${ic("mic", "xs")} in the question box to speak instead of typing. While reading, Space pauses and Escape stops.</p>`;
  wireReadingFields();
  if ($("#sp-stt")) $("#sp-stt").onchange = async e => {
    try { await api("/api/speech/settings", { dictation: e.target.value }); statusAt = 0; }
    catch (err) { toast(err.message, 5000); }
  };
}

// ---------- Calculator ----------
function calculators(params) {
  calculatorView.open(params);
}

// ---------- Learn ----------
function checked(key) { return profileLocal.getItem("ark.learn." + key) === "1"; }
async function learn(params) {
  const live = onScreen(); // see render()
  await currentStatus();
  if (!live()) return;
  const { guides, parts } = await api("/api/guides");
  if (!live()) return;
  const id = params.get("g"), topic = params.get("topic");
  if (id) {
    guideView(guides.find(g => g.id === id) || guides[0], parts);
    const at = $$(".stage")[+params.get("s")];
    if (params.has("s") && at) at.scrollIntoView();
    return;
  }
  if (topic) return topicView(topic, guides);
  main.innerHTML = `<h1 class="hero" aria-label="Learn">${$("#landscape").innerHTML}</h1>
    <p class="muted">Choose a guided path or enter a topic to get a reading list from your library.</p>
    ${searchForm({ placeholder: "e.g. " + arkIdeas.pick("topics", 4).join(", "), learn: true })}
    <a class="card tile" href="#/calculators"><span class="ttl">${ic("calculator")}<span><b>Calculator</b> · Math with units, variables and saved calculations</span></span></a>
    <h2>Guided paths</h2><div class="grid">${guides.map(g => {
      const steps = g.stages.flatMap((st, i) => st.do.map((_, j) => `${g.id}.${i}.${j}`)), done = steps.filter(checked).length;
      return `<a class="card tile" href="#/learn?g=${g.id}"><div class="t-icon">${ic(g.icon)}</div><h3>${esc(g.title)}</h3><div class="muted small">${esc(g.summary)}</div>
        <div class="meta" style="margin-top:8px"><span class="pill ${g.have === g.total ? "ok" : ""}">${g.have} of ${g.total} sources here</span>${done ? ` <span class="pill ok">${done} of ${steps.length} exercises done</span>` : ""}</div></a>`; }).join("")}</div>`;
  // Building the full reading list searches every collection. Preview just the index.
  attachSearch($("#lf"), q => ({ q, type: ["guide", "article", "pdf"], lang: preferredLang() }));
  $("#lq").focus();
}
function guideView(g, hasParts) {
  const planning = g.planner;
  const relatedTools = arkCalculators.starters.filter(t => t.guide === g.id);
  const hasAI = (state.status.llm?.models || []).length && !state.status.llm?.unsupported;
  const lessons = hasAI && arkIdeas.pick("lesson", g.stages.length * 2, "lesson." + g.id);
  main.innerHTML = `<a class="backlink" href="#/learn">${ic("arrow-left", "sm")}All paths</a><h1 class="ttl" style="margin-top:8px">${ic(g.icon, "lg")}${esc(g.title)}</h1><p class="muted">${esc(g.summary)} ${esc(g.time)}</p>
    <div class="notice warn"><b>Safety first</b><ul style="margin:6px 0 0;padding-left:1.2rem">${g.safety.map(x => `<li>${esc(x)}</li>`).join("")}</ul></div>
    ${relatedTools.length ? `<div class="row wrap notice"><a href="#/calculators"><b>Calculator</b></a>${relatedTools.map(t => `<a href="#/calculators?starter=${esc(t.id)}">${esc(t.title)}</a>`).join("")}</div>` : ""}
    ${g.id === "shelter" && hasParts ? `<p><a class="btn" href="#/parts">${ic("nut", "sm")}Identify parts &amp; compare repair materials</a></p>` : ""}
    ${planning ? `<div id="planner"></div>` : ""}${g.scratchpad ? scratchpadHTML() : ""}
    ${g.stages.map((st, i) => `<div class="card stage"><h2 style="margin:0"><span class="stage-num">${i + 1}</span>${esc(st.title)}</h2><p class="muted" style="margin-top:6px">${esc(st.goal)}</p>
      <h4>Understand</h4><ul>${st.learn.map(x => `<li>${esc(x)}</li>`).join("")}</ul>
      <h4>Read</h4>${st.read.map(r => `<div class="res split"><div>${r.available ? `<a href="${esc(r.link)}"><b>${esc(r.title)}</b></a>` : `<b class="muted">${esc(r.title)}</b>`}<div class="small muted">${esc(r.why)}</div></div>
        ${r.available ? "" : r.item ? `<span class="pill offline-only">Not in this library</span><button class="btn small" data-get="${esc(r.item)}" title="${esc(r.itemTitle || "")}">Get · ${fmtBytes(r.size)}</button>` : `<span class="pill">Not in this library</span>`}</div>`).join("")}
      <h4>Try it</h4>${st.do.map((x, j) => { const k = `${g.id}.${i}.${j}`; return `<label class="check"><input type="checkbox" data-step="${k}" ${checked(k) ? "checked" : ""}><span>${esc(x)}</span></label>`; }).join("")}
      <div class="ready"><b>You're ready to move on when:</b> ${esc(st.ready)}</div>
      ${hasAI ? askOptions("Ask for a lesson", lessons.slice(2 * i, 2 * i + 2), `Teach me “${st.title}” from “${g.title}” using my offline library. The learning goal is “${st.goal}”`) : ""}</div>`).join("")}`;
  guidePrintActions(g);
  if (planning) plannerView().catch(documentError);
  if (g.scratchpad) scratchpadInit();
  main.onchange = e => { const k = e.target.dataset.step; if (k) profileLocal.setItem("ark.learn." + k, e.target.checked ? "1" : "0"); };
  main.onclick = async e => {
    const id = e.target.dataset.get; if (!id) return;
    try { await api("/api/install", { ids: [id] }); e.target.outerHTML = `<a class="btn small" href="#/manage">Downloading…</a>`; } catch (err) { toast(err.message, 5000); }
  };
}
// ---------- Code scratchpad ----------
function scratchpadHTML() {
  return `<div class="card stage"><h2 class="ttl" style="margin:0">${ic("terminal")}Try code right here</h2><p class="muted" style="margin-top:6px">This runs JavaScript in a sealed sandbox, with nothing to install. Use <code>print()</code> to show results.</p>
    <textarea id="code" rows="7" spellcheck="false">${esc(arkIdeas.pick("code")[0])}</textarea>
    <div class="row wrap" style="margin:8px 0"><button class="btn primary small" id="runcode">Run</button>
      <button class="btn small" id="nextcode">Next example</button><button class="btn small" id="sumcode">Sum for exercise 1</button></div><pre class="code-out" id="codeout">Output appears here.</pre><iframe id="codebox" sandbox="allow-scripts" hidden></iframe></div>`;
}
function scratchpadInit() {
  const out = $("#codeout"), box = $("#codebox"); let timer;
  const editor = $("#code");
  let example = editor.value;
  async function switchExample(sum) {
    if (editor.value !== example && !await modal({ title: "Replace your code?", body: "Your edits to this example will be lost.", cancel: "Cancel", ok: "Replace" })) return;
    clearTimeout(timer);
    box.removeAttribute("srcdoc");
    const next = sum ? arkIdeas.firstProgram : arkIdeas.pick("code")[0];
    example = !sum && next === example ? arkIdeas.pick("code")[0] : next;
    editor.value = example;
    out.textContent = "Output appears here.";
  }
  $("#nextcode").onclick = () => switchExample(false);
  $("#sumcode").onclick = () => switchExample(true);
  window.onmessage = e => { if (e.source !== box.contentWindow) return; const d = e.data || {}; if (d.line !== undefined) out.textContent += d.line + "\n"; if (d.done) clearTimeout(timer); };
  $("#runcode").onclick = () => {
    clearTimeout(timer); out.textContent = "";
    const code = JSON.stringify(editor.value).replace(/</g, "\\u003c");
    box.srcdoc = `<script>const send=m=>parent.postMessage(m,"*");const print=(...a)=>send({line:a.map(x=>typeof x==="object"?JSON.stringify(x):String(x)).join(" ")});console.log=print;try{(0,eval)(${code});}catch(e){print("Error: "+e.message)}send({done:true})<\/script>`;
    timer = setTimeout(() => { box.removeAttribute("srcdoc"); box.src = "about:blank"; out.textContent += "Stopped: the program ran too long.\n"; }, 4000);
  };
}

// ---------- Seasonal planner ----------
const planDefaults = { climate: "frost", zone: "6", lastFrost: "04-20", firstFrost: "10-20", south: false, rainStart: 0, rainMonths: 0, space: "bed", water: "limited", sun: "full", protection: "none", indoors: true, seeds: "any", have: [], goal: "quick" };
const shortDate = iso => new Date(iso + "T12:00:00").toLocaleDateString(undefined, { month: "short", day: "numeric" });
const localToday = () => { const d = new Date(); return new Date(d - d.getTimezoneOffset() * 60000).toISOString().slice(0, 10); };
async function plannerView() {
  const box = $("#planner"), data = await api("/api/planner");
  const plans = await planFiles(".planting.json");
  const wanted = parseHash().params.get("plan");
  let plan = wanted ? await loadPlan(wanted) : null;
  const p = { ...planDefaults, ...plan?.data, today: localToday() };
  if (!Array.isArray(p.have)) throw Error("Invalid seed list in planting plan.");
  const save = async copy => {
    const saved = await savePlan(copy ? null : plan,{ ...p,today:undefined },"My garden",".planting.json");
    if (!saved?.id) return;
    plan = saved;
    if (!plans.some(f => f.id === plan.id)) plans.push({ id:plan.id,path:plan.path });
    history.replaceState(null,"","#/learn?g=agriculture&plan=" + encodeURIComponent(plan.id));
    form();
  };
  const sel = (key, label, opts) => `<label>${label}<select data-p="${key}">${opts.map(([v, t]) => `<option value="${esc(v)}" ${String(p[key]) === String(v) ? "selected" : ""}>${esc(t)}</option>`).join("")}</select></label>`;
  const months = ["January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"];
  const form = () => {
    box.innerHTML = `<div class="card stage"><h2 class="ttl" style="margin:0">${ic("calendar")}Plan for your place and season</h2>
      <p class="muted" style="margin-top:6px">Tell Ark where you are and what you have. Everything stays on this computer.</p>
      <div class="row wrap"><select id="garden-plan" aria-label="Planting plan"><option value="">New planting plan</option>${plans.map(f => `<option value="${esc(f.id)}" ${plan?.id === f.id ? "selected" : ""}>${esc(f.path)}</option>`).join("")}</select>
        <button class="btn small" id="save-garden">Save plan</button>${plan ? '<button class="btn small" id="copy-garden">Save a copy…</button>' : ""}</div>
      <div class="plan-form">
        <label>Date<input type="date" data-p="today" value="${esc(p.today)}"></label>
        ${sel("climate", "Climate", [["frost", "Has frost"], ["frost-free", "Frost-free or tropical"]])}
        ${p.climate === "frost" ? `${sel("zone", "Quick estimate", [["", "I'll enter my own dates"], ...data.zones.map(z => [z.id, z.label])])}${sel("south", "Hemisphere", [["false", "Northern"], ["true", "Southern"]])}
          <label>Last spring frost (MM-DD)<input type="text" data-p="lastFrost" value="${esc(p.lastFrost)}" pattern="[0-9]{2}-[0-9]{2}"></label><label>First fall frost (MM-DD)<input type="text" data-p="firstFrost" value="${esc(p.firstFrost)}" pattern="[0-9]{2}-[0-9]{2}"></label>`
        : `${sel("south", "Hemisphere", [["false", "Northern"], ["true", "Southern"]])}${sel("rainStart", "Rainy season starts", [["0", "Not relevant"], ...months.map((m, i) => [i + 1, m])])}${sel("rainMonths", "Rainy season length", [["0", "Not sure"], ...[2, 3, 4, 5, 6, 8].map(n => [n, n + " months"])])}`}
        ${sel("space", "Growing space", [["containers", "Containers or balcony"], ["bed", "A bed or small yard"], ["plot", "A large plot"]])}
        ${sel("water", "Water", [["plenty", "Plenty"], ["limited", "Limited"], ["rain", "Rain only"]])}
        ${sel("sun", "Sun", [["full", "6+ hours"], ["part", "Under 6 hours"]])}
        ${sel("protection", "Frost protection", [["none", "None"], ["cover", "Row cover or sheets"], ["frame", "Cold frame"], ["greenhouse", "Unheated greenhouse"]])}
        ${sel("indoors", "Can start seedlings indoors", [["true", "Yes"], ["false", "No"]])}
        ${sel("seeds", "Seeds", [["any", "I can get any seed"], ["grocery", "Only what's in the pantry or store"], ["have", "Only specific seeds I have"]])}
        ${sel("goal", "Priority", [["quick", "Food as soon as possible"], ["calories", "The most calories"], ["nutrition", "Vitamins and protein"], ["storage", "Food that keeps"]])}
      </div>
      ${p.seeds === "have" ? `<h4>Seeds you have</h4><div class="seed-pick">${data.crops.map(c => `<label><input type="checkbox" data-have="${c.id}" ${p.have.includes(c.id) ? "checked" : ""}>${esc(c.name)}</label>`).join("")}</div>` : ""}
      ${p.climate === "frost" ? `<p class="small muted">Zone dates are rough: zones measure winter cold, and local frost dates can differ by weeks. Use dates from neighbors, a local grower or your own records when you can.</p>` : ""}
      <div id="planout"></div></div>`;
    $("#save-garden",box).onclick = () => save(false).catch(documentError);
    if (plan) $("#copy-garden",box).onclick = () => save(true).catch(documentError);
    $("#garden-plan",box).onchange = e => { location.hash = "#/learn?g=agriculture&plan=" + encodeURIComponent(e.target.value); };
    run();
  };
  const crop = (s, line) => `<div class="crop"><b>${esc(s.name)}</b><div class="small">${esc(s.how)} ${line}</div><div class="small muted">${esc(s.why)}</div>${s.grocery ? `<div class="small muted">Source: ${esc(s.grocery)}</div>` : ""}</div>`;
  const run = async () => {

    const out = $("#planout");
    try {
      const r = await api("/api/planner", { ...p, south: String(p.south) === "true", indoors: String(p.indoors) === "true", rainStart: +p.rainStart, rainMonths: +p.rainMonths });
      const section = (title, icon, list, line) => list.length ? `<h4 class="ttl">${ic(icon, "sm")}${title}</h4><div class="plan-grid">${list.slice(0, 9).map(s => crop(s, line(s))).join("")}</div>${list.length > 9 ? `<p class="small muted">Also suitable: ${esc(list.slice(9).map(s => s.name).join(", "))}.</p>` : ""}` : "";
      out.innerHTML = `<div class="ready" style="margin-top:14px"><b>${esc(r.phase)}</b> ${esc(r.detail)}${r.seasonDays ? ` Your frost-free season is about ${r.seasonDays} days.` : ""}</div>
        ${section("Plant now", "sprout", r.now, s => `by ${shortDate(s.until)} · food around ${shortDate(s.ready)}`)}
        ${section("Start indoors now", "sun", r.start, s => `by ${shortDate(s.until)} · food around ${shortDate(s.ready)}`)}
        ${section("Coming up", "calendar", r.soon, s => `from ${shortDate(s.from)}`)}
        <h4>Do now</h4><ul>${r.tasks.map(x => `<li>${esc(x)}</li>`).join("")}</ul>
        ${r.strategy.length ? `<h4>For your situation</h4><ul>${r.strategy.map(x => `<li>${esc(x)}</li>`).join("")}</ul>` : ""}
        <h4>The year ahead</h4><div class="months">${r.months.map(m => `<div class="month"><b>${esc(m.label)}</b><div class="muted">${m.crops.length ? esc(m.crops.join(", ")) : "Rest and prepare"}</div></div>`).join("")}</div>
        <p class="small muted">Dates are estimates. Soil, weather and variety matter, so check seed packets and watch the forecast.</p>`;
    } catch (e) { out.innerHTML = `<div class="notice warn">${esc(e.message)}</div>`; }
  };
  box.onchange = e => {
    const t = e.target;
    if (t.dataset.have) { p.have = t.checked ? [...p.have, t.dataset.have] : p.have.filter(x => x !== t.dataset.have); return run(); }
    const k = t.dataset.p; if (!k) return;
    p[k] = t.value;
    const zone = data.zones.find(z => z.id === p.zone);
    const flip = md => { const [m, d] = md.split("-").map(Number); return `${String((m + 5) % 12 + 1).padStart(2, "0")}-${String(Math.min(d, 28)).padStart(2, "0")}`; };
    if ((k === "zone" || k === "south") && zone) { const south = String(p.south) === "true"; p.lastFrost = south ? flip(zone.lastFrost) : zone.lastFrost; p.firstFrost = south ? flip(zone.firstFrost) : zone.firstFrost; }
    if (k === "lastFrost" || k === "firstFrost") p.zone = "";
    ["climate", "zone", "south", "seeds"].includes(k) ? form() : run();
  };
  form();
}

async function topicView(topic, guides) {
  const live = onScreen(); // see render()
  main.innerHTML = `<a class="backlink" href="#/learn">${ic("arrow-left", "sm")}Learn</a><h1 style="margin-top:8px">Learning: ${esc(topic)}</h1><p class="muted">Building a reading list from your library…</p>`;
  const r = await api("/api/learn?topic=" + encodeURIComponent(topic));
  if (!live()) return;
  const words = topic.toLowerCase().split(/\s+/);
  const match = guides.filter(g => words.some(w => w.length > 3 && (g.title + " " + g.summary).toLowerCase().includes(w)));
  const hasAI = (state.status.llm?.models || []).length && !state.status.llm?.unsupported;
  main.innerHTML = `<a class="backlink" href="#/learn">${ic("arrow-left", "sm")}Learn</a><h1 style="margin-top:8px">Learning: ${esc(topic)}</h1>
    ${match.map(g => `<div class="notice notice-row"><span>There's a full guided path for this: <b>${esc(g.title)}</b></span><a class="btn small primary" href="#/learn?g=${g.id}">Open it</a></div>`).join("")}
    ${hasAI ? askOptions("Ask for a study plan", arkIdeas.pick("plan", 2), `Make a study plan for “${topic}” using my offline library. Include a first reading and a practice exercise.`) : ""}
    ${r.sections.length ? r.sections.map((sec, i) => `<div class="card stage"><h2 style="margin:0"><span class="stage-num">${i + 1}</span>${esc(sec.title)}</h2><p class="muted" style="margin-top:6px">${esc(sec.why)}</p>
      ${sec.items.map(x => `<div class="res"><div><a href="${esc(x.link)}"><b>${esc(x.title)}</b></a><div class="small muted">${esc(x.source)}</div></div></div>`).join("")}</div>`).join("") : `<div class="notice">Nothing in this library matches yet. Try a broader word, or add sources under <a href="#/manage" data-content-label>${esc(contentLabel())}</a>.</div>`}`;
}

// ---------- Care & Updates ----------
const careState = { updates: null, picked: new Set(), warning: "" };
async function care() {
  const live = onScreen(); // see render()
  await currentStatus();
  if (!live()) return;
  const [u, h] = await Promise.all([api("/api/updates"), api("/api/health")]);
  if (!live()) return;
  careState.updates = u; careState.health = h;
  careState.picked = new Set(u.items.map(i => i.id));
  main.innerHTML = `<h1>Care &amp; Updates</h1><p class="muted">Keep this Ark current and confirm its files are intact.</p>
    <div id="cjobs"></div><h2>Updates</h2><div id="cupd"></div><h2>Library health</h2><div id="chealth"></div><h2>Search index</h2><div id="cindex"></div><div id="cpassages" style="margin-top:12px"></div>`;
  drawUpdates(); drawHealth(); drawCareJobs(); drawSearchIndex(); drawPassageIndex();
  let tick = 0;
  startPolling(() => { drawCareJobs(); if (++tick % 3 === 0) { drawSearchIndex(); drawPassageIndex(); } }, 1000);
}
async function drawSearchIndex() {
  const box = $("#cindex"); if (!box) return;
  const { index: x, deep } = await api("/api/find/status").catch(() => ({ index: null }));
  if (!x || !$("#cindex")) return;
  const line = x.building ? `${x.stage === "Streets" ? "Adding street names" : x.stage === "Headings" ? "Adding section headings" : "Indexing names"} in ${esc(x.building)} (${Math.round(x.progress * 100)}%)` : x.paused ? esc(x.paused) : x.ready >= x.archives ? "Up to date" : "Waiting to continue";
  const html = `<div class="card stack"><div class="row split"><div><b>${x.ready} of ${x.archives} collections ready</b>
    <div class="small muted">${x.docs.toLocaleString()} names in ${fmtBytes(x.bytes)} · ${x.deep} with headings or streets · ${line}</div>${(x.failed || []).length ? `<div class="small" style="color:var(--danger)">Couldn't index: ${x.failed.map(esc).join(", ")}</div>` : ""}</div><div class="row wrap"><a class="btn small" href="#/storage?m=index">Size by source</a><button class="btn small" id="ix-rebuild">Rebuild</button></div></div>
    <label class="check"><input type="checkbox" id="ix-deep" ${deep ? "checked" : ""}><span>Include section headings and street names. This reads whole archives once, when no downloads are running, and adds a little to the index.</span></label></div>`;
  if (box.dataset.h === html) return;
  box.dataset.h = html; box.innerHTML = html;
  $("#ix-deep").onchange = e => api("/api/find/settings", { deep: e.target.checked }).then(drawSearchIndex);
  $("#ix-rebuild").onclick = async () => { await api("/api/find/rebuild", {}); toast("Rebuilding the search index"); drawSearchIndex(); };
}
// The passage index lets the assistant find paragraphs by meaning. Eligible collections are included unless unchecked here.
const passageView = { sort: "area", flip: false };
try { Object.assign(passageView, JSON.parse(profileLocal.getItem("ark.passageSort") || "{}")); } catch {}
async function drawPassageIndex() {
  const box = $("#cpassages"); if (!box) return;
  const p = await api("/api/passages").catch(() => null);
  if (!p || !$("#cpassages")) return;
  const x = p.status, items = p.items || [];
  let html;
  if (!p.models) {
    html = `<div class="card stack"><div class="row split"><div><b>Passage index</b>
      <div class="small muted">Add Passage finder to index articles, books and PDF manuals so the assistant can find paragraphs by meaning as well as by keyword.</div></div><a class="btn small" href="#/manage?cat=ai">Add it</a></div></div>`;
  } else {
    const speed = x.rate || x.speed, perPassage = 112;
    const time = n => speed && n > 0 ? "about " + fmtDuration(n / speed) : "";
    const v = passageView, done = i => i.ready >= i.books, todo = i => Math.max(0, i.estimate - i.passages);
    const area = i => i.area || "";
    // What a column sorts by. Time follows the passages still to read; status puts finished first, then chosen.
    const key = { title: i => i.title.toLowerCase(), area: i => area(i).toLowerCase() + " " + i.title.toLowerCase(), size: i => i.size, passages: i => i.estimate || i.passages,
      time: i => done(i) ? 0 : todo(i) || (i.estimate ? 0 : Infinity), index: i => done(i) ? i.bytes : (i.estimate || i.passages) * perPassage, status: i => (done(i) ? 3 : i.building || i.fetching ? 2 : i.selected ? 1 : 0) };
    const text = v.sort === "title" || v.sort === "area", k = key[v.sort] || key.area;
    const sorted = [...items].sort((x, y) => (text ? (k(x) < k(y) ? -1 : k(x) > k(y) ? 1 : 0) : k(y) - k(x)) * (v.flip ? -1 : 1) || x.title.localeCompare(y.title));
    let left = 0, unknown = 0, pending = 0;
    for (const i of items) if (i.selected && !done(i)) { pending++; left += todo(i); if (!i.estimate) unknown++; }
    const head = (id, label, cls = "") => `<th class="${cls}"><button data-px-sort="${id}" ${v.sort === id ? `aria-sort="${(id === "title" || id === "area") !== v.flip ? "ascending" : "descending"}" class="on"` : ""}>${label}${v.sort === id ? `<span class="sort-dir ${(id === "title" || id === "area") !== v.flip ? "up" : ""}">${ic("chevron", "xs")}</span>` : ""}</button></th>`;
    const rows = sorted.map(i => {
      const d = done(i), t = todo(i);
      const status = d ? `<span class="pill ok">Ready</span>` : !i.selected ? `<span class="muted">Excluded</span>` : i.noSpace ? `<span class="pill warn" title="This index needs about ${fmtBytes(i.needs)} free; the drive has ${fmtBytes(p.free)} to spare">Not enough space</span>` : i.fetching ? `<span class="pill">Downloading</span>` : `<span class="pill">${p.paused ? "Paused" : i.building && !x.waiting ? "Reading now" : "Waiting its turn"}</span>`;
      const count = d ? i.passages.toLocaleString() : i.passages ? (i.estimate > i.passages ? `${i.passages.toLocaleString()} of about ${i.estimate.toLocaleString()}` : `${i.passages.toLocaleString()} so far`) : i.estimate ? "about " + i.estimate.toLocaleString() : `<span class="muted">${p.paused ? "—" : "measuring…"}</span>`;
      return `<tr><td><label class="check"><input type="checkbox" data-px="${esc(i.id)}" ${i.selected ? "checked" : ""} aria-label="Index ${esc(i.title)}"><span><b>${esc(i.title)}</b>${i.books > 1 ? ` <span class="muted small">${i.books} archives</span>` : ""}</span></label></td>
        <td class="muted">${esc(area(i))}</td><td class="num">${fmtBytes(i.size)}</td><td class="num">${count}</td>
        <td class="num">${d ? `<span class="muted">—</span>` : time(t) ? `${time(t)}${i.passages ? " left" : ""}` : `<span class="muted">${i.estimate && !t ? "nearly done" : "—"}</span>`}</td>
        <td class="num">${d ? fmtBytes(i.bytes) : i.estimate ? "about " + fmtBytes(Math.max(i.estimate, i.passages) * perPassage) : `<span class="muted">—</span>`}</td>
        <td>${status}</td><td class="num">${!i.selected && i.passages ? `<button class="btn small" data-px-remove="${esc(i.id)}">Remove</button>` : ""}</td></tr>`;
    }).join("");
    const ready = items.filter(done).length;
    const pace = speed ? `This Mac reads about ${Math.round(speed).toLocaleString()} passages a second.` : "";
    const room = `${fmtBytes(p.free)} free for indexes.`;
    const plan = p.action === "start" ? "Ready to start indexing." : p.paused ? "Indexing is paused." : !pending ? "" : !left ? `${pending} remaining.` : `${unknown ? "At least" : "About"} ${left.toLocaleString()} passages to go${time(left) ? `, ${time(left)}` : ""}, ${fmtBytes(left * perPassage)}.`;
    html = `<div class="card stack"><div class="row split"><div><b>Passage index: ${ready} of ${items.length} collections ready</b>
      <div class="small muted">${x.passages.toLocaleString()} passages in ${fmtBytes(x.bytes)}. ${pace} ${plan} ${room}</div>
      <div class="small muted">Once enabled, Ark automatically indexes existing and new collections so the assistant can find passages by meaning. It uses this Mac’s graphics processor and pauses during downloads and assistant replies. Uncheck a collection to skip it. Keyword search and any passages already indexed stay available.</div>
      ${p.floating ? `<div class="notice small" style="margin-top:8px">Indexing can write to this external drive for hours and wear down flash storage. You can <a href="#/land">copy Ark to this Mac</a> before indexing.</div>` : ""}
      ${x.error ? `<div class="small" style="color:var(--danger)">${esc(x.error)}</div>` : ""}${p.documents ? "" : `<div class="small muted">This copy of Ark can't read inside PDF documents.</div>`}</div>
      <button class="btn small" id="px-pause">${p.action === "start" ? "Start indexing" : p.paused ? "Resume" : "Pause"}</button></div>
      <div class="table-wide"><table class="simple usage-t"><thead><tr>${head("title", "Collection")}${head("area", "Area")}${head("size", "On drive", "num")}${head("passages", "Passages", "num")}${head("time", "Time on this Mac", "num")}${head("index", "Index size", "num")}${head("status", "Status")}<th></th></tr></thead>
      <tbody>${rows || `<tr><td colspan="8" class="muted">Nothing in the library can be indexed yet.</td></tr>`}</tbody></table></div></div>`;
  }
  if (box.dataset.h === html) return;
  box.dataset.h = html; box.innerHTML = html;
  const set = body => api("/api/passages/settings", body).then(() => { statusChange++; loadStatus(); }).catch(e => toast(e.message)).then(() => { box.dataset.h = ""; drawPassageIndex(); });
  if ($("#px-pause")) $("#px-pause").onclick = () => set({ paused: !p.paused });
  box.querySelectorAll("[data-px]").forEach(el => el.onchange = () => set({ select: { [el.dataset.px]: el.checked } }));
  box.querySelectorAll("[data-px-sort]").forEach(el => el.onclick = () => {
    const id = el.dataset.pxSort; // a second click on a column turns its order around
    Object.assign(passageView, { sort: id, flip: passageView.sort === id && !passageView.flip });
    try { profileLocal.setItem("ark.passageSort", JSON.stringify(passageView)); } catch {}
    box.dataset.h = ""; drawPassageIndex();
  });
  box.querySelectorAll("[data-px-remove]").forEach(el => el.onclick = () => api("/api/passages/remove", { id: el.dataset.pxRemove }).then(() => { toast("Removed that passage index"); drawPassageIndex(); }).catch(e => toast(e.message)));
}
function drawUpdates() {
  const u = careState.updates, a = u.app, size = u.items.filter(i => careState.picked.has(i.id)).reduce((n, i) => n + i.size, 0);
  const when = u.checkedAt && !u.checkedAt.startsWith("0001") ? new Date(u.checkedAt).toLocaleString() : "not yet this session";
  $("#cupd").innerHTML = state.status.offline ? `<div class="card stack">
    <div>Offline mode is on. Turn it off in More to check for updates or download them.</div>
    ${a.restartNeeded ? '<button class="btn primary" id="restart">Restart Ark</button>' : ""}</div>` : `<div class="card stack">
    <div class="row split"><span>Last checked: ${esc(when)}</span><button class="btn" id="chk">Check now</button></div>
    ${careState.warning ? `<div class="notice warn">${esc(careState.warning)}</div>` : ""}
    <div class="row split"><div><b>Ark ${esc(a.current)}</b><div class="small muted">${a.restartNeeded ? "A new version is installed." : a.available ? `Version ${esc(a.latest)} is available. ${esc(a.notes || "")}` : a.configured ? (a.latest ? "This is the latest version." : a.error ? "Couldn't check for a new version." : "Check to look for a new version.") : "This build updates through new copies of Ark, from a drive or a download."}</div></div>
      ${a.restartNeeded ? `<button class="btn primary" id="restart">Restart Ark</button>` : a.available && a.canInstall ? `<button class="btn primary" id="appup">Update · ${fmtBytes(a.size)}</button>` : ""}</div>
    ${u.items.length ? u.items.map(i => `<label class="item ${careState.picked.has(i.id) ? "selected" : ""}"><input type="checkbox" data-up="${esc(i.id)}" ${careState.picked.has(i.id) ? "checked" : ""}><div class="main"><div class="row"><h3>${esc(i.title)}</h3><span class="spacer"></span><span class="sz">${fmtBytes(i.size)}</span></div>
      <div class="desc">${esc(i.from.startsWith("sha-") ? "Revised version" : i.from + " → " + i.to)} · ${i.source === "internet" ? "from the internet" : "from " + esc(i.source)}</div></div></label>`).join("") + `<div class="row split"><span class="muted small">The current version stays usable until its replacement is complete and verified. ${size + 2e9 > u.free ? "<b>There may not be enough free space for all of these at once.</b>" : ""}</span><button class="btn primary" id="apply" ${size ? "" : "disabled"}>Update ${careState.picked.size} · ${fmtBytes(size)}</button></div>` : `<p class="muted">No content updates found. Newer content on any connected Ark drive appears here too, with no internet needed.</p>`}
    <label class="check"><input type="checkbox" id="autoc" ${u.autoCheck ? "checked" : ""}><span>Look for updates automatically when online</span></label>
    <label class="check"><input type="checkbox" id="autou" ${u.autoUpdate ? "checked" : ""} ${u.autoCheck ? "" : "disabled"}><span>Also download content updates automatically, keeping 20 GB free</span></label></div>`;
  const rs = $("#restart"); if (rs) rs.onclick = () => api("/api/restart", {}).then(() => { main.innerHTML = "<h1>Restarting…</h1>"; });
  if (state.status.offline) return;
  $("#chk").onclick = async e => { e.target.disabled = true; e.target.textContent = "Checking…"; try { const r = await api("/api/updates/check", {}); careState.updates = r; careState.warning = r.warning || ""; careState.picked = new Set(r.items.map(i => i.id)); } catch (err) { toast(err.message, 5000); } drawUpdates(); loadStatus(); };
  $("#cupd").onchange = async e => {
    const id = e.target.dataset.up;
    if (id) { e.target.checked ? careState.picked.add(id) : careState.picked.delete(id); return drawUpdates(); }
    if (e.target.id === "autoc" || e.target.id === "autou") { u.autoCheck = $("#autoc").checked; u.autoUpdate = u.autoCheck && $("#autou").checked; await api("/api/updates/settings", { autoCheck: u.autoCheck, autoUpdate: u.autoUpdate }); drawUpdates(); }
  };
  const ap = $("#apply"); if (ap) ap.onclick = async () => { await api("/api/updates/apply", { ids: [...careState.picked] }); toast("Updates started"); drawCareJobs(); };
  const au = $("#appup"); if (au) au.onclick = async () => { await api("/api/updates/apply", { ids: [], app: true }); drawCareJobs(); };
}
function drawHealth() {
  const r = careState.health.report, problems = r?.problems || [];
  const labels = { missing: "Missing", "wrong-size": "Incomplete", damaged: "Damaged", unreadable: "Unreadable" };
  $("#chealth").innerHTML = `<div class="card stack"><div class="row split"><div><b>${problems.length ? `${problems.length} problem${problems.length > 1 ? "s" : ""} found` : "No problems found"}</b>
      <div class="small muted">${r ? `${r.full ? "Full check" : "Quick check"} of ${r.items} items, ${fmtBytes(r.bytes)} · ${new Date(r.checkedAt).toLocaleString()}` : "Not checked yet"}</div></div>
      <button class="btn" id="fullchk">Check every file</button></div>
    <div class="small muted">A quick check runs at every start. A full check reads everything to catch silent damage, and can be paused and resumed.</div>
    ${problems.map(p => `<div class="row wrap"><span class="pill warn">${labels[p.kind] || p.kind}</span><span>${esc(p.title)}</span><span class="spacer"></span><span class="small muted">${esc(p.path.split("/").pop())}</span></div>`).join("")}
    ${problems.length ? `<div class="row split"><span class="small muted">Ark can repair from another connected Ark or included files<span class="internet-only">, and download replacements if needed</span>.</span><button class="btn primary" id="repair">Repair</button></div>` : ""}</div>`;
  $("#fullchk").onclick = async () => { await api("/api/health/check", {}); drawCareJobs(); };
  const b = $("#repair"); if (b) b.onclick = async () => {
    const x = await api("/api/health/repair", {});
    if (x.unfixable.length) await modal({ title: "Some items can't be repaired right now", body: `No good copy is available for ${esc(x.unfixable.join(", "))}. Connect another Ark drive<span class="internet-only"> or the internet</span>, then try again.`, cancel: "" });
    drawCareJobs();
  };
}
async function drawCareJobs() {
  if (currentRoute !== "care") return;
  const all = (await api("/api/jobs").catch(() => ({ jobs: [] }))).jobs;
  const jobs = all.filter(j => ["verify", "repair", "update", "app-update"].includes(j.kind) || (j.kind === "install" && /^Repair /.test(j.title)) || (j.kind === "install" && careState.updates?.items.some(i => i.id === j.key)));
  const box = $("#cjobs"); if (!box) return;
  const live = j => j.state === "running" || j.state === "queued";
  box.innerHTML = jobs.length ? `<h2>In progress</h2><div class="card">${jobs.map(j => `<div class="job"><div class="row"><b>${esc(j.title)}</b><span class="pill">${{ queued: "Waiting", running: "Working", done: "Done", failed: "Failed", canceled: "Paused" }[j.state]}</span><span class="spacer"></span><span class="small muted">${j.total ? `${fmtBytes(j.done)} of ${fmtBytes(j.total)}` : ""}</span>
    ${live(j) ? `<button class="btn small" data-c="${j.id}">Pause</button>` : ""}${j.state === "failed" || j.state === "canceled" ? `<button class="btn small ${["install", "app-update"].includes(j.kind) ? "internet-only" : ""}" data-r="${j.id}">${j.state === "failed" ? "Retry" : "Resume"}</button>` : ""}</div>${j.message ? `<div class="small muted">${esc(j.message)}</div>` : ""}${j.error ? `<div class="small" style="color:var(--danger)">${esc(j.error)}</div>` : ""}${live(j) ? `<div class="bar"><div style="width:${(j.total ? 100 * j.done / j.total : 0).toFixed(1)}%"></div></div>` : ""}</div>`).join("")}</div>` : "";
  box.onclick = async e => { const c = e.target.dataset.c, r = e.target.dataset.r; if (c) await api(`/api/jobs/${c}/cancel`, {}); if (r) await api(`/api/jobs/${r}/retry`, {}); drawCareJobs(); };
  const sig = jobs.filter(j => j.state === "done").map(j => j.id).join();
  if (sig !== careState.doneSig) { const first = careState.doneSig === undefined; careState.doneSig = sig; if (!first) { careState.health = await api("/api/health"); careState.updates = await api("/api/updates"); drawHealth(); drawUpdates(); loadStatus(); } }
}

// ---------- boot ----------
loadStatus().then(async () => {
  if (state.status) {
    if (state.status.gift) {
      if (profileID !== "default") return switchProfile("default", true);
      if (profileLocal.getItem("ark.gift") !== state.status.gift) {
        resetGiftPreferences();
        profileLocal.setItem("ark.gift", state.status.gift);
        location.reload();
        return;
      }
      nativeReplace(null, "", "#/welcome");
    }
    try { await refreshProfiles(); if (!state.status.gift) await migratePlans(); }
    catch (e) {
      if (profileID !== "default" && e.message === "Unknown Ark profile") {
        await switchProfile("default", true).catch(error => toast(error.message));
        return;
      }
      toast(e.message);
    }
  }
  // Native handlers pass the complete, encoded URI as data in the fragment.
  const { route, params } = parseHash();
  if (route === "open") {
    const hash = arkAddress.hash(params.get("uri") || "");
    nativeReplace(null, "", hash || "#/");
    if (!hash) toast("This Ark address isn’t valid.");
  } else if (!navSeq && !route && !params.size && state.status && !state.status.driveMissing) {
    const hash = location.hash;
    const firstOpen = !incognito && !profileLocal.getItem("ark.opened");
    // Check what is installed even if Kiwix is still opening its books.
    const catalog = firstOpen ? null : await loadCatalog().catch(() => null);
    if (navSeq || location.hash !== hash) return;
    if (firstOpen) {
      profileLocal.setItem("ark.opened", "1");
      nativeReplace(null, "", "#/welcome");
    } else if (catalog && !catalog.items.some(item => item.installed && !item.required)) {
      nativeReplace(null, "", "#/manage");
    }
  }
  render();
});
