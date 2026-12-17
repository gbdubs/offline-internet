// Copy element path: right-click anything in Ark and copy where it is in the
// page (its path through the DOM, the screen, and on a map what's drawn there)
// and optionally its text and HTML, to point at it when asking for a change.
// In the Mac app the items are in the usual right-click menu. Option-right-
// click (Alt) opens a small menu with them anywhere, including over a map,
// which keeps right-clicks for turning.
"use strict";

const arkInspect = (() => {
  let last = null; // { el, x, y } of the last right-click
  let annotations;

  // One step of a path: tag, id, classes, and the attributes that name it.
  const NAMING = ["data-a", "data-l", "data-v", "data-p", "data-d", "data-g", "data-k", "data-id", "data-i", "data-folder", "data-kind", "data-resize-key", "role", "aria-label", "title", "name", "type", "href", "placeholder"];
  function step(el) {
    let s = el.localName;
    if (el.id) s += `#${el.id}`;
    const cls = typeof el.className === "string" ? el.className.trim().split(/\s+/).filter(Boolean) : [...(el.classList || [])];
    if (cls.length) s += "." + cls.slice(0, 4).join(".");
    const p = el.parentElement;
    if (p && !el.id) {
      const same = [...p.children].filter(c => c.localName === el.localName && c.className === el.className);
      if (same.length > 1) s += `:nth-of-type(${[...p.children].filter(c => c.localName === el.localName).indexOf(el) + 1})`;
    }
    const attrs = NAMING.filter(a => el.hasAttribute?.(a)).map(a => {
      let v = el.getAttribute(a);
      if (a === "href" && v.length > 80) v = v.slice(0, 77) + "…";
      if (v.length > 60) v = v.slice(0, 57) + "…";
      return `[${a}="${v.replace(/"/g, '\\"')}"]`;
    });
    return s + attrs.join("");
  }
  function pathOf(el) {
    const parts = [];
    for (let e = el; e && e.nodeType === 1 && e.localName !== "html"; e = e.parentElement) parts.unshift(step(e));
    return parts.join(" > ");
  }
  // Icons are <svg><use>; the svg itself is the useful end of the path.
  const settle = el => el?.closest?.("svg") || el;

  // On a map: where it is and what is drawn under the pointer.
  function mapNote(doc, x, y) {
    const m = doc.defaultView?.__openzim_map;
    if (!m) return "";
    const c = m.getCenter();
    let out = `Map: zoom ${m.getZoom().toFixed(2)}, center ${c.lat.toFixed(5)}, ${c.lng.toFixed(5)}`;
    try {
      const at = m.unproject([x, y]);
      out += `; clicked ${at.lat.toFixed(5)}, ${at.lng.toFixed(5)}`;
      const seen = new Set(), list = [];
      for (const f of m.queryRenderedFeatures([[x - 4, y - 4], [x + 4, y + 4]])) {
        const p = f.properties || {}, what = p.name || p["name:en"] || p.title || p.class || p.kind || p.type || p.group || (p.level !== undefined ? `${p.level}${p.unit || ""}` : "");
        const k = `${f.layer.id}|${what}`;
        if (seen.has(k)) continue;
        seen.add(k);
        list.push(`  ${f.layer.id}${f.sourceLayer ? ` (${f.sourceLayer})` : ""}${what ? `: ${String(what).slice(0, 60)}` : ""}`);
        if (list.length >= 12) break;
      }
      if (list.length) out += `\nDrawn there (top first):\n${list.join("\n")}`;
    } catch {}
    return out;
  }

  function describe(withContent, point = last, screen = location.hash || "#/") {
    if (!point?.el?.isConnected) return "";
    const el = settle(point.el), doc = el.ownerDocument, lines = [];
    const route = (location.hash.slice(2).split("?")[0] || "").split("/")[0];
    const source = "web/" + ({ translate: "translate", parts: "parts", documents: "documents", radio: "radio", "weather-radio": "weatherradio" }[route] || "app") + ".js";
    lines.push(`Ark screen: ${screen}${routes[route] ? ` (${source}, ${routes[route].name}())` : ""}`);
    // Inside an article or a map: the frame's own place, then the path within it.
    const frame = doc !== document ? [...document.querySelectorAll("iframe")].find(f => f.contentDocument === doc) : null;
    if (frame) lines.push(`In frame: ${pathOf(frame)}\nFrame page: ${doc.location.pathname}${doc.location.hash}`);
    lines.push(`Element: ${pathOf(el)}`);
    const note = mapNote(doc, point.x, point.y);
    if (note) lines.push(note);
    if (withContent) {
      const text = (el.innerText || el.textContent || "").replace(/\s+/g, " ").trim();
      if (text) lines.push(`Text: ${text.length > 600 ? text.slice(0, 597) + "…" : text}`);
      const html = el.outerHTML.replace(/\s+/g, " ");
      lines.push(`HTML: ${html.length > 2000 ? html.slice(0, 1997) + "…" : html}`);
    }
    return lines.join("\n");
  }

  // The browser's small menu (the Mac app adds these to its own menu).
  let menu = null;
  function closeMenu() { menu?.remove(); menu = null; }
  function openMenu(x, y) {
    closeMenu();
    menu = document.createElement("div");
    menu.className = "ctx-menu";
    menu.setAttribute("role", "menu");
    menu.innerHTML = `<button type="button" role="menuitem" data-c="note">Annotate element…</button><button type="button" role="menuitem" data-c="path">Copy element path</button><button type="button" role="menuitem" data-c="all">Copy element path and content</button>`;
    document.body.append(menu);
    const r = menu.getBoundingClientRect();
    menu.style.left = `${Math.min(x, innerWidth - r.width - 6)}px`;
    menu.style.top = `${Math.min(y, innerHeight - r.height - 6)}px`;
    menu.addEventListener("click", async e => {
      const c = e.target.closest("[data-c]")?.dataset.c; if (!c) return;
      closeMenu();
      if (c === "note") return annotateLast();
      const text = describe(c === "all");
      if (text && await copyText(text)) toast("Copied the element's path");
    });
  }
  document.addEventListener("mousedown", e => { if (menu && !menu.contains(e.target)) closeMenu(); }, true);
  document.addEventListener("keydown", e => { if (e.key === "Escape" && menu) { closeMenu(); e.stopPropagation(); } }, true);
  addEventListener("blur", closeMenu);

  function watch(doc) {
    if (!doc || doc._arkInspect) return;
    doc._arkInspect = true;
    annotations.watch(doc);
    doc.addEventListener("contextmenu", e => {
      if (annotations.contains(e.target)) { last = null; return; }
      last = { el: e.target, x: e.clientX, y: e.clientY };
      if (!e.altKey) return; // the Mac app also has the items in its usual menu
      e.preventDefault();
      let x = e.clientX, y = e.clientY;
      const frame = doc !== document ? [...document.querySelectorAll("iframe")].find(f => f.contentDocument === doc) : null;
      if (frame) { const r = frame.getBoundingClientRect(); x += r.left; y += r.top; }
      openMenu(x, y);
    }, true);
  }
  function start() {
    annotations = setupAnnotations(describe, settle);
    watch(document);
  }
  function annotateLast() {
    if (last?.el?.isConnected) annotations.add({ ...last, el: settle(last.el) });
    else toast("Select an element in Ark first");
  }
  // The Mac app's menu asks for the text, and puts it on the clipboard itself.
  return { start, watch, annotateLast, describe, copyLast: withContent => describe(!!withContent) };
})();
window.arkInspect = arkInspect;
