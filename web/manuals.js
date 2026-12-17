"use strict";
const manualID = () => crypto.getRandomValues(new Uint32Array(4)).join("-");
const recordKinds = { manual: "Manual", note: "Note", equipment: "Equipment", pdf: "Imported PDF" };
const blockLabels = { text: "Writing", excerpt: "Excerpt", pdf: "PDF page", image: "Image", attachment: "Attachment", break: "Page break", grid: "Table" };
const manualDesk = (() => {
  // Serial saves with a generation counter. If typing continues during a
  // write, advance the version and send the latest snapshot before leaving.
  let data, loading, saving, timer, dirty = false, error = "", revision = 0;
  const key = "ark.manualDraft." + manualID();
  const url = "/api/saved/manuals";
  function status() {
    const el = $("#manual-status");
    if (el) {
      el.classList.toggle("warn-text", !!error);
      el.innerHTML = error ? `${esc(error)} <button class="btn small" id="retry-save">Retry</button>
        <button class="btn small" id="recover-save">Recover as copies</button>` : dirty ? "Saving…" : "Saved";
      if (error) {
        $("#retry-save").onclick = () => flush().catch(() => {});
        $("#recover-save").onclick = () => recover(key, data).catch(e => toast(e.message));
      }
    } else if (error) toast(error + " Open Manuals to retry.", 7000);
  }
  async function load(refresh = false) {
    if (dirty || (data && !refresh)) return data;
    if (!loading) loading = api(url).finally(() => { loading = null; });
    const fresh = await loading;
    if (!dirty && data?.version !== fresh.version) data = fresh;
    return data;
  }
  function backup() {
    try { profileLocal.setItem(key, JSON.stringify(data)); }
    catch { toast("Browser storage full. Keep this window open until saved.", 5000); }
  }
  function change() {
    dirty = true; revision++;
    backup(); status();
    clearTimeout(timer);
    timer = setTimeout(() => flush().catch(() => {}), 450);
  }
  async function flush() {
    clearTimeout(timer);
    if (saving) return saving;
    if (!dirty) return;
    saving = (async () => {
      try {
        while (dirty) {
          const sent = revision;
          const reply = await api(url, data);
          if (!Number.isInteger(reply.version)) throw Error("No save confirmation received.");
          data.version = reply.version;
          if (sent === revision) {
            dirty = false; error = "";
            profileLocal.removeItem(key);
          } else backup();
        }
      } catch (e) { error = `Couldn’t save. ${e.message}`; throw e; }
      finally { saving = null; status(); }
    })();
    return saving;
  }
  function drafts() {
    const prefix = (profileID === "default" ? "" : `ark.${profileID}.`) + "ark.manualDraft.";
    return Object.keys(localStorage).filter(k => k.startsWith(prefix)).map(k => "ark.manualDraft." + k.slice(prefix.length)).filter(k => k !== key);
  }
  async function recover(id, draft) {
    if (!await modal({ title: "Recover draft?", body: "Changed records will be added as copies in Manuals. Existing files stay in place.", ok: "Recover" })) return;
    const fresh = await api(url);
    for (const r of draft.records) {
      if (!fresh.records.some(x => JSON.stringify(x) === JSON.stringify(r))) {
        fresh.records.push({ ...r, id: manualID(), folder: "", name: r.name + " (recovered)" });
      }
    }
    data = fresh;
    change();
    location.hash = "#/manuals";
    await render();
    await flush();
    if (key !== id) { profileLocal.removeItem(id); await render(); }
  }
  window.addEventListener("pagehide", () => { if (dirty) flush().catch(() => {}); });
  window.addEventListener("beforeunload", e => { if (dirty) { e.preventDefault(); e.returnValue = ""; } });
  return { load, change, flush, status, drafts, recover };
})();

function newRecord(kind, name, folder = "", blocks = []) {
  return { kind, name, folder, id: manualID(), blocks };
}
function manualURL(id = "", folder = "") {
  return "#/manuals?" + new URLSearchParams(id ? { id } : { folder });
}
function assetURL(b, page = 0) {
  return `/api/saved/assets/${encodeURIComponent(b.asset)}?` + new URLSearchParams({ profile: profileID, page: page || "" });
}
async function uploadManual(file) {
  const r = await fetch("/api/saved/assets", { method: "POST", headers: { "X-Ark": "1", "X-Ark-Profile": profileID }, body: file });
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
function pickManualFile(accept, callback) {
  const input = document.createElement("input");
  input.type = "file"; input.accept = accept;
  input.onchange = () => {
    const file = input.files[0];
    if (file) trackWrite(callback(file)).catch(e => toast(e.message, 6000));
  };
  input.click();
}

async function addToManual(blocks) {
  if (!blocks.length) return;
  const data = await manualDesk.load(currentRoute !== "manuals");
  const manuals = data.records.filter(r => r.kind === "manual");
  const recent = profileSession.getItem("ark.manual");
  let id, name;
  const dialog = modal({ title: "Add to manual", ok: "Add",
    body: `<label class="fld">Destination<select id="dest"><option value="">New manual</option>${manuals.map(r =>
      `<option value="${esc(r.id)}" ${r.id === recent ? "selected" : ""}>${esc([...chatFolderPath(data.folders, r.folder), r.name].join(" / "))}</option>`).join("")}</select></label>
      <label class="fld" id="new-name">New manual name<input type="text" value="${esc(blocks[0].title || "My manual")}"></label>`,
    onOk: () => { id = $("#dest").value; name = $("#new-name input").value.trim(); } });
  const dest = $("#dest");
  dest.onchange = () => $("#new-name").hidden = !!dest.value;
  dest.onchange();
  if (!await dialog) return;
  let record = manuals.find(r => r.id === id);
  if (!record) {
    if (!name) throw Error("Give the manual a name.");
    record = newRecord("manual", name);
    data.records.push(record);
  }
  record.blocks.push(...structuredClone(blocks));
  manualDesk.change();
  location.hash = manualURL(record.id);
  await manualDesk.flush();
}

async function manuals(params) {
  if (!state.status?.local) throw Error("Manuals are available on the Mac running Ark.");
  const live = onScreen(), d = await manualDesk.load(true);
  if (!live()) return;
  const record = d.records.find(r => r.id === params.get("id"));
  let folder = record?.folder || params.get("folder") || "";
  const getFolder = id => d.folders.find(f => f.id === id);
  if (!getFolder(folder)) folder = "";
  main.className = "manuals";
  main.innerHTML = `<div class="row"><a href="#/manuals" class="ttl">${ic("manual")}Manuals</a>
    <span class="spacer"></span><span role="status" class="small muted" id="manual-status"></span></div>
    <div id="manual-body"></div>`;
  const body = $("#manual-body");
  manualDesk.status();
  if (record) {
    if (record.kind === "manual") profileSession.setItem("ark.manual", record.id);
    return editRecord(body, d, record);
  }
  const f = getFolder(folder);
  const actions = `<button class="btn small" data-action="rename">Rename</button><button class="btn small" data-action="move">Move</button><button class="btn small" data-action="delete">Delete</button>`;
  const drafts = manualDesk.drafts();
  body.innerHTML = `${drafts.map((_, i) => `<div class="notice warn">A draft from another window may be unsaved. <button class="btn small" data-draft="${i}">Recover as copies</button></div>`).join("")}
    <div class="row"><div class="spacer">${f ? `<a class="backlink" href="${esc(manualURL("", f.parent))}">${ic("arrow-left","sm")}${esc(getFolder(f.parent)?.name || "All records")}</a>` : ""}
    <h1>${esc(f?.name || "Personal records")}</h1></div><input type="search" id="manual-search" placeholder="Search all records" aria-label="Search all records"></div>
    <div class="row"><button class="btn primary" data-new="manual">${ic("plus","sm")}New manual</button>
    <button class="btn" data-new="note">Note</button><button class="btn" data-new="equipment">Equipment</button>
    <button class="btn" data-new="pdf">${ic("import","sm")}Import PDF</button><button class="btn" data-new="folder">${ic("folder-plus","sm")}New folder</button></div>
    <div class="card" id="manual-list"></div>`;
  function list() {
    const q = $("#manual-search").value.trim().toLowerCase();
    const items = [...d.folders, ...d.records].filter(r => q ?
      [r.name, r.model, r.spares, ...(r.blocks || []).flatMap(b => [b.title, b.section, b.text, b.cells?.flat().join(" ")])].join(" ").toLowerCase().includes(q)
      : (r.folder || r.parent || "") === folder);
    $("#manual-list").innerHTML = items.map(r => `<div class="row split manual-item" data-id="${esc(r.id)}">
      <div class="row">${ic(r.kind === "manual" ? "manual" : r.kind ? "file" : "folder")}<div class="grow"><a href="${esc(r.kind ? manualURL(r.id) : manualURL("", r.id))}"><b>${esc(r.name)}</b></a>
      <div class="small muted">${esc([recordKinds[r.kind] || "Folder", r.model, ...(q ? chatFolderPath(d.folders,r.folder || r.parent) : [])].filter(Boolean).join(" · "))}</div></div></div><div class="row">${actions}</div></div>`).join("") ||
      `<div class="muted">${q ? "No matching records." : "Create a manual here, or choose Add to manual while reading a page or guide."}</div>`;
  }
  list();
  $("#manual-search").oninput = list;
  body.onclick = async e => {
    const btn = e.target.closest("button");
    if (!btn) return;
    const { action, draft, new: kind } = btn.dataset;
    try {
      if (draft != null) {
        const id = drafts[+draft];
        const saved = JSON.parse(profileLocal.getItem(id));
        if (saved) await manualDesk.recover(id, saved);
        else await render();
        return;
      }
      if (kind === "pdf") return pickManualFile("application/pdf", async file => {
        const src = await uploadManual(file);
        if (!src.pages) throw Error("Choose a PDF file.");
        const r = newRecord("pdf", file.name, folder, [src]);
        d.records.push(r); manualDesk.change(); location.hash = manualURL(r.id);
      });
      if (kind) {
        const name = await askName("New " + (recordKinds[kind] || "folder").toLowerCase());
        if (!name) return;
        if (kind === "folder") d.folders.push({ name, parent: folder, id: manualID() });
        else {
          const r = newRecord(kind, name, folder, kind === "manual" ? [] : [{ kind: "text", text: "" }]);
          d.records.push(r); manualDesk.change(); location.hash = manualURL(r.id); return;
        }
      } else {
        const id = btn.closest("[data-id]").dataset.id;
        const r = getFolder(id) || d.records.find(r => r.id === id);
        if (action === "rename") {
          const name = await askName("Rename", r.name);
          if (!name) return;
          r.name = name;
        }
        if (action === "move") {
          const field = r.kind ? "folder" : "parent";
          const target = await chooseFolder("Move " + r.name, d.folders, r[field], id);
          if (target === null) return;
          r[field] = target;
        }
        if (action === "delete") {
          if (!await modal({ title: `Delete “${r.name}”?`, ok: "Delete", danger: true, body: r.kind ? "This removes the record and its contents." : "Everything inside moves up one level." })) return;
          d.folders = d.folders.filter(x => x !== r);
          d.records = d.records.filter(x => x !== r);
          for (const x of d.folders) if (x.parent === id) x.parent = r.parent;
          for (const x of d.records) if (x.folder === id) x.folder = r.parent;
        }
      }
      manualDesk.change(); list();
    } catch (e) { toast(e.message); }
  };
}
function manualSections(r) {
  const blocks = [];
  if (r.kind !== "manual") {
    const details = [r.name, r.model && `Model · ${r.model}`, r.spares && `Spare parts · ${r.spares}`].filter(Boolean);
    blocks.push({ kind: "excerpt", text: details.join("\n") });
  }
  return blocks.concat(r.blocks);
}
function editRecord(body, d, r) {
  let preview = false;
  const change = manualDesk.change;
  const controls = ["Writing","Table","Image","PDF pages","Record","Page break","Attach file"];
  const formats = [["Bold","**","**"],["Italic","*","*"],["Heading","## ",""],["List","- ",""],["Numbered","1. ",""],["Link","[","](https://)"]];
  function draw(focus = -1) {
    body.innerHTML = `<div class="row"><a class="backlink spacer" href="${esc(manualURL("",r.folder))}">${ic("arrow-left","sm")}${esc(chatFolderPath(d.folders,r.folder).at(-1) || "All records")}</a>
      ${r.kind !== "manual" ? '<button class="btn small" data-send>Add to manual</button>' : ""}
      <div class="row manual-actions"><button class="btn" data-preview>${ic(preview ? "pencil" : "eye","sm")}${preview ? "Edit" : "Preview"}</button><button class="btn primary" data-print>${ic("printer","sm")}Print / Save PDF</button></div></div>
      <div class="row"><span class="small muted grow">${esc(recordKinds[r.kind])}</span><button class="btn small" data-rename>Rename</button></div>
      <h1>${esc(r.name)}</h1>
      ${preview ? printControls(d.print) + documentHTML(r, d.print) : `
      ${r.kind === "equipment" ? `<div class="card"><label class="fld">Model<input type="text" data-field="model" value="${esc(r.model)}"></label>
      <label class="fld">Spare parts<textarea data-field="spares">${esc(r.spares)}</textarea></label></div>` : ""}
      <div class="row manual-add">${controls.map((name,i) => `<button class="btn small" data-add="${i}">${ic("plus","xs")}${name}</button>`).join("")}</div>
      ${r.blocks.map((b,i) => `<div class="card manual-block">
        <div class="row"><b class="spacer">${i+1} · ${esc(blockLabels[b.kind])}</b>
        <button class="btn small" data-up ${i ? "" : "disabled"}>Up</button><button class="btn small" data-down ${i+1 === r.blocks.length ? "disabled" : ""}>Down</button>
        <button class="btn small danger" data-remove>Remove</button></div>
        ${b.kind === "grid" ? gridEditor(b) : b.kind === "break" ? "" : `
          ${b.kind === "text" ? `<div class="row">${formats.map(([name],j) => `<button class="btn small" data-format="${j}">${name}</button>`).join("")}</div>` : ""}
          ${b.asset ? `<div class="row"><a download="${esc(b.title)}" href="${esc(assetURL(b))}">${esc(b.title)}</a>
            ${b.pages ? `<button class="btn small" data-pages>Insert pages · ${esc(b.pages)} available</button>` : ""}</div>` : ""}
          ${["image","pdf"].includes(b.kind) ? `<img src="${esc(assetURL(b,b.page))}" loading="lazy" alt="${esc(b.title)}">` : ""}
          ${manualCredit(b)}
          <textarea rows="${b.asset ? 2 : 7}" aria-label="${b.asset ? "Caption" : "Text"}" placeholder="${b.asset ? "Caption or notes" : b.kind === "text" ? "Write in Markdown…" : "Edit the excerpt…"}">${esc(b.text)}</textarea>`}
      </div>`).join("") || '<p class="muted">Start with writing, a table or a file. You can also add excerpts from the reader.</p>'}`}`;
    if (preview) {
      wirePrintControls(body, d, r);
      return;
    }
    $$("[data-field]",body).forEach(el => el.oninput = () => { r[el.dataset.field] = el.value; change(); });
    $$(".manual-block",body).forEach((el,i) => {
      const b = r.blocks[i];
      if (b.kind === "grid") return wireGrid(el, b, change, () => draw(i));
      const input = $("textarea",el);
      if (!input) return;
      input.oninput = () => { b.text = input.value; change(); };
      if (b.kind !== "text") return;
      function format(j) {
        const [, before, after] = formats[j];
        const start = input.selectionStart, end = input.selectionEnd;
        const text = input.value.slice(start,end);
        const replacement = after ? before + (text || "text") + after : (start && input.value[start-1] !== "\n" ? "\n" : "") + text.split("\n").map(line => before + line).join("\n");
        input.setRangeText(replacement, start, end, "end");
        input.focus();
        if (after && !text) input.setSelectionRange(start+before.length,start+before.length+4);
        input.oninput();
      }
      $$("[data-format]", el).forEach(btn => btn.onclick = () => format(+btn.dataset.format));
      input.onkeydown = e => {
        const j = { b:0, i:1, k:5 }[e.key.toLowerCase()];
        if ((e.metaKey || e.ctrlKey) && j !== undefined) { e.preventDefault(); format(j); }
      };
    });
    const target = $$(".manual-block",body)[focus];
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
      if ("rename" in a) {
        const name = await askName("Rename",r.name);
        if (name) { r.name = name; change(); draw(); }
      }
      if ("send" in a) {
        await manualDesk.flush();
        const source = r.kind === "pdf" && !r.blocks.some(b => b.kind === "pdf") && r.blocks.find(b => b.pages);
        return await addToManual(source ? await choosePages(source) : manualSections(r));
      }
      if ("preview" in a) { preview = !preview; draw(); }
      if ("print" in a) {
        const source = r.kind === "pdf" && !r.blocks.some(b => b.kind === "pdf") && r.blocks.find(b => b.pages);
        if (!source) return await printManual(r, d.print);
        const blocks = await choosePages(source);
        if (blocks.length) await printManual({name:r.name, blocks}, d.print);
        return;
      }
      if ("add" in a) {
        const n = +a.add;
        if (n === 0) append({ kind:"text", text:"" });
        if (n === 1) append({ kind:"grid", cells:Array.from({length:5}, () => Array(4).fill("")) });
        if (n === 5) append({kind:"break"});
        if (n === 4) {
          const items = d.records.filter(item => item !== r);
          if (!items.length) return toast("Create a note or import a PDF first.");
          let item;
          if (!await modal({ title:"Insert a copy", ok:"Insert", body:`<select id="insert-record">${items.map((item,i) =>
            `<option value="${i}">${esc([...chatFolderPath(d.folders,item.folder),item.name].join(" / "))}</option>`).join("")}</select>`,
            onOk: () => { item = items[$("#insert-record").value]; } })) return;
          if (item.kind === "pdf" && item.blocks[0]?.pages) append(...await choosePages(item.blocks[0]));
          else append(...manualSections(item));
        }
        if ([2,3,6].includes(n)) pickManualFile(n === 2 ? "image/png,image/jpeg" : n === 3 ? "application/pdf" : "", async file => {
          const src = await uploadManual(file);
          if (n === 3) {
            if (!src.pages) throw Error("Choose a PDF file.");
            append(...await choosePages(src));
          } else if (n === 2) {
            if (!/\.(jpg|png)$/.test(src.asset)) throw Error("Choose a JPEG or PNG image.");
            append({ ...src, kind:"image" });
          } else append(src);
        });
      }
      const el = btn.closest(".manual-block");
      if (!el) return;
      const i = $$(".manual-block",body).indexOf(el);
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
