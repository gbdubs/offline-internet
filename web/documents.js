"use strict";

const documentsAPI = "/api/saved/documents";
const documentURL = folder => "#/documents" + (folder ? "?folder=" + encodeURIComponent(folder) : "");
const documentError = e => toast(e.message, 6000);
const inFinder = id => api(documentsAPI, { action:"finder", id }).catch(documentError);
const fileName = path => path.split("/").at(-1);

async function saveFileAs(title, base, extension, write, folder = "") {
  const focus = document.activeElement;
  let name = Array.from(base.replace(/[/:\\\x00-\x1f]/g, "-").replace(/^\.+/, "").trim()).slice(0, 60).join("") || "Untitled";
  let to = folder;
  for (;;) {
    const { items } = await api(documentsAPI);
    const folders = items.filter(f => f.kind === "folder");
    let newFolder = "";
    const dialog = modal({ title, ok:"Save", body:`
      <label class="fld">File name${extension ? " (" + esc(extension) + ")" : ""}<input id="doc-name" value="${esc(name)}" maxlength="160"></label>
      <label class="fld">Where<select id="doc-to"><option value="">Ark Documents</option>
      ${folders.map(f => `<option value="${esc(f.id)}" ${f.id === to ? "selected" : ""}>Ark Documents / ${esc(f.path)}</option>`).join("")}
      <option value="+">Choose another location on this Mac…</option></select></label>
      <button id="doc-subfolder" class="btn small">${ic("plus","xs")}New folder</button>
      <label class="fld" hidden id="doc-subfolder-label">New folder inside this location<input id="doc-folder-name"></label>
      <p class="small muted">Choose a new name. Existing files stay in place.</p>`,
      onOk: () => {
        name = $("#doc-name").value.trim();
        to = $("#doc-to").value;
        if (to !== "+") newFolder = $("#doc-folder-name").value.trim();
      } });
    $("#doc-subfolder").onclick = () => {
      $("#doc-subfolder").hidden = true;
      $("#doc-subfolder-label").hidden = false;
      $("#doc-folder-name").focus();
    };
    $("#doc-to").onchange = e => {
      $("#doc-subfolder").hidden = e.target.value === "+";
      $("#doc-subfolder-label").hidden = true;
      $("#doc-folder-name").value = "";
    };
    const input = $("#doc-name");
    input.focus(); input.select();
    input.onkeydown = e => { if (e.key === "Enter") $('#modal-root [data-a="1"]').click(); };
    if (!await dialog) { focus?.focus({preventScroll:true}); return; }
    if (!name) { toast("Give the file a name."); continue; }
    try {
      if (newFolder) {
        const created = await api(documentsAPI, { action:"folder", folder:to, name:newFolder });
        to = created.id;
      }
      const filename = extension && name.toLowerCase().endsWith(extension.toLowerCase()) ? name.slice(0, -extension.length) + extension : name + extension;
      const result = await write({ name:filename, folder:to === "+" ? folder : to, elsewhere:to === "+" });
      if (!result.cancelled) toast("Saved " + (result.id ? "Ark Documents / " : "") + result.path, 5000);
      return result;
    } catch (e) {
      if (!/already exists|file exists|choose a shorter/i.test(e.message)) throw e;
      toast("Choose a different file or folder name.", 5000);
    }
  }
}

function saveTextFile(title, text, ext = ".txt", folder = "") {
  return saveFileAs("Save a text file", title, ext, to => api(documentsAPI, { action:"text", text, ...to }), folder);
}

function saveExcerpt(source, text) {
  const credit = [source.title, source.section, source.link, source.license].filter(Boolean).join("\n");
  return saveTextFile(source.section || source.title, text + "\n\n" + credit + "\n");
}

async function savePDFPages(source, blob, page = 1, folder = "") {
  const send = async opts => {
    const q = new URLSearchParams({ id:source.id || "", asset:source.asset || "", ...opts });
    const response = await fetch(documentsAPI + "/pdf?" + q, { method:"POST", headers:{ "X-Ark":"1", "X-Ark-Profile":profileID }, body:blob });
    const data = await response.json();
    if (!response.ok) throw Error(data.error || "Could not save PDF.");
    return data;
  };
  const pages = source.pages || (await send({})).pages;
  const blocks = await choosePages({ ...source, pages }, page);
  if (!blocks.length) return;
  const credit = [source.title, source.link, source.license].filter(Boolean).join(" · ");
  return saveFileAs("Save pages as a new PDF", source.title.replace(/\.pdf$/i,"") + " pages", ".pdf",
    to => trackWrite(send({ ...to, pages:JSON.stringify(blocks.map(b => b.page)), credit })), folder);
}

// A directory reader may return only the first hundred entries at a time.
// Capture the handles during drop, before the browser clears DataTransfer.
async function copyIntoDocuments(folder, files, entries) {
  const body = new FormData();
  let count = 0, bytes = 0;
  function add(path, file) {
    if (path.split("/").some(part => part.startsWith("."))) return;
    bytes += file?.size || 0;
    if (++count > 1000 || file?.size > 128 * 1024 ** 2 || bytes > 512 * 1024 ** 2) {
      throw Error("For large selections, use Open in Finder and copy the files there.");
    }
    body.append("items", file || new Blob(), encodeURIComponent(path));
  }
  async function walk(entry, prefix) {
    if (entry.name.startsWith(".")) return;
    const path = prefix + entry.name;
    if (entry.isFile) return add(path, await new Promise((resolve, reject) => entry.file(resolve, reject)));
    add(path + "/");
    const reader = entry.createReader();
    for (;;) {
      const batch = await new Promise((resolve, reject) => reader.readEntries(resolve, reject));
      if (!batch.length) break;
      for (const child of batch) await walk(child, path + "/");
    }
  }
  if (entries?.length && entries.every(Boolean)) {
    const folders = new Set();
    for (const entry of entries) {
      if (entry.isDirectory && folders.has(entry.name)) throw Error("Copy folders with the same name one at a time.");
      if (entry.isDirectory) folders.add(entry.name);
      await walk(entry, "");
    }
  } else {
    for (const file of files) add(file.webkitRelativePath || file.name, file);
  }
  if (!count) throw Error("Choose visible files or drag a folder from Finder.");
  const response = await fetch(documentsAPI + "/add?" + new URLSearchParams({ folder }), {
    method:"POST", headers:{ "X-Ark":"1", "X-Ark-Profile":profileID }, body
  });
  const result = await response.json();
  if (!response.ok) throw Error(result.error || "Could not copy these files.");
  toast(`Copied ${result.count} item${result.count === 1 ? "" : "s"} into Documents.`);
}

window.addEventListener("focus", () => $("#doc-refresh")?.click());

async function documents(params) {
  const live = onScreen();
  const { items:initial, root } = await api(documentsAPI);
  if (!live()) return;
  if (params.has("file")) return openFile(initial.find(f => f.id === params.get("file")),initial,live);
  const drafts = fileEditor.drafts();
  let items = initial, byID, folders;
  const folder = items.find(f => f.kind === "folder" && f.id === params.get("folder"))?.id || "";
  const starred = params.has("starred");
  function index() {
    byID = new Map(items.map(f => [f.id, f]));
    folders = items.filter(f => f.kind === "folder").map(f => ({ id:f.id, name:fileName(f.path), parent:f.folder }));
    const trail = [];
    for (let f = byID.get(folder); f; f = byID.get(f.folder)) trail.unshift(f);
    const crumbs = [{ id:"", path:"Ark Documents" }, ...trail].map(f =>
      `<a href="${esc(documentURL(f.id))}">${esc(fileName(f.path))}</a>`).join(" / ");
    $("#doc-location").textContent = $("#doc-finder").title = folder ? root + "/" + byID.get(folder).path : root;
    $("#doc-path").innerHTML = starred ? "Starred" : crumbs;
  }
  main.className = "documents";
  main.innerHTML = `<div class="row wrap"><h1 class="grow">Documents</h1>

    <button class="btn" id="doc-finder">${ic("folder","sm")}Open in Finder</button>
    ${starred ? "" : `<button class="btn" id="doc-add">${ic("download","sm")}Add files…</button>
      <input type="file" id="doc-files" multiple hidden><input type="file" id="doc-directory" webkitdirectory multiple hidden>`}
    <button class="btn primary" id="doc-new">${ic("plus","sm")}New</button></div>
    ${drafts.map((_,i) => `<div class="notice warn">A document draft from another window may be unsaved. <button class="btn small" data-recover="${i}">Recover a copy</button></div>`).join("")}
    <div class="row wrap"><div class="tabs"><a class="chip ${starred ? "" : "active"}" href="${esc(documentURL(folder))}">Files</a>
      <a class="chip ${starred ? "active" : ""}" href="#/documents?starred=1">${ic("star","sm")}Starred</a></div>
      <span class="spacer"></span><input type="search" id="doc-search" placeholder="Search ${starred ? "starred files" : "names and contents"}" aria-label="Search documents">
      <button class="icon-btn" id="doc-refresh" aria-label="Refresh" title="Refresh">${ic("refresh")}</button></div>
    <div class="card" id="doc-card"><nav aria-label="Folder" class="doc-path" id="doc-path"></nav><div id="doc-list"></div>
      ${starred ? "" : `<div class="doc-drop muted small">Drop files or folders here to copy them, or <button class="linkish" id="doc-add-folder">choose a folder…</button></div>`}</div>
    <p class="muted small doc-path">Copy files into this folder in Finder. Ark checks for changes when you return.<br><span id="doc-location"></span></p>`;
  $$("[data-recover]",main).forEach(b => b.onclick = () => {
    const key = drafts[+b.dataset.recover];
    const draft = JSON.parse(profileLocal.getItem(key));
    if (draft) fileEditor.recover(key,draft).catch(documentError);
  });
  let request = 0;
  async function refresh() {
    if (!live()) return;
    const seq = ++request;
    try {
      const next = await api(documentsAPI);
      if (!live() || seq !== request) return;
      if (folder && !next.items.some(f => f.id === folder && f.kind === "folder")) {
        location.hash = documentURL("");
        return;
      }
      items = next.items;
      index();
      findText();
    } catch (e) { if (live()) documentError(e); }
  }
  const run = action => () => action().catch(documentError);
  const create = async kind => {
    if (kind === "pdf") return pickDocumentFile("application/pdf", async file => { await savePDFPages({ title:file.name },file,1,folder); refresh(); });
    if (kind === "sheet") { location.hash = "#/calculators?new=1&folder=" + encodeURIComponent(folder); return; }
    if (["csv","xlsx"].includes(kind)) {
      const saved = await exportTable({name:"Sheet1",cells:[[""]]},"Untitled","."+kind,folder);
      if (saved?.id && live()) location.hash = fileURL(saved.id);
      return;
    }
    const name = await askName("New " + kind);
    if (!name) return;
    if (kind === "map") {
      const m = await api("/api/maps/map", { name, folder, features:[] });
      location.hash = "#/maps?edit=" + encodeURIComponent(m.id);
      return;
    }
    if (kind === "folder") await api(documentsAPI, { action:"folder", name, folder });
    else {
      const record = await api(recordAPI, { kind, name, folder,
        blocks:[{ kind:"text", text:"" }] });
      location.hash = fileURL(record.id);
      return;
    }
    refresh();
  };
  $("#doc-new").onclick = e => popMenu(e.currentTarget, [["Folder","folder"],["Markdown note","note"],["CSV spreadsheet","csv"],["Excel workbook (.xlsx)","xlsx"],["Document with sections","document"],["Equipment record","equipment"],["Calculation","sheet"],["Map","map"],["PDF from pages…","pdf"]].map(([label,kind]) => [label,run(() => create(kind))]));
  $("#doc-finder").onclick = () => inFinder(folder);
  $("#doc-refresh").onclick = refresh;
  const icons = { ".chat.json":"message", ".view.json":"layers", ".planting.json":"sprout", ".coverage.json":"map", ".document.json":"book", folder:"folder", ".calc.txt":"sliders", ".ark.geojson":"map", ".geojson":"map", ".gpx":"map", ".bookmark.json":"bookmark" };
  const list = $("#doc-list"), search = $("#doc-search");
  let timer, matches = new Map(), controller;
  function findText() {
    clearTimeout(timer);
    controller?.abort();
    matches.clear();
    draw();
    const q = search.value.trim();
    if (!q) return;
    controller = new AbortController();
    const signal = controller.signal;
    timer = setTimeout(async () => {
      try {
        const hits = await requestJSON(documentsAPI + "/search?" + new URLSearchParams({ q }),undefined,signal);
        if (!live() || signal.aborted) return;
        matches = new Map(hits.map(h => [h.title,h.snippet]));
        draw();
      } catch (e) { if (!signal.aborted && live()) documentError(e); }
    },250);
  }
  function draw() {
    const q = search.value.trim().toLowerCase();
    const shown = items.filter(f => (starred ? f.starred : q || (f.folder || "") === folder) && (f.path.toLowerCase().includes(q) || matches.has(f.path)));
    shown.sort((a,b) => Number(b.kind === "folder") - Number(a.kind === "folder"));
    list.innerHTML = shown.map(f => {
      const name = q || starred ? f.path : fileName(f.path);
      return `<div class="res" data-id="${esc(f.id)}">${ic(icons[f.kind] || "file")}
        <button class="linkish grow doc-title" data-do="open">${esc(name)}${q && matches.get(f.path) ? `<span class="doc-match muted small">${esc(matches.get(f.path))}</span>` : ""}</button>
        <span class="small muted doc-info">${esc(f.kind === "folder" ? "" : f.size < 1000 ? f.size + " B" : fmtBytes(f.size))}</span>
        <span class="small muted doc-info">${esc(whenText(f.modified))}</span>
        <button class="icon-btn" data-do="star" aria-pressed="${!!f.starred}" aria-label="Star ${esc(name)}" title="${f.starred ? "Unstar" : "Star"}">${ic("star","sm")}</button>
        <button class="icon-btn" data-do="more" aria-label="Actions for ${esc(name)}">${ic("more")}</button></div>`;
    }).join("") || `<p class="muted">${q ? "No matching files." : starred ? "Star a file or folder to find it here." : "This folder is empty."}</p>`;
  }
  index();
  if (!starred) {
    const card = $("#doc-card"), add = $("#doc-add"), choose = $("#doc-add-folder");
    async function copy(files, entries) {
      if (add.disabled || !live()) return;
      add.disabled = choose.disabled = true;
      toast("Copying into Documents…", 60000);
      try {
        await trackWrite(copyIntoDocuments(folder, files, entries));
        search.value = "";
      } catch (e) { documentError(e); }
      finally { add.disabled = choose.disabled = false; refresh(); }
    }
    add.onclick = () => $("#doc-files").click();
    choose.onclick = () => $("#doc-directory").click();
    for (const input of [$("#doc-files"), $("#doc-directory")]) input.onchange = () => {
      if (input.files.length) copy([...input.files]);
      input.value = "";
    };
    card.ondragover = e => {
      if (!e.dataTransfer.types.includes("Files")) return;
      e.preventDefault();
      e.dataTransfer.dropEffect = "copy";
      card.classList.add("over");
    };
    card.ondragleave = e => { if (!card.contains(e.relatedTarget)) card.classList.remove("over"); };
    card.ondrop = e => {
      e.preventDefault();
      card.classList.remove("over");
      copy([...e.dataTransfer.files], [...e.dataTransfer.items].filter(i => i.kind === "file").map(i => i.webkitGetAsEntry?.()));
    };
  }
  search.oninput = findText;
  draw();
  list.onclick = async e => {
    const btn = e.target.closest("[data-do]");
    if (!btn) return;
    const id = btn.closest("[data-id]").dataset.id, f = byID.get(id), name = fileName(f.path);
    const change = async (action,opts) => { await api(documentsAPI,{ action, id, ...opts }); refresh(); };
    try {
      if (btn.dataset.do === "star") return await change("star");
      if (btn.dataset.do === "open") {
        if (f.kind === "folder") location.hash = documentURL(id);
        else if (editableDocument(f) || spreadsheetFile(f) || [".chat.json",".coverage.json",".planting.json",".view.json"].includes(f.kind)) location.hash = fileURL(id);
        else if (f.kind === ".calc.txt") location.hash = "#/calculators?sheet=" + encodeURIComponent(id);
        else if (f.kind === ".ark.geojson") location.hash = "#/maps?edit=" + encodeURIComponent(id);
        else if (f.kind === ".gpx" || f.kind === ".geojson") location.hash = "#/maps?show=" + encodeURIComponent(id);
        else if (f.kind === ".bookmark.json") {
          const mark = (await api("/api/saved/bookmarks")).items.find(b => b.id === id);
          if (!mark || !readHref(mark)) return toast("Check the bookmark file in Finder. It needs a valid Ark address or library link.", 5000);
          if (!mark.available) return toast("The bookmarked source is unavailable. Use Show in Finder to read the file.");
          location.hash = readHref(mark);
        } else if (/\.(md|txt|json|geojson|csv|tsv|gpx|pdf|png|jpe?g)$/i.test(name)) await api(documentsAPI,{ action:"open", id });
        else await inFinder(id);
        return;
      }
      const actions = [["Show in Finder", () => inFinder(id)],
        ["Rename…", run(async () => { const next = await askName("Rename",name); if (next) await change("rename",{ name:next }); })],
        ["Move…", run(async () => { const to = await chooseFolder("Move “" + name + "”", folders, f.folder, id); if (to !== null) await change("move",{ folder:to }); })]];
      if (editableDocument(f) || spreadsheetFile(f) && !/\.xlsx$/i.test(name)) actions.push(["Open in TextEdit",run(() => api(documentsAPI,{ action:"open", id }))]);
      if (f.kind !== "folder") actions.push(["Save a copy…", run(async () => {
        const ext = f.kind !== "file" && name.toLowerCase().endsWith(f.kind) ? f.kind : name.match(/\.[^.]+$/)?.[0] || "";
        await saveFileAs("Save a copy", name.slice(0, name.length-ext.length) + " copy", ext, to => api(documentsAPI,{ action:"copy", id, ...to }),f.folder);
        refresh();
      })]);
      if (/\.pdf$/i.test(name) && f.kind !== "folder") actions.push(["Save pages as PDF…", run(async () => { await savePDFPages({ title:name,id },null,1,f.folder); refresh(); })]);
      if (f.kind === "file" && /\.txt$/i.test(name)) actions.push(["Make a calculation copy", run(async () => {
        const sheet = await api(documentsAPI, { action:"calculation", id });
        if (live()) location.hash = "#/calculators?sheet=" + encodeURIComponent(sheet.id);
      })]);
      if (f.kind === ".gpx" || f.kind === ".geojson") {
        actions.push(["Make an editable map copy", run(async () => {
          const map = await api("/api/maps/copy", { id });
          if (live()) location.hash = "#/maps?edit=" + encodeURIComponent(map.id);
        })], ["Open in TextEdit", run(() => api(documentsAPI, { action:"open", id }))]);
      }
      popMenu(btn, actions);
    } catch (err) { documentError(err); }
  };
}

const planAPI = documentsAPI + "/plan";
const loadPlan = id => api(planAPI + "?id=" + encodeURIComponent(id));
async function planFiles(kind) {
  return (await api(documentsAPI)).items.filter(f => f.kind === kind);
}
async function savePlan(plan, data, title, ext) {
  if (plan) {
    const saved = await api(planAPI, { ...plan, data });
    toast("Saved " + saved.name);
    return saved;
  }
  return saveFileAs("Save plan", title, ext, async to => {
    if (to.elsewhere) return api(documentsAPI, { ...to, action:"plan", text:JSON.stringify(data,null,2) });
    return api(planAPI, { ...to, data });
  });
}

// Browser storage belongs to this profile and origin. Keep the original as
// a backup. The server recognizes retries across open windows.
async function migratePlans() {
  if (profileLocal.getItem("ark.plansMoved")) return;
  let failure;
  async function move(name, data) {
    try { await api(planAPI,{ name,data,import:true }); }
    catch (e) { failure ||= e; }
  }
  try {
    const old = JSON.parse(profileLocal.getItem("ark.coverage.plans") || "{}");
    for (const [name,data] of Object.entries(old)) await move(name + ".coverage.json", data);
  } catch (e) { failure ||= e; }
  try {
    const planting = JSON.parse(profileLocal.getItem("ark.plan") || "null");
    if (planting) await move("My garden.planting.json", planting);
  } catch (e) { failure ||= e; }
  if (failure) throw Error("Some plans could not be imported. Ark kept the originals and will retry. " + failure.message);
  profileLocal.setItem("ark.plansMoved","1");
}

async function openFile(f,items,live) {
  if (!f) throw Error("This file is missing. Check Documents.");
  if (spreadsheetFile(f)) return editSpreadsheet(f,items,live);
  if (editableDocument(f)) return editDocument(f,items,live);
  const id = encodeURIComponent(f.id);
  const routes = {
    ".coverage.json":"#/maps?coverage=", ".view.json":"#/maps?view=",
    ".planting.json":"#/learn?g=agriculture&plan=", ".calc.txt":"#/calculators?sheet=",
    ".ark.geojson":"#/maps?edit=", ".gpx":"#/maps?show=", ".geojson":"#/maps?show="
  };
  if (routes[f.kind]) return goReplace(routes[f.kind] + id);
  if (f.kind === ".chat.json" && state.status?.llm?.models?.length && !state.status.llm.unsupported) return goReplace("#/ask?c=" + id);
  return previewFile(f,live);
}

async function previewFile(f,live,error) {
  const text = await api(documentsAPI + "/text?id=" + encodeURIComponent(f.id)).then(x => x.text).catch(() => "");
  if (!live()) return;
  main.className = "documents";
  main.innerHTML = `<div class="row wrap"><a class="backlink" href="${esc(documentURL(f.folder))}">${ic("arrow-left","sm")}Documents</a>
    <span class="spacer"></span><button class="btn" id="file-reveal">Show in Finder</button></div>
    <h1>${esc(fileName(f.path))}</h1>${error ? `<p class="notice warn">Read only. ${esc(error)}</p>` : ""}<div class="card doc-preview">${esc(text || "Open the original in Finder to see this file.")}</div>`;
  $("#file-reveal").onclick = () => inFinder(f.id);
}
