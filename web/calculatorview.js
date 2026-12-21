"use strict";

// The calculator: a sheet of lines worked out as you type, with saved sheets
// on the Mac and starter sheets anyone can open as their own copy.
const calculatorView = (() => {
  const { starters } = arkCalculators;
  const { units, evaluate, highlight, equivalents, display, format, convert } = arkUnits;
  const evaluateSheet = text => arkUnits.evaluateSheet(text, { imperial: imperialUnits });
  const nist = "NIST Special Publication 811, Appendix B, conversion factors. US kitchen measures use the customary cup (1/16 US gallon).";
  const handoffKey = "ark.calc.handoff";
  // Remembered on this device: closed list sections, a hidden list, open folders.
  const secKey = "ark.calc.sections", sideKey = "ark.calc.side", foldKey = "ark.calc.folds";
  // The assistant can write sheets on the Mac, when a model is installed.
  const aiReady = () => !!state.status?.llm?.models?.length && !state.status.llm.unsupported;
  const href = (key, value) => "#/calculators?" + key + "=" + encodeURIComponent(value);
  const wordsOf = s => s.toLowerCase().split(/[^a-z0-9]+/).filter(Boolean);
  const titleFrom = text => {
    const line = text.split("\n").map(l => l.trim()).find(Boolean) || "";
    return line.replace(/^(#+|\/\/)\s*/, "").slice(0, 80);
  };

  // A sheet the assistant wrote opens as a new draft, linked to its conversation.
  function openDraft(sheet, chat) {
    sessionStorage.setItem(handoffKey, JSON.stringify({ title: sheet.title, text: sheet.text, chat: chat || "" }));
    location.hash = "#/calculators?draft=" + Date.now().toString(36);
  }
  // The card under an answer: the sheet worked out here, so what it shows is
  // what the calculator will show.
  function draftCard(sheet, i, pending) {
    let rows = "", problems = 0, more = 0;
    try {
      const r = evaluateSheet(sheet.text), src = sheet.text.split("\n");
      problems = r.lines.filter(l => l.kind === "error").length;
      const all = r.lines.map((l, n) => [l, src[n]]).filter(([l]) => l.kind !== "blank" && !(l.kind === "comment" && (!l.heading || l.text.trim() === sheet.title.trim())));
      // Results and errors always show; inputs fill what room is left, from the top.
      const keep = new Set(all.map((x, n) => x[0].kind === "value" || x[0].kind === "error" || n === all.length - 1 ? n : -1).filter(n => n >= 0));
      for (let n = 0; n < all.length && keep.size < 12; n++) keep.add(n);
      more = all.length - keep.size;
      const shown = all.flatMap((x, n) => keep.has(n) ? [x] : keep.has(n - 1) ? [[{ kind: "gap" }]] : []);
      rows = shown.map(([l, line]) => l.kind === "gap" ? `<div class="sd-gap small muted">\u22ee</div>` : l.kind === "comment" ? `<div class="sd-head">${esc(l.text)}</div>`
        : `<div class="sd-row${l.kind === "value" ? " sd-val" : ""}"><code>${esc(line.trim())}</code><span class="${l.kind === "error" ? "calc-err" : ""}">${esc(l.kind === "error" ? l.error : l.kind === "unit" ? (l.unit.def ? "= " + l.unit.def : "new unit") : l.values.map(v => display(v)).join(" · "))}</span></div>`).join("");
    } catch {}
    const status = pending ? "Checking…" : problems ? `${problems} line${problems === 1 ? "" : "s"} need${problems === 1 ? "s" : ""} attention` : "Every line works";
    return `<div class="card sheet-draft"><div class="row sd-top">${ic("calculator")}<b class="spacer">${esc(sheet.title)}</b><span class="small ${problems && !pending ? "calc-err" : "muted"}">${esc(status)}</span></div>
      <div class="sd-rows">${rows}</div>${more ? `<div class="small muted">${more} more line${more === 1 ? "" : "s"} in the calculator</div>` : ""}
      ${pending ? "" : `<div class="row"><button class="btn small primary" data-open-sheet="${i}">${ic("calculator", "sm")}Open in Calculator</button></div>`}</div>`;
  }
  // A calculation as plain text, each line followed by its result.
  function withResults(text, r = evaluateSheet(text)) {
    const width = Math.min(60, Math.max(...text.split("\n").map(l => l.length)) + 2);
    return text.split("\n").map((l, n) => {
      const x = r.lines[n];
      const out = x?.values ? x.values.map(v => display(v)).join(", ") : x?.kind === "error" ? "? " + x.error : "";
      return out ? l.padEnd(width) + "= " + out : l;
    }).join("\n");
  }
  // Lines of b that are new or changed since a.
  function changedLines(a, b) {
    const x = a.split("\n"), y = b.split("\n"), out = new Set();
    if (!a.trim()) return out;
    if (x.length * y.length > 250000) return new Set(y.keys());
    const t = Array.from({ length: x.length + 1 }, () => new Int32Array(y.length + 1));
    for (let i = x.length - 1; i >= 0; i--) for (let j = y.length - 1; j >= 0; j--) {
      t[i][j] = x[i] === y[j] ? t[i + 1][j + 1] + 1 : Math.max(t[i + 1][j], t[i][j + 1]);
    }
    let i = 0, j = 0;
    while (j < y.length) {
      if (i < x.length && x[i] === y[j]) { i++; j++; }
      else if (i < x.length && t[i + 1][j] >= t[i][j + 1]) i++;
      else out.add(j++);
    }
    return out;
  }

  // Search answers a calculation directly and points to matching starter sheets.
  function suggestions(q) {
    q = q.trim();
    if (q.length < 2) return "";
    let answer = "";
    if (/\d/.test(q) || /\b(today|now|pi)\b/.test(q)) {
      try {
        const r = evaluate(q, { strict: true, imperial: imperialUnits });
        answer = `<a class="card calc-answer" href="${esc(href("q", q))}">${ic("calculator")}<span><span class="small muted">${esc(q)} =</span>
          <b>${esc(r.text)}</b></span><span class="small spacer muted" style="text-align:right">Open in Calculator</span></a>`;
      } catch {}
    }
    const words = wordsOf(q);
    const found = q.length >= 3 ? starters.filter(s => s.id !== "start" && words.every(w => wordsOf(`calculator calculators calc ${s.title} ${s.terms}`).includes(w))) : [];
    const links = found.length ? `<div class="row wrap notice"><a href="#/calculators"><b>Calculator</b></a>${found.map(s => `<a class="backlink" href="${esc(href("starter", s.id))}">${ic(s.icon, "sm")}${esc(s.title)}</a>`).join("")}</div>` : "";
    return answer + links;
  }

  function glossaryView(box) {
    box.classList.add("print-units");
    box.innerHTML = `<div class="row wrap calc-head"><input type="search" id="unit-search" aria-label="Search units" placeholder="Search units, symbols or uses" autocomplete="off">
      <button class="btn" id="unit-print">Print tables</button></div><div id="unit-tables"></div>`;
    const search = $("#unit-search");
    const list = units.filter(u => u.example);
    const groups = [...new Set(list.map(u => u.group))];
    const practical = { "US cup": "mL", "metric cup": "mL", "US fl oz": "mL", "imp fl oz": "mL", tbsp: "mL", tsp: "mL", oz: "g", mg: "g",
      "µg": "mg", in: "cm", ft: "in", yd: "m", mi: "km", min: "s", s: "ms", ms: "s", kcal: "kJ", psi: "kPa", mmHg: "kPa", acre: "m²", lb: "kg" };
    const print = $("#unit-print");
    let hints;
    print.onclick = () => {
      const bridge = window.webkit?.messageHandlers?.ark;
      if (bridge) bridge.postMessage("printUnits");
      else window.print();
    };
    search.oninput = () => {
      const q = search.value.trim(), lower = q.toLowerCase();
      const exactly = list.find(u => u.symbol === q);
      const tables = groups.map(group => {
        const inGroup = list.filter(u => u.group === group);
        const rows = inGroup.filter(u => exactly ? u === exactly :
          [u.symbol, ...u.aliases, u.group, u.example].some(s => s.toLowerCase().includes(lower)));
        if (!rows.length) return "";
        return `<table class="simple"><caption>${esc(group)}</caption>
          <thead><tr><th>Unit and aliases</th><th>Equivalent</th><th>Example</th></tr></thead>
          <tbody>${rows.map(u => {
            const to = practical[u.symbol] || (inGroup.find(other => other !== u) || u).symbol;
            const n = u.symbol === "°F" ? 32 : u.kind ? 0 : 1;
            let eq = "";
            try { eq = `≈ ${format(convert(n, u.symbol, to), 9)} ${to}`; } catch {}
            return `<tr><th scope="row">${esc(n)} ${esc(u.symbol)}<span>${esc(u.aliases.join(", "))}</span></th>
              <td>${esc(eq)}</td><td>${esc(u.example)}</td></tr>`;
          }).join("")}</tbody></table>`;
      }).join("");
      print.disabled = !tables;
      $("#unit-tables").innerHTML = tables ? `<h2>Unit equivalents</h2>
        <p class="small">Symbols are case-sensitive where it matters (mW and MW differ). Metric prefixes work on SI units: kPa, µm, GHz. Δ means a difference. Cups and spoons are US customary. Values are rounded for display.</p>
        ${tables}<p class="small muted">${esc(nist)}</p>`
        : `<p role="status">No matches. Try ${esc((hints ??= arkIdeas.rotate("glossary", groups, 2)).join(" or "))}.</p>`;
    };
    search.oninput();
  }

  // The guide to the language: lessons from calculators.js, each example
  // worked out and coloured here, so it always shows what Ark really does.
  const fmt = t => esc(t).replace(/`([^`]+)`/g, "<code>$1</code>");
  const help = `<details class="calc-help" id="calc-guide"><summary>Guide to the calculator language</summary><div class="cg" id="calc-guide-body"></div></details>`;
  function guideHTML() {
    const { guide } = arkCalculators;
    const lesson = (g, i) => {
      const r = arkUnits.evaluateSheet(g.example), pieces = highlight(g.example, r);
      const rows = r.lines.map((l, n) => {
        const code = pieces[n].map(([k, t]) => k ? `<span class="hl-${k}">${esc(t)}</span>` : esc(t)).join("");
        const out = l.kind === "error" ? `<span class="calc-err">${ic("alert", "xs")}${esc(l.error)}</span>`
          : l.kind === "unit" ? `<span class="muted">${esc(l.unit.def ? "1 " + l.name + " = " + l.unit.def : "new unit")}</span>`
          : l.values ? `<b>${esc(l.values.map(v => display(v)).join("  \u00b7  "))}</b>` : "";
        return `<code class="cg-code${l.kind === "error" ? " hl-err" : ""}">${code || " "}</code><span class="cg-res">${out}</span>`;
      }).join("");
      return `<details class="cg-lesson" id="cg-${esc(g.id)}"${i ? "" : " open"}><summary><span class="cg-n">${i + 1}</span><span class="grow">${esc(g.title)}</span>${ic("chevron", "sm")}</summary>
        <p>${fmt(g.intro)}</p>
        <div class="cg-ex">${rows}</div>
        ${g.notes?.length ? `<ul class="cg-notes">${g.notes.map(n => `<li>${fmt(n)}</li>`).join("")}</ul>` : ""}
        ${g.legend ? `<div class="cg-legend">${[["var", "battery", "a name you defined"], ["unit", "kg", "a unit"], ["own", "eggs", "a counted thing or your own unit"],
          ["fn", "sqrt", "a function or today"], ["kw", "to", "a word like to, as or in"], ["num", "12", "a number"], ["note", "# note", "a heading or note"]]
          .map(([k, w, what]) => `<span><code class="hl-${k}">${w}</code> ${what}</span>`).join("")}</div>` : ""}
        <a class="btn small" href="#/calculators?q=${encodeURIComponent(g.example)}&title=${encodeURIComponent(g.title)}" title="Open this example as a new calculation to change and experiment with">${ic("pencil", "sm")}Try it</a></details>`;
    };
    return `<p>The calculator reads plain lines of text, top to bottom. These ${guide.length} short lessons go from a first sum to counting, rates and dates. Every example is worked out live; press Try it to open one as a new calculation and change it.</p>
      <nav class="cg-toc" aria-label="Lessons">${guide.map((g, i) => `<button type="button" class="chip" data-lesson="${esc(g.id)}">${i + 1}. ${esc(g.title)}</button>`).join("")}</nav>
      ${guide.map(lesson).join("")}
      <p class="small muted">Every unit, with its symbol and other names, is in the <a href="#/calculators?tool=glossary">Unit glossary</a>. The Starters at the left are worked examples to copy.</p>`;
  }
  // Opens the guide (and a lesson) wherever it sits on the page.
  function wireGuide(root) {
    const box = $("#calc-guide", root);
    if (!box) return;
    const fill = () => { const b = $("#calc-guide-body", box); if (!b.innerHTML) b.innerHTML = guideHTML(); };
    box.addEventListener("toggle", () => { if (box.open) fill(); });
    box.addEventListener("click", e => {
      const b = e.target.closest("[data-lesson]");
      if (!b) return;
      const l = $(`#cg-${CSS.escape(b.dataset.lesson)}`, box);
      l.open = true;
      l.scrollIntoView({ behavior: "smooth", block: "start" });
    });
    return () => { box.open = true; fill(); box.scrollIntoView({ behavior: "smooth", block: "start" }); };
  }

  let flushPending = null, currentURL;
  async function open(params) {
    const live = onScreen();
    await currentStatus();
    if (!live()) return;
    if (params.get("tool") === "glossary") {
      main.innerHTML = `<nav class="row wrap calc-nav"><a href="#/calculators" class="backlink">${ic("arrow-left", "sm")}Calculator</a></nav>
        <div id="calc-editor"><h1>Unit glossary</h1><div id="calc-units"></div></div>`;
      return glossaryView($("#calc-units"));
    }
    const saved = await api("/api/saved/sheets");
    if (!live()) return;
    const sheets = saved.sheets || [], folders = saved.folders || [];
    // What to open: a saved sheet, a starter copy, a calculation from search, or the last sheet.
    const starter = starters.find(s => s.id === params.get("starter"));
    let sheet = sheets.find(s => s.id === params.get("sheet"));
    if (params.get("q")) sheet = { id: "", title: params.get("title") || "", text: params.get("q") + "\n" };
    else if (starter) sheet = { id: "", title: starter.title, text: starter.text, starter };
    else if (params.has("new")) sheet = { id: "", title: "", text: "", folder: params.get("folder") || "" };
    else if (params.has("draft")) {
      let h = null;
      try { h = JSON.parse(sessionStorage.getItem(handoffKey)); } catch {}
      if (h?.text) sheet = { id: "", title: h.title || "", text: h.text, chat: h.chat || "", drafted: true };
    }
    if (!sheet && params.has("sheet")) throw Error("This calculation is missing or unreadable. Check the file in Documents.");
    if (!sheet) sheet = sheets[0] || { id: "", title: starters[0].title, text: starters[0].text, starter: starters[0] };
    if (sheet.id && !params.has("sheet")) history.replaceState(null, "", href("sheet", sheet.id));
    render(sheet, sheets, params.has("ai"), folders);
  }

  function render(sheet, sheets, askFirst, folders = []) {
    const canAsk = aiReady();
    const featured = arkIdeas.rotate("starters", starters.slice(1), 3);
    const others = starters.slice(1).filter(s => !featured.includes(s));
    const starterLink = s => `<a class="calc-item${sheet.starter === s ? " on" : ""}" href="${esc(href("starter", s.id))}" title="${esc(s.purpose)}">${ic(s.icon, "sm")}<span>${esc(s.title)}</span></a>`;
    const shut = new Set(JSON.parse(profileLocal.getItem(secKey) || "[]")); // closed sections of the list
    const sec = (key, title, body, extra = "") => `<section class="calc-sec${shut.has(key) ? " shut" : ""}" data-sec="${key}">
      <div class="calc-sec-h"><button type="button" class="calc-sec-t" aria-expanded="${!shut.has(key)}">${ic("chevron", "xs")}${esc(title)}</button>${extra}</div>${body}</section>`;
    main.innerHTML = `<div class="calc-page${profileLocal.getItem(sideKey) === "shut" ? " side-shut" : ""}">
      <aside class="calc-side" data-resize="right" data-resize-key="calc-sheets" data-resize-min="170" data-resize-max="40%" data-resize-label="Drag to change the width of the calculation list">
        <div class="calc-new-row"><a class="btn small" href="#/calculators?new=1">${ic("plus", "sm")}New calculation</a>
        ${canAsk ? `<a class="btn small" href="#/calculators?new=1&ai=1" title="Describe what to work out and the assistant drafts the calculation">${ic("message", "sm")}Draft with assistant</a>` : ""}</div>
        ${sec("mine", "Your calculations", '<div class="calc-list" id="calc-mine"></div>', `<button type="button" class="icon-btn calc-newfold" id="calc-newfold" title="New folder" aria-label="New folder">${ic("folder-plus", "sm")}</button>`)}
        ${sec("starters", "Starters", `<div class="calc-list" id="calc-starters">${[starters[0], ...featured].map(starterLink).join("")}
          <details${others.includes(sheet.starter) ? " open" : ""}><summary class="calc-item">More starters</summary>${others.map(starterLink).join("")}</details></div>`)}
        ${sec("reference", "Reference", `<div class="calc-list"><button type="button" class="calc-item" id="calc-guide-link">${ic("help", "sm")}<span>Guide to the language</span></button><a class="calc-item" href="#/calculators?tool=glossary">${ic("book", "sm")}<span>Unit glossary</span></a></div>`)}
      </aside>
      <section class="calc-main">
        <div class="row calc-top"><button class="icon-btn" id="calc-side-toggle" title="Show or hide the calculation list" aria-label="Show or hide the calculation list">${ic("sidebar")}</button><input id="calc-title" aria-label="Calculation name" placeholder="${esc(titleFrom(sheet.text) || "Untitled calculation")}" value="${esc(sheet.title)}" autocomplete="off">
          <span id="calc-status" class="small muted" role="status"></span>
          ${canAsk ? `<button class="btn small" id="calc-ai-toggle" aria-expanded="false" title="Ask the assistant to draft or change this calculation">${ic("message", "sm")}Assistant</button>` : ""}
          <button class="icon-btn" id="calc-copy" title="Copy the calculation with its results" aria-label="Copy the calculation with its results">${ic("copy")}</button>
          <button class="btn small" id="calc-files">File</button><button class="icon-btn" id="calc-delete" title="Delete this calculation" aria-label="Delete this calculation"${sheet.id ? "" : " hidden"}>${ic("trash")}</button></div>
        ${sheet.starter ? `<p class="small muted calc-note">${esc(sheet.starter.purpose)} Your changes save as a new calculation.${sheet.starter.guide ? ` Related guide · <a href="#/learn?g=${esc(sheet.starter.guide)}">${esc(sheet.starter.guideTitle)}</a>` : ""}</p>` : ""}
        ${sheet.drafted ? `<p class="small muted calc-note">Drafted by the assistant. Your changes save as a new calculation.</p>` : ""}
        ${canAsk ? `<form class="card calc-ai" id="calc-ai" hidden>
          <div id="calc-ai-log" aria-live="polite"></div>
          <div class="calc-ai-ask"><textarea id="calc-ai-q" rows="2" aria-label="What should the assistant work out or change?"></textarea>
            <button class="btn primary" id="calc-ai-go"></button></div>
          <div class="calc-ideas" id="calc-ideas"></div>
          <div class="small muted calc-ai-foot"><span>A local AI model drafts the calculation. Ark runs each line and sends errors back to the model for correction. Check the inputs before relying on the result.</span><span id="calc-ai-link"></span></div>
        </form>` : ""}
        <div class="notice calc-review" id="calc-review" hidden></div>
        <div class="calc-sheet"><div class="calc-edit" data-resize="right" data-resize-key="calc-split" data-resize-min="160" data-resize-max="85%" data-resize-label="Drag to change how much room the results get"><pre id="calc-hl" aria-hidden="true"></pre><textarea id="calc-text" wrap="off" spellcheck="false" autocapitalize="off" autocomplete="off" aria-label="Calculation">${esc(sheet.text)}</textarea></div>
          <div id="calc-results" aria-hidden="true"></div></div>
        <section class="card" id="calc-detail" aria-live="polite"></section>
        ${help}
      </section></div>`;

    // Your calculations: folders, which open and close, then calculations, newest first.
    const mine = $("#calc-mine");
    const openFolds = new Set(JSON.parse(profileLocal.getItem(foldKey) || "[]"));
    const saveFolds = () => profileLocal.setItem(foldKey, JSON.stringify([...openFolds]));
    const list = () => {
      const known = new Set(folders.map(f => f.id)), home = s => known.has(s.folder) ? s.folder : "";
      const kids = id => folders.filter(f => (f.parent || "") === id);
      const under = id => [id, ...kids(id).flatMap(f => under(f.id))];
      const cur = sheets.find(s => s.id === sheet.id);
      for (let f = cur && folders.find(x => x.id === home(cur)); f; f = folders.find(x => x.id === f.parent)) openFolds.add(f.id); // keep the open one in view
      const pad = d => `style="padding-left:${8 + d * 14}px"`;
      const more = (kind, id, what) => `<button type="button" class="conv-more" data-more-${kind}="${esc(id)}" aria-label="More actions for this ${what}">${ic("more", "sm")}</button>`;
      const item = (s, d) => `<a class="calc-item${s.id === sheet.id ? " on" : ""}" draggable="true" data-sheet="${esc(s.id)}" ${pad(d)} href="${esc(href("sheet", s.id))}" title="${esc(s.title)}">${ic("calculator", "sm")}<span>${esc(s.title)}</span>${more("sheet", s.id, "calculation")}</a>`;
      const folder = (f, d) => {
        const ids = new Set(under(f.id)), n = sheets.filter(s => ids.has(home(s))).length, open = openFolds.has(f.id);
        return `<div class="cfold calc-fold${open ? " open" : ""}" draggable="true" data-fold="${esc(f.id)}" ${pad(d)} role="button" tabindex="0" aria-expanded="${open}" title="${esc(f.name)}">${ic("chevron", "xs")}${ic("folder", "sm")}<span class="grow">${esc(f.name)}</span><span class="small muted">${n || ""}</span>${more("fold", f.id, "folder")}</div>`
          + (open ? level(f.id, d + 1) || `<div class="small muted calc-empty" ${pad(d + 1)}>Empty</div>` : "");
      };
      const level = (id, d) => kids(id).map(f => folder(f, d)).join("") + sheets.filter(s => home(s) === id).map(s => item(s, d)).join("");
      mine.innerHTML = level("", 0) || '<p class="small muted calc-empty">Calculations save as you type.</p>';
    };
    list();
    const text = $("#calc-text"), hl = $("#calc-hl"), results = $("#calc-results"), detail = $("#calc-detail"), status = $("#calc-status"), title = $("#calc-title");
    let sheetResult = null, current = -1, review = null, fresh = new Set(), chat = sheet.chat || "";

    function resultHTML(l) {
      if (l.kind === "error") return `<span class="calc-err" title="${esc(l.error)}">${ic("alert", "xs")}${esc(l.error)}</span>`;
      if (l.kind === "unit") return `<span class="muted">${esc(l.unit.def ? "1 " + l.name + " = " + l.unit.def : "new unit")}</span>`;
      if (!l.values) return "";
      const fresh = l.newUnits?.length ? `<span class="calc-new" title="${esc(l.newUnits.map(u => u.symbol).join(", "))}: counted only, never converted">new unit</span>` : "";
      return `${fresh}<b class="${l.kind === "assign" && !l.label ? "calc-var" : ""}">${esc(l.values.map(v => display(v)).join("  ·  "))}</b>`;
    }
    function lineAt(pos) { return text.value.slice(0, pos).split("\n").length - 1; }
    function size() {
      text.style.height = "auto";
      text.style.height = Math.max(text.scrollHeight, 240) + "px";
    }
    function recalc() {
      if (!text.value && !text.placeholder) text.placeholder = "Try " + arkIdeas.pick("expression")[0];
      try { sheetResult = evaluateSheet(text.value); }
      catch (e) { sheetResult = { lines: text.value.split("\n").map(() => ({ kind: "blank" })), units: [], vars: new Map() }; status.textContent = e.message; }
      paint();
      results.innerHTML = sheetResult.lines.map((l, n) => `<div class="calc-row${n === current ? " on" : ""}${fresh.has(n) ? " calc-added" : ""}" data-line="${n}">${resultHTML(l)}</div>`).join("");
      text.classList.toggle("calc-reviewing", !!review);
      size();
      showDetail();
    }
    // The coloured copy of the text behind the textarea: names, units, numbers, notes.
    function paint() {
      let pieces = [];
      try { pieces = highlight(text.value, sheetResult); } catch {}
      hl.innerHTML = pieces.map((p, n) => {
        const html = p.map(([k, t]) => k ? `<span class="hl-${k}">${esc(t)}</span>` : esc(t)).join("");
        return sheetResult.lines[n]?.kind === "error" ? `<span class="hl-err">${html}</span>` : html;
      }).join("\n") + "\n";
      hl.scrollLeft = text.scrollLeft;
    }
    function showDetail() {
      const n = lineAt(text.selectionStart);
      if (current !== n) {
        $(`.calc-row.on`, results)?.classList.remove("on");
        results.children[n]?.classList.add("on");
        current = n;
      }
      const l = sheetResult?.lines[n];
      const src = text.value.split("\n")[n] || "";
      let body = "";
      if (!l || l.kind === "blank" || l.kind === "comment") {
        body = `<p class="muted small">Click a line to see its result in other units and how it was worked out.</p>`;
      } else if (l.kind === "error") {
        body = `<div class="calc-err-full">${ic("alert", "sm")}${esc(l.error)}</div>`;
      } else {
        const v = l.value;
        const eq = l.kind === "unit" ? [] : equivalents(v, sheetResult.units, 8);
        body = `${l.label || l.name ? `<div class="small muted">${esc(l.label || l.name)}</div>` : ""}
          <div class="calc-big">${l.kind === "unit" ? esc(l.unit.def ? `1 ${l.name} = ${l.unit.def}` : `${l.name} is a new counted unit`) : esc(l.values.map(x => display(x, 12)).join("  ·  "))}
          ${l.kind === "unit" ? "" : `<button class="icon-btn" id="calc-copy-one" title="Copy result" aria-label="Copy result">${ic("copy", "sm")}</button>`}</div>
          ${eq.length ? `<div class="calc-eq">${eq.map(e => e.target
            ? `<button class="chip" data-target="${esc(e.target)}" title="Show this line in ${esc(e.target)}">${esc(e.text)}</button>`
            : `<span class="chip">${esc(e.text)}</span>`).join("")}</div>` : ""}
          ${l.newUnits?.length ? `<p class="small muted">${esc(l.newUnits.map(u => u.symbol).join(", "))} ${l.newUnits.length > 1 ? "are new units" : "is a new unit"} in this calculation. Counted things convert only to themselves; define a size with <code>unit name = amount</code>.</p>` : ""}
          ${l.steps?.length ? `<h4>How it was worked out</h4>${l.steps.map(s => `<div class="small calc-step">${esc(s)}</div>`).join("")}` : ""}`;
      }
      const names = [...sheetResult.vars].slice(-40);
      const own = sheetResult.units.filter(u => u.custom);
      const defined = names.length || own.length ? `<details class="calc-defs"${detail.querySelector(".calc-defs[open]") ? " open" : ""}><summary class="small">In this calculation · ${names.length} name${names.length === 1 ? "" : "s"}${own.length ? `, ${own.length} unit${own.length === 1 ? "" : "s"}` : ""}</summary>
        <table class="simple small">${names.map(([k, v]) => `<tr><th scope="row">${esc(k)}</th><td>${esc(display(v))}</td></tr>`).join("")}
        ${own.map(u => `<tr><th scope="row">${esc(u.symbol)}</th><td class="muted">${esc(u.def ? "unit · " + u.def : "counted unit")}</td></tr>`).join("")}</table></details>` : "";
      detail.innerHTML = `<div class="small muted calc-src">Line ${n + 1}${src.trim() ? " · " + esc(src.trim()) : ""}</div>${body}${defined}`;
      const copyOne = $("#calc-copy-one", detail);
      if (copyOne) copyOne.onclick = () => copy(l.values.map(x => display(x, 12)).join(", "));
    }
    function copy(s) {
      navigator.clipboard?.writeText(s).then(() => toast("Copied"), () => toast("Couldn’t copy"));
    }
    detail.onclick = e => {
      const b = e.target.closest("[data-target]");
      if (!b) return;
      // Show this line in the chosen unit: replace any "to …" already on it.
      const lines = text.value.split("\n");
      const n = current, line = lines[n];
      const [code, comment = ""] = line.split(/(?=\s#)/);
      lines[n] = code.replace(/\s+(to|as|->)\s+[^#]*$/, "").trimEnd() + " to " + b.dataset.target + comment;
      text.value = lines.join("\n");
      const end = lines.slice(0, n + 1).join("\n").length;
      text.setSelectionRange(end, end);
      text.focus();
      changed();
    };
    results.onclick = e => {
      const row = e.target.closest(".calc-row");
      if (!row) return;
      const n = +row.dataset.line, lines = text.value.split("\n");
      const end = lines.slice(0, n + 1).join("\n").length;
      text.focus();
      text.setSelectionRange(end, end);
      showDetail();
    };
    // Results line up with the lines they belong to.
    text.onscroll = () => { results.scrollTop = text.scrollTop; hl.scrollLeft = text.scrollLeft; hl.scrollTop = text.scrollTop; };

    // Save changes as you type.
    let timer = 0, chain = Promise.resolve(), id = sheet.id, failure;
    const live = onScreen(), initialURL = location.hash;
    currentURL = () => id ? href("sheet",id) : initialURL;
    function save() {
      clearTimeout(timer);
      timer = 0;
      const body = { title: title.value.trim() || titleFrom(text.value) || "Untitled calculation", text: text.value, chat, folder: sheet.folder || "" };
      status.textContent = "Saving…";
      chain = chain.then(async () => {
        try {
          const saved = await api("/api/saved/sheets", { ...body, id, revision:sheet.revision });
          failure = null;
          sheet.revision = saved.revision;
          sheet.folder = saved.folder;
          if (!live()) { id = saved.id; return; }
          if (title.value.trim() === body.title && saved.title !== body.title) title.value = saved.title;
          if (!id) {
            id = saved.id;
            if (location.hash === initialURL) history.replaceState(null, "", href("sheet", id));
            sheet.id = id;
            delete sheet.starter;
            $$(".calc-item.on", $("#calc-starters")).forEach(a => a.classList.remove("on"));
            const del = $("#calc-delete");
            del.hidden = false;
          }
          sheets = [saved, ...sheets.filter(s => s.id !== saved.id)];
          if (main.contains(mine)) list();
          if (!timer && main.contains(status)) status.textContent = "Saved";
        } catch (err) {
          failure = err;
          if (main.contains(status)) status.textContent = "Not saved: " + err.message;
        }
      });
    }
    function changed() {
      if (review) settle(true);
      recalc();
      if (!text.value.trim() && !id) return;
      status.textContent = "";
      clearTimeout(timer);
      timer = setTimeout(save, 600);
    }
    text.oninput = changed;
    title.oninput = () => { status.textContent = ""; clearTimeout(timer); timer = setTimeout(save, 600); };
    title.onkeydown = e => { if (e.key === "Enter") { e.preventDefault(); text.focus(); } };
    text.onkeyup = text.onclick = () => showDetail();
    text.onkeydown = e => {
      if (e.key === "Tab" && !e.shiftKey && !e.metaKey && !e.ctrlKey) {
        e.preventDefault();
        document.execCommand("insertText", false, "  ");
      }
    };
    const settled = async () => { if (timer) save(); await chain; if (failure) throw failure; };
    flushPending = settled;
    $("#calc-files").onclick = e => {
      const base = title.value.trim() || titleFrom(text.value) || "Calculation";
      popMenu(e.currentTarget, [
        ["Save a copy…", () => saveTextFile(base + " copy",text.value,".calc.txt",sheet.folder).then(result => {
          if (live() && result?.id) api("/api/saved/sheets").then(data => { sheets = data.sheets; folders = data.folders; if (live()) list(); }).catch(documentError);
        }).catch(documentError)],
        ["Save with results…", () => saveTextFile(base + " results", withResults(text.value,sheetResult),".txt",sheet.folder).catch(documentError)],
        ["Show in Finder", () => settled().then(() => inFinder(id || sheet.folder || "")).catch(documentError)],
        ["Documents", () => { location.hash = documentURL(sheet.folder); }],
      ]);
    };
    $("#calc-copy").onclick = () => copy(withResults(text.value, sheetResult));
    const del = $("#calc-delete");
    del.onclick = async () => {
      const name = title.value.trim() || titleFrom(text.value) || "this calculation";
      if (!await modal({ title: `Delete ${name}?`, body: "The calculation and everything written in it will be removed.", ok: "Delete", danger: true })) return;
      clearTimeout(timer);
      timer = 0;
      try {
        await chain;
        await api("/api/saved/sheets/remove", { id });
        toast("Calculation deleted");
        location.hash = "#/calculators?new=1";
      } catch (err) { toast(err.message, 5000); }
    };
    // ---------- The list: sections, hiding it, and organizing ----------
    const page = $(".calc-page", main), sideBtn = $("#calc-side-toggle");
    const sideLabel = () => { sideBtn.title = page.classList.contains("side-shut") ? "Show the calculation list" : "Hide the calculation list"; };
    sideLabel();
    sideBtn.onclick = () => {
      const hide = page.classList.toggle("side-shut");
      if (hide) profileLocal.setItem(sideKey, "shut"); else profileLocal.removeItem(sideKey);
      sideLabel();
    };
    const showGuide = wireGuide(main);
    $("#calc-guide-link").onclick = showGuide;
    $$(".calc-sec-t", main).forEach(b => b.onclick = () => {
      const box = b.closest(".calc-sec"), closed = box.classList.toggle("shut");
      b.setAttribute("aria-expanded", !closed);
      profileLocal.setItem(secKey, JSON.stringify($$(".calc-sec.shut", main).map(x => x.dataset.sec)));
    });
    {
      const findSheet = sid => sheets.find(s => s.id === sid), findFold = fid => folders.find(f => f.id === fid);
      const refresh = async () => {
        const saved = await api("/api/saved/sheets").catch(() => null);
        if (!saved || !main.contains(mine)) return;
        sheets = saved.sheets || [];
        folders = saved.folders || [];
        list();
      };
      const act = p => p.catch(e => toast(e.message, 5000)).then(refresh);
      const moveSheet = (sid, folder) => { if ((findSheet(sid)?.folder || "") !== folder) act(api("/api/saved/sheets/move", { id: sid, folder })); };
      const moveFold = (fid, parent) => { const f = findFold(fid); if (f && fid !== parent && (f.parent || "") !== parent) act(api("/api/saved/sheets/folders", { ...f, parent })); };
      const toggleFold = fid => { if (!openFolds.delete(fid)) openFolds.add(fid); saveFolds(); list(); };
      const newFolder = async (parent = "") => {
        const name = await askName("New folder");
        if (!name) return;
        if (parent) openFolds.add(parent);
        act(api("/api/saved/sheets/folders", { name, parent }).then(f => { openFolds.add(f.id); saveFolds(); }));
      };
      const removeSheet = async s => {
        if (!await modal({ title: `Delete “${s.title}”?`, body: "The calculation and everything written in it will be removed. This can’t be undone.", ok: "Delete", danger: true })) return;
        if (s.id === id) { clearTimeout(timer); timer = 0; await chain; }
        try {
          await api("/api/saved/sheets/remove", { id: s.id });
          toast("Calculation deleted");
          if (s.id === id) return void (location.hash = "#/calculators?new=1");
        } catch (err) { toast(err.message, 5000); }
        refresh();
      };
      const sheetMenu = (btn, sid) => { const s = findSheet(sid); if (s) popMenu(btn, [
        ["Rename\u2026", async () => {
          const name = await askName("Rename calculation", s.id === id ? title.value.trim() || s.title : s.title);
          if (!name) return;
          if (s.id === id) {
            title.value = name;
            save();
          } else act(api("/api/saved/sheets/rename", { id: s.id, title: name }));
        }],
        ["Duplicate", async () => {
          try {
            await settled();
            const dup = await api("/api/saved/sheets/copy", { id: s.id });
            location.hash = href("sheet", dup.id);
          } catch (err) { toast(err.message, 5000); }
        }],
        ["Show in Finder", () => inFinder(s.id)],
        ["Copy with results", () => copy(s.id === id ? withResults(text.value, sheetResult) : withResults(s.text))],
        ["Move to folder\u2026", async () => {
          if (!folders.length) return toast("Make a folder first, with the folder button above the list.");
          const to = await chooseFolder(`Move “${s.title}”`, folders, s.folder || "");
          if (to !== null) { if (to) { openFolds.add(to); saveFolds(); } moveSheet(s.id, to); }
        }],
        ["Delete\u2026", () => removeSheet(s)]]); };
      const foldMenu = (btn, fid) => { const f = findFold(fid); if (f) popMenu(btn, [
        ["New calculation here", () => { location.hash = `#/calculators?new=1&folder=${encodeURIComponent(f.id)}`; }],
        ["New folder inside\u2026", () => newFolder(f.id)],
        ["Rename\u2026", async () => { const name = await askName("Rename folder", f.name); if (name) act(api("/api/saved/sheets/folders", { ...f, name })); }],
        ["Move to folder\u2026", async () => { const to = await chooseFolder(`Move “${f.name}”`, folders, f.parent || "", f.id); if (to !== null) moveFold(f.id, to); }],
        ["Delete folder\u2026", async () => { if (await modal({ title: `Delete “${f.name}”?`, body: "All files and folders in this Documents folder move up one level, including maps and bookmarks.", ok: "Delete", danger: true })) act(api("/api/saved/sheets/folders/remove", { id: f.id })); }]]); };
      $("#calc-newfold").onclick = () => newFolder();
      mine.onclick = e => {
        const m = e.target.closest(".conv-more");
        if (m) { e.preventDefault(); return m.dataset.moreSheet ? sheetMenu(m, m.dataset.moreSheet) : foldMenu(m, m.dataset.moreFold); }
        const f = e.target.closest("[data-fold]");
        if (f) toggleFold(f.dataset.fold);
      };
      mine.onkeydown = e => { if (e.target.dataset?.fold && (e.key === "Enter" || e.key === " ")) { e.preventDefault(); toggleFold(e.target.dataset.fold); } };
      // Drag a calculation or folder onto a folder to file it there, or onto the list to take it out.
      const target = e => e.target.closest?.(".calc-fold") || mine;
      const clear = () => $$(".over", mine.parentNode).forEach(x => x.classList.remove("over"));
      mine.ondragstart = e => {
        const c = e.target.closest?.("[data-sheet]"), f = e.target.closest?.("[data-fold]");
        if (c) e.dataTransfer.setData("text/ark-calc", c.dataset.sheet); else if (f) e.dataTransfer.setData("text/ark-calc-fold", f.dataset.fold);
      };
      mine.ondragover = e => { if (![...e.dataTransfer.types].some(t => t.startsWith("text/ark-calc"))) return; e.preventDefault(); clear(); target(e).classList.add("over"); };
      mine.ondragleave = e => { if (!mine.contains(e.relatedTarget)) clear(); };
      mine.ondragend = clear;
      mine.ondrop = e => {
        clear();
        const to = target(e).dataset.fold || "", c = e.dataTransfer.getData("text/ark-calc"), f = e.dataTransfer.getData("text/ark-calc-fold");
        if (!c && !f) return;
        e.preventDefault();
        if (to) { openFolds.add(to); saveFolds(); }
        if (c) moveSheet(c, to); else moveFold(f, to);
      };
    }

    // ---------- The assistant ----------
    const ai = $("#calc-ai"), bar = $("#calc-review");
    let refreshAssistant;
    function settle(keep) {
      if (!review) return;
      if (!keep) {
        text.value = review.text;
        title.value = review.title;
      }
      review = null;
      fresh = new Set();
      bar.hidden = true;
      recalc();
      if (!keep) refreshAssistant?.();
      if (keep && (id || text.value.trim())) save();
    }
    // A draft replaces the sheet until it is kept (or edited) or undone.
    function propose(draft, reply) {
      const before = { text: text.value, title: title.value };
      review = before;
      fresh = changedLines(before.text, draft.text);
      text.value = draft.text;
      if (!before.title.trim()) title.value = draft.title;
      recalc();
      const n = sheetResult.lines.filter(l => l.kind === "error").length;
      bar.hidden = false;
      bar.innerHTML = `<div class="row wrap"><span class="spacer"><b>${before.text.trim() ? "The assistant changed this calculation" : "The assistant drafted this calculation"}</b>
        <span class="small muted">${fresh.size ? `${fresh.size} line${fresh.size === 1 ? "" : "s"} new or changed, marked at the side. ` : ""}${n ? `${n} line${n === 1 ? "" : "s"} still need${n === 1 ? "s" : ""} attention.` : "Ark worked out every line."}</span></span>
        <button class="btn small primary" data-keep>${ic("check", "sm")}Keep</button><button class="btn small" data-undo>${ic("undo", "sm")}Undo</button></div>`;
      $("[data-keep]", bar).onclick = () => { settle(true); toast("Calculation saved"); };
      $("[data-undo]", bar).onclick = () => settle(false);
    }
    if (ai) {
      const toggle = $("#calc-ai-toggle"), log = $("#calc-ai-log"), q = $("#calc-ai-q"), go = $("#calc-ai-go"), list = $("#calc-ideas");
      let asking = false, wasEmpty;
      const link = () => { $("#calc-ai-link").innerHTML = chat ? `<a href="#/ask?c=${esc(chat)}">Open the conversation</a>` : ""; };
      const ready = (refresh = false) => {
        if (ai.hidden) return;
        const empty = !text.value.trim();
        go.textContent = asking ? "Working…" : empty ? "Draft" : "Revise";
        go.disabled = asking;
        list.hidden = asking;
        if (!asking && (refresh || empty !== wasEmpty)) {
          wasEmpty = empty;
          const examples = arkIdeas.pick(empty ? "draft" : "revise", empty ? 5 : 3);
          q.placeholder = (empty ? "Try “" : "Ask for a change, like “") + examples.pop() + "”";
          list.innerHTML = examples.map(t => `<button type="button" class="chip">${esc(t)}</button>`).join("")
            + `<button type="button" class="btn small" data-more-ideas>${ic("shuffle", "sm")}More ideas</button>`;
        }
        link();
      };
      refreshAssistant = ready;
      const show = on => {
        ai.hidden = !on;
        toggle.setAttribute("aria-expanded", on);
        toggle.classList.toggle("active", on);
        if (on) { ready(true); q.focus(); }
      };
      toggle.onclick = () => show(ai.hidden);
      text.addEventListener("input", () => { if (!asking && !text.value.trim() !== wasEmpty) ready(); });
      list.onclick = e => {
        if (e.target.closest("[data-more-ideas]")) { ready(true); $("[data-more-ideas]", list).focus(); return; }
        const b = e.target.closest(".chip");
        if (b) { q.value = b.textContent; ai.requestSubmit(); }
      };
      q.onkeydown = e => { if (e.key === "Enter" && !e.shiftKey) { e.preventDefault(); ai.requestSubmit(); } };
      const progress = (asked, m, waiting) => {
        const steps = (m?.steps || []).filter(s => !/^Loading/.test(s) || !m.text);
        log.innerHTML = `<div class="calc-ai-q">${esc(asked)}</div>
          ${waiting ? `<div class="small muted">${ic("clock", "xs")}${esc(waiting)}</div>` : ""}
          ${steps.length ? `<div class="calc-ai-steps small muted">${steps.map(s => `<div>${esc(s)}</div>`).join("")}</div>` : ""}
          ${m?.text ? `<div class="calc-ai-reply">${renderMarkdown(m.text, m.sources)}</div>` : ""}
          ${m?.memory ? memoryNotice(m.memory) : m?.error ? `<div class="notice error small">${esc(m.error)}</div>` : ""}`;
      };
      ai.onsubmit = e => { e.preventDefault(); askCalculator(q.value.trim()); };
      async function askCalculator(asked, retry) {
        if (!asked || asking) return;
        if (review) settle(true); // build on the draft that is showing
        asking = true;
        chat ||= newConversationId();
        ready();
        progress(asked, null, "Sending…");
        try {
          if (retry) await api(`/api/conversations/${chat}/retry`, retry);
          else await api(`/api/conversations/${chat}/send`, { model: profileLocal.getItem("ark.model") || state.status.llm.default || "", text: asked, imperial: unitPreferences(),
            calc: { title: title.value.trim() || titleFrom(text.value), text: text.value } });
        } catch (err) {
          asking = false;
          ready();
          return progress(asked, { error: err.message });
        }
        if (!retry) q.value = "";
        if (id) save(); // remember which conversation revises this sheet
        watchChat(chat, ev => {
          if (ev.type !== "chat" || !main.contains(log)) return;
          const m = ev.chat?.at(-1);
          if (!m) return;
          if (m.role === "user") return progress(asked, null, m.queued && ev.state !== "answering" ? "Waiting for the assistant to finish another answer…" : "Starting…");
          progress(asked, m, m.pending && !m.text ? (m.thinking ? "Thinking it through…" : !(m.steps || []).length ? "Starting…" : "") : "");
          if (m.pending) return;
          unwatchChat();
          asking = false;
          api(`/api/conversations/${chat}/read`, {}).catch(() => {});
          if (m.memory) log.onclick = e => {
            const choice = memoryChoice(e);
            if (choice) askCalculator(asked, choice);
          };
          if (m.sheet) propose(m.sheet, m.text);
          ready(true);
          if (!m.sheet && !m.error) log.insertAdjacentHTML("beforeend", '<p class="small muted">The assistant didn’t write a calculation this time. Try describing the numbers you have and what you want to know.</p>');
        });
      }
      if (askFirst || (canAsk && !sheet.id && !text.value.trim())) show(true);
    }

    recalc();
    if (!sheet.text && ai?.hidden !== false) text.focus();
  }
  window.addEventListener("pagehide", () => flushPending?.().catch(() => {}));
  return { open, suggestions, openDraft, draftCard, currentURL: () => currentURL?.() || "#/calculators", discard() { flushPending = null; }, async flush(leaving = false) {
    const pending = flushPending;
    if (pending) await pending();
    if (leaving && flushPending === pending) flushPending = null;
  } };
})();
