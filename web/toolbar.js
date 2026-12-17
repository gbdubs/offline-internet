"use strict";

// Keep the original links (including their badges and local-only rules) when
// moving them between the toolbar and More.
function setupToolbar() {
  const nav = $("#nav"), more = $(".more-links"), page = $("#tb-page");
  const defaults = $$("a", nav).map(a => a.dataset.route);
  const links = new Map($$("#top a[data-route]").map(a => [a.dataset.route, a]));
  const reader = {
    "print-article": ["printer", "Print"], "save-article": ["download", "Save as"],
    rel: ["graph", "Related pages"], srcb: ["list", "Browse source"], "translate-page": ["translate", "Translate"],
    speak: ["volume", "Read aloud"], mark: ["bookmark", "Bookmark"], askthis: ["message", "Ask about this page"],
    newtab: ["window", "Open in new window"]
  };
  for (const a of links.values()) {
    const label = $("span:not(.ni)", a);
    label.classList.add("nl");
    a.setAttribute("aria-label", label.textContent);
  }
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
    const order = prefs.links || defaults;
    const narrow = innerWidth <= 760;
    const names = prefs.labels !== "icons" && (narrow || prefs.labels === "names" || (innerWidth >= 1200 && !page.childElementCount));
    nav.classList.toggle("names", names);
    const actions = prefs.reader || Object.keys(reader);
    for (const b of $$(":scope > [id]", page)) if (reader[b.id]) {
      b.hidden = !actions.includes(b.id);
      b.style.order = actions.indexOf(b.id) + 1;
    }
    const pinned = order.map(id => links.get(id)).filter(a => a && !a.hidden &&
      !(a.classList.contains("local-only") && document.body.classList.contains("remote")));
    nav.replaceChildren(...pinned);
    // Leave enough space to type when the compact search field opens.
    const search = $("#tb-search");
    search.classList.remove("icon-only");
    // Measure actual labels and controls, including the reader's page actions.
    // The phone bar gets the full screen width at the bottom.
    const moreButton = $("#more-btn");
    const widths = pinned.map(a => a.getBoundingClientRect().width + 2);
    let over = narrow ? widths.reduce((sum, w) => sum + w, 0) + 6 - nav.clientWidth
      : moreButton.getBoundingClientRect().right + 10 - innerWidth;
    search.classList.toggle("icon-only", !!prefs.compact);
    while (over > 0.5 && pinned.length) { over -= widths.pop(); pinned.pop(); }
    for (const a of links.values()) {
      if (pinned.includes(a)) a.dataset.tip = a.getAttribute("aria-label");
      else {
        delete a.dataset.tip;
        more.append(a);
      }
    }
    moreButton.classList.toggle("active", !!$("a.active", more));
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
      form.classList.toggle("icon-only", !!prefs.compact);
      refreshSearchMode(form);
      if (bar) {
        // Keep the compact field open until a button click has landed.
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
          layout();
          input.focus();
          input.dispatchEvent(new Event("input"));
        };
        popMenu(options, [
          ["Search library", () => selectMode("search"), mode === "search"],
          ["Calculate", () => selectMode("calculate"), mode === "calculate"],
          ["Ask AI in sidebar", () => selectMode("ask"), mode === "ask"],
          ["Icon and name", () => choose("compact", false), !prefs.compact],
          ["Icon only", () => choose("compact", true), !!prefs.compact]
        ]);
      };
    }
  }

  async function customize() {
    showMore(false);
    const draft = { links: [...(prefs.links || defaults)], reader: [...(prefs.reader || Object.keys(reader))] };
    const result = modal({ title: "Customize toolbar", ok: "Done", body: `
      <div class="tool-editor">
        <div class="tool-tabs"><button type="button" data-set="links">Shortcuts</button><button type="button" data-set="reader">Reader actions</button></div>
        <p class="small">Drag buttons to arrange them or move them between lists. You can also use the controls on each button.</p>
        <strong>On the toolbar</strong><div data-zone="on"></div>
        <strong id="off-title"></strong><div data-zone="off"></div>
        <label class="fld">Shortcut labels<select id="tool-labels"><option value="auto">Automatic</option><option value="names">Icons and names</option><option value="icons">Icons only</option></select></label>
        <button class="btn small" id="tool-reset">Restore defaults</button>
      </div>`, onOk: () => {
        Object.assign(prefs, draft, { labels: $("#tool-labels").value });
        profileLocal.setItem(key, JSON.stringify(prefs));
      } });
    const editor = $(".tool-editor");
    $("#tool-labels").value = prefs.labels || "auto";
    let set = "links", dragged;
    const visible = id => set === "reader" ? !!reader[id] : links.has(id) && (!links.get(id).classList.contains("local-only") || state.status?.local);
    const draw = () => {
      for (const b of $$("[data-set]", editor)) b.setAttribute("aria-pressed", b.dataset.set === set);
      $("#off-title").textContent = set === "links" ? "In More" : "Hidden";
      const on = draft[set].filter(visible);
      const off = (set === "reader" ? Object.keys(reader) : [...links.keys()]).filter(id => visible(id) && !on.includes(id));
      const chip = (id, pinned) => {
        const a = links.get(id);
        const [icon, label] = reader[id] || [$("use", a).getAttribute("href").split("#i-")[1], a.getAttribute("aria-label")];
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
      const items = draft[set].filter(x => x !== id);
      if (zone === "on") items.splice(before ? items.indexOf(before) : items.length, 0, id);
      draft[set] = items;
      draw();
    };
    editor.onclick = e => {
      const button = e.target.closest("button");
      if (!button) return;
      if (button.dataset.set) { set = button.dataset.set; draw(); return; }
      if (button.id === "tool-reset") {
        draft.links = [...defaults]; draft.reader = Object.keys(reader); $("#tool-labels").value = "auto"; draw(); return;
      }
      const id = button.closest("[data-tool]").dataset.tool, op = button.dataset.move;
      const items = draft[set].filter(visible), i = items.indexOf(id);
      move(id, op === "off" ? "off" : "on", op === "left" ? items[i - 1] : op === "right" ? items[i + 2] : null);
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
  window.addEventListener("resize", layout);
  new ResizeObserver(layout).observe($("#tb-act"));
  window.addEventListener("storage", e => {
    if (!e.key?.endsWith(key)) return;
    const mode = preferredSearchMode();
    load();
    if (mode !== preferredSearchMode() && document.activeElement.matches("#tq, #q")) document.activeElement.dispatchEvent(new Event("input"));
  });
  load();
  return { layout, refreshSearch, refreshSearchMode };
}
