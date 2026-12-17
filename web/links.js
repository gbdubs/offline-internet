// Links to the web. When an installed archive holds the page a link points
// to (a Wikipedia article, a Gutenberg book, a Stack Exchange question, an
// archived website) or a map link names a place, the link opens in Ark. The
// rest leave Ark, and are marked so: an arrow after the link, a line at the
// bottom of the window on hover, and a question before going.
"use strict";

const arkLinks = (() => {
  const known = new Map(); // web address -> where in Ark, or null for nowhere
  const isWeb = href => /^https?:\/\//i.test(href || "") && !href.startsWith(location.origin + "/");
  let books = null; // collection names, for the status line

  async function resolve(urls) {
    const ask = [...new Set(urls)].filter(u => !known.has(u));
    for (let i = 0; i < ask.length; i += 1000) {
      const part = ask.slice(i, i + 1000);
      const r = await fetch("/api/links/resolve", { method: "POST", headers: { "Content-Type": "application/json", "X-Ark": "1" }, body: JSON.stringify({ urls: part }) })
        .then(x => (x.ok ? x.json() : null)).catch(() => null);
      if (!r) continue; // the server couldn't say; ask again next time
      for (const u of part) known.set(u, r.links?.[u] || null);
    }
  }
  const arkHref = t => t.map ? `#/maps?${new URLSearchParams({ lat: t.map.lat, lon: t.map.lon, ...(t.map.zoom ? { zoom: t.map.zoom } : {}) })}`
    : `#/read?u=${encodeURIComponent(t.link)}&t=${encodeURIComponent(t.title || "")}`;

  // --- marking a page's links ---
  const ARROW = "url(\"data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 24 24' fill='none' stroke='black' stroke-width='2.4' stroke-linecap='round' stroke-linejoin='round'%3E%3Cpath d='M7 17L17 7M9 7h8v8'/%3E%3C/svg%3E\")";
  function styleFor(doc) {
    if (doc.getElementById("ark-link-style")) return;
    const s = doc.createElement("style");
    s.id = "ark-link-style";
    s.textContent = `a[data-ark="out"]::after{content:"";display:inline-block;width:.68em;height:.68em;margin-left:.18em;vertical-align:.02em;background:currentColor;opacity:.65;-webkit-mask:${ARROW} no-repeat center/contain;mask:${ARROW} no-repeat center/contain}
      a[data-ark].external,a[data-ark][class*="extiw"]{background-image:none!important;padding-right:0!important}`;
    (doc.head || doc.documentElement).append(s);
  }
  async function mark(doc) {
    const anchors = [...doc.querySelectorAll("a[href]")].filter(a => isWeb(a.href));
    if (!anchors.length) return;
    styleFor(doc);
    await resolve(anchors.map(a => a.href));
    for (const a of anchors) if (known.has(a.href)) a.dataset.ark = known.get(a.href) ? "in" : "out";
  }

  // --- the status line ---
  const status = () => document.getElementById("linkstat");
  async function bookTitle(name) {
    if (!books) books = fetch("/api/library").then(x => x.json()).then(r => new Map((r.books || []).map(b => [b.name, b.title]))).catch(() => new Map());
    return (await books).get(name) || name.replace(/_\d{4}-\d{2}$/, "").replace(/_/g, " ");
  }
  const pageName = path => { try { return decodeURIComponent(path.split("/").pop().split("#")[0]).replace(/_/g, " ").replace(/\.html?$/, ""); } catch { return path; } };
  let hoverRun = 0;
  async function describe(a) {
    const raw = a.getAttribute("href") || "";
    if (raw.startsWith("#") || raw.startsWith("javascript:")) return null;
    if (/^geo:/i.test(raw)) return { in: true, text: "Maps" };
    const href = a.href;
    if (isWeb(href)) {
      if (!known.has(href)) await resolve([href]);
      const t = known.get(href);
      if (t === undefined) return null;
      if (t?.map) return { in: true, text: `Maps — ${t.map.lat.toFixed(4)}, ${t.map.lon.toFixed(4)}` };
      if (t) return { in: true, text: `${t.source || "Library"} — ${t.title || pageName(t.link)}` };
      let host = href; try { host = new URL(href).hostname.replace(/^www\./, ""); } catch {}
      return { in: false, text: `${host} — needs an internet connection` };
    }
    const m = /^\/kiwix\/content\/([^/]+)\/(.+)/.exec(new URL(href, location.href).pathname);
    if (m && new URL(href, location.href).origin === location.origin) return { in: true, text: `${await bookTitle(m[1])} — ${pageName(m[2])}` };
    if (/\/files\//.test(href) && href.startsWith(location.origin)) return { in: true, text: `Document — ${pageName(href)}` };
    return null;
  }
  async function hover(a) {
    const run = ++hoverRun, el = status();
    if (!el) return;
    const d = await describe(a);
    if (run !== hoverRun) return;
    if (!d) { el.hidden = true; return; }
    el.className = `linkstat ${d.in ? "in" : "out"}`;
    el.innerHTML = `${ic(d.in ? "book" : "external", "sm")}<b>${d.in ? "In Ark" : "Leaves Ark"}</b><span>${esc(d.text)}</span>`;
    el.hidden = false;
  }
  function unhover() { hoverRun++; const el = status(); if (el) el.hidden = true; }

  // --- following a link ---
  function openTab(hash, e) {
    window.webkit.messageHandlers.ark.postMessage({ tab: hash, foreground: e.shiftKey });
  }
  async function follow(a, e, newTab) {
    const href = a.href;
    if (!isWeb(href)) return false;
    e.preventDefault();
    e.stopPropagation();
    if (!known.has(href)) await resolve([href]);
    const t = known.get(href);
    if (t) {
      unhover();
      if (newTab) openTab(arkHref(t), e);
      else location.hash = arkHref(t);
      return true;
    }
    leave(href, (a.textContent || "").trim().slice(0, 120));
    return true;
  }
  async function leave(url, text) {
    unhover();
    if (profileSession.getItem("ark.leaveOk")) return openOutside(url);
    let host = url; try { host = new URL(url).hostname.replace(/^www\./, ""); } catch {}
    const searchable = text && !/^https?:/i.test(text) && text.length > 1;
    const p = modal({ title: "Leave Ark?", ok: "Open in browser", extra: searchable ? "Search Ark instead" : "", extraStyle: "",
      body: `<p>This link goes to <b>${esc(host)}</b> on the internet, so it only opens when this computer is online. None of your collections has a copy.</p>
        <div class="leave-url"><span>${esc(url)}</span><button class="btn small" id="leave-copy" type="button">${ic("copy", "sm")}Copy</button></div>
        <label class="leave-ok"><input type="checkbox" id="leave-ok"> Don't ask again until Ark restarts</label>`,
      onOk: root => { if (root.querySelector("#leave-ok")?.checked) profileSession.setItem("ark.leaveOk", "1"); } });
    const copy = document.getElementById("leave-copy");
    if (copy) copy.onclick = async e => { e.stopPropagation(); if (await copyText(url)) flashCopied(copy); };
    const r = await p;
    if (r === true) openOutside(url);
    else if (r === "extra") location.hash = `#/search?${new URLSearchParams({ q: text })}`;
  }
  function openOutside(url) { window.open(url, "_blank", "noopener"); }

  // watch handles a document's links: Ark's own page, or an article's frame.
  function watch(doc) {
    if (!doc || doc._arkLinks) return;
    doc._arkLinks = true;
    doc.addEventListener("mouseover", e => { const a = e.target.closest?.("a[href]"); if (a) hover(a); }, true);
    doc.addEventListener("mouseout", e => { const a = e.target.closest?.("a[href]"); if (a && !a.contains(e.relatedTarget)) unhover(); }, true);
    doc.addEventListener("click", e => {
      const a = e.target.closest?.("a[href]");
      if (!a || e.button || e.ctrlKey || a.hasAttribute("download")) return;
      const newTab = window.arkTabs && e.metaKey;
      if (!newTab && (e.metaKey || e.shiftKey)) return;
      if (newTab && !isWeb(a.href)) {
        let url;
        try { url = new URL(a.href, doc.baseURI); } catch { return; }
        const geo = parseGeo(a.getAttribute("href"));
        let hash;
        if (geo) hash = geoHash(geo);
        else if (url.origin === location.origin && url.pathname === "/" && url.hash.startsWith("#/")) hash = url.search + url.hash;
        else if (url.origin === location.origin && /^\/(kiwix\/content|files)\//.test(url.pathname)) {
          hash = arkHref({ link: url.pathname + url.search + url.hash, title: a.textContent.trim().slice(0, 120) });
        } else return;
        e.preventDefault();
        e.stopPropagation();
        unhover();
        openTab(hash, e);
        return;
      }
      follow(a, e, newTab);
    }, true);
    if (doc !== document) mark(doc);
  }
  return { watch, mark, resolve, leave, known };
})();
window.arkLinks = arkLinks;
