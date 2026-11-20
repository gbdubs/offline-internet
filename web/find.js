// Find on page: Ctrl+F or Command-F on any screen, including inside articles.
// Matches are marked in the page itself, so it works the same in the Mac app
// and in a browser, and searches the article rather than Ark's surroundings.
"use strict";

const arkFind = (() => {
  const MAX = 2000;
  let bar = null, marks = [], placed = [], at = -1, doc = null, timer = 0, returnFocus = null;

  // The document being read: an article's frame when there is one, otherwise Ark's page.
  function target() {
    const f = document.querySelector("#frame");
    try { if (f?.contentDocument?.body && f.contentDocument.URL !== "about:blank") return f.contentDocument; } catch {}
    return document;
  }

  function styleFor(d) {
    if (d.getElementById("ark-find-style")) return;
    const s = d.createElement("style");
    s.id = "ark-find-style";
    s.textContent = "mark.ark-find{background:#ffe066;color:#1d1c1a;border-radius:2px;padding:0;box-shadow:0 0 0 1px rgba(0,0,0,.08)}mark.ark-find.now{background:#ff9632}";
    (d.head || d.documentElement).append(s);
  }

  function clear() {
    for (const m of placed) {
      const p = m.parentNode;
      if (!p) continue;
      p.replaceChild(m.ownerDocument.createTextNode(m.textContent), m);
      p.normalize();
    }
    marks = []; placed = []; at = -1;
  }

  const skip = new Set(["SCRIPT", "STYLE", "NOSCRIPT", "TEXTAREA", "INPUT", "SELECT", "OPTION", "SVG", "MARK", "IFRAME", "TEMPLATE"]);
  function search(q) {
    clear();
    doc = target();
    if (!q) return;
    styleFor(doc);
    const root = doc === document ? (document.querySelector("#main") || document.body) : doc.body;
    const want = q.toLocaleLowerCase();
    const walker = doc.createTreeWalker(root, NodeFilter.SHOW_TEXT, {
      acceptNode(n) {
        for (let e = n.parentElement; e && e !== root.parentElement; e = e.parentElement) {
          if (skip.has(e.tagName.toUpperCase()) || e.hidden || e.id === "ark-findbar") return NodeFilter.FILTER_REJECT;
        }
        return n.nodeValue.toLocaleLowerCase().includes(want) ? NodeFilter.FILTER_ACCEPT : NodeFilter.FILTER_SKIP;
      },
    });
    const nodes = [];
    while (walker.nextNode() && nodes.length < MAX) nodes.push(walker.currentNode);
    for (const n of nodes) {
      let text = n.nodeValue, lower = text.toLocaleLowerCase(), i = lower.indexOf(want), node = n;
      while (i >= 0 && marks.length < MAX) {
        const rest = node.splitText(i), after = rest.splitText(q.length);
        const m = doc.createElement("mark");
        m.className = "ark-find";
        rest.parentNode.replaceChild(m, rest);
        m.append(rest);
        marks.push(m);
        node = after; text = node.nodeValue; lower = text.toLocaleLowerCase(); i = lower.indexOf(want);
      }
    }
    // Only count what can be seen; everything marked is still removed on close.
    placed = marks;
    marks = marks.filter(m => m.getClientRects().length > 0);
    if (marks.length) go(0);
    paint();
  }

  function go(i) {
    if (!marks.length) return;
    marks[at]?.classList.remove("now");
    at = (i + marks.length) % marks.length;
    const m = marks[at];
    m.classList.add("now");
    m.scrollIntoView({ block: "center", inline: "nearest" });
    paint();
  }

  function paint() {
    if (!bar) return;
    const q = bar.querySelector("input").value;
    bar.querySelector(".fb-n").textContent = !q ? "" : marks.length ? `${at + 1} of ${marks.length}${marks.length >= MAX ? "+" : ""}` : "Not found";
    bar.classList.toggle("none", !!q && !marks.length);
  }

  function open() {
    if (!bar) {
      bar = document.createElement("div");
      bar.id = "ark-findbar";
      bar.className = "findbar";
      bar.setAttribute("role", "search");
      bar.innerHTML = `<input type="search" placeholder="Find on this page" aria-label="Find on this page" spellcheck="false" autocomplete="off">
        <span class="fb-n" aria-live="polite"></span>
        <button class="fb-b" data-f="prev" data-tip="Previous (Shift-Return)" aria-label="Previous match">${ic("chevron", "sm")}</button>
        <button class="fb-b fb-down" data-f="next" data-tip="Next (Return)" aria-label="Next match">${ic("chevron", "sm")}</button>
        <button class="fb-b" data-f="close" data-tip="Close (Esc)" aria-label="Close">${ic("x", "sm")}</button>`;
      document.body.append(bar);
      const input = bar.querySelector("input");
      input.addEventListener("input", () => { clearTimeout(timer); timer = setTimeout(() => search(input.value), 120); });
      input.addEventListener("keydown", e => {
        if (e.key === "Enter") { e.preventDefault(); if (timer) { clearTimeout(timer); timer = 0; } if (!marks.length || doc !== target()) search(input.value); else go(at + (e.shiftKey ? -1 : 1)); }
        if (e.key === "Escape") { e.preventDefault(); close(); }
      });
      bar.addEventListener("click", e => {
        const f = e.target.closest("[data-f]")?.dataset.f;
        if (f === "close") close();
        if (f === "next") go(at + 1);
        if (f === "prev") go(at - 1);
      });
    }
    returnFocus = document.activeElement;
    const input = bar.querySelector("input");
    let sel = "";
    try { sel = String(target().getSelection?.() || "").trim(); } catch {}
    if (sel && sel.length < 80 && !sel.includes("\n")) input.value = sel;
    bar.hidden = false;
    input.focus();
    input.select();
    if (input.value && (!marks.length || doc !== target())) search(input.value);
  }

  function close() {
    if (!bar || bar.hidden) return;
    clear();
    bar.hidden = true;
    try { returnFocus?.focus?.(); } catch {}
  }

  function step(back) {
    if (!bar || bar.hidden) return open();
    const input = bar.querySelector("input");
    if (!marks.length || doc !== target()) search(input.value);
    else go(at + (back ? -1 : 1));
  }

  // Shortcuts work wherever focus is, including inside an article's frame.
  function keys(e) {
    const k = e.key.toLowerCase();
    if ((e.ctrlKey || e.metaKey) && !e.altKey && k === "f") { e.preventDefault(); e.stopPropagation(); open(); }
    else if (e.metaKey && !e.ctrlKey && k === "g") { e.preventDefault(); step(e.shiftKey); }
    else if (e.key === "Escape" && bar && !bar.hidden && e.target.ownerDocument !== document) close();
  }
  function watch(d) {
    if (!d || d._arkFind) return;
    d._arkFind = true;
    d.addEventListener("keydown", keys, true);
  }
  watch(document);
  window.addEventListener("hashchange", close);
  return { open, close, next: () => step(false), previous: () => step(true), watch };
})();
window.arkFind = arkFind;
