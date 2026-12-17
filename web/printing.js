"use strict";
function manualActions() {
  return `<button id="print-article" class="btn small">${ic("printer","sm")}Print</button>
    <button id="clip-article" class="btn small">${ic("plus","xs")}Add to manual</button>`;
}

async function sourceLicense(link) {
  const library = await api("/api/library");
  const path = new URL(link, location.origin).pathname;
  const item = library.books.find(b => link.startsWith(b.link + "/") || link === b.link) ||
    library.docs.find(d => new URL(d.link, location.origin).pathname === path);
  if (!item?.itemId) return "";
  return library.licenses[item.itemId] || (await loadCatalog()).items.find(c => c.id === item.itemId)?.license || "";
}

// Read visible text only. No nodes, markup, scripts or external resources
// from the reader are inserted into the workspace or the print document.
function readerManualActions(frame, cur, page, stale) {
  async function capture(print) {
    let doc;
    try { doc = frame.contentDocument; } catch {}
    const link = cur.link;
    const source = { title: doc?.title || cur.title || link.split("/").pop(), link: stableLink(link) };
    const pdf = /\.pdf(?:[?#]|$)/i.test(link) || doc?.contentType === "application/pdf" || doc?.querySelector('embed[type="application/pdf"]');
    if ((doc && doc === stale()) || doc?.URL === "about:blank" || doc?.readyState === "loading") throw Error("Wait for the page to finish loading.");
    const article = doc?.querySelector("main,[role=main]") || (doc?.querySelectorAll("article").length === 1 && doc.querySelector("article")) || doc?.body;
    const text = pdf ? "" : article?.innerText?.trim();
    const selected = doc?.getSelection();
    const selection = selected?.toString().trim();
    const headings = text ? $$("h1,h2,h3,h4,h5,h6", article).filter(h => h.innerText.trim()) : [];
    const context = selection && headings.filter(h => h.contains(selected.anchorNode) || (h.compareDocumentPosition(selected.anchorNode) & Node.DOCUMENT_POSITION_FOLLOWING)).at(-1)?.innerText;
    const license = doc?.querySelector('meta[name="license"]')?.content || doc?.querySelector('a[rel~="license"]')?.innerText || doc?.querySelector('link[rel~="license"],a[rel~="license"]')?.href;
    source.license = license || await sourceLicense(link).catch(() => "");
    if (print && text) return printArticle(source, text);
    if (pdf) {
      try {
        const url = new URL(link, location.origin);
        if (url.origin !== location.origin || !/^\/(kiwix|files)\//.test(url.pathname)) throw Error("Open a local PDF.");
        const response = await fetch(url, { redirect:"error" });
        if (!response.ok) throw Error("Could not open this PDF.");
        const src = await uploadManual(await response.blob());
        if (!src.pages) throw Error("The viewer did not provide PDF pages.");
        const pages = await choosePages({ ...src, ...source }, page || 1);
        if (!pages.length) return;
        if (print) return printManual({name:source.title,blocks:pages}, (await manualDesk.load()).print);
        return addToManual(pages);
      } catch (e) { return pasteExcerpt(source, print, e.message); }
    }
    if (!text) return pasteExcerpt(source, print, "Ark can’t read this viewer. Paste text here or import a local PDF in Manuals.");
    let choice;
    const ok = await modal({ title:"Add to manual", ok:"Continue",
      body:`<label class="fld">Excerpt<select id="clip-choice">
        ${selection ? '<option value="selected">Selected text</option>' : ""}
        <option value="whole">Whole article</option>
        ${headings.map((h,i) => `<option value="${i}">Section · ${esc(h.innerText)}</option>`).join("")}
        <option value="paste">Paste text…</option></select></label>`,
      onOk: () => { choice = $("#clip-choice").value; } });
    if (!ok) return;
    if (choice === "paste") return pasteExcerpt(source, false);
    let body = text;
    if (choice === "selected") { source.section = context ? "Selection · " + context : "Selection"; body = selection; }
    else if (choice !== "whole") {
      const start = headings[+choice];
      const end = headings.slice(+choice+1).find(h => h.tagName <= start.tagName);
      source.section = start.innerText.trim();
      const range = doc.createRange();
      range.selectNodeContents(article);
      range.setStartBefore(start);
      if (end) range.setEndBefore(end);
      // Range.toString includes scripts and loses paragraph boundaries.
      const sel = doc.getSelection();
      const prior = sel.rangeCount ? sel.getRangeAt(0).cloneRange() : null;
      sel.removeAllRanges(); sel.addRange(range);
      body = sel.toString().trim();
      sel.removeAllRanges(); if (prior) sel.addRange(prior);
    }
    if (!body) return pasteExcerpt(source, false, "This section has no readable text.");
    await addToManual([{ ...source, kind:"excerpt", text:body }]);
  }
  $("#clip-article").onclick = () => capture(false).catch(e => toast(e.message,6000));
  $("#print-article").onclick = () => capture(true).catch(e => toast(e.message,6000));
}
async function pasteExcerpt(source, print, reason = "") {
  let text;
  if (!await modal({ title:print ? "Print text" : "Add to manual", ok:print ? "Print" : "Continue",
    body:`${esc(reason)}<label class="fld">Paste text<textarea id="paste-excerpt" rows="7"></textarea></label>`,
    onOk: () => { text = $("#paste-excerpt").value.trim(); } })) return;
  if (!text) throw Error("Paste some text first.");
  if (print) return printArticle(source,text);
  return addToManual([{ ...source, section:"Pasted text", kind:"excerpt", text }]);
}
function guideManualActions(g) {
  pageBar(`<span class="grow"></span>${manualActions()}`);
  const source = { title:g.title, link:`#/learn?g=${encodeURIComponent(g.id)}`, license:g.license };
  const text = [g.summary, "Safety first", ...g.safety, ...g.stages.flatMap((st,i) => [
    `\n${i+1}. ${st.title}`,st.goal,"Understand",...st.learn,"Read",...st.read.map(x => `${x.title} — ${x.why}`),"Try it",...st.do,st.ready,
  ])].join("\n");
  $("#print-article").onclick = () => printArticle(source,text).catch(e => toast(e.message));
  $("#clip-article").onclick = () => addToManual([{ ...source, kind:"excerpt", text }]).catch(e => toast(e.message));
}
async function printArticle(source, text) {
  const prefs = await manualDesk.load(true).then(d => d.print).catch(() => ({}));
  return printManual({name:source.title, blocks:[{ ...source, kind:"excerpt", text }]}, prefs);
}

function manualCredit(b) {
  const credit = [b.title,b.section,b.link,b.license].filter(Boolean).join(" · ");
  return credit ? `<div class="credit">${esc(credit)}</div>` : "";
}
const printOptions = {
  font: ["Font", ["Georgia","Helvetica","Times","Courier"]],
  size: ["Size (pt)", [10,11,12,14,16,18,20]],
  margin: ["Margins (mm)", [10,15,20,25]],
  paper: ["Paper", ["Letter","A4"]],
};
function printSettings(raw) {
  const p = { font:"Georgia", size:12, margin:15, paper:"Letter", landscape:!!raw.landscape, ink:!!raw.ink };
  for (const [key,[,values]] of Object.entries(printOptions)) if (values.includes(raw[key])) p[key] = raw[key];
  return p;
}
function printControls(raw) {
  const p = printSettings(raw);
  return `<div class="row card print-settings">${Object.entries(printOptions).map(([key,[label,values]]) =>
    `<label>${esc(label)}<select data-pref="${key}">${values.map(v => `<option ${v === p[key] ? "selected" : ""}>${esc(v)}</option>`).join("")}</select></label>`).join("")}
    <label>Orientation<select data-pref="landscape"><option>Portrait</option><option ${p.landscape ? "selected" : ""}>Landscape</option></select></label>
    <label><input type="checkbox" data-pref="ink" ${p.ink ? "checked" : ""}> Low ink</label></div>`;
}
function wirePrintControls(el, d, r) {
  $$("[data-pref]", el).forEach(input => input.onchange = () => {
    const key = input.dataset.pref;
    d.print[key] = key === "ink" ? input.checked : key === "landscape" ? input.selectedIndex === 1 : ["margin","size"].includes(key) ? +input.value : input.value;
    manualDesk.change();
    $(".paper", el).outerHTML = documentHTML(r,d.print);
  });
}
function paperHTML(content, p) {
  const [w,h] = p.paper === "Letter" ? [215.9,279.4] : [210,297];
  const width = p.landscape ? h : w, height = p.landscape ? w : h;
  const style = `--sheet:${width}mm;--edge:${p.margin}mm;--page-height:${height - 2*p.margin}mm;font:${p.size}pt/1.45 ${p.font},serif`;
  return `<article class="paper ${p.ink ? "low-ink" : ""}" style="${esc(style)}">${content}</article>`;
}
function documentHTML(r, raw) {
  return paperHTML(manualContent(r), printSettings(raw));
}
function manualContent(r) {
  const details = [r.model && `Model · ${r.model}`,r.spares && `Spare parts · ${r.spares}`].filter(Boolean).join("\n");
  const first = r.blocks.find(b => b.kind !== "break");
  const firstPDF = first?.kind === "pdf" && !details;
  return `
    ${firstPDF ? "" : `<h1>${esc(r.name)}</h1>`}${details ? `<div class="plain">${esc(details)}</div>` : ""}
    ${r.blocks.map(b => {
      if (b.kind === "break") return `<hr class="page-break">`;
      if (b.kind === "grid") return gridTable(b);
      if (b.kind === "text") return renderMarkdown(b.text || "");
      const image = b.kind === "image" || b.kind === "pdf";
      return `<section class="${b.kind === "pdf" ? "pdf-page" : image ? "photo" : ""}">
        ${firstPDF && b === first ? `<strong>${esc(r.name)}</strong>` : ""}
        ${manualCredit(b)}${image ? `<img src="${esc(assetURL(b,b.page))}" alt="${esc(b.title)}">` : ""}
        <div class="plain">${esc(b.text)}</div></section>`;
    }).join("")}`;
}
async function printManual(record, raw) {
  return printDocument(manualContent(record), raw);
}
async function printDocument(content, raw) {
  const p = printSettings(raw);
  const root = document.createElement("div");
  root.id = "print-copy";
  root.innerHTML = paperHTML(content, p);
  if (!root.querySelector("img,table") && !root.textContent.trim()) throw Error("Nothing to print.");
  if ($("#print-copy")) throw Error("Finish the current print job first.");
  const style = document.createElement("style");
  const native = window.webkit?.messageHandlers?.ark;
  if (!native) style.textContent = `@page { size: ${p.paper} ${p.landscape ? "landscape" : "portrait"}; margin:${p.margin}mm; }`;
  document.head.append(style);
  document.body.append(root);
  function cleanup() {
    root.remove(); style.remove(); document.body.classList.remove("printing");
    window.removeEventListener("afterprint", cleanup);
    window.removeEventListener("ark-print-done", cleanup);
  }
  try {
    await Promise.all($$("img",root).map(img => img.decode().catch(() => { throw Error(`Couldn’t print ${img.alt}. Check the original attachment.`); })));
    await document.fonts.ready;
    document.body.classList.add("printing");
    // Safari and the Mac app use WebKit for pagination.
    if (native || CSS.supports("-webkit-touch-callout", "none") || window.safari) splitPrintTables(root);
    if (native) {
      window.addEventListener("ark-print-done", cleanup);
      native.postMessage({ print:p });
    } else {
      window.addEventListener("afterprint", cleanup);
      window.print();
    }
  } catch (e) { cleanup(); throw e; }
}
// WebKit doesn't repeat thead on subsequent sheets. Measure at the chosen
// print width and make each group a separate table with its own heading.
function splitPrintTables(root) {
  const paper = $(".paper", root);
  const probe = document.createElement("div");
  probe.style.height = "var(--page-height)";
  paper.append(probe);
  const limit = probe.offsetHeight * 0.8;
  probe.remove();
  for (const table of $$("table", paper)) {
    if (!table.tHead || !table.tBodies.length || !table.tBodies[0].rows.length) continue;
    table.classList.add("print-group");
    if (table.offsetHeight < limit) continue;
    const rows = [...table.tBodies[0].rows];
    const heights = rows.map(row => row.getBoundingClientRect().height);
    const header = table.tHead.offsetHeight;
    let used = header, current = table;
    rows.forEach((row,i) => {
      if (used > header && used + heights[i] > limit) {
        const next = table.cloneNode(false);
        next.append(table.tHead.cloneNode(true));
        next.createTBody();
        current.after(next);
        current = next;
        used = header;
      }
      if (current !== table) current.tBodies[0].append(row);
      used += heights[i];
    });
  }
}
