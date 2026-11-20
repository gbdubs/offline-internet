// Resizable regions. Any element marked data-resize="right", "left", "top" or
// "bottom" gets a handle on that edge to drag. Sizes are remembered under
// data-resize-key, double-click resets, and the arrow keys work on a focused
// handle. Limits come from data-resize-min and data-resize-max, in pixels or
// as a share of the parent ("40%") or the window ("60vh", "50vw"). With
// data-resize-target, the handle sits on this element but sizes an ancestor,
// for a visible panel inside a larger invisible frame.
"use strict";

const arkResize = (() => {
  const EDGES = { right: ["width", 1, "x"], left: ["width", -1, "x"], bottom: ["height", 1, "y"], top: ["height", -1, "y"] };
  const stored = el => el.dataset.resizeKey && "ark.size." + el.dataset.resizeKey;
  const sized = el => (el.dataset.resizeTarget && el.closest(el.dataset.resizeTarget)) || el;

  function bounds(el) {
    const t = sized(el), dim = EDGES[el.dataset.resize][0], parent = t.offsetParent || t.parentElement;
    const room = dim === "width" ? parent?.clientWidth || innerWidth : parent?.clientHeight || innerHeight;
    const read = (s, fallback) => {
      if (!s) return fallback;
      const n = parseFloat(s);
      if (s.endsWith("vh")) return innerHeight * n / 100;
      if (s.endsWith("vw")) return innerWidth * n / 100;
      if (s.endsWith("%")) return room * n / 100;
      return n;
    };
    const min = read(el.dataset.resizeMin, 60);
    return [min, Math.max(min, read(el.dataset.resizeMax, room - 40))];
  }

  function apply(el, size, save) {
    const [dim] = EDGES[el.dataset.resize], [min, max] = bounds(el);
    size = Math.round(Math.min(max, Math.max(min, size)));
    const t = sized(el);
    t.style[dim] = size + "px";
    t.style[dim === "width" ? "maxWidth" : "maxHeight"] = "none";
    t.style[dim === "width" ? "flexBasis" : "flex"] = dim === "width" ? size + "px" : "none";
    el.classList.add("rz-sized");
    t.classList.add("rz-sized");
    el._rzHandle?.setAttribute("aria-valuenow", size);
    if (save && stored(el)) localStorage.setItem(stored(el), size);
    el.dispatchEvent(new CustomEvent("ark-resize", { detail: { size } }));
    return size;
  }

  function reset(el) {
    const [dim] = EDGES[el.dataset.resize], t = sized(el);
    for (const p of [dim, dim === "width" ? "maxWidth" : "maxHeight", "flexBasis", "flex"]) t.style[p] = "";
    el.classList.remove("rz-sized");
    t.classList.remove("rz-sized");
    if (stored(el)) localStorage.removeItem(stored(el));
    el.dispatchEvent(new CustomEvent("ark-resize", { detail: { size: 0 } }));
  }

  function attach(el) {
    const edge = EDGES[el.dataset.resize];
    if (!edge || el._rzHandle) return;
    const [dim, sign, axis] = edge;
    const cs = getComputedStyle(el);
    if (cs.position === "static") el.style.position = "relative";
    if (/auto|scroll/.test(cs.overflowX + cs.overflowY)) console.warn("resize: a handle inside a scrolling region scrolls away; wrap it in an .rz-box", el);
    const h = document.createElement("div");
    h.className = `rz rz-${el.dataset.resize}`;
    h.tabIndex = 0;
    h.setAttribute("role", "separator");
    h.setAttribute("aria-orientation", axis === "x" ? "vertical" : "horizontal");
    h.setAttribute("aria-label", el.dataset.resizeLabel || "Resize");
    h.title = (el.dataset.resizeLabel || "Drag to resize") + ". Double-click to reset.";
    el._rzHandle = h;
    el.append(h);
    const saved = stored(el) && +localStorage.getItem(stored(el));
    if (saved) requestAnimationFrame(() => apply(el, saved, false)); // once laid out, so limits are known
    const current = () => sized(el).getBoundingClientRect()[dim];

    h.addEventListener("pointerdown", e => {
      if (e.button !== 0) return;
      e.preventDefault();
      e.stopPropagation();
      const start = current(), from = axis === "x" ? e.clientX : e.clientY;
      let last = start;
      h.setPointerCapture(e.pointerId);
      document.body.classList.add("rz-dragging", `rz-drag-${axis}`);
      const move = ev => { last = apply(el, start + sign * ((axis === "x" ? ev.clientX : ev.clientY) - from), false); };
      const end = () => {
        h.removeEventListener("pointermove", move);
        document.body.classList.remove("rz-dragging", `rz-drag-${axis}`);
        if (last !== start) apply(el, last, true);
      };
      h.addEventListener("pointermove", move);
      h.addEventListener("pointerup", end, { once: true });
      h.addEventListener("pointercancel", end, { once: true });
    });
    h.addEventListener("dblclick", e => { e.stopPropagation(); reset(el); });
    h.addEventListener("click", e => e.stopPropagation());
    h.addEventListener("keydown", e => {
      const grow = { right: "ArrowRight", left: "ArrowLeft", bottom: "ArrowDown", top: "ArrowUp" }[el.dataset.resize];
      const shrink = { ArrowRight: "ArrowLeft", ArrowLeft: "ArrowRight", ArrowDown: "ArrowUp", ArrowUp: "ArrowDown" }[grow];
      const step = e.shiftKey ? 64 : 16;
      if (e.key === grow || e.key === shrink) { e.preventDefault(); apply(el, current() + (e.key === grow ? step : -step), true); }
      else if (e.key === "Home") { e.preventDefault(); reset(el); }
    });
  }

  // A region whose contents are redrawn keeps its handle.
  function ensure(el) {
    if (!el?.dataset?.resize) return;
    if (!el._rzHandle) attach(el);
    else if (el._rzHandle.parentNode !== el) el.append(el._rzHandle);
  }
  function scan(root) {
    if (root.nodeType !== 1) return;
    if (root.matches("[data-resize]")) ensure(root);
    root.querySelectorAll("[data-resize]").forEach(ensure);
  }
  new MutationObserver(list => {
    for (const m of list) {
      m.addedNodes.forEach(scan);
      ensure(m.target.closest?.("[data-resize]"));
    }
  }).observe(document.documentElement, { childList: true, subtree: true });
  scan(document.documentElement);
  return { attach, reset, apply };
})();
window.arkResize = arkResize;
