"use strict";
const recordKinds = { document:"Document", note:"Note", equipment:"Equipment", pdf:"PDF collection" };
const blockLabels = { text:"Writing", excerpt:"Excerpt", pdf:"PDF page", image:"Image", attachment:"Attachment", break:"Page break", grid:"Table" };
const writingFile = f => f.kind === "file" && /\.(md|markdown|txt)$/i.test(f.path);
const editableDocument = f => [".document.json",".equipment.json"].includes(f.kind) || writingFile(f);
const recordAPI = "/api/saved/documents/edit";
const readRecord = id => api(recordAPI + "?id=" + encodeURIComponent(id));
const fileURL = id => "#/documents?file=" + encodeURIComponent(id);

// Only the open file is sent. A save in flight advances the expected
// revision even if more edits arrived while it was being written.
const fileEditor = (() => {
  let file, saving, timer, dirty = false, generation = 0, error = "";
  const key = "ark.documentDraft." + crypto.getRandomValues(new Uint32Array(4)).join("-");
  function status() {
    const el = $("#record-status");
    if (!el) return;
    if (!error) {
      // Replacing DOM on every keystroke breaks typing into single-character
      // undo steps in Chromium, even when the label is outside the editor.
      const label = dirty ? "Saving…" : "Saved";
      if (el.childNodes.length !== 1 || el.firstChild.nodeType !== Node.TEXT_NODE) el.textContent = label;
      else if (el.firstChild.data !== label) el.firstChild.data = label;
      return;
    }
    if ($(".warn-text",el)?.textContent === error) return;
    el.innerHTML = `<span class="warn-text">${esc(error)}</span> <button class="btn small" id="retry-save">Retry</button>
      <button class="btn small" id="recover-save">Save a copy</button>`;
    $("#retry-save").onclick = () => flush().catch(() => {});
    $("#recover-save").onclick = () => recover(key,file).catch(documentError);
  }
  function change() {
    dirty = true;
    generation++;
    try { profileLocal.setItem(key,JSON.stringify(file)); }
    catch { toast("Keep this window open until saved. Browser storage is full."); }
    status();
    clearTimeout(timer);
    timer = setTimeout(() => flush().catch(() => {}),450);
  }
  async function flush() {
    clearTimeout(timer);
    if (saving) return saving;
    if (!dirty) return;
    saving = (async () => {
      try {
        while (dirty) {
          const sent = generation;
          const reply = await api(file.tables ? tableAPI : recordAPI,file);
          file.revision = reply.revision;
          if (sent === generation) {
            file.name = reply.name;
            dirty = false;
            error = "";
            profileLocal.removeItem(key);
          }
        }
      } catch (e) { error = e.message; throw e; }
      finally { saving = null; status(); }
    })();
    return saving;
  }
  async function recover(id,draft) {
    if (draft.tables && /\.xlsx$/i.test(draft.name) && !await modal({
      title:"Recover visible sheets?",
      body:"The new workbook will contain visible sheets’ values and formulas. Formatting, hidden sheets and other workbook features stay with the original.",
      ok:"Recover a copy"
    })) return;
    const sent = generation;
    let copy;
    if (draft.tables || draft.kind === "note" && draft.blocks.length === 1 && draft.blocks[0].kind === "text" && /\.(md|markdown|txt)$/i.test(draft.name)) {
      const base = tableStem(draft.name) + " (recovered)", ext = tableExt(draft.name);
      const write = to => draft.tables ? api(tableAPI,{tables:draft.tables,...to})
        : api(documentsAPI,{action:"text",text:draft.blocks[0].text || "",...to});
      try { copy = await write({name:base + ext}); }
      catch (e) {
        if (!/already exists|file exists|choose a shorter/i.test(e.message)) throw e;
        copy = await saveFileAs("Recover a copy",base,ext,write);
        if (!copy || copy.cancelled) return;
      }
    } else {
      copy = await api(recordAPI,{ ...draft,id:"",revision:"",folder:"",name:draft.name + " (recovered)" });
    }
    if (id === key && sent !== generation) return toast("Saved a copy. Your newer edits are still in this window.");
    if (id !== key && profileLocal.getItem(id) !== JSON.stringify(draft)) return toast("Saved a copy. The draft has changed in the other window.");
    profileLocal.removeItem(id);
    if (id === key) { dirty = false; error = ""; }
    if (copy.id) location.hash = fileURL(copy.id);
    else location.hash = documentURL("");
  }
  function drafts() {
    const prefix = (profileID === "default" ? "" : `ark.${profileID}.`) + "ark.documentDraft.";
    return Object.keys(localStorage).filter(k => k.startsWith(prefix)).map(k => "ark.documentDraft." + k.slice(prefix.length)).filter(k => k !== key);
  }
  window.addEventListener("pagehide", () => { if (dirty) flush().catch(() => {}); });
  window.addEventListener("beforeunload", e => { if (dirty) { e.preventDefault(); e.returnValue = ""; } });
  return { change,flush,status,drafts,recover,discard() { dirty = false; error = ""; profileLocal.removeItem(key); },open(r) { file = r; status(); }, current: () => file?.id };
})();

async function editDocument(f,items,live) {
  let r;
  try { r = await readRecord(f.id); }
  catch (e) { return previewFile(f,live,e.message); }
  if (!live()) return;
  main.className = "document-editor";
  main.innerHTML = `${editorHeader(f,items)}<div id="record-body"></div>`;
  wireEditorHeader();
  fileEditor.open(r);
  editRecord($("#record-body"),r,items);
}

function assetURL(b, page = 0) {
  return `/api/saved/assets/${encodeURIComponent(b.asset)}?` + new URLSearchParams({ profile: profileID, page: page || "" });
}
async function uploadAttachment(file, folder) {
  const r = await fetch("/api/saved/assets?" + new URLSearchParams({ name:file.name, folder }), { method: "POST", headers: { "X-Ark": "1", "X-Ark-Profile": profileID }, body: file });
  const info = await r.json();
  if (!r.ok) throw Error(info.error || "Could not save this file.");
  return { ...info, title: file.name, kind: "attachment" };
}
function pdfPages(source, range) {
  const pages = [];
  for (const part of range.split(",")) {
    const m = /^\s*(\d+)(?:\s*-\s*(\d+))?\s*$/.exec(part);
    if (!m || +m[1] < 1 || +m[1] > +(m[2] || m[1]) || +(m[2] || m[1]) > source.pages) throw Error(`Enter pages from 1 to ${source.pages}, like 1, 3-5.`);
    for (let page = +m[1]; page <= +(m[2] || m[1]); page++) {
      if (pages.length >= 5000) throw Error("Choose up to 5,000 pages at once.");
      pages.push({ ...source, kind: "pdf", page, section: `Page ${page}` });
    }
  }
  return pages;
}
async function choosePages(source, page = 1) {
  let range;
  const ok = await modal({ title: source.title, ok: "Use pages",
    body: `<label class="fld">Pages (1–${esc(source.pages)})<input type="text" id="pdf-range" value="${esc(page)}" placeholder="1, 3-5"></label>`,
    onOk: () => { range = $("#pdf-range").value; } });
  return ok ? pdfPages(source, range) : [];
}
function pickDocumentFile(accept, callback) {
  const input = document.createElement("input");
  input.type = "file"; input.accept = accept;
  input.onchange = () => {
    const file = input.files[0];
    if (file) trackWrite(callback(file)).catch(e => toast(e.message, 6000));
  };
  input.click();
}

function documentSections(r) {
  const blocks = [];
  if (r.kind !== "document") {
    const details = [r.name, r.model && `Model · ${r.model}`, r.spares && `Spare parts · ${r.spares}`].filter(Boolean);
    blocks.push({ kind: "excerpt", text: details.join("\n") });
  }
  return blocks.concat(r.blocks);
}
function editRecord(body, r, items) {
  const d = r;
  const file = items.find(f => f.id === r.id);
  const plain = writingFile(file);
  const plainText = plain && /\.txt$/i.test(file.path);

  let preview = false;
  const change = fileEditor.change;
  const controls = ["Writing","Table","Image","PDF pages","Document","Page break","Attach file","From spreadsheet"];
  function draw(focus = -1) {
    body.innerHTML = `${plain ? "" : `<div class="small muted record-kind">${esc(recordKinds[r.kind])}</div>`}
      <div class="row wrap editor-actions"><h1 class="spacer">${esc(r.name)}</h1><button class="btn small" data-rename>Rename</button>
      <button class="btn small" data-finder>${ic("folder","sm")}Show in Finder</button>
      <button class="btn small" data-text-copy>${ic("copy","sm")}${plain ? "Save a copy…" : "Save text as…"}</button><button class="btn small" data-preview>${preview ? "Edit" : "Preview"}</button><button class="btn small primary" data-print>Print / Save PDF</button></div>
      ${preview ? printControls(d.print) + documentHTML(r, d.print) : `
      ${r.kind === "equipment" ? `<div class="card"><label class="fld">Model<input type="text" data-field="model" value="${esc(r.model)}"></label>
      <label class="fld">Spare parts<textarea data-field="spares">${esc(r.spares)}</textarea></label></div>` : ""}
      <div class="row record-add" ${plain ? "hidden" : ""}>${controls.map((name,i) => `<button class="btn small" data-add="${i}">${ic("plus","xs")}${name}</button>`).join("")}</div>
      ${r.blocks.map((b,i) => `<div class="card record-block ${plain ? "standalone-writing" : ""}">
        <div class="row" ${plain ? "hidden" : ""}><b class="spacer">${i+1} · ${esc(blockLabels[b.kind])}</b>
        ${["text","grid"].includes(b.kind) ? `<button class="btn small" data-section-full>${ic("expand","sm")}Full screen</button>` : ""}
        <button class="btn small" data-up ${i ? "" : "disabled"}>Up</button><button class="btn small" data-down ${i+1 === r.blocks.length ? "disabled" : ""}>Down</button>
        <button class="btn small danger" data-remove>Remove</button></div>
        ${b.kind === "grid" ? '<section class="sheet-grid"></section>' : b.kind === "break" ? "" :
          b.kind === "text" ? '<section class="writing-editor"></section>' : `
          ${b.asset ? `<div class="row"><a download="${esc(b.title)}" href="${esc(assetURL(b))}">${esc(b.title)}</a>
            ${b.pages ? `<button class="btn small" data-extract>Save pages as PDF…</button><button class="btn small" data-pages>Insert pages · ${esc(b.pages)} available</button>` : ""}</div>` : ""}
          ${["image","pdf"].includes(b.kind) ? `<img src="${esc(assetURL(b,b.page))}" loading="lazy" alt="${esc(b.title)}">` : ""}
          ${sourceCredit(b)}
          <textarea rows="${b.asset ? 2 : 7}" aria-label="${b.asset ? "Caption" : "Text"}" placeholder="${b.asset ? "Caption or notes" : "Edit the excerpt…"}">${esc(b.text)}</textarea>`}
      </div>`).join("") || '<p class="muted">Start with writing, a table or a file.</p>'}`}`;
    if (preview) {
      wirePrintControls(body, d, r);
      return;
    }
    $$("[data-field]",body).forEach(el => el.oninput = () => { r[el.dataset.field] = el.value; change(); });
    $$(".record-block",body).forEach((el,i) => {
      const b = r.blocks[i];
      if (b.kind === "grid") return wireGrid($(".sheet-grid",el), b, change, null, r.folder);
      if (b.kind === "text") return wireWriting($(".writing-editor",el),b,change,plainText);
      const input = $("textarea",el);
      if (!input) return;
      input.oninput = () => { b.text = input.value; change(); };
    });
    const target = $$(".record-block",body)[focus];
    target?.scrollIntoView({block:"nearest"});
  }
  function append(...blocks) {
    if (!blocks.length) return;
    r.blocks.push(...structuredClone(blocks));
    change(); draw(r.blocks.length-1);
  }
  body.onclick = async e => {
    const btn = e.target.closest("button");
    if (!btn) return;
    const a = btn.dataset;
    try {
      if ("finder" in a) { await fileEditor.flush(); return inFinder(r.id); }
      if ("rename" in a) {
        const name = await askName("Rename",r.name);
        if (name) {
          const ext = plain ? tableExt(file.path) : "";
          r.name = name.toLowerCase().endsWith(ext.toLowerCase()) ? name : name + ext;
          change(); await fileEditor.flush(); draw();
        }
      }
      if ("textCopy" in a) {
        if (plain) return await saveTextFile(tableStem(r.name) + " copy",r.blocks[0].text || "",tableExt(r.name),r.folder);
        const blocks = r.blocks.map(b => [b.title, b.section, b.text, b.cells?.map(row => row.join("\t")).join("\n"), b.link, b.license].filter(Boolean).join("\n"));
        return await saveTextFile(r.name, ["# " + r.name, r.model, r.spares, ...blocks].filter(Boolean).join("\n\n"), ".md");
      }
      if ("preview" in a) { preview = !preview; draw(); }
      if ("print" in a) {
        const source = r.kind === "pdf" && !r.blocks.some(b => b.kind === "pdf") && r.blocks.find(b => b.pages);
        if (!source) return await printDocument(r, d.print);
        const blocks = await choosePages(source);
        if (blocks.length) await printDocument({name:r.name, blocks}, d.print);
        return;
      }
      if ("add" in a) {
        const n = +a.add;
        if (n === 0) append({ kind:"text", text:"" });
        if (n === 1) append({ kind:"grid", cells:Array.from({length:5}, () => Array(4).fill("")) });
        if (n === 7) {
          const choices = items.filter(spreadsheetFile);
          if (!choices.length) return toast("Add a CSV, TSV or XLSX file to Documents first.");
          let id, index = 0;
          if (!await modal({ title:"Insert a table copy", ok:"Continue", body:`<select id="insert-sheet">${choices.map(f =>
            `<option value="${esc(f.id)}">${esc(f.path)}</option>`).join("")}</select>`, onOk: () => { id = $("#insert-sheet").value; } })) return;
          const {tables} = await api(tableAPI + "?id=" + encodeURIComponent(id));
          if (tables.length>1 && !await modal({title:"Choose a sheet",ok:"Insert",body:`<select id="sheet-index">${tables.map(t => `<option>${esc(t.name)}</option>`).join("")}</select>`,onOk:() => {index = $("#sheet-index").selectedIndex;}})) return;
          const cells = rectangle(tables[index].cells);
          if (cells.length>200 || cells[0].length>26) return toast("Document tables hold up to 200 rows and 26 columns.");
          if (body.isConnected) append({kind:"grid",cells});
        }
        if (n === 5) append({kind:"break"});
        if (n === 4) {
          const choices = items.filter(f => f.id !== r.id && editableDocument(f));
          if (!choices.length) return toast("Create another document or note first.");
          let id;
          if (!await modal({ title:"Insert a copy", ok:"Insert", body:`<select id="insert-record">${choices.map(f =>
            `<option value="${esc(f.id)}">${esc(f.path)}</option>`).join("")}</select>`,
            onOk: () => { id = $("#insert-record").value; } })) return;
          append(...documentSections(await readRecord(id)));
        }
        if ([2,3,6].includes(n)) pickDocumentFile(n === 2 ? "image/png,image/jpeg" : n === 3 ? "application/pdf" : "", async file => {
          const src = await uploadAttachment(file,r.folder);
          if (n === 3) {
            if (!src.pages) throw Error("Choose a PDF file.");
            append(...await choosePages(src));
          } else if (n === 2) {
            if (!["image/jpeg","image/png"].includes(src.mime)) throw Error("Choose a JPEG or PNG image.");
            append({ ...src, kind:"image" });
          } else append(src);
        });
      }
      const el = btn.closest(".record-block");
      if (!el) return;
      const i = $$(".record-block",body).indexOf(el);
      if ("sectionFull" in a) return toggleEditorSize(el);
      if ("extract" in a) return await savePDFPages(r.blocks[i], null, r.blocks[i].page || 1);
      if ("pages" in a) append(...await choosePages(r.blocks[i]));
      if ("remove" in a && await modal({ title:"Remove this section?", body:"Its contents will be removed from this record.", ok:"Remove", danger:true })) {
        r.blocks.splice(i,1); change(); draw();
      }
      if ("up" in a || "down" in a) {
        const j = i + ("up" in a ? -1 : 1);
        [r.blocks[i],r.blocks[j]] = [r.blocks[j],r.blocks[i]];
        change(); draw(j);
      }
    } catch (e) { toast(e.message,6000); }
  };
  draw();
}

// Shared controls for notes, worksheets and documents with sections.
// Expand the existing editor in place so native selections and undo survive.
function editorKeys(keys) {
  return keys.replaceAll("Mod", /Mac|iPhone|iPad/.test(navigator.platform) ? "Command" : "Ctrl");
}
function editorHeader(f,items) {
  const parent = items.find(x => x.id === f.folder)?.path || "Ark Documents";
  return `<div class="row editor-head"><a class="backlink" href="${esc(documentURL(f.folder))}">${ic("arrow-left","sm")}${esc(parent)}</a>
    <button class="btn small" data-editor-file aria-haspopup="menu">File ${ic("chevron","sm")}</button>
    <strong class="editor-name"></strong><span class="grow"></span><span class="small muted" role="status" id="record-status"></span>
    <button class="btn small" data-editor-find title="${editorKeys("Find (Mod+F)")}">${ic("search","sm")}Find</button>
    <button class="btn small" data-shortcuts title="${editorKeys("Keyboard shortcuts (Mod+/)")}">${ic("keyboard","sm")}Shortcuts</button>
    <button class="btn small" data-expand></button></div>`;
}
function toggleEditorSize(block) {
  const full = main.classList.toggle("editor-full");
  const target = full ? block : $(".expanded-section",main);
  if (target) target.classList.toggle("expanded-section",full);
  editorSizeLabel(full);
  $(".editor-name",main).textContent = $(".editor-actions h1",main)?.textContent || "";
  const area = $(".selected textarea, .writing",target || main);
  if (area && !document.activeElement.matches(".writing, textarea")) area.focus({preventScroll:true});
  if (full) main.scrollTop = 0;
  else if (target) target.scrollIntoView({block:"nearest"});
}
function editorSizeLabel(full) {
  const button = $("[data-expand]",main);
  button.innerHTML = full ? ic("collapse","sm")+"Exit full screen" : ic("expand","sm")+"Full screen";
  button.title = editorKeys(full ? "Exit full screen (Esc)" : "Fill this tab (Mod+Shift+Enter)");
  button.setAttribute("aria-pressed",String(full));
}
function wireEditorHeader() {
  const head = $(".editor-head",main);
  const button = $("[data-expand]",head);
  editorSizeLabel(false);
  button.onclick = () => toggleEditorSize();
  for (const control of $$("button",head)) control.onmousedown = e => e.preventDefault();
  $("[data-shortcuts]",head).onclick = editorHelp;
  $("[data-editor-find]",head).onclick = () => arkFind.open();
  $("[data-editor-file]",head).onclick = e => {
    const actions = $$(".editor-actions button",main).filter(b => !b.matches("[data-rename]") && (!b.matches("[data-preview]") || !$(".expanded-section",main)));
    popMenu(e.currentTarget,[["Save",saveEditor],...actions.map(b => [b.textContent,() => b.click()])]);
  };
  head.onmousedown = e => {
    if (main.classList.contains("editor-full") && !e.button && !e.target.closest("a,button")) window.webkit?.messageHandlers?.ark?.postMessage("drag");
  };
}
function saveEditor() {
  fileEditor.flush().then(() => toast("Saved")).catch(documentError);
}
async function editorHelp() {
  const focus = document.activeElement;
  const scope = $(".expanded-section",main) || main;
  const copy = $("[data-copy], [data-text-copy]",main).textContent;
  const rows = [
    ["Full screen / exit","Mod+Shift+Enter / Esc"],["Save / "+copy,"Mod+S / Mod+Shift+S"],["Print or save PDF","Mod+P"],
    ["Find / next / previous","Mod+F / Mod+G / Mod+Shift+G"],["Undo / redo","Mod+Z / Mod+Shift+Z or Ctrl+Y"],
    ["Select all / cut / copy / paste","Mod+A / X / C / V"],["Show shortcuts","Mod+/"]
  ];
  if ($(".writing-editor [data-writing-mode]",scope)) rows.push(
    ["Markdown"],["Visual / source","Mod+Shift+M"],["Bold / italic / link","Mod+B / I / K"],["Strikethrough","Mod+Shift+X"],
    ["Heading 1–3 / paragraph","Mod+Alt+1–3 / 0"],["Numbered / bulleted list","Mod+Shift+7 / 8"],["Quote","Mod+Shift+9"]
  );
  if ($(".sheet-grid",scope)) rows.push(
    ["Spreadsheet"],["Move / extend selection","Arrows / Shift+Arrows"],["Move across / down","Tab / Enter (Shift reverses)"],
    ["First / last column","Home / End"],["First / last cell","Mod+Home / End"],["Jump to edge","Mod+Arrows"],
    ["Page through rows","Page Up / Page Down"],["Edit cell / cancel edit","F2 / Esc"],["New line in cell","Alt+Enter"],
    ["Select column / row","Ctrl+Space / Shift+Space"],["Fill down / right","Mod+D / Mod+R"],["Apply entry to selection","Mod+Enter"],["Clear selection","Delete or Backspace"],
    ["Previous / next sheet","Alt+Page Up / Page Down"]
  );
  const done = modal({title:"Keyboard shortcuts",cancel:"",ok:"Done",body:`<div class="editor-keys">${rows.map(([label,keys]) =>
    keys ? `<div>${esc(label)}<kbd>${esc(editorKeys(keys))}</kbd></div>` : `<h3>${esc(label)}</h3>`).join("")}</div>`});
  $("#modal-root [data-a='1']").focus();
  await done;
  focus?.focus({preventScroll:true});
}

// The Mac Edit and View menus can consume these keys before WKWebView
// receives a keydown. Return false to keep their normal actions elsewhere.
window.arkEditorCommand = key => {
  if (!$("#main.document-editor") || $("#modal-root .modal")) return false;
  return document.activeElement.closest(".writing-editor,.sheet-grid")?.editorCommand?.(key) || false;
};

window.addEventListener("keydown", e => {
  if (e.defaultPrevented || e.isComposing || !$("#main.document-editor")) return;
  const modal = $("#modal-root .modal");
  if (modal) {
    if (e.key === "Escape") { e.preventDefault(); $(".modal-bg").click(); }
    return;
  }
  if ($("#ark-findbar:not([hidden])") && e.key === "Escape") { arkFind.close(); return; }
  if (e.key === "Escape" && main.classList.contains("editor-full")) {
    e.preventDefault(); toggleEditorSize(); return;
  }
  if (!(e.metaKey || e.ctrlKey) || e.altKey || !main.contains(e.target) && e.target !== document.body) return;
  const k = e.key.toLowerCase();
  if (k === "s" && !e.shiftKey) saveEditor();
  else if (k === "s") $("[data-copy], [data-text-copy]",main)?.click();
  else if (k === "p" && !e.shiftKey) $("[data-print]",main)?.click();
  else if (k === "enter" && e.shiftKey) toggleEditorSize(e.target.closest(".record-block:not(.standalone-writing):has([data-section-full])"));
  else if (k === "/") editorHelp();
  else return;
  e.preventDefault();
});
