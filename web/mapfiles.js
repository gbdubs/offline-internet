// The maps people make, kept as GeoJSON files: each map holds points, lines,
// tracks, areas and closures, and maps sit in folders that can sit inside each
// other. Views choose which maps, or whole folders of maps, show on the map
// screen and how: highlighted, faded, without names, only when zoomed in, or
// with routes free to go through their closures. A view also keeps how the
// base map looks (web/maplayers.js). Stored by internal/userdata/maps.go.
"use strict";

const MAP_KIND_NAMES = { point: ["point", "points"], line: ["line", "lines"], track: ["track", "tracks"], area: ["area", "areas"], closed: ["closure", "closures"] };
const mapCountText = c => Object.entries(MAP_KIND_NAMES).filter(([k]) => c?.[k]).map(([k, [one, many]]) => `${c[k]} ${c[k] === 1 ? one : many}`).join(" · ") || "Empty";
// "Show from zoom" choices for a map in a view.
const MAP_MIN_ZOOMS = [[0, "Always"], [8, "Region (zoom 8)"], [11, "Town (zoom 11)"], [13, "Neighborhood (zoom 13)"], [15, "Street (zoom 15)"]];

// mapFiles runs the Maps panel and the views. ctx comes from mapTools.
function mapFiles(ctx, panel) {
  const lib = ctx.lib;
  const open = new Set(JSON.parse(profileLocal.getItem("ark.mapOpenFolders") || "[]"));
  const saveOpen = () => profileLocal.setItem("ark.mapOpenFolders", JSON.stringify([...open]));
  const expanded = new Set(); // view entries whose settings show in Layers
  let filter = "";

  // --- views ---
  const active = () => lib.views.views?.find(v => v.id === lib.views.active) || lib.views.views?.[0];
  const folderOf = id => lib.folders.find(f => f.id === id);
  const within = (id, folder) => { for (let hops = 0; id && hops <= lib.folders.length; hops++) { if (id === folder) return true; id = folderOf(id)?.parent || ""; } return false; };
  // Which maps the active view shows, and how: the same as ShownMaps on the server.
  function computeShown() {
    const v = active(), out = {};
    for (const l of v?.show || []) if (l.map && !out[l.map]) out[l.map] = { ...l };
    for (const l of v?.show || []) {
      if (!l.folder) continue;
      for (const m of lib.maps) if (!out[m.id] && m.folder && within(m.folder, l.folder)) out[m.id] = { ...l, map: m.id, folder: "", via: l.folder };
    }
    for (const k of Object.keys(out)) if (out[k].mode === "off") delete out[k];
    return out;
  }
  const same = (l, ref) => ref.map ? l.map === ref.map : l.folder === ref.folder;
  const entry = ref => active()?.show.find(l => same(l, ref));
  let viewTimer = 0, viewFailed = false, saving = Promise.resolve();
  function saveViews(now = false) {
    clearTimeout(viewTimer); viewTimer = 0;
    const go = async () => {
      const sent = JSON.stringify(lib.views);
      const r = await api("/api/maps/views", lib.views).catch(e => (toast(e.message, 5000), null));
      viewFailed = !r;
      if (!r) return;
      // A reply to an older save mustn't undo a change made since; that change saves next.
      if (JSON.stringify(lib.views) === sent) lib.views = r.views;
      else lib.views.revisions = r.views.revisions;
      // Routes now go around what the server knows is shown.
      ctx.closuresChanged();
    };
    const enqueue = () => saving = saving.then(go);
    if (now) return enqueue();
    viewTimer = setTimeout(() => { viewTimer = 0; enqueue(); }, 400);
  }
  // Something about what shows changed: draw it now, and save it.
  async function changed({ panelToo = true } = {}) {
    lib.shown = computeShown();
    saveViews();
    if (panelToo) render();
    ctx.layers()?.render();
    await ctx.refreshShown({ closures: false });
  }
  function setShown(ref, on) {
    const v = active(); if (!v) return;
    const e = entry(ref);
    if (e) e.mode = on ? (e.mode === "off" ? "on" : e.mode) : "off";
    else if (on) v.show.push({ ...ref, mode: "on" });
    changed();
  }
  // Makes sure a map shows, as when it has just been drawn on.
  function ensureShown(id) {
    if (computeShown()[id]) return;
    setShown({ map: id }, true);
  }
  async function switchView(id) {
    lib.views.active = id;
    lib.shown = computeShown();
    ctx.layers()?.useState(active()?.layers || null);
    await saveViews(true);
    render(); ctx.layers()?.render();
    await ctx.refreshShown();
  }
  async function viewMenu() {
    const v = active(); if (!v) return;
    const many = lib.views.views.length > 1;
    const a = await menu(`View “${v.name}”`, [["rename", "pencil", "Rename"], ["copy", "copy", "Make a copy"], ...(many ? [["delete", "trash", "Delete this view", true]] : [])],
      `<p class="small">A view remembers which of your maps show and how, and how the rest of the map looks. Switch views to change everything at once, such as one for hiking and one for driving.</p>`);
    if (a === "rename") { const name = await askName("Rename view", v.name); if (name) { v.name = name; await saveViews(true); ctx.layers()?.render(); } }
    if (a === "copy") newView(v);
    if (a === "delete" && await modal({ title: `Delete the view “${v.name}”?`, body: "Your maps stay. Only this way of showing them is deleted.", ok: "Delete", danger: true }) === true) {
      lib.views.views = lib.views.views.filter(x => x !== v);
      switchView(lib.views.views[0].id);
    }
  }
  async function newView(from = active()) {
    const name = await askName("New view", from ? `${from.name} copy` : "");
    if (!name) return ctx.layers()?.render();
    await saveViews(true);
    if (viewFailed) return;
    const v = { id: "", name, show: JSON.parse(JSON.stringify(from?.show || [])), layers: from?.layers ? JSON.parse(JSON.stringify(from.layers)) : undefined };
    lib.views.views.push(v);
    lib.views.active = "";
    const r = await api("/api/maps/views", lib.views).catch(e => (toast(e.message, 5000), null));
    if (!r) { lib.views.views.pop(); return; }
    lib.views = r.views;
    switchView(r.views.views.at(-1).id);
  }

  // --- the Layers panel's part: the view, and the maps it shows ---
  function viewBar() {
    if (!active()) return "";
    return `<div class="ml-view"><label class="grow"><span class="muted small">View</span><select data-mv="pick" aria-label="View">${lib.views.views.map(v => `<option value="${esc(v.id)}" ${v === active() ? "selected" : ""}>${esc(v.name)}</option>`).join("")}<option value="+">New view…</option></select></label>
      <button class="map-x" data-mv="menu" title="Rename, copy or delete this view" aria-label="View options">${ic("more", "sm")}</button></div>`;
  }
  const entryKey = l => l.map ? `m:${l.map}` : `f:${l.folder}`;
  function layersSection(seg, far) {
    const v = active(); if (!v) return "";
    const rows = v.show.map(l => {
      const m = l.map && lib.maps.find(x => x.id === l.map), f = l.folder && folderOf(l.folder);
      if (!m && !f) return "";
      const key = entryKey(l), color = m ? ctx.mapColor(m.id) : "var(--muted)";
      const title = m ? m.name : `${f.name} (folder)`;
      const closures = m ? m.count?.closed : lib.maps.some(x => x.count?.closed && x.folder && within(x.folder, f.id));
      const more = expanded.has(key) ? `<div class="ml-kinds ml-mine">
          <label class="ml-range"><span class="muted small">Opacity</span><input type="range" min="10" max="100" step="5" value="${l.opacity || 100}" data-mo="${esc(key)}" aria-label="How strongly ${esc(title)} shows"><span class="muted small">${l.opacity || 100}%</span></label>
          <label class="check small"><input type="checkbox" data-mn="${esc(key)}" ${l.noLabels ? "" : "checked"}><span>Names on the map</span></label>
          <label class="small ml-zoom">Show <select data-mz="${esc(key)}">${MAP_MIN_ZOOMS.map(([z, t]) => `<option value="${z}" ${+(l.minZoom || 0) === z ? "selected" : ""}>${z ? `from ${esc(t.toLowerCase())}` : "at every zoom"}</option>`).join("")}</select></label>
          ${closures ? `<label class="check small"><input type="checkbox" data-mc="${esc(key)}" ${l.openClosures ? "" : "checked"}><span>Routes go around its closures</span></label>` : ""}
          <div class="row wrap">${m && !m.source ? `<button class="btn small" data-me="${esc(m.id)}">${ic("pencil", "sm")}Edit map</button>` : ""}<button class="btn small" data-mr="${esc(key)}">${ic("x", "sm")}Remove from this view</button></div></div>` : "";
      return `<div class="ml-row ${l.mode === "off" ? "is-off" : ""}"><span class="mm-sw" style="background:${esc(color)}"></span><span class="grow" title="${esc(title)}">${m ? "" : ic("folder", "xs")}${esc(m ? m.name : f.name)}</span>
        ${far(l.minZoom, l.mode)}<button class="map-x" data-mx="${esc(key)}" title="Settings for this map" aria-label="Settings" aria-expanded="${expanded.has(key)}">${ic("sliders", "sm")}</button>${seg(`mine.${key}`, l.mode)}</div>${more}`;
    }).join("");
    return `<div class="ml-sec ml-sec-row"><span>Your maps</span><button class="linkish small" data-mv="files">${ic("folder", "xs")}Choose maps</button></div>
      ${rows || `<p class="muted small">No maps in this view. Use Choose maps to show some, or make one.</p>`}`;
  }
  const byKey = key => active()?.show.find(l => entryKey(l) === key);
  // Clicks and changes in the Layers panel that belong to the view; true if handled.
  function layersEvent(e) {
    const t = e.target, b = t.closest?.("[data-mv], [data-mx], [data-mr], [data-me], [data-l^='mine.']");
    if (e.type === "click" && b) {
      if (b.dataset.mv === "menu") viewMenu();
      else if (b.dataset.mv === "files") ctx.openFiles();
      else if (b.dataset.mx) { expanded.has(b.dataset.mx) ? expanded.delete(b.dataset.mx) : expanded.add(b.dataset.mx); ctx.layers()?.render(); }
      else if (b.dataset.mr) { const v = active(); v.show = v.show.filter(l => entryKey(l) !== b.dataset.mr); changed(); }
      else if (b.dataset.me) ctx.edit(b.dataset.me);
      else if (b.dataset.l) { const l = byKey(b.dataset.l.slice(5)); if (l) { l.mode = b.dataset.v; changed(); } }
      else return false;
      return true;
    }
    if (e.type === "change") {
      if (t.dataset.mv === "pick") { if (t.value === "+") newView(); else switchView(t.value); return true; }
      const l = byKey(t.dataset.mn || t.dataset.mz || t.dataset.mc || "");
      if (!l) return false;
      if (t.dataset.mn) l.noLabels = !t.checked;
      if (t.dataset.mz) l.minZoom = +t.value;
      if (t.dataset.mc) l.openClosures = !t.checked;
      changed();
      return true;
    }
    if (e.type === "input" && t.dataset.mo) {
      const l = byKey(t.dataset.mo); if (!l) return true;
      l.opacity = +t.value === 100 ? 0 : +t.value;
      t.nextElementSibling.textContent = `${t.value}%`;
      lib.shown = computeShown(); ctx.draw(); saveViews();
      return true;
    }
    return false;
  }

  // --- the Maps panel ---
  const kids = id => lib.folders.filter(f => (f.parent || "") === id);
  const mapsIn = id => lib.maps.filter(m => (m.folder || "") === id);
  function treeHTML() {
    const query = filter.trim().toLowerCase();
    const matches = m => m.name.toLowerCase().includes(query);
    const anyMatch = id => mapsIn(id).some(matches) || kids(id).some(f => matches(f) || anyMatch(f.id));
    const shown = computeShown(), editing = ctx.editing()?.id;
    const mapRow = (m, depth) => {
      const s = shown[m.id], via = s?.via && folderOf(s.via);
      const viaOn = via && !entry({ map: m.id });
      return `<div class="mm-item ${editing === m.id ? "on" : ""}" data-map="${esc(m.id)}" draggable="true" style="padding-left:${depth * 16}px">
        <input type="checkbox" data-a="show" ${s ? "checked" : ""} ${viaOn ? `disabled title="Shows with the folder “${esc(via.name)}”"` : ""} aria-label="Show ${esc(m.name)} on the map">
        <span class="mm-sw" style="background:${esc(ctx.mapColor(m.id))}"></span>
        <button class="linkish grow" data-a="go" title="Show where it is"><span>${esc(m.name)}</span><small class="muted">${m.source ? esc(m.source.toUpperCase()) + " · Read only · " : ""}${esc(mapCountText(m.count))}</small></button>
        ${m.source ? `<button class="map-x" data-a="copy" title="Make an editable copy" aria-label="Make an editable copy of ${esc(m.name)}">${ic("copy", "sm")}</button>` :
          `<button class="map-x" data-a="edit" title="Edit this map" aria-label="Edit ${esc(m.name)}">${ic("pencil", "sm")}</button>`}
        <button class="map-x" data-a="menu" title="Rename, copy, move, export or delete" aria-label="Options for ${esc(m.name)}">${ic("more", "sm")}</button></div>`;
    };
    const folderRow = (f, depth) => {
      if (!matches(f) && !anyMatch(f.id)) return "";
      const isOpen = open.has(f.id) || !!query, e = entry({ folder: f.id }), on = !!e && e.mode !== "off";
      const n = lib.maps.filter(m => m.folder && within(m.folder, f.id)).length;
      return `<div class="mm-fhead" data-folder="${esc(f.id)}" draggable="true" style="padding-left:${depth * 16}px">
          <input type="checkbox" data-a="fshow" ${on ? "checked" : ""} title="Show everything in this folder, and whatever goes in it later" aria-label="Show the folder ${esc(f.name)}">
          <button class="linkish grow" data-a="ftoggle" aria-expanded="${isOpen}"><span class="mm-chev ${isOpen ? "open" : ""}">${ic("chevron", "xs")}</span>${ic("folder", "sm")}<b>${esc(f.name)}</b> <span class="muted small">${n}</span></button>
          <button class="map-x" data-a="fmenu" title="Folder options" aria-label="Options for the folder ${esc(f.name)}">${ic("more", "sm")}</button></div>
        ${isOpen ? kids(f.id).map(k => folderRow(k, depth + 1)).join("") + mapsIn(f.id).filter(matches).map(m => mapRow(m, depth + 1)).join("") : ""}`;
    };
    const tree = kids("").map(f => folderRow(f, 0)).join("") + mapsIn("").filter(matches).map(m => mapRow(m, 0)).join("");
    return tree || (lib.maps.length || lib.folders.length ? `<p class="muted small">No maps match.</p>` : `<p class="muted small">A map holds points, lines, tracks, areas and closed roads that you draw, record or import. Make one with New map, then check the box beside a map to show it. Maps can go in folders, and a folder can show everything in it at once.</p>`);
  }
  function render() {
    if (panel.hidden) return;
    const keep = panel.querySelector(".map-body")?.scrollTop || 0;
    panel.innerHTML = `<div class="map-head"><b>Your maps</b><span class="grow"></span><span class="muted small">View: ${esc(active()?.name || "")}</span><button class="map-x" data-a="close" aria-label="Close">${ic("x", "sm")}</button></div>
      <div class="map-body mm-body">
        <div class="row wrap"><button class="btn small primary" data-a="new">${ic("plus", "sm")}New map</button><button class="btn small" data-a="folder">${ic("folder-plus", "sm")}New folder</button><button class="btn small" data-a="import" title="GPX or GeoJSON">${ic("import", "sm")}Import</button></div>
        ${lib.maps.length > 6 || filter ? `<input type="search" class="mm-filter" data-a="filter" placeholder="Find a map…" value="${esc(filter)}" aria-label="Find a map">` : ""}
        <div class="mm-tree" data-drop="">${treeHTML()}</div>
        <p class="muted small mm-tip">Checked maps show in the view <b>${esc(active()?.name || "")}</b>. Change how they look in ${ic("layers", "xs")}Layers. Copy GPX and GeoJSON files into <a href="#/documents">Documents</a> to see them here. Make an editable copy to draw on them. Drag a map onto a folder to move it.</p>
      </div>`;
    const body = panel.querySelector(".map-body"); if (body) body.scrollTop = keep;
  }

  // Moves maps to a folder, telling the editor when it has one of them open.
  async function moved(ids, to) {
    const ok = await api("/api/maps/move", { ids, folder: to }).then(() => true, e => (toast(e.message), false));
    const ed = ctx.editing();
    if (ok && ed && ids.includes(ed.id)) ed.setInfo({ folder: to });
  }
  async function newMap(folder = "") {
    const name = await askName("New GeoJSON map in " + (folderOf(folder)?.name || "Ark Documents"), "");
    if (!name) return;
    const m = await api("/api/maps/map", { name, folder, features: [] }).catch(e => (toast(e.message, 5000), null));
    if (!m) return;
    await ctx.load();
    ctx.edit(m.id);
  }
  async function newFolder(parent = "") {
    const name = await askName("New folder", "");
    if (!name) return;
    const f = await api("/api/maps/folder", { name, parent }).catch(e => (toast(e.message, 5000), null));
    if (f) { open.add(f.id); if (parent) open.add(parent); saveOpen(); ctx.load(); }
  }
  async function importFile(folder = "", into = "") {
    toast("Choose a GPX or GeoJSON file…");
    const r = await api("/api/maps/import", { folder, into }).catch(e => (toast(e.message, 5000), null));
    if (!r?.count) return;
    toast(`Imported ${r.count} thing${r.count === 1 ? "" : "s"} into “${r.map.name}”`, 4000);
    await ctx.load();
    ensureShown(r.map.id);
    ctx.fitBox(r.map.bounds);
  }
  async function exportMaps(what, name, format) {
    if (ctx.editing() && !await ctx.editing().flush()) return;
    await saveFileAs("Export map", name, "." + format,
      to => api(documentsAPI, { ...to, action:format, ids:what.ids, mapFolder:what.folder })).catch(documentError);
  }
  const exportItems = [["gpx", "export", "Export as GPX"], ["geojson", "export", "Export as GeoJSON"]];
  async function editMapCopy(id) {
    if (ctx.editing() && !await ctx.editing().flush()) return;
    const copy = await api("/api/maps/copy", { id }).catch(documentError);
    if (!copy) return;
    await ctx.load();
    ctx.edit(copy.id);
  }
  async function mapMenu(m) {
    const a = await menu(m.name, m.source ? [
      ["copy", "copy", "Make an editable copy"], ["finder", "folder", "Show in Finder"], ["move", "folder", "Move to a folder"], ...exportItems,
    ] : [["edit", "pencil", "Edit"], ["finder", "folder", "Show in Finder"], ["rename", "pencil", "Rename"], ["copy", "copy", "Make a copy"], ["move", "folder", "Move to a folder"], ["import", "import", "Import into this map"], ...exportItems, ["delete", "trash", "Delete", true]],
      `<p class="small">${esc(mapCountText(m.count))}${m.note ? `<br>${esc(m.note)}` : ""}</p>`);
    if (a === "finder") return inFinder(m.id);
    if (a === "edit") ctx.edit(m.id);
    if (a === "rename") {
      const name = await askName("Rename map", m.name);
      if (name && ctx.editing()?.id === m.id) { ctx.editing().setInfo({ name }); }
      else if (name) { const full = await ctx.fetchMap(m.id); if (full) { await api("/api/maps/map", { ...full, name }).catch(e => toast(e.message)); ctx.load(); } }
    }
    if (a === "copy" && m.source) return editMapCopy(m.id);
    if (a === "copy") { if (ctx.editing() && !await ctx.editing().flush()) return; const c = await api("/api/maps/copy", { id: m.id }).catch(e => (toast(e.message, 5000), null)); if (c) { toast(`Copied as “${c.name}”`); ctx.load(); } }
    if (a === "move") { const to = await chooseFolder(`Move “${m.name}” to`, lib.folders, m.folder || ""); if (to !== null) { await moved([m.id], to); if (to) { open.add(to); saveOpen(); } ctx.load(); } }
    if (a === "import") { if (ctx.editing()?.id === m.id) toast("Press Done in the editor first, then import into this map.", 4000); else importFile("", m.id); }
    if (a === "gpx" || a === "geojson") exportMaps({ ids: [m.id] }, m.name, a);
    if (a === "delete" && await modal({ title: `Delete “${m.name}”?`, body: `${esc(mapCountText(m.count))}. This can't be undone. Export it first to keep a copy.`, ok: "Delete map", danger: true }) === true) {
      if (ctx.editing()?.id === m.id) ctx.editing().close(false);
      await api("/api/maps/remove", { ids: [m.id] }).catch(e => toast(e.message));
      ctx.load();
    }
  }
  async function folderMenu(f) {
    const a = await menu(`Folder “${f.name}”`, [["map", "plus", "New map here"], ["folder", "folder-plus", "New folder inside"], ["rename", "pencil", "Rename"], ["copy", "copy", "Copy maps and folders"], ["move", "folder", "Move to a folder"], ...exportItems, ["delete", "trash", "Delete folder", true]]);
    if (a === "map") newMap(f.id);
    if (a === "folder") newFolder(f.id);
    if (a === "rename") { const name = await askName("Rename folder", f.name); if (name) { await api("/api/maps/folder", { ...f, name }).catch(e => toast(e.message)); ctx.load(); } }
    if (a === "copy") { const c = await api("/api/maps/folder/copy", { id: f.id }).catch(e => (toast(e.message, 5000), null)); if (c) { toast(`Copied as “${c.name}”`); ctx.load(); } }
    if (a === "move") { const to = await chooseFolder(`Move “${f.name}” to`, lib.folders, f.parent || "", f.id); if (to !== null) { await api("/api/maps/folder", { ...f, parent: to }).catch(e => toast(e.message)); ctx.load(); } }
    if (a === "gpx" || a === "geojson") exportMaps({ folder: f.id }, f.name, a);
    if (a === "delete" && await modal({ title: `Delete the folder “${f.name}”?`, body: "All files and folders in this Documents folder move up one level, including calculations and bookmarks.", ok: "Delete folder", danger: true }) === true) {
      await api("/api/maps/folder/remove", { id: f.id }).catch(e => toast(e.message));
      const ed = ctx.editing(), em = ed && lib.maps.find(x => x.id === ed.id);
      if (em?.folder === f.id) ed.setInfo({ folder: f.parent || "" });
      await ctx.load(); lib.shown = computeShown(); ctx.draw();
    }
  }

  panel.addEventListener("click", e => {
    const el = e.target.closest("[data-a]"); if (!el) return;
    const a = el.dataset.a, row = el.closest("[data-map]"), fold = el.closest("[data-folder]");
    const m = row && lib.maps.find(x => x.id === row.dataset.map), f = fold && folderOf(fold.dataset.folder);
    if (a === "close") ctx.closeFiles();
    else if (a === "new") newMap();
    else if (a === "folder") newFolder();
    else if (a === "import") importFile();
    else if (a === "go" && m) { ensureShown(m.id); ctx.fitBox(m.bounds); }
    else if (a === "edit" && m) ctx.edit(m.id);
    else if (a === "copy" && m) editMapCopy(m.id);
    else if (a === "menu" && m) mapMenu(m);
    else if (a === "ftoggle" && f) { open.has(f.id) ? open.delete(f.id) : open.add(f.id); saveOpen(); render(); }
    else if (a === "fmenu" && f) folderMenu(f);
  });
  panel.addEventListener("change", e => {
    const a = e.target.dataset.a;
    if (a === "show") setShown({ map: e.target.closest("[data-map]").dataset.map }, e.target.checked);
    if (a === "fshow") setShown({ folder: e.target.closest("[data-folder]").dataset.folder }, e.target.checked);
  });
  panel.addEventListener("input", e => { if (e.target.dataset.a === "filter") { filter = e.target.value; panel.querySelector(".mm-tree").innerHTML = treeHTML(); } });
  // Dragging a map or folder onto a folder moves it there; onto the list's
  // background, out of any folder.
  panel.addEventListener("dragstart", e => {
    const r = e.target.closest?.("[data-map], [data-folder]"); if (!r) return;
    e.dataTransfer.setData("text/ark-map", r.dataset.map ? `m:${r.dataset.map}` : `f:${r.dataset.folder}`);
    e.dataTransfer.effectAllowed = "move";
  });
  const dropOn = e => e.target.closest?.("[data-folder].mm-fhead") || e.target.closest?.(".mm-tree");
  panel.addEventListener("dragover", e => { const t = dropOn(e); if (!t || !e.dataTransfer.types.includes("text/ark-map")) return; e.preventDefault(); panel.querySelectorAll(".over").forEach(x => x.classList.remove("over")); t.classList.add("over"); });
  panel.addEventListener("dragleave", e => e.target.closest?.(".over")?.classList.remove("over"));
  panel.addEventListener("drop", async e => {
    const t = dropOn(e), what = e.dataTransfer.getData("text/ark-map"); if (!t || !what) return;
    e.preventDefault();
    const to = t.dataset.folder || "", [kind, id] = [what.slice(0, 1), what.slice(2)];
    if (kind === "m") await moved([id], to);
    else if (id !== to) { const f = folderOf(id); if (f) await api("/api/maps/folder", { ...f, parent: to }).catch(err => toast(err.message, 4000)); }
    if (to) { open.add(to); saveOpen(); }
    ctx.load();
  });

  return { render, computeShown, active, switchView, ensureShown, setShown, viewBar, layersSection, layersEvent, saveViews, async flushViews() { if (viewTimer || viewFailed) await saveViews(true); await saving; return !viewFailed; }, newMap };
}

// menu shows a list of choices in a dialog. It resolves to the chosen key, or
// null when closed.
function menu(title, items, body = "") {
  return new Promise(done => {
    modal({ title, ok: "Close", cancel: "", body: `${body}<div class="mm-menu">${items.map(([k, icon, t, danger]) => `<button class="btn small ${danger ? "danger" : ""}" data-m="${esc(k)}">${ic(icon, "sm")}${esc(t)}</button>`).join("")}</div>` }).then(() => done(null));
    $("#modal-root .modal")?.addEventListener("click", e => {
      const b = e.target.closest("[data-m]");
      if (b) { $("#modal-root").innerHTML = ""; done(b.dataset.m); }
    });
  });
}
