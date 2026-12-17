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
    clearTimeout(timer);
    timer = 0;
    CSS.highlights?.delete("ark-editor");
    marks[at]?.field?.classList.remove("editor-match");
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
    if (!q) return paint();
    styleFor(doc);
    const root = doc === document ? (document.querySelector("#main") || document.body) : doc.body;
    const want = q.toLocaleLowerCase();
    // Textareas and off-page cells are absent from the text-node walker.
    // Keep matches as positions, never inject markup into editable fields.
    if (root.classList.contains("document-editor") && root.querySelector(".record-block,.sheet-grid")) {
      const scope = root.querySelector(".expanded-section") || root;
      for (const el of scope.querySelectorAll(".sheet-grid,.writing,.record-block > textarea,[data-field]")) {
        if (marks.length >= MAX) break;
        if (el.findCells) {
          el.findCells(want,marks,MAX);
          continue;
        }
        if (el.isContentEditable) {
          const walker = doc.createTreeWalker(el,NodeFilter.SHOW_TEXT);
          while (marks.length < MAX && walker.nextNode()) {
            const node = walker.currentNode;
            add(node.data, (start,end) => {
              const range = doc.createRange();
              range.setStart(node,start);
              range.setEnd(node,end);
              return (select = false) => {
                if (select) {
                  const s = doc.getSelection();
                  s.removeAllRanges(); s.addRange(range);
                } else if (CSS.highlights) CSS.highlights.set("ark-editor",new Highlight(range));
                node.parentElement?.scrollIntoView({block:"center"});
                return el;
              };
            });
          }
        } else add(el.value,(start,end) => () => {
          el.setSelectionRange(start,end);
          el.scrollIntoView({block:"center"});
          el.scrollTop = el.scrollHeight * start / el.value.length - el.clientHeight / 2;
          return el;
        });
      }
      function add(value, make) {
        const text = value.toLocaleLowerCase();
        for (let i=text.indexOf(want); i>=0 && marks.length<MAX; i=text.indexOf(want,i+want.length)) {
          if (i+q.length<=value.length) marks.push({show:make(i,i+q.length)});
        }
      }
      if (marks.length) go(0);
      return paint();
    }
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
    CSS.highlights?.delete("ark-editor");
    marks[at]?.classList?.remove("now");
    marks[at]?.field?.classList.remove("editor-match");
    at = (i + marks.length) % marks.length;
    const m = marks[at];
    if (m.show) {
      const input = bar.querySelector("input");
      m.field = m.show();
      m.field?.classList.add("editor-match");
      input.focus({preventScroll:true});
      return paint();
    }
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
      input.addEventListener("input", () => { clearTimeout(timer); if (!input.value) search(""); else timer = setTimeout(() => search(input.value), 120); });
      input.addEventListener("keydown", e => {
        if (e.key === "Enter") { e.preventDefault(); step(e.shiftKey); }
        if (e.key === "Escape") { e.preventDefault(); close(); }
      });
      bar.addEventListener("click", e => {
        const f = e.target.closest("[data-f]")?.dataset.f;
        if (f === "close") close();
        if (f === "next") step(false);
        if (f === "prev") step(true);
      });
    }
    if (!bar.contains(document.activeElement)) returnFocus = document.activeElement;
    const input = bar.querySelector("input");
    let sel = "";
    try { sel = String(target().getSelection?.() || "").trim(); } catch {}
    if (sel && sel.length < 80 && !sel.includes("\n")) input.value = sel;
    bar.hidden = false;
    input.focus();
    input.select();
    search(input.value);
  }

  function close() {
    if (!bar || bar.hidden) return;
    const match = marks[at];
    clear();
    bar.hidden = true;
    try {
      (match?.field || returnFocus)?.focus?.();
      if (match?.field?.isContentEditable) match.show(true);
    } catch {}
  }

  function step(back) {
    if (!bar || bar.hidden) return open();
    const input = bar.querySelector("input");
    if (timer || !marks.length || doc !== target()) search(input.value);
    else go(at + (back ? -1 : 1));
  }

  // Shortcuts work wherever focus is, including inside an article's frame.
  function keys(e) {
    const k = e.key.toLowerCase();
    if ((e.ctrlKey || e.metaKey) && !e.altKey && k === "f") { e.preventDefault(); e.stopPropagation(); open(); }
    else if ((e.metaKey || e.ctrlKey) && !e.altKey && k === "g") { e.preventDefault(); step(e.shiftKey); }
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
