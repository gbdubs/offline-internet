"use strict";
// A small Markdown renderer for assistant replies. Everything is escaped, so
// model output can never add markup, and it copes with text still streaming in.
(function (root) {
  const esc = s => String(s ?? "").replace(/[&<>"']/g, c => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));

  // geo: links, as used by Wikipedia and Wikivoyage (RFC 5870).
  function parseGeo(uri) {
    const m = /^geo:\s*(-?\d+(?:\.\d+)?)\s*,\s*(-?\d+(?:\.\d+)?)(?:,-?\d+(?:\.\d+)?)?([;?].*)?$/i.exec(String(uri || "").trim());
    if (!m) return null;
    const lat = +m[1], lon = +m[2], rest = m[3] || "";
    if (lat < -90 || lat > 90 || lon < -180 || lon > 180) return null;
    const crs = /;crs=([^;?]+)/i.exec(rest);
    if (crs && crs[1].toLowerCase() !== "wgs84") return null;
    const out = { lat, lon };
    const z = /[?&]z=(\d+)/i.exec(rest);
    if (z) out.zoom = +z[1];
    const q = /[?&]q=[^&(]*\(([^)]*)\)/i.exec(rest);
    if (q) { try { out.label = decodeURIComponent(q[1].replace(/\+/g, " ")); } catch { out.label = q[1]; } }
    return out;
  }
  function geoHash(g) {
    const p = new URLSearchParams({ lat: g.lat, lon: g.lon });
    if (g.zoom) p.set("zoom", g.zoom);
    if (g.label) p.set("label", g.label);
    return "#/maps?" + p;
  }

  function linkAttrs(url) {
    if (/^ark:\/\//i.test(url)) return `href="${esc(url)}"`;
    if (/^https?:\/\//i.test(url)) return `href="${esc(url)}" target="_blank" rel="noopener"`;
    if (/^\/(kiwix|files)\//.test(url)) return `href="#/read?u=${encodeURIComponent(url)}"`;
    if (/^#\//.test(url)) return `href="${esc(url)}"`;
    const g = parseGeo(url);
    return g ? `href="${esc(geoHash(g))}"` : "";
  }

  const isSpace = c => c === undefined || /\s/.test(c);
  const isWord = c => c !== undefined && /[\p{L}\p{N}]/u.test(c);

  function closing(s, delim, from) {
    for (let i = from; (i = s.indexOf(delim, i)) >= 0; i++) {
      if (s[i - 1] !== "\\" && !isSpace(s[i - 1]) && s[i + delim.length] !== delim[0]) return i;
    }
    return -1;
  }

  function inline(s, sources) {
    let out = "", text = "";
    const flush = () => { out += esc(text); text = ""; };
    const emit = html => { flush(); out += html; };
    for (let i = 0; i < s.length;) {
      const c = s[i], rest = s.slice(i);
      let m;
      if (c === "\\" && /[\\`*_{}[\]()#+\-.!|~>]/.test(s[i + 1] || "")) { text += s[i + 1]; i += 2; continue; }
      if (c === "\n") { emit("<br>"); i++; continue; }
      if (c === "`" && (m = /^(`+)([\s\S]*?[^`])\1(?!`)/.exec(rest))) {
        emit(`<code>${esc(m[2].replace(/^ (.*) $/s, "$1"))}</code>`); i += m[0].length; continue;
      }
      if ((c === "[" || (c === "!" && s[i + 1] === "[")) && (m = /^!?\[((?:[^\[\]\\]|\\.|\[[^\]]*\])*)\]\(\s*<?([^\s<>()]+(?:\([^\s()]*\)[^\s<>()]*)*)>?(?:\s+"[^"]*")?\s*\)/.exec(rest))) {
        const attrs = linkAttrs(m[2]), label = inline(m[1], sources);
        emit(attrs ? `<a ${attrs}>${label || esc(m[2])}</a>` : label); i += m[0].length; continue;
      }
      if (c === "[" && (m = /^\[(\d+(?:\s*,\s*\d+)*)\]/.exec(rest))) {
        const nums = m[1].split(",").map(n => +n), found = nums.map(n => sources?.find(x => x.n === n));
        if (found.every(Boolean)) {
          emit(found.map(x => !x.link ? `<span class="cite" title="${esc(x.title)}">${x.n}</span>` // an attached file
            : `<a class="cite" title="${esc(x.title)}" href="${x.link.startsWith("#") ? esc(x.link) : `#/read?u=${encodeURIComponent(x.link)}&t=${encodeURIComponent(x.title)}`}">${x.n}</a>`).join(""));
          i += m[0].length; continue;
        }
      }
      if (c === "<" && (m = /^<((?:(?:https?|ark):\/\/|geo:)[^\s<>]+)>/i.exec(rest))) {
        emit(`<a ${linkAttrs(m[1])}>${esc(m[1])}</a>`); i += m[0].length; continue;
      }
      if (/[ahg]/i.test(c) && !isWord(s[i - 1]) && (m = /^(?:(?:https?|ark):\/\/[^\s<>]+|geo:-?\d+(?:\.\d+)?,-?\d+(?:\.\d+)?)/i.exec(rest))) {
        const url = m[0].replace(/[.,;:!?'")\]]+$/, "");
        const attrs = linkAttrs(url);
        if (attrs) { emit(`<a ${attrs}>${esc(url)}</a>`); i += url.length; continue; }
      }
      let done = false;
      for (const [d, tag] of [["**", "strong"], ["__", "strong"], ["~~", "del"], ["*", "em"], ["_", "em"]]) {
        if (!rest.startsWith(d) || isSpace(s[i + d.length])) continue;
        if (d[0] === "_" && isWord(s[i - 1])) continue;
        let end = closing(s, d, i + d.length);
        if (end >= 0 && d[0] === "_" && isWord(s[end + d.length])) end = -1;
        if (end > i + d.length) {
          emit(`<${tag}>${inline(s.slice(i + d.length, end), sources)}</${tag}>`);
          i = end + d.length; done = true; break;
        }
      }
      if (done) continue;
      text += c; i++;
    }
    flush();
    return out;
  }

  const HR = /^ {0,3}([-*_])(?:\s*\1){2,}\s*$/;
  const HEADING = /^ {0,3}(#{1,6})\s+(.*?)\s*#*\s*$/;
  const FENCE = /^( {0,3})(`{3,}|~{3,})\s*([^\s`]*)[^`]*$/;
  const QUOTE = /^ {0,3}>\s?/;
  const ITEM = /^(\s*)([-*+•]|\d{1,9}[.)])(\s+)(.*)$/;
  const TABLE_RULE = /^\s*\|?\s*:?-{1,}:?\s*(\|\s*:?-{1,}:?\s*)*\|?\s*$/;

  function cells(line) {
    let s = line.trim().replace(/^\|/, "");
    const out = []; let cur = "", code = false;
    for (let i = 0; i < s.length; i++) {
      const c = s[i];
      if (c === "\\" && s[i + 1] === "|") { cur += "|"; i++; continue; }
      if (c === "`") code = !code;
      if (c === "|" && !code) { out.push(cur.trim()); cur = ""; continue; }
      cur += c;
    }
    if (cur.trim()) out.push(cur.trim());
    return out;
  }
  const startsTable = (l, i) => l[i].includes("|") && i + 1 < l.length && l[i + 1].includes("-") && TABLE_RULE.test(l[i + 1]) && l[i + 1].includes("|") === true;
  const startsBlock = (l, i) => HEADING.test(l[i]) || FENCE.test(l[i]) || HR.test(l[i]) || QUOTE.test(l[i]) || startsTable(l, i) || (ITEM.test(l[i]) && !/^\s*\d{2,}/.test(l[i]));

  function codeBlock(lang, code) {
    return `<div class="code-block"><div class="code-head"><span>${esc(lang)}</span><button type="button" class="code-copy" data-copy-code>Copy</button></div><pre><code>${esc(code)}</code></pre></div>`;
  }

  function list(l, start, sources) {
    const first = ITEM.exec(l[start]);
    const ordered = /\d/.test(first[2]), base = first[1].length;
    let html = "", i = start;
    while (i < l.length) {
      const m = ITEM.exec(l[i]);
      if (!m || m[1].length > base + 1 || /\d/.test(m[2]) !== ordered) break;
      const inner = m[1].length + m[2].length + m[3].length;
      const body = [m[4]];
      i++;
      for (; i < l.length; i++) {
        const line = l[i];
        if (!line.trim()) {
          let n = i; while (n < l.length && !l[n].trim()) n++;
          if (n >= l.length) { i = n; break; }
          const indent = /^\s*/.exec(l[n])[0].length;
          if (indent >= Math.min(inner, base + 2)) { body.push(""); continue; }
          break;
        }
        const indent = /^\s*/.exec(line)[0].length, sub = ITEM.exec(line);
        if (sub && indent <= base) break;
        if (indent >= Math.min(inner, base + 2)) { body.push(line.slice(Math.min(indent, inner))); continue; }
        if (startsBlock(l, i)) break;
        body.push(line.trim()); // a wrapped line
      }
      let content = body;
      let box = "";
      const task = /^\[([ xX])\]\s+(.*)$/.exec(content[0]);
      if (task) { box = `<input type="checkbox" disabled ${task[1] !== " " ? "checked" : ""}> `; content = [task[2], ...content.slice(1)]; }
      html += `<li>${box}${blocks(content, sources, true)}</li>`;
      let n = i; while (n < l.length && !l[n].trim()) n++;
      const next = n < l.length && ITEM.exec(l[n]);
      if (next && next[1].length <= base + 1 && /\d/.test(next[2]) === ordered) i = n; else break;
    }
    const num = parseInt(first[2], 10);
    return { end: i, html: ordered ? `<ol${num > 1 ? ` start="${num}"` : ""}>${html}</ol>` : `<ul>${html}</ul>` };
  }

  function blocks(l, sources, tight) {
    let html = "";
    for (let i = 0; i < l.length;) {
      const line = l[i];
      let m;
      if (!line.trim()) { i++; continue; }
      if ((m = FENCE.exec(line))) {
        const close = new RegExp(`^ {0,3}${m[2][0]}{${m[2].length},}\\s*$`);
        const code = [];
        for (i++; i < l.length && !close.test(l[i]); i++) code.push(l[i].slice(Math.min(m[1].length, /^ */.exec(l[i])[0].length)));
        i++;
        html += codeBlock(m[3], code.join("\n"));
      } else if ((m = HEADING.exec(line))) {
        const h = Math.min(m[1].length + 1, 6);
        html += `<h${h}>${inline(m[2], sources)}</h${h}>`; i++;
      } else if (HR.test(line)) {
        html += "<hr>"; i++;
      } else if (QUOTE.test(line)) {
        const q = [];
        for (; i < l.length && QUOTE.test(l[i]); i++) q.push(l[i].replace(QUOTE, ""));
        html += `<blockquote>${blocks(q, sources)}</blockquote>`;
      } else if (startsTable(l, i)) {
        const head = cells(line), rule = cells(l[i + 1]);
        const align = rule.map(c => c.startsWith(":") && c.endsWith(":") ? "center" : c.endsWith(":") ? "right" : c.startsWith(":") ? "left" : "");
        const td = (tag, row) => head.map((_, k) => `<${tag}${align[k] ? ` style="text-align:${align[k]}"` : ""}>${inline(row[k] || "", sources)}</${tag}>`).join("");
        let body = "";
        for (i += 2; i < l.length && l[i].trim() && l[i].includes("|"); i++) body += `<tr>${td("td", cells(l[i]))}</tr>`;
        html += `<div class="table-wrap"><table><thead><tr>${td("th", head)}</tr></thead><tbody>${body}</tbody></table></div>`;
      } else if (ITEM.test(line)) {
        const r = list(l, i, sources);
        html += r.html; i = Math.max(r.end, i + 1);
      } else {
        const p = [line.trim()];
        for (i++; i < l.length && l[i].trim() && !startsBlock(l, i); i++) {
          if (/^ {0,3}=+\s*$/.test(l[i])) break;
          p.push(l[i].trim());
        }
        if (i < l.length && /^ {0,3}(=+|-{2,})\s*$/.test(l[i])) {
          const h = l[i].trim()[0] === "=" ? 2 : 3;
          html += `<h${h}>${inline(p.join(" "), sources)}</h${h}>`; i++;
        } else {
          const text = inline(p.join("\n"), sources);
          html += tight && !html ? text : `<p>${text}</p>`;
        }
      }
    }
    return html;
  }

  root.renderMarkdown = (src, sources) => blocks(String(src ?? "").replace(/\r\n?/g, "\n").split("\n"), sources);
  root.parseGeo = parseGeo;
  root.geoHash = geoHash;
})(globalThis);
