"use strict";

function setupToolbar() {
  const page = $("#tb-page");
  const tools = {
    resume: ["history", "Continue where you left off"],
    "print-article": ["printer", "Print"], "save-article": ["download", "Save as…"],
    rel: ["graph", "Related pages"], srcb: ["list", "Browse this source"], "translate-page": ["translate", "Translate"],
    speak: ["volume", "Read aloud"], mark: ["bookmark", "Bookmark"],
    newtab: ["window", "Open in new window"], "ask-side": ["sidebar", "Ask in sidebar"]
  };
  const defaults = Object.keys(tools);
  function button(id, { preview = false, label = tools[id][1], href } = {}) {
    const attrs = `class="tb-icon" data-tool="${esc(id)}" data-tip="${esc(label)}" aria-label="${esc(label)}"`;
    const icon = ic(tools[id][0]);
    if (preview) return `<button ${attrs} type="button">${icon}</button>`;
    if (id === "rel" || id === "srcb" || id === "newtab") {
      return `<a ${attrs} id="${esc(id)}" draggable="false"${href ? ` href="${esc(href)}" target="_blank"` : ""}>${icon}</a>`;
    }
    if (id === "ask-side") return `<button ${attrs} id="ask-side" aria-expanded="false" aria-controls="ask-panel">${icon}<span class="dot" id="ask-dot" hidden></span></button>`;
    return `<button ${attrs} id="${esc(id)}"${id === "translate-page" ? ' aria-expanded="false"' : ""}>${icon}</button>`;
  }
  // Keep the sidebar's listener, expanded state and unread dot across page changes.
  page.innerHTML = button("ask-side");
  const side = $("#ask-side");
  const key = "ark.toolbar";
  const searchOverrides = new WeakMap();
  const bar = $("#tb-search"), field = $("#tq"), copy = $("#copy-address"), star = $("#address-mark");
  let prefs, address = "", editing = false;
  function syncAddress(navigating = false) {
    address = arkAddress.format(parseHash());
    if (navigating && prefs.address) editing = false;
    if (prefs.address && !editing) {
      field.value = address;
      field.scrollLeft = 0;
      refreshSearchMode(bar);
    }
    bookmarks.paint();
  }
  function focusAddress() {
    const input = !prefs.address && document.body.classList.contains("no-tb-search") ? $("#q") : field;
    input?.focus();
    input?.select();
  }
  field.addEventListener("focus", () => {
    if (prefs.address && field.value === address) field.select();
  });
  // WebKit places the caret after focus. Select on the first click and
  // leave subsequent clicks and drags to the normal text editor.
  field.addEventListener("mousedown", e => {
    if (e.button || !prefs.address || document.activeElement === field) return;
    e.preventDefault();
    focusAddress();
  });
  field.addEventListener("input", () => { editing = !!prefs.address; });
  field.addEventListener("blur", () => {
    if (!prefs.address) return;
    editing = false;
    syncAddress();
  });
  field.addEventListener("keydown", e => {
    if (prefs.address && e.key === "Escape") { e.preventDefault(); field.blur(); }
  });
  copy.onclick = async () => { if (await copyText(address)) toast("Ark address copied"); };
  function showAddress(on) {
    prefs.address = on;
    save(prefs.actions);
  }
  const preferredSearchMode = () => prefs.searchMode || (prefs.ai === false ? "search" : "ask");
  function load() {
    try { prefs = JSON.parse(profileLocal.getItem(key)); } catch { prefs = null; }
    prefs ||= {};
    // Resume and the sidebar were always available, outside the old reader list.
    const legacy = prefs.reader && ["resume", ...prefs.reader, "ask-side"];
    prefs.actions = (prefs.actions || legacy || defaults).filter(id => defaults.includes(id));
    const wasShown = document.body.classList.contains("show-address");
    document.body.classList.toggle("show-address", !!prefs.address);
    if (wasShown !== !!prefs.address) { editing = false; field.value = ""; }
    field.type = prefs.address ? "text" : "search";
    star.hidden = !prefs.address;
    const setting = $("#show-address");
    if (setting) setting.checked = !!prefs.address;
    syncAddress();
    refreshSearch();
    layout();
  }
  function layout() {
    if (!page.contains(side)) page.append(side);
    for (const b of page.children) {
      b.hidden = !prefs.actions.includes(b.id) || (b === side && currentRoute === "ask") || (b.id === "mark" && !!prefs.address);
    }
    // Match tab order to the visible order, including on pages with fewer tools.
    let next = page.firstElementChild;
    for (const id of prefs.actions) {
      const b = page.children.namedItem(id);
      if (!b) continue;
      if (next !== b) page.insertBefore(b, next);
      next = b.nextElementSibling;
    }
  }
  function save(actions) {
    prefs.actions = actions;
    delete prefs.reader;
    profileLocal.setItem(key, JSON.stringify(prefs));
    load();
  }

  function refreshSearchMode(form) {
    const input = $("input", form), action = $(".search-action", form), options = $(".search-options", form);
    const q = input.value.trim();
    action.disabled = !q;
    if (form === bar) {
      copy.hidden = !prefs.address || input.value !== address;
      action.hidden = !copy.hidden;
    }
    const preferred = preferredSearchMode();
    if (preferred === "calculate" || searchOverrides.get(form) !== q) searchOverrides.delete(form);
    const isAddress = /^ark:/i.test(q);
    const calculation = isAddress || searchOverrides.has(form) ? null : searchCalculation(q, preferred !== "calculate");
    const mode = isAddress ? "address" : calculation ? "calculate" : preferred;
    if (form.dataset.searchMode === mode) return calculation;
    const [icon, label] = mode === "address" ? ["link", "Open Ark address"] : mode === "calculate" ? ["calculator", "Calculate"]
      : mode === "ask" ? ["message", "Ask"] : ["search", "Search Ark"];
    form.dataset.searchMode = mode;
    input.dataset.placeholder ??= input.placeholder;
    input.placeholder = mode === "search" ? input.dataset.placeholder : label;
    input.setAttribute("aria-label", form === bar && prefs.address ? "Ark address or search" : label);
    options.innerHTML = ic(icon, "sm") + ic("chevron", "xs");
    options.title = "Search options: " + label;
    options.setAttribute("aria-label", options.title);
    action.title = label;
    action.setAttribute("aria-label", label);
    return calculation;
  }

  function refreshSearch() {
    for (const form of $$("#tb-search, #sf")) {
      const input = $("input", form), options = $(".search-options", form);
      refreshSearchMode(form);
      // Keep the draft until the button submits or the menu takes focus.
      if (form === bar) options.onmousedown = $(".search-action", form).onmousedown = e => e.preventDefault();
      options.onclick = () => {
        const mode = form.dataset.searchMode === "address" ? preferredSearchMode() : form.dataset.searchMode;
        const draft = input.value;
        const selectMode = value => {
          if (form === bar) input.value = draft;
          // An explicit choice wins over automatic math until the query changes.
          const q = input.value.trim();
          if (value !== "calculate" && q) searchOverrides.set(form, q);
          else searchOverrides.delete(form);
          prefs.searchMode = value;
          profileLocal.setItem(key, JSON.stringify(prefs));
          refreshSearch();
          input.focus();
          input.dispatchEvent(new Event("input"));
        };
        popMenu(options, [
          ["Search library", () => selectMode("search"), mode === "search"],
          ["Calculate", () => selectMode("calculate"), mode === "calculate"],
          ["Ask in sidebar", () => selectMode("ask"), mode === "ask"]
        ]);
      };
    }
  }

  // Use pointer capture so Translate can still prevent focus loss on mousedown
  // and links can be moved without navigating or dragging their URL.
  function arrange(root, getOrder, change) {
    let press, ghost, drop, moved;
    function clear() {
      drop?.zone.classList.remove("target");
      drop?.item?.classList.remove("before", "after");
      drop = null;
    }
    root.onpointerdown = e => {
      moved = false;
      const source = e.target.closest("[data-tool]");
      if (e.button || !e.isPrimary || !source || e.ctrlKey || e.metaKey) return;
      press = { source, x: e.clientX, y: e.clientY, id: e.pointerId };
      source.setPointerCapture(e.pointerId);
    };
    root.onpointermove = e => {
      if (e.pointerId !== press?.id) return;
      const { source, x, y } = press;
      if (!ghost) {
        if (Math.hypot(e.clientX - x, e.clientY - y) < 5) return;
        moved = true;
        source.classList.add("dragging");
        ghost = document.createElement("span");
        ghost.className = "tb-icon tool-ghost";
        ghost.append($(".icon", source).cloneNode(true));
        root.append(ghost);
      }
      ghost.style.left = e.clientX + "px";
      ghost.style.top = e.clientY + "px";
      clear();
      const zone = document.elementFromPoint(e.clientX, e.clientY)?.closest("#tb-page, [data-zone]");
      if (!zone || !root.contains(zone)) return;
      const items = $$("[data-tool]:not([hidden])", zone);
      // Pick the nearest button, including in gaps and wrapped preview rows.
      let item, after, nearest = Infinity;
      for (const b of items) {
        const r = b.getBoundingClientRect();
        const dx = e.clientX - r.left - r.width / 2;
        const distance = Math.hypot(dx, e.clientY - r.top - r.height / 2);
        if (distance >= nearest) continue;
        nearest = distance;
        item = b;
        // A drop near the center should swap neighboring buttons either way.
        after = Math.abs(dx) < 5 ? items.indexOf(source) < items.indexOf(b) : dx > 0;
      }
      zone.classList.add("target");
      if (item && item !== source && zone.dataset.zone !== "off") item.classList.add(after ? "after" : "before");
      drop = { zone, item, after };
    };
    root.onpointerup = root.onpointercancel = root.onlostpointercapture = e => {
      if (e.pointerId !== press?.id) return;
      const { source } = press, target = drop;
      press = null;
      ghost?.remove();
      ghost = null;
      source.classList.remove("dragging");
      clear();
      if (!target || e.type !== "pointerup" || target.item === source) return;
      if (target.zone.dataset.zone === "off" && target.zone.contains(source)) return;
      const id = source.dataset.tool, order = getOrder().filter(x => x !== id);
      if (target.zone.dataset.zone !== "off") {
        const i = target.item ? order.indexOf(target.item.dataset.tool) + Number(target.after) : order.length;
        order.splice(i, 0, id);
      }
      change(order, id);
    };
    root.addEventListener("click", e => {
      if (moved && e.detail) { e.preventDefault(); e.stopPropagation(); }
    }, true);
  }
  arrange(page, () => prefs.actions, save);
  page.oncontextmenu = e => {
    const b = e.target.closest(".tb-icon");
    if (!b || e.altKey || e.defaultPrevented) return;
    e.preventDefault();
    showMore(false);
    popMenu(b, [
      ...(b.toolSettings ? [b.toolSettings] : []),
      ["Remove from toolbar", () => save(prefs.actions.filter(id => id !== b.id))],
      ["Customize toolbar…", () => customize(b.id)]
    ]);
  };

  function customize(selected) {
    showMore(false);
    let on = prefs.actions;
    selected ||= $(".tb-icon:not([hidden])", page)?.id || on[0] || defaults[0];
    modal({ title: "Customize toolbar", ok: "Done", body: `
      <div class="tool-editor">
        <label class="check"><input type="checkbox" id="tool-address" ${prefs.address ? "checked" : ""}>Show the Ark address in the search bar with a bookmark star</label>
        <p class="small">Drag buttons to move or hide them. You can also select a button and use the controls below. Some buttons only appear on certain pages.</p>
        <strong>On the toolbar</strong><div data-zone="on" role="group" aria-label="On the toolbar"></div>
        <strong>Hidden</strong><div data-zone="off" role="group" aria-label="Hidden"></div>
        <div class="tool-controls">
          <span class="grow small" aria-live="polite"></span>
          <button class="tb-icon" data-move="-1" data-tip="Move earlier" aria-label="Move earlier">${ic("arrow-left","sm")}</button>
          <button class="tb-icon" data-move="1" data-tip="Move later" aria-label="Move later">${ic("arrow-right","sm")}</button>
          <button class="btn small" id="tool-toggle"></button>
        </div>
      </div>`, onOk: () => { prefs.address = $("#tool-address").checked; save(on); } });
    const editor = $(".tool-editor");
    $(".modal > .row").insertAdjacentHTML("afterbegin", '<button class="btn" id="tool-reset">Restore defaults</button>');
    $("#tool-reset").onclick = () => { $("#tool-address").checked = false; draw(defaults, selected); };
    const toggle = $("#tool-toggle");
    function select(id) {
      selected = id;
      const i = on.indexOf(id);
      for (const b of $$("[data-tool]", editor)) b.setAttribute("aria-pressed", b.dataset.tool === id);
      $(".tool-controls span", editor).textContent = tools[id][1];
      $('[data-move="-1"]', editor).disabled = i <= 0;
      $('[data-move="1"]', editor).disabled = i < 0 || i === on.length - 1;
      toggle.textContent = i < 0 ? "Add" : "Remove";
    }
    function draw(order, id) {
      on = order;
      const off = defaults.filter(x => !on.includes(x));
      for (const [zone, items] of [["on", on], ["off", off]]) {
        $(`[data-zone="${zone}"]`, editor).innerHTML = items.map(x => button(x, { preview: true })).join("") || "Drop here";
      }
      select(id);
    }
    editor.onclick = e => {
      const b = e.target.closest("button");
      if (!b) return;
      if (b.dataset.tool) return select(b.dataset.tool);
      const i = on.indexOf(selected), order = on.filter(x => x !== selected);
      if (b === toggle) {
        if (i < 0) order.push(selected);
      } else order.splice(i + Number(b.dataset.move), 0, selected);
      draw(order, selected);
    };
    arrange(editor, () => on, draw);
    draw(on, selected);
    $('[aria-pressed="true"]', editor).focus();
  }
  $("#customize").onclick = () => customize();
  window.addEventListener("storage", e => {
    if (!e.key?.endsWith(key)) return;
    const mode = preferredSearchMode();
    load();
    if (mode !== preferredSearchMode() && document.activeElement.matches("#tq, #q")) document.activeElement.dispatchEvent(new Event("input"));
  });
  load();
  return { button, layout, refreshSearch, refreshSearchMode, syncAddress, showAddress, customize, focusAddress,
    get showsAddress() { return !!prefs.address; } };
}
