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
  let prefs;
  const preferredSearchMode = () => prefs.searchMode || (prefs.ai ? "ask" : "search");
  function load() {
    try { prefs = JSON.parse(profileLocal.getItem(key)); } catch { prefs = null; }
    prefs ||= {};
    refreshSearch();
    layout();
  }
  function layout() {
    const actions = prefs.reader || Object.keys(reader);
    for (const b of $$(":scope > [id]", page)) if (reader[b.id]) {
      b.hidden = !actions.includes(b.id);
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
    const mode = calculation ? "calculate" : preferred;
    const [icon, label] = mode === "calculate" ? ["calculator", "Calculate"]
      : mode === "ask" ? ["message", "Ask AI"] : ["search", bar ? "Search Ark" : "Search"];
    form.dataset.searchMode = mode;
    input.dataset.placeholder ??= input.placeholder;
    input.placeholder = mode === "search" ? input.dataset.placeholder : label;
    input.setAttribute("aria-label", mode === "search" ? "Search Ark" : label);
    action.innerHTML = ic(icon, "sm") + (bar || prefs.compact ? "" : esc(label));
    action.title = label;
    action.setAttribute("aria-label", label);
    return calculation;
  }

  function refreshSearch() {
    for (const form of $$("#tb-search, #sf")) {
      const bar = form.id === "tb-search", input = $("input", form);
      const action = $(".search-action", form), options = $(".search-options", form);
      if (!action) continue;
      refreshSearchMode(form);
      if (bar) {
        options.onmousedown = action.onmousedown = e => e.preventDefault();
        action.onclick = () => input.value.trim() ? form.requestSubmit() : input.focus();
      }
      options.innerHTML = ic("chevron", "xs");
      options.title = "Search options";
      options.onclick = () => {
        const mode = form.dataset.searchMode;
        const selectMode = value => {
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
          ["Ask AI in sidebar", () => selectMode("ask"), mode === "ask"]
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
        <p class="small">Drag reader actions to arrange them or move them between lists. You can also use the controls on each button.</p>
        <strong>On the toolbar</strong><div data-zone="on"></div>
        <strong>Hidden</strong><div data-zone="off"></div>
        <button class="btn small" id="tool-reset">Restore defaults</button>
      </div>`, onOk: () => {
        prefs.reader = on;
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
    if (await result) layout();
  }
  $("#customize").onclick = customize;
  window.addEventListener("storage", e => {
    if (!e.key?.endsWith(key)) return;
    const mode = preferredSearchMode();
    load();
    if (mode !== preferredSearchMode() && document.activeElement.matches("#tq, #q")) document.activeElement.dispatchEvent(new Event("input"));
  });
  load();
  return { layout, refreshSearch, refreshSearchMode };
}
