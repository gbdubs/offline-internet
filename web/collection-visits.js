"use strict";

// Runs inside a downloaded website. The iframe remains cross-origin to Ark.
(() => {
  if (window.parent === window) return;
  const style = document.createElement("style");
  style.textContent = `a[href][data-ark-visited]:not([download], [role="button"], [role="tab"], .btn, .button, .chip, .icon-btn, .tb-icon, .primary, .secondary) {
    color: var(--ark-visited-light) !important;
    color: light-dark(var(--ark-visited-light), var(--ark-visited-dark)) !important;
  }`;
  document.head.append(style);

  let visited = new Set(), pending = false, request = 0;
  function paint() {
    if (pending || !visited.size) return;
    pending = true;
    requestAnimationFrame(() => {
      pending = false;
      for (const anchor of document.querySelectorAll("a[href]:not([download])")) {
        let wasVisited = false;
        const href = anchor.getAttribute("href");
        try {
          const url = new URL(href, anchor.baseURI);
          const key = url.pathname.replace(/\/index\.html$/, "/") + url.search;
          wasVisited = !href.startsWith("#") && url.origin === location.origin && visited.has(key);
        } catch {}
        anchor.toggleAttribute("data-ark-visited", wasVisited);
      }
    });
  }
  function refresh() {
    // A reply on this port belongs to this document, even if the iframe
    // navigates before Ark responds.
    const channel = new MessageChannel();
    const current = ++request;
    channel.port1.onmessage = e => {
      channel.port1.close();
      if (current !== request) return;
      visited = new Set(e.data.visited);
      document.documentElement.style.setProperty("--ark-visited-light", e.data.light);
      document.documentElement.style.setProperty("--ark-visited-dark", e.data.dark);
      paint();
    };
    window.parent.postMessage({ type: "ark-collection-visit", path: location.pathname + location.search }, location.origin, [channel.port2]);
  }
  const hasLink = node => node.matches?.("a[href]") || node.querySelector?.("a[href]");
  new MutationObserver(records => {
    if (records.some(r => r.type === "attributes" ? r.target.localName === "a" : [...r.addedNodes].some(hasLink))) paint();
  }).observe(document, { subtree: true, childList: true, attributes: true, attributeFilter: ["href", "download"] });
  window.addEventListener("pageshow", refresh);
  window.addEventListener("popstate", refresh);
})();
