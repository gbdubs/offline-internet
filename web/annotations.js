"use strict";

// Capture once, before focusing the comment or leaving the screen. The inspector's
// descriptive path is for people. Keep a queryable selector for the pins too.
function annotationSelector(el) {
  const path = [];
  for (let node = el; node; node = node.parentElement) {
    if (node.id) { path.unshift("#" + CSS.escape(node.id)); break; }
    let part = CSS.escape(node.localName);
    const siblings = [...(node.parentElement?.children || [])].filter(c => c.localName === node.localName);
    if (siblings.length > 1) part += `:nth-of-type(${siblings.indexOf(node) + 1})`;
    path.unshift(part);
  }
  return path.join(" > ");
}

function annotationLabel(el) {
  const control = el.closest("button, a, [aria-label], [title], label") || el;
  const name = control.getAttribute("aria-label") || control.getAttribute("title") || control.getAttribute("alt") ||
    control.getAttribute("placeholder") || (control.matches("button, a, label, h1, h2, h3") && control.innerText);
  return (name || el.id || el.classList[0] || el.localName).trim().replace(/\s+/g, " ").slice(0, 70);
}

function annotationRect(el, r = el.getBoundingClientRect()) {
  const frame = el.ownerDocument.defaultView.frameElement;
  const offset = frame?.getBoundingClientRect();
  return { x: r.x + (frame ? offset.x + frame.clientLeft : 0), y: r.y + (frame ? offset.y + frame.clientTop : 0),
    width: r.width, height: r.height };
}

function annotationRecord({ el, x, y }, describe) {
  const win = el.ownerDocument.defaultView, frame = win.frameElement, style = win.getComputedStyle(el);
  const address = arkAddress.format(parseHash()), local = el.getBoundingClientRect(), r = annotationRect(el, local);
  const selection = win.getSelection();
  const excerpt = s => (s || "").trim().replace(/\s+/g, " ").slice(0, 240);
  const text = el.matches("input, textarea, select") || el.isContentEditable ? "" : excerpt(el.innerText);
  const selected = selection?.anchorNode && el.contains(selection.anchorNode) && el.contains(selection.focusNode) ? excerpt(selection.toString()) : "";
  return {
    id: crypto.randomUUID?.() || String(Date.now()), address, label: annotationLabel(el), tag: el.localName,
    selector: annotationSelector(el), frame: frame && annotationSelector(frame),
    anchorX: local.width ? (x - local.x) / local.width : 0.5, anchorY: local.height ? (y - local.y) / local.height : 0.5,
    context: describe(false, { el, x, y }, address), text, selected,
    bounds: `x=${Math.round(r.x)}, y=${Math.round(r.y)}, width=${Math.round(r.width)}, height=${Math.round(r.height)}`,
    point: `${Math.round(r.x + x - local.x)}, ${Math.round(r.y + y - local.y)}`,
    viewport: `${innerWidth} × ${innerHeight} @ ${devicePixelRatio}x, ${document.documentElement.dataset.theme} theme`,
    styles: ["display", "position", "color", "background-color", "font-size", "font-weight", "padding", "margin", "gap", "border-radius"]
      .map(key => key + ": " + style.getPropertyValue(key)).join("; ")
  };
}

function annotationMarkdown(items) {
  const lines = ["# Ark UI feedback", "", "Please address each comment and verify the changes in the rendered interface.", ""];
  items.forEach((a, i) => {
    const details = [a.context, `Selector: ${a.frame ? a.frame + " → " : ""}${a.selector}`,
      `Viewport: ${a.viewport}`, `Bounds: ${a.bounds} · Selected at (${a.point})`];
    if (a.text) details.push("Element text: " + JSON.stringify(a.text));
    if (a.selected) details.push("Selected text: " + JSON.stringify(a.selected));
    details.push("Computed styles: " + a.styles);
    // Indent the captured page data as a Markdown code block.
    lines.push(`## Annotation ${i + 1} · ${a.label}`, "", a.note, "", details.join("\n").replace(/^/gm, "    "), "");
  });
  return lines.join("\n");
}

function setupAnnotations(describe, settle) {
  const key = "ark.annotations", storage = incognito ? null : profileLocal;
  function load() {
    try {
      const saved = JSON.parse(storage?.getItem(key) || "[]");
      if (Array.isArray(saved)) return saved.filter(a => a?.id && a.selector && a.note);
    } catch {}
    return [];
  }
  let items = load(), picking = false, hover = null, target = null, copying = false;
  const root = document.createElement("aside");
  root.id = "annotations";
  root.setAttribute("aria-label", "Interface annotations");
  root.innerHTML = `
    <div class="ann-outline" hidden><span></span></div>
    <div class="ann-pins" hidden></div>
    <div class="ann-bar row" hidden>
      <button class="icon-btn ann-grip" aria-label="Move annotation toolbar" title="Drag or use arrow keys to move">${ic("more", "sm")}</button>
      <button class="btn small ann-pick" aria-pressed="false" title="Select an element (Option-A)">${ic("locate", "sm")}Annotate</button>
      <button class="icon-btn ann-count" aria-expanded="false" aria-controls="ann-review" title="Review annotations">${ic("list", "sm")}<b></b></button>
      <button class="icon-btn ann-copy">${ic("copy", "sm")}</button>
      <button class="icon-btn ann-hide" title="Hide annotation toolbar" aria-label="Hide annotation toolbar">${ic("x", "sm")}</button>
      <div class="ann-hint small" hidden>Click to select · Up/Down change level · Esc cancels</div>
    </div>
    <section id="ann-review" hidden aria-label="Review annotations">
      <div class="row"><strong>Annotations</strong><span class="spacer"></span><button class="icon-btn ann-close" aria-label="Collapse annotations">${ic("x", "sm")}</button></div>
      <div class="ann-list"></div>
      <div class="row small ann-actions"><button class="icon-btn ann-clear">Clear…</button>
        <label><input type="checkbox"> Clear on copy</label><span class="spacer"></span>
        <button class="btn small primary ann-copy">${ic("copy", "sm")}<span>Copy annotations</span></button></div>
      <textarea class="ann-manual" readonly hidden aria-label="Copy feedback manually"></textarea>
    </section>
    <dialog aria-labelledby="ann-title">
      <div class="row"><strong id="ann-title"></strong><span class="spacer"></span>
        <button class="icon-btn ann-mic" aria-label="Dictate" title="Dictate">${ic("mic", "sm")}</button></div>
      <div class="ann-target small muted"></div>
      <textarea rows="3" autofocus aria-label="Comment" placeholder="What should change?"></textarea>
      <div class="row small ann-actions"><label><input type="checkbox"> Include excerpt</label><span class="spacer"></span>
        <button class="btn small ann-cancel">Cancel</button><button class="btn small primary ann-save" title="Save (Command-Enter)"></button></div>
    </dialog>`;
  const get = sel => $(sel, root), bar = get(".ann-bar"), panel = get("#ann-review"), editor = get("dialog");
  const note = get("dialog textarea"), include = get("dialog input"), save = get(".ann-save"), clear = get("#ann-review input");
  const outline = get(".ann-outline"), picker = get(".ann-pick"), count = get(".ann-count"), manual = get(".ann-manual");
  const contains = el => root.contains(el);
  for (const type of ["click", "pointerdown", "mousedown", "keydown"]) root.addEventListener(type, e => e.stopPropagation());
  document.body.append(root);
  arkSpeech.dictateInto(get(".ann-mic"), note);
  clear.checked = storage?.getItem(key + ".clear") === "true";
  clear.onchange = () => { storage?.setItem(key + ".clear", clear.checked); updateCopy(); };

  function persist() {
    try {
      if (items.length) storage?.setItem(key, JSON.stringify(items));
      else storage?.removeItem(key);
    } catch { toast("Couldn't save annotations. Copy them before closing this tab."); }
    render();
  }
  if (storage) window.addEventListener("storage", e => {
    if (e.key === (profileID === "default" ? key : `ark.${profileID}.${key}`)) { items = load(); render(); }
  });

  // Clamp floating controls to the viewport, even after resizing the window.
  const fit = (n, max) => Math.max(8, Math.min(n, max - 8));
  function place(el, x, y) {
    el.style.left = fit(x, innerWidth - el.offsetWidth) + "px";
    el.style.top = fit(y, innerHeight - el.offsetHeight) + "px";
  }
  function layout() {
    if (bar.hidden) return;
    if (bar.style.left) place(bar, bar.offsetLeft, bar.offsetTop);
    const b = bar.getBoundingClientRect(), extra = picking ? get(".ann-hint") : panel;
    if (!extra.hidden) {
      const above = b.top > innerHeight - b.bottom;
      extra.style.maxHeight = Math.max(80, (above ? b.top : innerHeight - b.bottom) - 16) + "px";
      place(extra, b.right - extra.offsetWidth, above ? b.top - extra.offsetHeight - 8 : b.bottom + 8);
    }
  }
  const grip = get(".ann-grip");
  grip.onpointerdown = e => {
    const dx = e.clientX - bar.offsetLeft, dy = e.clientY - bar.offsetTop;
    grip.setPointerCapture(e.pointerId);
    grip.onpointermove = ev => { place(bar, ev.clientX - dx, ev.clientY - dy); layout(); };
    grip.onlostpointercapture = () => { grip.onpointermove = null; refresh(); };
  };
  grip.onkeydown = e => {
    if (!e.key.startsWith("Arrow")) return;
    e.preventDefault();
    place(bar, bar.offsetLeft + (e.key === "ArrowRight" ? 16 : e.key === "ArrowLeft" ? -16 : 0),
      bar.offsetTop + (e.key === "ArrowDown" ? 16 : e.key === "ArrowUp" ? -16 : 0));
    layout();
  };

  function show() {
    if (!bar.hidden) return;
    bar.hidden = false;
    changes.observe(document.body, { childList: true, subtree: true, attributes: true, attributeFilter: ["hidden", "open", "class"] });
    profileSession.setItem(key + ".open", "1");
    refresh();
  }
  let confirmClear = false;
  function expand(open) {
    confirmClear = false;
    panel.hidden = !open || !items.length;
    count.setAttribute("aria-expanded", String(!panel.hidden));
    get(".ann-clear").textContent = "Clear…";
    manual.hidden = true;
    manual.value = "";
    layout();
    refresh();
  }
  function pick(on) {
    if (on) show();
    picking = on;
    hover = null;
    outline.hidden = true;
    picker.setAttribute("aria-pressed", String(on));
    get(".ann-hint").hidden = !on;
    document.documentElement.classList.toggle("ann-picking", on);
    expand(false);
  }
  picker.onclick = () => pick(!picking);
  $("#annotate-ui").onclick = () => { showMore(false); pick(true); };
  count.onclick = () => { const open = panel.hidden; pick(false); expand(open); };
  get(".ann-close").onclick = () => expand(false);
  get(".ann-hide").onclick = () => {
    pick(false);
    bar.hidden = true;
    changes.disconnect();
    if (root.parentElement !== document.body) document.body.append(root);
    profileSession.removeItem(key + ".open");
    get(".ann-pins").hidden = true;
  };

  function compose(item, el) {
    pick(false);
    show();
    target = item;
    const editing = item.note !== undefined;
    get("#ann-title").textContent = editing ? "Edit annotation" : "Add annotation";
    const description = get(".ann-target");
    description.textContent = `${item.label} · <${item.tag}> · ${item.address}`;
    description.title = item.context;
    note.value = item.note || "";
    include.parentElement.hidden = !item.text && !item.selected;
    include.checked = true;
    save.textContent = editing ? "Save" : "Add";
    save.disabled = !note.value.trim();
    get(".ann-mic").hidden = !canDictate();
    editor.showModal();
    if (el) {
      highlight(el);
      const r = annotationRect(el), below = r.y + r.height + 12;
      place(editor, r.x, below + editor.offsetHeight < innerHeight ? below : r.y - editor.offsetHeight - 12);
    } else place(editor, (innerWidth - editor.offsetWidth) / 2, (innerHeight - editor.offsetHeight) / 2);
    note.focus();
  }
  function add(point) { compose(annotationRecord(point, describe), point.el); }
  function finish() {
    if (note.readOnly) arkSpeech.cancelDictation();
    editor.close();
    target = null;
    outline.hidden = true;
    expand(true);
    if (items.length) count.focus();
    else picker.focus();
  }
  note.oninput = () => { save.disabled = !note.value.trim(); };
  get(".ann-cancel").onclick = finish;
  editor.oncancel = e => { e.preventDefault(); finish(); };
  save.onclick = () => {
    if (arkSpeech.finishDictation(note, save.onclick) || !note.value.trim()) return;
    const item = { ...target, note: note.value.trim() };
    if (!include.checked) { item.text = ""; item.selected = ""; }
    const i = items.findIndex(a => a.id === target.id);
    if (i < 0) items.push(item);
    else items[i] = item;
    persist();
    finish();
    get(".ann-list").children[i < 0 ? items.length - 1 : i].scrollIntoView({ block: "nearest" });
  };

  function updateCopy() {
    const label = clear.checked ? "Copy and clear annotations" : "Copy annotations";
    get(".ann-copy span").textContent = clear.checked ? "Copy and clear" : "Copy annotations";
    for (const b of $$(".ann-copy", root)) {
      b.disabled = copying || !items.length;
      b.title = label;
      b.setAttribute("aria-label", label);
    }
  }
  async function copy() {
    if (copying || !items.length) return;
    pick(false);
    const batch = items.slice(), remove = clear.checked, text = annotationMarkdown(batch);
    copying = true;
    updateCopy();
    try {
      if (!await copyText(text)) {
        expand(true);
        manual.value = text;
        manual.hidden = false;
        layout();
        manual.select();
        return;
      }
      // An edit replaces the item, so newer feedback survives a slow clipboard.
      if (remove) {
        items = items.filter(a => !batch.includes(a));
        persist();
      }
      toast(`Copied ${batch.length} annotation${batch.length === 1 ? "" : "s"}`);
    } finally { copying = false; updateCopy(); }
  }
  for (const b of $$(".ann-copy", root)) b.onclick = copy;
  get(".ann-clear").onclick = e => {
    if (!confirmClear) { confirmClear = true; e.currentTarget.textContent = "Clear all?"; layout(); return; }
    items = [];
    persist();
  };

  function render() {
    $("b", count).textContent = items.length;
    count.setAttribute("aria-label", `Review annotations (${items.length})`);
    count.disabled = !items.length;
    updateCopy();
    const list = get(".ann-list"), pins = get(".ann-pins");
    list.replaceChildren();
    pins.replaceChildren();
    items.forEach((item, i) => {
      const row = document.createElement("div"), pin = document.createElement("button");
      row.className = "ann-row";
      row.innerHTML = `<button class="ann-jump" title="Locate on this screen"><b>${i + 1}</b><span><strong>${esc(item.label)}</strong>
        <small class="muted">${esc(item.address)}</small></span></button>
        <button class="icon-btn" aria-label="Edit annotation ${i + 1}" title="Edit">${ic("pencil", "sm")}</button>
        <button class="icon-btn" aria-label="Remove annotation ${i + 1}" title="Remove">${ic("trash", "sm")}</button>
        <div>${esc(item.note)}</div>`;
      const [jump, edit, remove] = $$("button", row);
      edit.onclick = () => compose(item);
      remove.onclick = () => { items.splice(i, 1); persist(); };
      jump.onclick = () => {
        const el = find(item);
        if (!el?.getClientRects().length) return toast("This element isn't on the current screen.");
        el.scrollIntoView({ block: "center", inline: "nearest" });
        highlight(el);
        setTimeout(() => { if (!picking && !target) outline.hidden = true; }, 1400);
      };
      pin.className = "ann-pin";
      pin.textContent = i + 1;
      pin.title = item.note;
      pin.setAttribute("aria-label", `Show annotation ${i + 1}`);
      pin.onclick = () => { expand(true); jump.focus({ preventScroll: true }); row.scrollIntoView({ block: "nearest" }); };
      pins.append(pin);
      list.append(row);
    });
    expand(!panel.hidden);
  }

  function find(item, address = arkAddress.format(parseHash())) {
    if (item.address !== address) return null;
    try {
      const doc = item.frame ? $(item.frame)?.contentDocument : document;
      const el = doc?.querySelector(item.selector);
      if (el?.localName === item.tag && annotationLabel(el) === item.label) return el;
    } catch {} // The frame may have navigated away.
    return null;
  }

  let queued = false;
  function refresh() {
    if (queued || bar.hidden) return;
    queued = true;
    requestAnimationFrame(() => {
      queued = false;
      if (bar.hidden) return;
      // Native dialogs sit above all fixed layers and make their siblings inert.
      const host = document.querySelector("dialog[open]:not(#annotations dialog)") || document.body;
      if (root.parentElement !== host) host.append(root);
      if (hover?.el.isConnected) highlight(hover.el);
      else if (hover) { hover = null; outline.hidden = true; }
      const pins = get(".ann-pins");
      pins.hidden = picking || !!target;
      if (pins.hidden) return;
      const address = arkAddress.format(parseHash());
      items.forEach((item, i) => {
        const pin = pins.children[i], el = find(item, address);
        pin.hidden = true;
        if (!el) return;
        const r = annotationRect(el);
        if (!r.width || !r.height) return;
        const x = r.x + item.anchorX * r.width, y = r.y + item.anchorY * r.height;
        const surface = el.ownerDocument.defaultView.frameElement || el;
        if (!surface.contains(document.elementFromPoint(x, y))) return;
        if (item.frame) {
          const local = el.getBoundingClientRect();
          if (!el.contains(el.ownerDocument.elementFromPoint(local.x + x - r.x, local.y + y - r.y))) return;
        }
        pin.style.left = fit(x + 3, innerWidth - 22) + "px";
        pin.style.top = fit(y - 23, innerHeight - 22) + "px";
        pin.hidden = false;
      });
    });
  }
  function highlight(el) {
    outline.hidden = !el.isConnected;
    const r = annotationRect(el);
    Object.assign(outline.style, { left: r.x + "px", top: r.y + "px", width: r.width + "px", height: r.height + "px" });
    const label = $("span", outline);
    label.textContent = `<${el.localName}> ${annotationLabel(el)}`;
    place(label, r.x, r.y >= 38 ? r.y - 32 : r.y + r.height + 6);
  }

  function keys(e) {
    if (e.isComposing || bar.hidden && !e.altKey) return;
    // Home, Learn and Ask automatically focus their empty fields.
    const typing = e.target.isContentEditable || (e.target.matches?.("input, textarea, select") && e.target.value);
    if (editor.open) {
      if (e.key === "Escape") note.readOnly ? arkSpeech.cancelDictation() : finish();
      else if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) save.click();
      else return;
    } else if (e.altKey && !e.metaKey && !e.ctrlKey && e.code === "KeyA" && !typing) { if (!e.repeat) pick(!picking); }
    else if (e.key === "Escape" && picking) pick(false);
    else if (e.key === "Escape" && !panel.hidden) expand(false);
    else if (picking && hover && (e.key === "ArrowUp" || e.key === "ArrowDown")) {
      const next = e.key === "ArrowUp" ? hover.el.parentElement : hover.trail.pop();
      if (next && !next.matches("html, body")) {
        if (e.key === "ArrowUp") hover.trail.push(hover.el);
        hover.el = next;
        highlight(next);
      }
    } else if (picking && hover && e.key === "Enter") add(hover);
    else return;
    e.preventDefault();
    e.stopImmediatePropagation();
  }
  function watch(doc) {
    const win = doc.defaultView;
    win.addEventListener("keydown", keys, true);
    win.addEventListener("scroll", refresh, true);
    win.addEventListener("pointerover", e => {
      if (!picking) return;
      hover = null;
      outline.hidden = true;
      if (contains(e.target) || e.target.matches("html, body")) return;
      hover = { el: settle(e.target), x: e.clientX, y: e.clientY, trail: [] };
      highlight(hover.el);
    }, true);
    win.addEventListener("pointermove", e => {
      if (hover && hover.el.contains(e.target)) { hover.x = e.clientX; hover.y = e.clientY; }
    }, true);
    // Intercept before Ark, the frame's links and the map's drag handlers.
    for (const type of ["pointerdown", "mousedown", "pointerup", "mouseup", "click"]) win.addEventListener(type, e => {
      if (!picking || contains(e.target) || e.button !== 0 || e.target.closest(".ctx-menu")) return;
      e.stopImmediatePropagation();
      e.preventDefault();
      if (type !== "click" && !(type === "pointerup" && e.target.closest(":disabled"))) return;
      const el = hover?.el.contains(e.target) ? hover.el : settle(e.target);
      if (!el.matches("html, body")) add({ el, x: e.clientX, y: e.clientY });
    }, true);
    refresh();
  }
  const changes = new MutationObserver(records => {
    if (records.some(r => !contains(r.target))) refresh();
  });
  window.addEventListener("resize", () => {
    if (editor.open) place(editor, editor.offsetLeft, editor.offsetTop);
    layout();
    refresh();
  });
  window.addEventListener("hashchange", () => { if (picking) pick(false); refresh(); });
  if (profileSession.getItem(key + ".open")) show();
  render();
  return { watch, contains, add };
}
