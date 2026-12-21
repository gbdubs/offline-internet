"use strict";

function setupToolbar() {
  const page = $("#tb-page");
  const tools = {
    resume: ["history", "Continue where you left off"],
    "print-article": ["printer", "Print"], "save-article": ["download", "Save as…"],
    rel: ["graph", "Related pages"], srcb: ["list", "Browse this source"], "translate-page": ["translate", "Translate"],
    speak: ["volume", "Read aloud"], mark: ["bookmark", "Reader bookmark (when the address is hidden)"],
    newtab: ["window", "Open in new window"], "ask-side": ["sidebar", "Ask in sidebar"]
  };
  const allTools = Object.keys(tools);
  const defaults = ["mark", "speak", "translate-page", "save-article", "ask-side"];
  function button(id, { preview = false, disabled = false, label = tools[id][1], href } = {}) {
    const attrs = `class="tb-icon" data-tool="${esc(id)}" data-tip="${esc(label)}" aria-label="${esc(label)}"`;
    const icon = ic(tools[id][0]);
    if (preview) return `<button ${attrs} type="button">${icon}</button>`;
    if (!disabled && (id === "rel" || id === "srcb" || id === "newtab")) {
      return `<a ${attrs} id="${esc(id)}" draggable="false"${href ? ` href="${esc(href)}" target="_blank"` : ""}>${icon}</a>`;
    }
    if (id === "ask-side") return `<button ${attrs} id="ask-side" aria-expanded="false" aria-controls="ask-panel">${icon}<span class="dot" id="ask-dot" hidden></span></button>`;
    return `<button ${attrs} id="${esc(id)}"${disabled ? " disabled" : ""}>${icon}</button>`;
  }
  function pageButtons(actions = {}) {
    return allTools.filter(id => id !== "ask-side").map(id =>
      button(id, { disabled: !actions[id], ...actions[id] })).join("");
  }
  // Keep the sidebar's listener, expanded state and unread dot across page changes.
  page.innerHTML = pageButtons() + button("ask-side");
  const side = $("#ask-side");
  const key = "ark.toolbar";
  const modes = {
    ask: ["message", "Ask", "Ask the assistant"],
    search: ["search", "Search", "Search library by keyword"],
    calculate: ["calculator", "Calculate", "Calculate"]
  };
  const bar = $("#tb-search"), field = $("#tq"), copy = $("#copy-address"), star = $("#address-mark"), restore = $("#restore-address");
  const mic = $("#tqmic");
  mic.innerHTML = ic("mic");
  // Keep an empty Ask draft open when the microphone is clicked.
  mic.onmousedown = e => e.preventDefault();
  arkSpeech.dictateInto(mic, field);
  let prefs, address = "", editing = false;
  function resetBar() {
    if (field.readOnly) arkSpeech.cancelDictation();
    editing = false;
    delete bar.dataset.choice;
    delete bar.dataset.asText;
    field.value = prefs.address ? address : "";
    field.scrollLeft = 0;
    refreshSearchMode(bar);
  }
  function syncAddress(navigating = false) {
    address = arkAddress.format(parseHash());
    if (prefs.address && (navigating || !editing)) resetBar();
    bookmarks.paint();
  }
  function focusAddress() {
    if (prefs.address && editing) {
      field.blur();
      resetBar();
    }
    const input = !prefs.address && document.body.classList.contains("no-tb-search") ? $("#q") : field;
    input?.focus();
    input?.select();
  }
  function focusSearch() {
    const input = document.body.classList.contains("no-tb-search") ? $("#q") : field;
    if (input === field && prefs.address && !editing) {
      editing = true;
      field.value = "";
      refreshSearchMode(bar);
    }
    input?.focus();
    input?.select();
  }
  field.addEventListener("focus", () => {
    if (prefs.address && !editing) field.select();
  });
  // WebKit places the caret after focus. Select the page address on the
  // first click, but leave drafts and subsequent clicks to the text editor.
  field.addEventListener("mousedown", e => {
    if (e.button || !prefs.address || editing || document.activeElement === field) return;
    e.preventDefault();
    focusAddress();
  });
  field.addEventListener("blur", e => {
    if (e.relatedTarget === mic || field.readOnly) return;
    if (prefs.address && !field.value.trim() && !bar.dataset.choice) resetBar();
  });
  field.addEventListener("keydown", e => {
    if (prefs.address && e.key === "Escape" && !e.defaultPrevented && !e.isComposing) { e.preventDefault(); field.blur(); resetBar(); }
  });
  restore.onclick = () => { field.blur(); resetBar(); };
  copy.onclick = async () => { if (await copyText(address)) toast("Ark address copied"); };
  function showAddress(on) {
    prefs.address = on;
    save(prefs.actions);
  }
  const preferredSearchMode = () => Object.hasOwn(modes, prefs.searchMode) ? prefs.searchMode : prefs.ai === false ? "search" : "ask";
  function load() {
    try { prefs = JSON.parse(profileLocal.getItem(key)); } catch { prefs = null; }
    prefs ||= {};
    prefs.address ??= true;
    // Resume and the sidebar were always available, outside the old reader list.
    const legacy = prefs.reader && ["resume", ...prefs.reader, "ask-side"];
    prefs.actions = (prefs.actions || legacy || defaults).filter(id => allTools.includes(id));
    document.body.classList.toggle("show-address", prefs.address);
    if (!prefs.address && !editing) field.value = "";
    field.type = prefs.address ? "text" : "search";
    const setting = $("#show-address");
    if (setting) setting.checked = !!prefs.address;
    layout();
    syncAddress();
    refreshSearch();
  }
  // Rebuild page actions to discard old handlers and link destinations.
  // Keep unavailable actions as native disabled buttons in the same slots.
  function setPage(actions) {
    page.innerHTML = pageButtons(actions);
    page.append(side);
    side.disabled = currentRoute === "ask";
    layout();
  }
  function layout() {
    for (const b of page.children) {
      b.hidden = !prefs.actions.includes(b.id);
      if (b.id === "mark") {
        b.disabled = currentRoute !== "read" || !!prefs.address;
        if (b.disabled) {
          b.classList.remove("on");
          b.dataset.tip = tools.mark[1];
          b.setAttribute("aria-label", b.dataset.tip);
        }
      }
    }
    // Match tab order to the visible order, even when an action is disabled.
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

  const drafts = new WeakMap();
  function refreshSearchMode(form, event) {
    const input = $("input", form), action = $(".search-action", form), options = $(".search-options", form);
    const q = input.value.trim(), link = /^ark:/i.test(q), dictating = form === bar && input.readOnly;
    if (event) {
      if (form === bar) editing = prefs.address || !!input.value;
      // A partial transcript can look like a calculation or search filter.
      if (dictating) form.dataset.choice = "ask";
      else if (!input.value) delete form.dataset.choice;
      if (!link || event.inputType === "insertFromPaste") delete form.dataset.asText;
    }
    const current = form === bar && prefs.address && !editing;
    // A settings or model update between typing and Return must not reroute
    // the draft. Only edits to its text or an explicit choice change the action.
    if (current || !q) drafts.delete(form);
    else if (!drafts.has(form)) {
      const llm = state.status?.llm;
      drafts.set(form, { mode: preferredSearchMode(), canAsk: llm?.models?.length && !llm.unsupported });
    }
    const draft = drafts.get(form);
    const fixed = form.dataset.choice || form.dataset.defaultMode;
    const preferred = fixed || draft?.mode || preferredSearchMode();
    const open = link && !form.dataset.choice && !form.dataset.asText;
    const calculation = open || (fixed && fixed !== "calculate") ? null : searchCalculation(q, preferred !== "calculate");
    const mode = current ? "page" : open ? "address" : calculation ? "calculate"
      : fixed || typedSearchMode(q, preferred, draft?.canAsk);
    action.disabled = current || (!q && !dictating);
    if (form === bar) {
      mic.hidden = mode !== "ask" || (!dictating && !canDictate());
      copy.hidden = star.hidden = !current;
      restore.hidden = !prefs.address || current;
      action.hidden = current;
    }
    if (form.dataset.searchMode === mode) return calculation;
    const [icon, name, label] = current ? ["link", "Page", "Current page address"]
      : open ? ["arrow-right", "Open", "Open Ark address"] : modes[mode];
    form.dataset.searchMode = mode;
    input.dataset.placeholder ??= input.placeholder;
    input.placeholder = mode === "ask" ? "Ask a question…" : mode === "calculate" ? "Enter a calculation…" : input.dataset.placeholder;
    input.setAttribute("aria-label", label);
    options.innerHTML = `${ic(icon, "sm")}<span>${esc(name)}</span>${ic("chevron", "xs")}`;
    options.title = label + " · Choose how to use this field";
    options.setAttribute("aria-label", options.title);
    action.title = label;
    action.setAttribute("aria-label", label);
    return calculation;
  }

  function refreshSearch() {
    for (const form of $$("#tb-search, #sf")) {
      const input = $("input", form), options = $(".search-options", form);
      refreshSearchMode(form);
      options.onclick = () => {
        const mode = form.dataset.searchMode;
        const selectMode = value => {
          if (form === bar && field.readOnly) arkSpeech.cancelDictation();
          if (mode === "page") input.value = "";
          if (form === bar) editing = true;
          if (value === "address") {
            delete form.dataset.choice;
            delete form.dataset.asText;
          } else form.dataset.choice = value;
          refreshSearchMode(form);
          input.focus();
        };
        const automatic = !form.dataset.choice && !form.dataset.defaultMode && mode !== drafts.get(form)?.mode;
        const items = Object.entries(modes).map(([value, [, , label]]) =>
          [label + (value === preferredSearchMode() ? " (default)" : automatic && mode === value ? " (auto)" : ""), () => selectMode(value), mode === value]);
        if (mode === "page") items.unshift(["Current page address", focusAddress, true]);
        else if (/^ark:/i.test(input.value.trim())) items.unshift(["Open Ark address", () => selectMode("address"), mode === "address"]);
        popMenu(options, items);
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
        <label class="fld">Default for new queries<select id="tool-mode">
          ${Object.entries(modes).map(([value, [, , label]]) => `<option value="${esc(value)}"${preferredSearchMode() === value ? " selected" : ""}>${esc(label)}</option>`).join("")}
        </select></label>
        <p class="small">Ark recognizes questions, search commands and calculations as you type. Choose a mode in the search box to keep it for one query.</p>
        <p class="small">Drag buttons to move or hide them. You can also select a button and use the controls below. Buttons are dimmed when unavailable on the current page.</p>
        <strong>On the toolbar</strong><div data-zone="on" role="group" aria-label="On the toolbar"></div>
        <strong>Hidden</strong><div data-zone="off" role="group" aria-label="Hidden"></div>
        <div class="tool-controls">
          <span class="grow small" aria-live="polite"></span>
          <button class="tb-icon" data-move="-1" data-tip="Move earlier" aria-label="Move earlier">${ic("arrow-left","sm")}</button>
          <button class="tb-icon" data-move="1" data-tip="Move later" aria-label="Move later">${ic("arrow-right","sm")}</button>
          <button class="btn small" id="tool-toggle"></button>
        </div>
      </div>`, onOk: () => { prefs.searchMode = $("#tool-mode").value; save(on); } });
    const editor = $(".tool-editor");
    $(".modal > .row").insertAdjacentHTML("afterbegin", '<button class="btn" id="tool-reset">Restore defaults</button>');
    $("#tool-reset").onclick = () => { $("#tool-mode").value = "ask"; draw(defaults, selected); };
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
      const off = allTools.filter(x => !on.includes(x));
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
    if (e.key === profileLocal.key(key)) load();
  });
  load();
  return { setPage, refreshSearch, refreshSearchMode, syncAddress, resetBar, showAddress, customize, focusAddress, focusSearch,
    get showsAddress() { return !!prefs.address; } };
}
