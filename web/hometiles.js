"use strict";

const homeTiles = (() => {
  const key = "ark.homeTiles";
  const ids = ["library", "maps", "music", "ask", "first-aid", "documents", "calculators", "translate", "radio", "learn", "saved", "manage"];

  function layout(saved) {
    const uniqueIDs = value => Array.isArray(value) ? [...new Set(value.filter(id => ids.includes(id)))] : [];
    return {
      order: [...new Set([...uniqueIDs(saved?.order), ...ids])],
      hidden: uniqueIDs(saved?.hidden),
      ghosts: saved?.ghosts === true,
    };
  }

  function move(order, id, target) {
    const from = order.indexOf(id), to = order.indexOf(target);
    if (from < 0 || to < 0 || from === to) return order;
    const next = [...order];
    next.splice(from, 1);
    next.splice(to, 0, id);
    return next;
  }

  function read() {
    let saved;
    try { saved = JSON.parse(profileLocal.getItem(key)); } catch { /* Use the default layout. */ }
    return layout(saved);
  }

  function mount(root, { collections, documents }) {
    const tiles = Object.fromEntries(ids.map(id => {
      const [icon, title] = id === "first-aid" ? ["medical", "First Aid"]
        : id === "manage" ? ["library-plus", "Get Content"] : sections[id];
      const route = id === "first-aid" ? "learn?g=first-aid" : id;
      return [id, { icon, title, route }];
    }));
    const descriptions = {
      library: `${collections.toLocaleString()} ${collections === 1 ? "collection" : "collections"} · ${documents.toLocaleString()} ${documents === 1 ? "document" : "documents"}`,
      maps: "Find places and plan routes",
      music: "Listen to recordings offline",
    };
    const covers = id => `<img src="/home/${esc(id)}.webp" alt="" draggable="false">`;
    const illustrations = {
      library: covers("poetry") + covers("books"),
      maps: covers("maps"),
      music: `<span class="home-record"></span>${covers("jazz")}`,
    };

    root.innerHTML = `<div class="home-tile-toolbar">
      <div class="home-tile-options" hidden>
        <span class="muted">Drag to reorder</span>
        <label><input type="checkbox" id="home-ghosts"> Show ghost tiles</label>
        <select id="home-add-tile" aria-label="Add a tile"><option value="">Add a tile…</option></select>
      </div>
      <button class="btn small" type="button" id="home-edit-tiles" aria-expanded="false" aria-controls="home-tile-grid">${ic("sliders", "sm")} Edit tiles</button>
    </div>
    <div class="home-tiles" id="home-tile-grid" role="group" aria-label="Home tiles"></div>
    <div class="home-sr-only" id="home-tile-status" role="status"></div>`;
    const grid = $("#home-tile-grid", root), edit = $("#home-edit-tiles", root);
    const ghosts = $("#home-ghosts", root), add = $("#home-add-tile", root);
    const status = $("#home-tile-status", root);
    let current = read(), editing = false, dragged, dropTarget;

    const visible = () => current.order.filter(id => current.ghosts || !current.hidden.includes(id));
    const iconButton = (action, label, icon, disabled = false) =>
      `<button class="icon-btn" type="button" data-tile-action="${esc(action)}" title="${esc(label)}" aria-label="${esc(label)}"${disabled ? " disabled" : ""}>${ic(icon, "sm")}</button>`;

    function draw() {
      const shown = visible();
      edit.innerHTML = editing ? `${ic("check", "sm")} Done` : `${ic("sliders", "sm")} Edit tiles`;
      edit.setAttribute("aria-expanded", editing);
      $(".home-tile-options", root).hidden = !editing;
      ghosts.checked = current.ghosts;
      add.hidden = current.ghosts || !current.hidden.length;
      add.innerHTML = '<option value="">Add a tile…</option>' + current.order.filter(id => current.hidden.includes(id))
        .map(id => `<option value="${esc(id)}">${esc(tiles[id].title)}</option>`).join("");
      grid.classList.toggle("editing", editing);
      grid.innerHTML = shown.map((id, index) => {
        const { icon, title, route } = tiles[id];
        const ghost = current.hidden.includes(id);
        const glyph = `<span class="home-tile-icon">${ic(icon, "sm")}</span>`;
        const label = `<span class="home-tile-label">${esc(title)}</span>`;
        const actions = editing ? `<div class="home-tile-actions">
          ${iconButton("earlier", `Move ${title} earlier`, "arrow-left", index === 0)}
          ${iconButton("later", `Move ${title} later`, "arrow-right", index === shown.length - 1)}
          ${ghost ? "" : iconButton("hide", `Hide ${title}`, "minus")}
        </div>` : "";
        const art = illustrations[id] ? `<span class="home-tile-art" aria-hidden="true">${illustrations[id]}</span>` : "";
        const detail = descriptions[id] ? `<span class="home-tile-detail">${esc(descriptions[id])}</span>` : "";
        const content = ghost
          ? `<button type="button" class="home-tile-content home-tile-add" data-tile-action="add" aria-label="Add ${esc(title)}">
               ${glyph}${label}${ic("plus", "sm")}</button>`
          : editing ? `<div class="home-tile-content">${glyph}${label}</div>`
          : `<a class="home-tile-content" href="#/${esc(route)}" draggable="false">${glyph}${label}${detail}${art}</a>`;
        return `<div class="home-tile${ghost ? " ghost" : ""}" data-home-tile="${esc(id)}"${editing ? ' draggable="true"' : ""}>
          ${content}${actions}</div>`;
      }).join("");
      if (!shown.length) grid.innerHTML = '<p class="muted home-no-tiles">No tiles on Home. Use Edit tiles to add some.</p>';
    }

    function save(next) {
      current = next;
      profileLocal.setItem(key, JSON.stringify(current));
      draw();
    }

    function focusTile(id, action) {
      const tile = grid.querySelector(`[data-home-tile="${id}"]`);
      const control = tile?.querySelector(`[data-tile-action="${action}"]:enabled`)
        || tile?.querySelector("button:enabled, a[href]") || (editing && !add.hidden ? add : edit);
      control.focus();
    }

    function toggleTile(id, hide) {
      const next = read();
      next.hidden = hide ? [...new Set([...next.hidden, id])] : next.hidden.filter(hidden => hidden !== id);
      save(next);
      status.textContent = `${tiles[id].title} ${hide ? "hidden" : "added"}.`;
      focusTile(id, hide ? "add" : "hide");
    }

    function reorder(id, target, focus) {
      const next = read();
      next.order = move(next.order, id, target);
      save(next);
      status.textContent = `${tiles[id].title} moved to position ${visible().indexOf(id) + 1}.`;
      if (focus) focusTile(id, focus);
    }

    edit.onclick = () => { editing = !editing; draw(); };
    ghosts.onchange = () => save({ ...read(), ghosts: ghosts.checked });
    add.onchange = () => { if (add.value) toggleTile(add.value, false); };
    grid.onclick = e => {
      const button = e.target.closest("[data-tile-action]");
      if (!button) return;
      const id = button.closest("[data-home-tile]").dataset.homeTile;
      const action = button.dataset.tileAction;
      if (action === "add" || action === "hide") return toggleTile(id, action === "hide");
      const shown = visible();
      const target = shown[shown.indexOf(id) + (action === "earlier" ? -1 : 1)];
      if (target) reorder(id, target, action);
    };

    const clearDrop = () => {
      dropTarget?.classList.remove("drop-before", "drop-after");
      dropTarget = null;
    };
    grid.ondragstart = e => {
      const tile = e.target.closest("[data-home-tile]");
      if (!editing || !tile) return;
      dragged = tile.dataset.homeTile;
      e.dataTransfer.effectAllowed = "move";
      e.dataTransfer.setData("text/plain", tiles[dragged].title);
      tile.classList.add("dragging");
    };
    grid.ondragover = e => {
      if (!dragged) return;
      const tile = e.target.closest("[data-home-tile]");
      if (tile === dropTarget) { e.preventDefault(); return; }
      clearDrop();
      if (!tile || dragged === tile.dataset.homeTile) return;
      e.preventDefault();
      e.dataTransfer.dropEffect = "move";
      dropTarget = tile;
      const after = current.order.indexOf(dragged) < current.order.indexOf(tile.dataset.homeTile);
      tile.classList.add(after ? "drop-after" : "drop-before");
    };
    grid.ondragleave = e => { if (!dropTarget?.contains(e.relatedTarget)) clearDrop(); };
    grid.ondragend = () => {
      dragged = null;
      clearDrop();
      $(".dragging", grid)?.classList.remove("dragging");
    };
    grid.ondrop = e => {
      if (!dragged || !dropTarget) return;
      e.preventDefault();
      const id = dragged, target = dropTarget.dataset.homeTile;
      grid.ondragend();
      reorder(id, target);
    };
    root.addEventListener("ark-home-layout", () => { current = read(); draw(); });
    draw();
  }

  window.addEventListener("storage", e => {
    if (e.key === profileLocal.key(key)) $("#home-shortcuts")?.dispatchEvent(new Event("ark-home-layout"));
  });

  return { mount, layout, move };
})();
