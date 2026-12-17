// Reader zoom lives inside the reading pane. Native PDF viewers and sandboxed
// collections own their document, so scale their frame within a scrollable pane.
const arkReaderZoom = (() => {
  let active;

  function open(frame, stale, pdf) {
    const pane = frame.closest(".reader-view");
    const viewport = pane.querySelector(".reader-viewport");
    const surface = frame.parentElement;
    const controls = pane.querySelector(".reader-controls");
    const toggle = controls.querySelector(".reader-tools-toggle");
    const tools = pane.querySelector(".reader-tools");
    const panButton = tools.querySelector("[data-pan]");
    const [zoomOut, reset, zoomIn] = tools.querySelectorAll("[data-zoom]");
    const overlay = viewport.querySelector(".reader-pan");
    const events = new AbortController();
    const options = { capture: true, signal: events.signal };
    let scale = 1, doc, style, childEvents, drag;
    let panning = false, control = false, openedByButton = false, hideTimer;

    function showTools(show) {
      clearTimeout(hideTimer);
      tools.hidden = !show;
      toggle.setAttribute("aria-expanded", show);
    }
    function hideAfterZoom() {
      clearTimeout(hideTimer);
      if (openedByButton || panning || tools.hidden) return;
      hideTimer = setTimeout(() => {
        if (!controls.matches(":hover") && !tools.matches(":focus-within")) showTools(false);
      }, 2000);
    }
    function dismissTools() {
      const restoreFocus = tools.contains(document.activeElement) || document.activeElement === overlay;
      openedByButton = panning = false;
      paintPan();
      showTools(false);
      if (restoreFocus) toggle.focus({ preventScroll: true });
    }
    function dismissOutside(e) {
      if (!tools.hidden && !panning && !controls.contains(e.target)) dismissTools();
    }

    function paint() {
      if (doc) {
        style.textContent = scale === 1 ? "" : `html { zoom: ${scale} !important; }`;
      }
      frame.style.transform = !doc && scale !== 1 ? `scale(${scale})` : "";
      reset.textContent = `${Math.round(scale * 100)}%`;
      reset.setAttribute("aria-label", `Reset zoom, currently ${reset.textContent}`);
      zoomOut.disabled = scale === 0.5;
      zoomIn.disabled = scale === 4;
    }

    function scrollTarget() { return doc ? scrollerOf(doc) : surface; }
    function scrollScale(el) {
      return doc && el !== doc.scrollingElement && el !== doc.documentElement ? scale : 1;
    }
    function setZoom(value, point) {
      showTools(true);
      hideAfterZoom();
      const next = Math.min(4, Math.max(0.5, value));
      if (next === scale) return;
      const el = scrollTarget();
      const root = doc && (doc.scrollingElement || doc.documentElement);
      const rect = !doc ? viewport.getBoundingClientRect()
        : el === root ? { left: 0, top: 0, width: frame.clientWidth, height: frame.clientHeight }
        : el.getBoundingClientRect();
      const x = (point?.x ?? rect.left + rect.width / 2) - rect.left;
      const y = (point?.y ?? rect.top + rect.height / 2) - rect.top;
      const unit = scrollScale(el);
      const left = (el.scrollLeft * unit + x) * next / scale - x;
      const top = (el.scrollTop * unit + y) * next / scale - y;
      scale = next;
      paint();
      el.scrollLeft = left / scrollScale(el);
      el.scrollTop = top / scrollScale(el);
    }

    function change(step) {
      const percent = Math.round(scale * 100);
      const n = step > 0 ? Math.floor(percent / 25) + 1 : Math.ceil(percent / 25) - 1;
      setZoom(step ? n / 4 : 1);
    }
    function onKey(e) {
      if (e.key === "Escape" && !tools.hidden && visible()) { dismissTools(); return; }
      if ((!e.ctrlKey && !e.metaKey) || e.altKey || !visible()) return;
      const step = { "+": 1, "=": 1, "-": -1, "0": 0 }[e.key];
      if (step === undefined) return;
      e.preventDefault();
      change(step);
    }
    function visible() { return pane.isConnected && getComputedStyle(pane).visibility === "visible"; }
    function wheel(delta, x, y) {
      if (!visible()) return false;
      const rect = viewport.getBoundingClientRect();
      if (x < rect.left || y < rect.top || x >= rect.right || y >= rect.bottom) return false;
      // Child scroll positions are measured in the frame's coordinate space.
      const point = doc ? { x: x - rect.left, y: y - rect.top } : { x, y };
      setZoom(scale * Math.exp(-Math.max(-200, Math.min(200, delta)) / 500), point);
      return true;
    }
    function onWheel(e) {
      const rect = e.currentTarget === doc ? frame.getBoundingClientRect() : { left: 0, top: 0 };
      const unit = e.deltaMode === 1 ? 16 : e.deltaMode === 2 ? viewport.clientHeight : 1;
      if (e.ctrlKey && wheel(e.deltaY * unit, rect.left + e.clientX, rect.top + e.clientY)) e.preventDefault();
      else if (e.target === overlay && panning) {
        const el = scrollTarget();
        el.scrollBy(e.deltaX * unit / scrollScale(el), e.deltaY * unit / scrollScale(el));
        e.preventDefault();
      }
    }

    function attach() {
      const found = frame.hasAttribute("sandbox") ? null : frame.contentDocument;
      if (found && (found === stale || found.URL === "about:blank")) return;
      childEvents?.abort();
      style?.remove();
      doc = !pdf && found?.body && /html|text\/plain/.test(found.contentType) && !found.querySelector("embed[type='application/pdf']") ? found : null;
      if (doc) {
        style = doc.createElement("style");
        (doc.head || doc.documentElement).append(style);
        childEvents = new AbortController();
        const opts = { capture: true, signal: childEvents.signal };
        doc.addEventListener("keydown", onKey, opts);
        doc.addEventListener("wheel", onWheel, { ...opts, passive: false });
        doc.addEventListener("pointerdown", dismissOutside, opts);
      }
      paint();
    }
    frame.addEventListener("load", attach, options);
    attach();

    // With an opaque frame, the browser delivers wheel events to the outer
    // pane while Control is held in Ark's window or the pan tool has focus.
    function paintPan() {
      overlay.hidden = !panning && !control;
      overlay.classList.toggle("on", panning);
      panButton.setAttribute("aria-pressed", panning);
    }
    toggle.addEventListener("click", () => {
      if (!tools.hidden) { dismissTools(); return; }
      openedByButton = true;
      showTools(true);
    }, options);
    controls.addEventListener("pointerleave", hideAfterZoom, options);
    controls.addEventListener("focusout", hideAfterZoom, options);
    window.addEventListener("pointerdown", dismissOutside, options);
    tools.addEventListener("click", e => {
      const button = e.target.closest("button");
      if (button?.hasAttribute("data-zoom")) change(Number(button.dataset.zoom));
      if (button === panButton) {
        panning = !panning;
        paintPan();
        if (panning) overlay.focus({ preventScroll: true });
        hideAfterZoom();
      }
    }, options);
    window.addEventListener("keydown", e => {
      if (e.key === "Control" && !doc && !window.arkNative && visible()) { control = true; paintPan(); }
      onKey(e);
    }, options);
    window.addEventListener("keyup", e => {
      if (e.key === "Control" && control) { control = false; paintPan(); }
    }, options);
    window.addEventListener("blur", () => {
      control = false;
      paintPan();
      if (!panning && document.activeElement === frame) dismissTools();
    }, options);
    viewport.addEventListener("wheel", onWheel, { ...options, passive: false });
    overlay.addEventListener("pointerdown", e => {
      if (!panning || e.button !== 0) return;
      const el = scrollTarget();
      drag = { id: e.pointerId, el, x: e.clientX, y: e.clientY, left: el.scrollLeft, top: el.scrollTop };
      overlay.focus({ preventScroll: true });
      overlay.setPointerCapture(e.pointerId);
      overlay.classList.add("dragging");
    });
    overlay.addEventListener("pointermove", e => {
      if (drag?.id !== e.pointerId) return;
      const unit = scrollScale(drag.el);
      drag.el.scrollLeft = drag.left - (e.clientX - drag.x) / unit;
      drag.el.scrollTop = drag.top - (e.clientY - drag.y) / unit;
    });
    overlay.addEventListener("lostpointercapture", () => {
      drag = null;
      overlay.classList.remove("dragging");
    });
    overlay.addEventListener("keydown", e => {
      const offset = { ArrowLeft: [-1, 0], ArrowRight: [1, 0], ArrowUp: [0, -1], ArrowDown: [0, 1] }[e.key];
      if (!offset || e.ctrlKey || e.metaKey || e.altKey) return;
      e.preventDefault();
      const el = scrollTarget(), unit = 40 / scrollScale(el);
      el.scrollBy(offset[0] * unit, offset[1] * unit);
    });
    active = { change, wheel, visible, close() {
      events.abort();
      childEvents?.abort();
      style?.remove();
      frame.style.transform = "";
      surface.scrollTo(0, 0);
      openedByButton = panning = control = false;
      paintPan();
      showTools(false);
    } };
  }
  return {
    open,
    close() { active?.close(); active = null; },
    change(step) {
      if (!active?.visible()) return false;
      active.change(step);
      return true;
    },
    wheel(delta, x, y) { return active?.wheel(delta, x, y) ?? false; },
  };
})();
