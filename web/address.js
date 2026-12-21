"use strict";

// Public links describe a destination in the receiving library. The server
// address, tab, profile, incognito mode and one-shot actions stay out of them.
const stableLink = l => l.replace(/^(\/kiwix\/content\/[^/?#]+?)_\d{4}-\d{2}[a-z]?(?=[/?#]|$)/, "$1");
const arkAddress = (() => {
  // Keep keys in a fixed order so equivalent routes share a bookmark. A new
  // screen gets a plain address automatically. Opt in to shareable parameters
  // here, never commands like ask?q= (send a message) or music?play=.
  const fields = {
    search: "q in not type xtype sort match scope lang item",
    learn: "g s topic plan", ask: "c", music: "c q",
    calculators: "tool sheet starter new folder q title ai",
    parts: "family q id sheet", manage: "tab item cat coverage lat lon", storage: "cat m safe sort",
    maps: "book lat lon zoom label q coverage view edit show mode stops",
    radio: "q kind band country sort same state area", "weather-radio": "q country sort state area",
    saved: "tab f q offset", documents: "file folder starred", workshop: "p", help: "p q",
    browse: "book at pos", read: "page at query", file: "page query", related: "t query"
  };
  const release = /_\d{4}-\d{2}[a-z]?$/;
  const stem = name => name.replace(release, "");
  const suffix = p => p.toString() ? "?" + p : "";
  function select(name, params) {
    const out = new URLSearchParams();
    for (const key of (fields[name] || "").split(" ")) {
      if (key && params.has(key)) out.set(key, key === "book" ? stem(params.get(key)) : params.get(key));
    }
    return out;
  }

  function format({ route, params }) {
    let name = route || (params.get("q") ? "search" : "home");
    if (!Object.prototype.hasOwnProperty.call(routes, route)) return "ark://home";
    if (name === "manuals") name = "documents";
    if (name === "search" && !params.get("q")) return "ark://home";
    if (name === "read" || name === "related") {
      const link = params.get("u") || "";
      const file = link.startsWith("/files/");
      if (!file && !link.startsWith("/kiwix/content/")) return "ark://home";
      if (file) name = "file";
      const url = new URL(link, location.origin);
      const path = file ? url.pathname.slice("/files".length)
        : stableLink(url.pathname).slice("/kiwix/content".length);
      const p = select(name, params);
      // The underlying page can have a query of its own.
      if (url.search) p.set("query", url.search.slice(1));
      return "ark://" + name + path + suffix(p) + url.hash;
    }
    const p = select(name, params);
    if (name === "saved") {
      if (p.get("tab") === "bookmarks") p.delete("tab");
      if (p.get("f") === "all") p.delete("f");
    }
    return "ark://" + name + suffix(p);
  }

  // Parse the original spelling before URL can normalize away dot segments,
  // credentials or a port. Only ever return a hash in the current Ark shell.
  function hash(value) {
    const match = /^ark:\/\/([a-z][a-z0-9-]*)(\/[^?#]*)?(?:\?([^#]*))?(#.*)?$/i.exec(value.trim());
    if (!match || /[\x00-\x1f\\]/.test(match[0])) return null;
    const [, host, path = "", query = "", anchor = ""] = match;
    const name = host.toLowerCase(), route = name === "home" ? "" : name === "file" ? "read" : name;
    if (!Object.prototype.hasOwnProperty.call(routes, route)) return null;
    try {
      decodeURIComponent(match[0]);
      const raw = new URLSearchParams(query), p = select(name, raw);
      if ([...raw].length !== [...p].length) return null;
      if (route === "read" || route === "related") {
        const decoded = decodeURIComponent(path);
        if (!/^\/[^/]/.test(decoded) || /[\x00-\x1f\\]|(?:^|\/)\.{1,2}(?:\/|$)/.test(decoded)) return null;
        if (name === "file" && !/^\/(docs|apps|web)\/.+/.test(path)) return null;
        if (p.has("page") && !/^[1-9]\d*$/.test(p.get("page"))) return null;
        if (p.has("at") && !(+p.get("at") >= 0 && +p.get("at") <= 1)) return null;
        const inner = p.get("query") || "";
        if (inner.includes("#")) return null;
        p.delete("query");
        const base = name === "file" ? "/files" : "/kiwix/content";
        const url = new URL(base + path + (inner ? "?" + inner : "") + anchor, location.origin);
        p.set("u", url.pathname + url.search + url.hash);
      } else if (path && path !== "/" || anchor) return null;
      return "#/" + route + suffix(p);
    } catch { return null; }
  }

  // As with saved reading positions, prefer the exact release if present.
  function archive(books, name) {
    if (!name) return;
    return books.find(b => b.name === name) || books.find(b => stem(b.name) === stem(name));
  }
  return { format, hash, stem, archive };
})();
