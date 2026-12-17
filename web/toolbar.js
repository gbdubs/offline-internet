"use strict";

function setupToolbar() {
  const page = $("#tb-page");
  const reader = {
    "print-article": ["printer", "Print"], "save-article": ["download", "Save as"],
    rel: ["graph", "Related pages"], srcb: ["list", "Browse source"], "translate-page": ["translate", "Translate"],
    speak: ["volume", "Read aloud"], mark: ["bookmark", "Bookmark"], askthis: ["message", "Ask about this page"],
    newtab: ["window", "Open in new window"]
  };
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
    profileLocal.setItem(key, JSON.stringify(prefs));
    load();
  }
  const preferredSearchMode = () => prefs.searchMode || (prefs.ai ? "ask" : "search");
  function load() {
    try { prefs = JSON.parse(profileLocal.getItem(key)); } catch { prefs = null; }
    prefs ||= {};
    const wasShown = document.body.classList.contains("show-address");
    document.body.classList.toggle("show-address", !!prefs.address);
    if (wasShown !== !!prefs.address) { editing = false; field.value = ""; }
    field.type = prefs.address ? "text" : "search";
    copy.hidden = star.hidden = !prefs.address;
    const setting = $("#show-address");
    if (setting) setting.checked = !!prefs.address;
    syncAddress();
    refreshSearch();
    layout();
  }
  function layout() {
    const actions = prefs.reader || Object.keys(reader);
    for (const b of $$(":scope > [id]", page)) if (reader[b.id]) {
      b.hidden = !actions.includes(b.id) || (b.id === "mark" && !!prefs.address);
      b.style.order = actions.indexOf(b.id) + 1;
    }
  }

  function refreshSearchMode(form) {
    const bar = form.id === "tb-search", input = $("input", form), action = $(".search-action", form);
    const q = input.value.trim();
    const preferred = preferredSearchMode();
    if (searchOverrides.get(form) !== q) searchOverrides.delete(form);
    const calculation = preferred === "calculate" || (preferred === "search" && !searchOverrides.has(form))
      ? searchCalculation(q, preferred === "search") : null;
    const mode = /^ark:/i.test(q) ? "address" : calculation ? "calculate" : preferred;
    const [icon, label] = mode === "address" ? ["link", "Open Ark address"] : mode === "calculate" ? ["calculator", "Calculate"]
      : mode === "ask" ? ["message", "Ask"] : ["search", bar ? "Search Ark" : "Search"];
    form.dataset.searchMode = mode;
    input.dataset.placeholder ??= input.placeholder;
    input.placeholder = mode === "search" ? input.dataset.placeholder : label;
    input.setAttribute("aria-label", bar && prefs.address ? "Ark address or search" : mode === "search" ? "Search Ark" : label);
    action.innerHTML = ic(icon, "sm") + (bar || prefs.compact ? "" : esc(label));
    action.title = label;
    action.setAttribute("aria-label", label);
    return mode === "calculate" ? calculation : null;
  }

  function refreshSearch() {
    for (const form of $$("#tb-search, #sf")) {
      const bar = form.id === "tb-search", input = $("input", form);
      const action = $(".search-action", form), options = $(".search-options", form);
      if (!action) continue;
      refreshSearchMode(form);
      if (bar) {
        options.onmousedown = action.onmousedown = e => e.preventDefault();
        action.onclick = () => prefs.address && input.value === address ? focusAddress() : input.value.trim() ? form.requestSubmit() : input.focus();
      }
      options.innerHTML = ic("chevron", "xs");
      options.title = "Search options";
      options.onclick = () => {
        // Focusing the pop-up restores the address. Put the draft back if a
        // mode was selected so the same text can be searched or calculated.
        const mode = form.dataset.searchMode, draft = input.value;
        const selectMode = value => {
          if (bar) input.value = draft;
          searchOverrides.delete(form);
          if (value === "search" && input.value.trim()) searchOverrides.set(form, input.value.trim());
          choose("searchMode", value);
        };
        const choose = (name, value) => {
          prefs[name] = value;
          profileLocal.setItem(key, JSON.stringify(prefs));
          refreshSearch();
          input.focus();
          input.dispatchEvent(new Event("input"));
        };
        const choices = [
          ["Search library", () => selectMode("search"), mode === "search"],
          ["Calculate", () => selectMode("calculate"), mode === "calculate"],
          ["Ask in sidebar", () => selectMode("ask"), mode === "ask"]
        ];
        if (!bar) choices.push(
          ["Icon and name", () => choose("compact", false), !prefs.compact],
          ["Icon only", () => choose("compact", true), !!prefs.compact]
        );
        popMenu(options, choices);
      };
    }
  }

  async function customize() {
    showMore(false);
    let on = (prefs.reader || Object.keys(reader)).filter(id => reader[id]), dragged;
    const result = modal({ title: "Customize toolbar", ok: "Done", body: `
      <div class="tool-editor">
        <label class="check"><input type="checkbox" id="tool-address" ${prefs.address ? "checked" : ""}>Show the Ark address in the search bar${state.status?.local ? " with a bookmark star" : ""}</label>
        <p class="small">Drag reader actions to arrange them or move them between lists. You can also use the controls on each button.</p>
        <strong>On the toolbar</strong><div data-zone="on"></div>
        <strong>Hidden</strong><div data-zone="off"></div>
        <button class="btn small" id="tool-reset">Restore defaults</button>
      </div>`, onOk: () => {
        prefs.reader = on;
        prefs.address = $("#tool-address").checked;
        profileLocal.setItem(key, JSON.stringify(prefs));
      } });
    const editor = $(".tool-editor");
    const draw = () => {
      const off = Object.keys(reader).filter(id => !on.includes(id));
      const chip = (id, pinned) => {
        const [icon, label] = reader[id];
        const control = (op, icon, title) => `<button type="button" class="icon-btn" data-move="${esc(op)}" aria-label="${esc(title + " " + label)}" title="${esc(title)}">${ic(icon, "xs")}</button>`;
        return `<div draggable="true" data-tool="${esc(id)}">${ic(icon, "sm")}${esc(label)}
          ${pinned && id !== on[0] ? control("left", "arrow-left", "Move earlier") : ""}
          ${pinned && id !== on.at(-1) ? control("right", "arrow-right", "Move later") : ""}
          ${pinned ? control("off", "x", "Remove") : control("on", "plus", "Add")}</div>`;
      };
      for (const [zone, items] of [["on", on], ["off", off]]) {
        $(`[data-zone="${zone}"]`, editor).innerHTML = items.map(id => chip(id, zone === "on")).join("") || "Drop here";
      }
    };
    const move = (id, zone, before) => {
      if (before === id) return;
      on = on.filter(x => x !== id);
      if (zone === "on") on.splice(before ? on.indexOf(before) : on.length, 0, id);
      draw();
    };
    editor.onclick = e => {
      const button = e.target.closest("button");
      if (!button) return;
      if (button.id === "tool-reset") {
        $("#tool-address").checked = false;
        on = Object.keys(reader); draw(); return;
      }
      const id = button.closest("[data-tool]").dataset.tool, op = button.dataset.move;
      const i = on.indexOf(id);
      move(id, op === "off" ? "off" : "on", op === "left" ? on[i - 1] : op === "right" ? on[i + 2] : null);
      $(`[data-tool="${id}"] button:last-child`, editor)?.focus();
    };
    const clear = () => $$(":is(.target,.before,.after)", editor).forEach(el => el.classList.remove("target","before","after"));
    editor.ondragstart = e => {
      dragged = e.target.closest("[data-tool]")?.dataset.tool;
      if (dragged) { e.dataTransfer.effectAllowed = "move"; e.dataTransfer.setData("text/plain", dragged); }
    };
    editor.ondragend = () => { clear(); dragged = null; };
    editor.ondragover = editor.ondrop = e => {
      const zone = e.target.closest("[data-zone]");
      if (!dragged || !zone) return;
      e.preventDefault(); clear();
      const chip = e.target.closest("[data-tool]");
      const after = chip && e.clientX > chip.getBoundingClientRect().left + chip.offsetWidth / 2;
      if (e.type === "drop") {
        move(dragged, zone.dataset.zone, (after ? chip.nextElementSibling : chip)?.dataset.tool);
        dragged = null;
      } else {
        zone.classList.add("target");
        if (zone.dataset.zone === "on") chip?.classList.add(after ? "after" : "before");
      }
    };
    draw();
    if (await result) load();
  }
  $("#customize").onclick = customize;
  window.addEventListener("storage", e => {
    if (!e.key?.endsWith(key)) return;
    const mode = preferredSearchMode();
    load();
    if (mode !== preferredSearchMode() && document.activeElement.matches("#tq, #q")) document.activeElement.dispatchEvent(new Event("input"));
  });
  load();
  return { layout, refreshSearch, refreshSearchMode, syncAddress, showAddress, customize, focusAddress,
    get showsAddress() { return !!prefs.address; } };
}
