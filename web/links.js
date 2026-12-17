// Links to the web. When an installed archive holds the page a link points
// to (a Wikipedia article, a Gutenberg book, a Stack Exchange question, an
// archived website) or a map link names a place, the link opens in Ark. The
// rest leave Ark, and are marked so: an arrow after the link, a line at the
// bottom of the window on hover, and a question before going.
"use strict";

const arkLinks = (() => {
  const known = new Map(); // web address -> where in Ark, or null for nowhere
  const hrefOf = a => {
    if (typeof a.href === "string") return a.href;
    try { return new URL(a.href.baseVal, a.baseURI).href; } catch { return ""; }
  };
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

  // The browser does not record every hash navigation or reader-frame load as
  // a visited URL. Use saved reading history for library pages and remember
  // other destinations opened in this tab for as long as it is open.
  const opened = new Set();
  const visitPainters = new WeakMap();
  const collectionVisits = new Map();
  // Sandboxed collections have opaque origins. Share only this tab's visits
  // within the active collection, never the profile's saved reading history.
  window.addEventListener("message", e => {
    const frame = document.querySelector("#frame[sandbox]");
    const reply = e.ports[0];
    if (incognito || !frame || e.source !== frame.contentWindow || e.origin !== "null" ||
        e.data?.type !== "ark-collection-visit" || typeof e.data.path !== "string" || !reply) return;
    const collection = new URL(frame.src).pathname.match(/^\/files\/web\/[^/]+/)?.[0];
    let page;
    try { page = new URL(e.data.path, location.origin); } catch { return; }
    if (!collection || page.origin !== location.origin || !page.pathname.startsWith(collection + "/")) return;
    if (!collectionVisits.has(collection)) collectionVisits.set(collection, new Set());
    const visited = collectionVisits.get(collection);
    visited.add(page.pathname + page.search);
    const theme = getComputedStyle(document.documentElement);
    reply.postMessage({
      visited: [...visited],
      light: theme.getPropertyValue("--visited-light"),
      dark: theme.getPropertyValue("--visited-dark")
    });
  });
  const libraryPath = path => /^\/(kiwix\/content|files)\//.test(path);
  function visitKey(href) {
    if (!href) return "";
    if (/^ark:/i.test(href)) href = arkAddress.hash(href);
    if (!href) return "";
    const target = known.get(href);
    if (target) href = arkHref(target);
    try {
      let url = new URL(href, location.href);
      if (url.origin !== location.origin) return isWeb(url.href) ? url.href : "";
      if (url.pathname === "/" && (!url.hash || url.hash.startsWith("#/"))) {
        const [path, query] = (url.hash || "#/").split(/\?(.*)/s);
        const params = new URLSearchParams(query);
        if (path !== "#/read") {
          params.sort();
          return path + (params.size ? "?" + params : "");
        }
        if (!params.has("u")) return "";
        url = new URL(params.get("u"), location.origin);
      }
      if (url.origin === location.origin && libraryPath(url.pathname)) return stableLink(url.pathname + url.search);
    } catch {}
    return "";
  }
  const visitSelector = "a[href]:not([download])";
  const anchorKey = a => {
    const href = a.getAttribute("href");
    return href?.startsWith("#") && !href.startsWith("#/") ? "" : visitKey(hrefOf(a));
  };
  function watchVisits(doc) {
    if (incognito) return;
    let pending = false, run = 0;
    const paint = () => {
      run++;
      if (pending) return;
      pending = true;
      requestAnimationFrame(async () => {
        pending = false;
        const current = run;
        const pages = new Map();
        for (const a of doc.querySelectorAll(visitSelector)) {
          const key = anchorKey(a);
          if (libraryPath(key)) {
            if (!pages.has(key)) pages.set(key, []);
            pages.get(key).push(a);
          } else a.toggleAttribute("data-ark-visited", opened.has(key));
        }
        const links = [...pages.keys()];
        for (let i = 0; i < links.length && current === run; i += 1000) {
          const part = links.slice(i, i + 1000);
          const matches = await requestJSON("/api/saved/history/visited", { links: part }).catch(() => null);
          if (current !== run || !matches) return;
          const visited = new Set(matches);
          for (const link of part) for (const a of pages.get(link)) {
            if (a.isConnected && anchorKey(a) === link) a.toggleAttribute("data-ark-visited", visited.has(link));
          }
        }
      });
    };
    visitPainters.set(doc, paint);
    const hasLink = node => node.matches?.(visitSelector) || node.querySelector?.(visitSelector);
    new MutationObserver(records => {
      if (records.some(r => r.type === "attributes" ? r.target.localName === "a" : [...r.addedNodes].some(hasLink))) paint();
    }).observe(doc, { subtree: true, childList: true, attributes: true, attributeFilter: ["href", "download"] });
    paint();
  }
  function refreshVisited() {
    visitPainters.get(document)?.();
    for (const frame of document.querySelectorAll("#frame, #mapf")) {
      if (frame.contentDocument) visitPainters.get(frame.contentDocument)?.();
    }
  }
  function recordOpened(href = location.href) {
    if (incognito) return;
    const key = visitKey(href);
    if (key && !libraryPath(key)) opened.add(key);
    refreshVisited();
  }

  // --- marking a page's links ---
  const ARROW = "url(\"data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 24 24' fill='none' stroke='black' stroke-width='2.4' stroke-linecap='round' stroke-linejoin='round'%3E%3Cpath d='M7 17L17 7M9 7h8v8'/%3E%3C/svg%3E\")";
  function styleFor(doc) {
    if (doc.getElementById("ark-link-style")) return;
    const s = doc.createElement("style");
    s.id = "ark-link-style";
    s.textContent = `a[data-ark="out"]::after{content:"";display:inline-block;width:.68em;height:.68em;margin-left:.18em;vertical-align:.02em;background:currentColor;opacity:.65;-webkit-mask:${ARROW} no-repeat center/contain;mask:${ARROW} no-repeat center/contain}
      a[data-ark].external,a[data-ark][class*="extiw"]{background-image:none!important;padding-right:0!important}`;
    if (doc !== document) {
      const purple = getComputedStyle(document.documentElement).getPropertyValue("--visited-light");
      s.textContent += `a[href][data-ark-visited]:not([download], [role="button"], [role="tab"], .btn, .button, .chip, .icon-btn, .tb-icon){color:var(--ark-visited,${purple})!important}`;
    }
    (doc.head || doc.documentElement).append(s);
  }
  async function mark(doc) {
    const anchors = [...doc.querySelectorAll("a[href],area[href]")].filter(a => isWeb(hrefOf(a)));
    if (!anchors.length) return;
    styleFor(doc);
    await resolve(anchors.map(hrefOf));
    for (const a of anchors) {
      const href = hrefOf(a);
      if (known.has(href)) a.dataset.ark = known.get(href) ? "in" : "out";
    }
    visitPainters.get(doc.ownerDocument || doc)?.();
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
    if (/^ark:/i.test(raw)) return { in: true, text: raw };
    if (/^geo:/i.test(raw)) return { in: true, text: "Maps" };
    const href = hrefOf(a);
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
    const href = hrefOf(a);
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
    const offline = state.status?.offline || await internetBlocked();
    if (!offline && profileSession.getItem("ark.leaveOk")) return openOutside(url);
    let host = url; try { host = new URL(url).hostname.replace(/^www\./, ""); } catch {}
    const searchable = text && !/^https?:/i.test(text) && text.length > 1;
    const p = modal({ title: offline ? "Offline mode is on" : "Leave Ark?", ok: offline ? "Close" : "Open in browser", cancel: offline ? "" : "Cancel", extra: searchable ? "Search Ark instead" : "", extraStyle: "",
      body: `<p>Ark couldn't find a local copy of this page from <b>${esc(host)}</b>. ${offline ? "You can copy the address for later." : "Opening it requires an internet connection."}</p>
        <div class="leave-url"><span>${esc(url)}</span><button class="btn small" id="leave-copy" type="button">${ic("copy", "sm")}Copy</button></div>
        ${offline ? "" : `<label class="leave-ok"><input type="checkbox" id="leave-ok"> Don't ask again until Ark restarts</label>`}`,
      onOk: root => { if (root.querySelector("#leave-ok")?.checked) profileSession.setItem("ark.leaveOk", "1"); } });
    const copy = document.getElementById("leave-copy");
    if (copy) copy.onclick = async e => { e.stopPropagation(); if (await copyText(url)) flashCopied(copy); };
    const r = await p;
    if (r === true && !offline) openOutside(url);
    else if (r === "extra") location.hash = `#/search?${new URLSearchParams({ q: text })}`;
  }
  // Other tabs can switch modes while a confirmation dialog is open.
  async function internetBlocked() {
    try { return (await api("/api/offline")).offline !== false; }
    catch { return true; }
  }
  async function openOutside(url) {
    if (await internetBlocked()) return toast("Internet links are blocked.");
    window.open(url, "_blank", "noopener");
    recordOpened(url);
  }

  // The response policy already prevented the request. Explain the gap
  // without discarding alternate text or replacing a usable local source.
  function labelMissingMedia(doc) {
    for (const el of doc.querySelectorAll("img,iframe[src],video,audio,embed[src],object[data]")) {
      if (el.srcdoc || el.currentSrc && !isWeb(el.currentSrc)) continue;
      if (el.tagName === "IMG" && (el.srcset || el.closest("picture")) && doc.readyState !== "complete") continue;
      let url = el.currentSrc || el.src || el.data;
      if (el.matches("video,audio")) {
        if (doc.readyState !== "complete" || el.poster && !isWeb(el.poster)) continue;
        const sources = [...el.querySelectorAll("source[src]")];
        if (sources.some(s => !isWeb(s.src))) continue;
        url ||= sources[0]?.src;
      }
      if (!isWeb(url)) continue;
      let host;
      try { host = new URL(url).hostname; } catch { continue; }
      const note = doc.createElement("span");
      note.textContent = [el.alt || el.title, `Media not archived (${host})`].filter(Boolean).join(" — ");
      note.style.cssText = "display:inline-block;padding:.3em .5em;border:1px solid;border-radius:4px;font-size:.9em";
      el.replaceWith(note);
    }
  }

  // watch handles a document's links: Ark's own page, or an article's frame.
  function watch(doc) {
    if (!doc || doc._arkLinks) return;
    doc._arkLinks = true;
    watchVisits(doc);
    doc.addEventListener("mouseover", e => { const a = e.target.closest?.("a[href],area[href]"); if (a) hover(a); }, true);
    doc.addEventListener("mouseout", e => { const a = e.target.closest?.("a[href],area[href]"); if (a && !a.contains(e.relatedTarget)) unhover(); }, true);
    for (const type of ["contextmenu", "dragstart"]) doc.addEventListener(type, e => {
      const a = e.target.closest?.("a[href],area[href]");
      if (state.status?.offline && a && isWeb(hrefOf(a))) e.preventDefault();
    }, true);
    function click(e) {
      const a = e.target.closest?.("a[href],area[href]");
      if (!a || e.button > 1) return;
      const newTab = window.arkTabs && (e.metaKey || e.button === 1);
      if (/^ark:/i.test(hrefOf(a))) {
        e.preventDefault();
        e.stopPropagation();
        unhover();
        const hash = arkAddress.hash(a.getAttribute("href") || hrefOf(a));
        if (!hash) return toast("This Ark address isn’t valid.");
        if (newTab) openTab(hash, e);
        else if (e.metaKey || e.ctrlKey || e.button === 1 || a.target === "_blank") window.open(hash, "_blank");
        else location.hash = hash;
        return;
      }
      if (isWeb(hrefOf(a))) return follow(a, e, newTab);
      if (e.button || e.ctrlKey || a.hasAttribute("download")) return;
      if (newTab) {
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
    }
    doc.addEventListener("click", click, true);
    doc.addEventListener("auxclick", click, true);
    if (doc !== document) { styleFor(doc); mark(doc); }
  }
  return { watch, mark, resolve, leave, known, labelMissingMedia, internetBlocked, recordOpened, refreshVisited };
})();
window.arkLinks = arkLinks;
