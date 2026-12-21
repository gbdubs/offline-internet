"use strict";

// Translations live only in the open screen or reader. Language preferences
// belong to the current profile and are independent of the search language.
const arkTranslate = (() => {
  const always = () => profileLocal.getItem("ark.translateAlways") === "1";
  const available = llm => !llm.unsupported && llm.models?.some(m => m.fits);
  function language(languages) {
    const saved = profileLocal.getItem("ark.translateDefault") || profileLocal.getItem("ark.translateTo");
    return languages.includes(saved) ? saved : "English";
  }
  const scrollPreference = "ark.translateOnScroll";
  let active = null;

  // The Settings page saves changes immediately. The toolbar dialog waits
  // for Save before applying automatic translation to the current page.
  async function drawSettings(box, onEnable) {
    const live = onScreen();
    let llm;
    try { llm = await api("/api/llm"); }
    catch (e) {
      if (box) box.textContent = e.message;
      else if (live()) toast(e.message);
      return;
    }
    if (!live()) return;
    const prefix = box ? "settings" : "tr";
    const body = `<label class="fld">Default translation language<select id="${prefix}-default">
      ${llm.languages.map(lang => `<option>${esc(lang)}</option>`).join("")}</select></label>
      <label class="check"><input type="checkbox" id="${prefix}-always">Always translate pages I open</label>
      <p class="small muted">These settings apply to this profile. Automatic translation covers whole articles and the PDF page you open.</p>
      ${available(llm) ? "" : '<p class="small">Translation needs a compatible model from Get Content.</p>'}`;
    function save() {
      const changed = target.value !== language(llm.languages) || auto.checked !== always();
      profileLocal.setItem("ark.translateDefault", target.value);
      profileLocal.setItem("ark.translateAlways", auto.checked ? "1" : "0");
      if (!changed || !live()) return;
      if (!box && $("#settings-default")) {
        $("#settings-default").value = target.value;
        $("#settings-always").checked = auto.checked;
      }
      if (!onEnable) return;
      if (active?.automatic || auto.checked) close();
      if (auto.checked && available(llm)) onEnable(true);
    }
    if (box) box.innerHTML = body;
    else modal({ title: "Translation settings", body: `<div class="stack">${body}</div>`, ok: "Save", onOk: save });
    const target = $(`#${prefix}-default`), auto = $(`#${prefix}-always`);
    target.value = language(llm.languages);
    auto.checked = always();
    if (box) target.onchange = auto.onchange = save;
    else target.focus();
  }

  function close() {
    if (!active) return;
    active.job?.abort();
    active.job = null;
    const restore = active.cleanup?.();
    active.root.remove();
    restore?.();
    active.button?.classList.remove("on");
    active.button?.setAttribute("aria-expanded", "false");
    active = null;
  }

  async function screen() {
    main.innerHTML = '<section class="translator" id="translator"></section>';
    await open($("#translator"));
  }

  function article(frame) {
    const doc = frame.contentDocument;
    const sections = [];
    if (doc?.body && doc.URL !== "about:blank" && /^(text\/(html|plain)|application\/xhtml\+xml)$/.test(doc.contentType)) {
      const numbering = new Map();
      const blocks = arkSpeech.articleBlocks(doc, false, el => {
        if (!el.getClientRects().length) return "";
        const text = el.innerText.trim();
        if (!text || el.tagName !== "LI") return text;
        const list = el.parentElement;
        if (list.tagName !== "OL") return "- " + text;
        const start = list.reversed && !list.hasAttribute("start") ? list.children.length : list.start;
        const n = el.hasAttribute("value") ? el.value : numbering.get(list) ?? start;
        numbering.set(list, n + (list.reversed ? -1 : 1));
        return n + ". " + text;
      });
      for (const { el, text } of blocks) {
        const heading = /^H[1-6]$/.test(el.tagName);
        if (!sections.length || heading) sections.push({ title: heading ? text : "Introduction", blocks: [], el });
        sections.at(-1).blocks.push({ el, text });
      }
      return { frame, doc, sections };
    }
    return {};
  }

  // Keep passages crossing the viewport edges intact. Read visible text first,
  // then text up to a third of a screen below it when following the scroll.
  function pagePassages(doc, whole, follow = false) {
    const app = doc === document, win = doc.defaultView;
    const scroll = app ? main : scrollerOf(doc);
    const bounds = scroll.getBoundingClientRect();
    const inner = scroll !== doc.scrollingElement;
    const top = app ? active.root.getBoundingClientRect().bottom : inner ? Math.max(0, bounds.top) : 0;
    const bottom = inner ? Math.min(win.innerHeight, bounds.bottom) : win.innerHeight;
    const limit = follow ? bottom + (bottom - top) / 3 : bottom;
    const walker = doc.createTreeWalker(app ? main : doc.body, NodeFilter.SHOW_TEXT | NodeFilter.SHOW_ELEMENT, {
      acceptNode(node) {
        if (app && node.isContentEditable) return NodeFilter.FILTER_REJECT;
        if (node.parentElement?.classList.contains("ark-tr-layer")) return NodeFilter.FILTER_REJECT;
        if (node.nodeType === Node.TEXT_NODE || node.matches("br,img,svg,video,audio,iframe,canvas,.ark-tr-layer")) return NodeFilter.FILTER_ACCEPT;
        return node.matches("script,style,noscript,textarea,select,template,[hidden]") ? NodeFilter.FILTER_REJECT : NodeFilter.FILTER_SKIP;
      },
    });
    const range = doc.createRange(), passages = [];
    let passage;
    // Group inline links and emphasis with their surrounding text. Tables,
    // captions and plain divs can also contain visible text outside articleBlocks.
    for (let node = walker.nextNode(); node; node = walker.nextNode()) {
      if (node.nodeType !== Node.TEXT_NODE) {
        if (node.getClientRects().length) passage = null;
        continue;
      }
      const parent = node.parentElement;
      if (parent.closest("svg,video,audio,iframe,canvas")) continue;
      // On Ark screens, wrap only the text. Never move a control, combine
      // neighboring labels or hide a link inside a translated passage.
      if (app && (!/\p{L}/u.test(node.data) || /^\s*(?:ark|https?):\/\/\S+\s*$/i.test(node.data))) continue;
      const el = app ? node : parent.closest("p,h1,h2,h3,h4,h5,h6,li,dt,dd,blockquote,figcaption,pre,td,th,caption,div,section,article,main,body") || parent;
      if (whole && !whole.has(el) && !whole.has(el.closest("li,dd,blockquote"))) continue;
      if (passage?.el !== el && !node.data.trim()) continue;
      range.selectNodeContents(node);
      const r = range.getBoundingClientRect();
      if (!r.height || (!whole && (r.right <= 0 || r.left >= win.innerWidth))) continue;
      const style = win.getComputedStyle(parent);
      if (style.visibility !== "visible" || (style.display !== "contents" && parent.checkVisibility?.({ opacityProperty: true }) === false)) continue;
      if (passage?.el !== el) {
        passage = { el, node, text: "", visible: false, nearby: false, top: r.top };
        passages.push(passage);
      }
      passage.last = node;
      passage.text += node.data;
      if (whole || (r.bottom > top && r.top < bottom)) passage.visible = true;
      if (r.bottom > top && r.top < limit) passage.nearby = true;
    }
    return { readable: passages.length > 0,
      passages: [...passages.filter(p => p.visible), ...passages.filter(p => p.nearby && !p.visible)] };
  }

  function bind(openReader) {
    const button = $("#translate-page");
    button.disabled = false;
    button.setAttribute("aria-expanded", "false");
    button.onmousedown = e => e.preventDefault(); // keep the reader selection
    button.onclick = () => {
      if (openReader) return openReader(false);
      if (active) return close();
      pane({ doc: document });
    };
    button.toolSettings = ["Translation settings…", () => drawSettings(null, openReader)];
  }

  function reader(frame, link, page, automatic = false) {
    if (active) { if (!automatic) close(); return; }
    const pdf = /\.pdf(?:[?#]|$)/i.test(link) ? link.split(/[?#]/)[0] : "";
    pane(pdf ? { pdf, page } : article(frame), frame, automatic);
  }

  function pane(source, frame, automatic) {
    const root = document.createElement("aside");
    root.className = "translator tr-pane" + (source.doc ? " tr-overlay" : "");
    root.setAttribute("aria-label", "Translate");
    if (frame) frame.closest(".reader-view").after(root);
    else main.before(root);
    open(root, source, automatic);
  }

  async function open(root, source, automatic = false) {
    const find = sel => $(sel, root);
    const button = source && $("#translate-page");
    const view = active = { root, button, automatic };
    button?.classList.add("on");
    button?.setAttribute("aria-expanded", "true");
    root.innerHTML = source ? `<div class="row tr-head"><h2 class="ttl">${ic("translate")}Translate</h2>
      <span class="spacer"></span><button class="btn small tr-original">Original</button>
      <button class="btn small tr-compare" hidden>Show original</button>
      <button class="btn small tr-options" hidden>Translation options</button>
      <button class="btn small" id="tr-clear" hidden>Clear</button>
      <button class="icon-btn tr-close" aria-label="Close translation">${ic("x")}</button></div>
      <div class="tr-form"><div class="small" role="status">Preparing translation…</div></div><button class="btn tr-return" hidden>Show translation</button>`
      : `<h1 class="ttl">${ic("translate", "lg")}Translate</h1><div class="tr-form"></div>`;
    if (source) {
      find(".tr-close").onclick = close;
      const toggle = () => { find(".tr-return").hidden = !root.classList.toggle("show-original"); };
      find(".tr-original").onclick = find(".tr-return").onclick = toggle;
    }
    const form = find(".tr-form");
    let llm;
    try { llm = await api("/api/llm"); }
    catch (e) { root.classList.remove("tr-overlay"); form.textContent = e.message; return; }
    if (view !== active) return;
    if (!available(llm)) {
      if (automatic) return close();
      root.classList.remove("tr-overlay");
      form.innerHTML = `<div class="notice warn">${esc(llm.unsupported || "Translation needs an installed language model that fits this Mac.")}</div>
        ${llm.unsupported ? "" : '<a class="btn primary" href="#/manage?cat=ai">Get Content</a>'}`;
      return;
    }
    const { sections = [], frame, doc, pdf } = source || {};
    if (frame && frame.contentDocument !== doc) { close(); return; }
    if (source && !pdf && !doc?.body) {
      if (automatic) return close();
      root.classList.remove("tr-overlay");
      form.innerHTML = '<p>No readable page found. Paste text into <a href="#/translate">Translate</a>.</p>';
      return;
    }
    const options = llm.languages.map(lang => `<option>${esc(lang)}</option>`).join("");
    const scope = pdf ? `<label class="row">PDF page <input id="tr-page" type="number" min="1" value="${esc(source.page)}"></label>`
      : source ? `<select id="tr-scope" aria-label="Text to translate" ${frame ? "" : "hidden"}>
        <option value="visible">Visible text on this page</option>
        <option value="selection" disabled>Selected text</option>
        ${sections.length ? '<option value="all">Whole article</option>' : ""}
        ${sections.map((s, i) => `<option value="${i}">${i + 1}. ${esc(s.title.slice(0, 100))}</option>`).join("")}</select>` : "";
    form.innerHTML = `<p class="small muted">Runs on this Mac. Ark doesn’t save your translation.</p>
      <div class="tr-langs">
        <label>From<select id="tr-from"><option value="">Detect language</option>${options}</select></label>
        <button class="icon-btn" id="tr-swap" aria-label="Swap languages">${ic("swap")}</button>
        <label>To<select id="tr-to">${options}</select></label>
      </div>
      ${scope}
      ${doc ? '<label class="tr-follow small" hidden><input type="checkbox" id="tr-follow">Translate as you scroll</label>' : ""}
      ${frame ? '<p class="small muted tr-hint"></p>' : ""}
      <div class="tr-texts">
        ${source ? "" : '<textarea id="tr-input" rows="9" dir="auto" autocomplete="off" spellcheck="false" aria-label="Original text" placeholder="Type or paste text here"></textarea>'}
        <div class="tr-result"><div id="tr-output" role="region" aria-label="Translation" dir="auto"></div></div>
      </div>
      <div class="row wrap tr-actions">
        <button class="btn primary" id="tr-start">Translate</button>
        <button class="btn" id="tr-stop" hidden>${ic("stop", "sm")}Stop</button>
        <button class="btn" id="tr-next" hidden>Next section ${ic("arrow-right", "sm")}</button>
        <span class="spacer"></span>
        ${source ? "" : '<button class="btn small" id="tr-clear">Clear</button>'}
        <button class="btn small" id="tr-copy" disabled>${ic("copy", "sm")}Copy</button>
      </div>
      <div class="small" role="status" id="tr-status"></div>
      <p class="small muted" id="tr-warning">Machine translations can be wrong. Check names, numbers and important instructions against the original.</p>`;
    const from = find("#tr-from"), to = find("#tr-to"), swap = find("#tr-swap");
    const input = find("#tr-input"), page = find("#tr-page"), pick = find("#tr-scope");
    const output = find("#tr-output"), status = find("#tr-status"), copy = find("#tr-copy");
    const start = find("#tr-start"), stop = find("#tr-stop"), next = find("#tr-next");
    const warning = find("#tr-warning"), disclaimer = warning.textContent;
    const clear = find("#tr-clear"), follow = find("#tr-follow");
    let retry = null, scrollTimer, viewportChanged = false;
    const layers = [];
    const compare = find(".tr-compare"), optionsButton = find(".tr-options");
    let selection = "", quick;
    to.value = language(llm.languages);
    if (follow) follow.checked = profileLocal.getItem(scrollPreference) !== "off";
    const inViewportMode = () => pick?.value === "visible" && root.classList.contains("tr-overlay");
    const original = () => input?.value.trim() || "";
    const results = () => layers.length ? layers.map(l => l.target) : $$(".tr-target", output);
    const translated = () => {
      const targets = layers.length ? [...layers].sort((a, b) =>
        a.host.compareDocumentPosition(b.host) & Node.DOCUMENT_POSITION_FOLLOWING ? -1 : 1).map(l => l.target) : results();
      return targets.flatMap(el => [...el.children].map(b => b.textContent)).join("\n\n");
    };
    function controls() {
      const busy = !!view.job;
      for (const el of [from, to, pick, page]) if (el) el.disabled = busy;
      if (input) input.readOnly = busy;
      swap.disabled = busy || !from.value;
      swap.title = from.value ? "Swap languages" : "Choose a source language to swap";
      if (!busy && !retry && pick?.value === "selection" && !selection) pick.value = "visible";
      start.hidden = busy || !!retry?.memory || (!retry && (inViewportMode() ? follow.checked : layers.length > 0));
      stop.hidden = !busy || (inViewportMode() && follow.checked);
      if (follow) follow.parentElement.hidden = !inViewportMode();
      start.textContent = retry ? "Retry" : pick?.value === "visible" ? "Translate this page" :
        pick?.value === "selection" ? "Translate selection" : "Translate";
      start.disabled = (input && !original()) || from.value === to.value || (page && (!page.value || !page.validity.valid));
      copy.disabled = !results().some(el => el.childElementCount);
      clear.hidden = !input && !busy && !retry && !output.childElementCount && !layers.length && !selection;
      if (quick) {
        find(".tr-hint").textContent = selection ? "Select a different passage in the original at any time." : "Select text in the original to translate just that passage.";
        quick.disabled = (busy && !inViewportMode()) || from.value === to.value;
        positionQuick();
      }
    }
    function showOriginal(show) {
      for (const { host } of layers) host.toggleAttribute("data-original", show);
      find(".tr-head h2").innerHTML = ic("translate") + (show ? "Original" : esc(to.value) + " · Machine translation");
      compare.textContent = show ? "Show translation" : "Show original";
      compare.setAttribute("aria-pressed", String(show));
    }
    if (doc) compare.onclick = () => showOriginal(compare.getAttribute("aria-pressed") !== "true");

    function removeLayers(keep = 0) {
      for (const { host } of layers.splice(keep)) host.replaceWith(...host.childNodes);
    }

    // Reflowing the article to make room for the panel can change the scroll
    // offset by many screens. Keep the same passage at the top of the reader.
    function readingPosition() {
      if (!frame || !layers.length || !doc.defaultView) return;
      const scroll = scrollerOf(doc);
      const top = scroll === doc.scrollingElement ? 0 : scroll.getBoundingClientRect().top;
      for (const { host, node } of layers) {
        const r = host.getBoundingClientRect();
        if (r.bottom <= top || r.top >= frame.clientHeight) continue;
        const offset = textTop(node);
        return () => align(node, offset);
      }
    }
    function textTop(node) {
      const range = doc.createRange();
      range.selectNodeContents(node);
      return range.getBoundingClientRect().top;
    }
    function align(node, top) {
      if (!node.isConnected || !doc.defaultView) return;
      scrollerOf(doc).scrollBy({ top: textTop(node) - top, behavior: "instant" });
    }

    function overlayMode(on) {
      if (!doc || (root.classList.contains("tr-overlay") === on && compare.hidden === !on)) return;
      root.classList.toggle("tr-overlay", on);
      compare.hidden = optionsButton.hidden = !on;
      if (on) showOriginal(compare.getAttribute("aria-pressed") === "true");
      else {
        compare.setAttribute("aria-pressed", "false");
        find(".tr-head h2").innerHTML = ic("translate") + "Translate";
      }
    }

    function reset() {
      retry = null;
      clearTimeout(scrollTimer);
      view.job?.abort();
      view.job = null;
      const restore = readingPosition();
      removeLayers();
      overlayMode(false);
      restore?.();
      output.replaceChildren();
      warning.textContent = disclaimer;
      status.textContent = from.value === to.value ? "Choose two different languages." :
        /^\S{1,24}$/u.test(pick?.value === "selection" ? selection : original()) ? "For a single word, choose its language or include a sentence for context." : "";
      next.hidden = true;
      controls();
    }
    for (const el of [from, to, pick, page, input]) if (el) el.oninput = reset;
    to.onchange = () => profileLocal.setItem("ark.translateTo", to.value);
    if (pick) pick.onchange = () => {
      const section = sections[pick.value === "all" ? 0 : +pick.value];
      section?.el.scrollIntoView();
    };
    swap.onclick = () => {
      [from.value, to.value] = [to.value, from.value];
      if (input && output.textContent && !retry) input.value = translated();
      to.onchange();
      reset();
    };
    clear.onclick = () => {
      if (input) { input.value = ""; input.focus(); }
      if (frame) { doc.getSelection()?.removeAllRanges(); selection = ""; pick.value = "visible"; }
      reset();
    };
    if (optionsButton) optionsButton.onclick = () => {
      reset();
      to.focus();
    };
    if (input) {
      input.onkeydown = e => { if ((e.ctrlKey || e.metaKey) && e.key === "Enter" && !view.job) start.click(); };
      input.focus();
    }
    copy.onclick = async () => { if (await copyText(translated())) flashCopied(copy); };
    stop.onclick = () => view.job?.abort();
    status.onclick = e => {
      const choice = memoryChoice(e);
      if (!choice || !retry?.memory || view.job) return;
      if (retry.viewport) translateViewport(choice);
      else run(retry.keep, retry.parts, false, choice);
    };
    start.onclick = () => {
      if (pick?.value === "visible") translateViewport();
      else if (retry) run(retry.keep, retry.parts);
      else run(0, requests());
    };
    next.onclick = () => {
      pick.value = String(+pick.value + 1);
      pick.onchange();
      run(output.childElementCount, requests());
    };
    if (follow) follow.onchange = () => {
      profileLocal.setItem(scrollPreference, follow.checked ? "on" : "off");
      if (follow.checked) {
        if (view.job) viewportChanged = true;
        else translateViewport();
      } else {
        clearTimeout(scrollTimer);
        view.job?.abort();
      }
      controls();
    };
    if (doc) {
      watchPage();
      // Opted-in profiles translate whole articles when they open. A toolbar
      // click starts with the text in view and respects Translate as you scroll.
      if (automatic && sections.length) {
        pick.value = "all";
        run(0, requests());
      } else translateViewport();
    } else {
      reset();
      if (automatic && pdf) run(0, requests());
    }

    function viewportRequests() {
      const { readable, passages } = pagePassages(doc, null, follow.checked);
      return { readable, parts: passages.flatMap(p => splitText(p.text.trim(), p)) };
    }

    function translateViewport(choice) {
      overlayMode(true);
      viewportChanged = false;
      const { readable, parts } = viewportRequests();
      if (!readable && !layers.length) {
        overlayMode(false);
        status.textContent = "No readable text on this page.";
        controls();
        return;
      }
      run(layers.length, parts, true, choice);
    }

    function queueViewport() {
      if (!follow.checked || !inViewportMode() || retry) return;
      clearTimeout(scrollTimer);
      if (view.job && !view.job.signal.aborted) { viewportChanged = true; return; }
      scrollTimer = setTimeout(() => {
        if (view !== active || !inViewportMode() || !follow.checked || retry) return;
        if (view.job) viewportChanged = true;
        else translateViewport();
      }, 120);
    }

    // Keep the action in Ark's shell so it never becomes part of the article.
    function positionQuick() {
      const sel = doc.getSelection();
      quick.hidden = true;
      if (!selection || !sel?.rangeCount || (view.job && !inViewportMode()) || getComputedStyle(frame).visibility === "hidden") return;
      if (sel.anchorNode?.getRootNode() !== doc) return;
      if (pick.value === "selection" && output.querySelector(".tr-source")?.textContent === selection) return;
      const r = sel.getRangeAt(0).getBoundingClientRect();
      if (!r.height || r.bottom <= 0 || r.top >= frame.clientHeight) return;
      quick.hidden = false;
      const x = Math.min(r.right, frame.clientWidth - quick.offsetWidth - 8);
      const y = r.bottom + quick.offsetHeight + 8 <= frame.clientHeight ? r.bottom + 6 : r.top - quick.offsetHeight - 6;
      quick.style.left = Math.max(8, x) + "px";
      quick.style.top = frame.offsetTop + Math.max(8, y) + "px";
    }

    function watchPage() {
      const listeners = new AbortController();
      const signal = listeners.signal;
      doc.addEventListener("scroll", queueViewport, { capture: true, signal });
      doc.defaultView.addEventListener("resize", queueViewport, { signal });
      view.cleanup = () => {
        const restore = readingPosition();
        clearTimeout(scrollTimer);
        listeners.abort();
        removeLayers();
        return restore;
      };
      if (!frame) return;

      quick = document.createElement("button");
      quick.className = "btn primary tr-quick";
      quick.innerHTML = `${ic("translate", "sm")}Translate`;
      frame.after(quick);
      quick.onmousedown = e => e.preventDefault();
      quick.onclick = () => {
        if (!selection || (view.job && !inViewportMode())) return;
        reset();
        root.classList.remove("show-original");
        find(".tr-return").hidden = true;
        pick.value = "selection";
        run(0, requests());
      };
      const update = () => {
        selection = doc.getSelection()?.toString().trim() || "";
        find('option[value="selection"]').disabled = !selection;
        if (!inViewportMode() && !view.job && !retry && !output.childElementCount && !layers.length) {
          if (selection) pick.value = "selection";
          reset();
        } else controls();
      };
      doc.addEventListener("selectionchange", update, { signal });
      doc.addEventListener("scroll", positionQuick, { capture: true, signal });
      frame.contentWindow.addEventListener("resize", positionQuick, { signal });
      root.addEventListener("click", positionQuick, { signal });
      const style = doc.createElement("style");
      const paint = () => {
        const colors = getComputedStyle(root);
        style.textContent = `.ark-tr-layer { --tr-bg: ${colors.getPropertyValue("--accent-2")};
          --tr-text: ${colors.getPropertyValue("--text")}; --tr-accent: ${colors.getPropertyValue("--accent")}; }
          html:has(#ark-dark) .ark-tr-layer { --tr-filter: invert(1) hue-rotate(180deg); }`;
      };
      (doc.head || doc.documentElement).append(style);
      paint();
      const theme = new MutationObserver(paint);
      theme.observe(document.documentElement, { attributes: true, attributeFilter: ["data-theme"] });
      signal.addEventListener("abort", () => {
        quick.remove();
        theme.disconnect();
        style.remove();
      });
      update();
    }

    function requests() {
      if (pdf) return [{ pdf, page: +page.value }];
      if (input) return splitText(original());
      const scope = pick.value;
      if (scope === "selection") return splitText(selection, { text: selection });
      if (scope === "all") {
        const whole = new Set(sections.flatMap(s => s.blocks.map(b => b.el)));
        return pagePassages(doc, whole).passages.flatMap(p => splitText(p.text.trim(), p));
      }
      return splitText(sections[+scope].blocks.map(b => b.text).join("\n\n"));
    }

    // Keep each POST small, including for books that have no headings.
    // The server splits further to fit the running model's context.
    function splitText(text, passage) {
      const parts = [];
      while (text.length > 24000) {
        let end = text.lastIndexOf("\n\n", 24000);
        if (end < 12000) end = text.lastIndexOf(" ", 24000);
        if (end < 12000) {
          end = /[\uD800-\uDBFF]/.test(text[23999]) ? 23999 : 24000;
          // Match the model's number boundaries even in text without spaces.
          for (const m of text.slice(0, end + 4).matchAll(/\p{Nd}+(?:[.,٫٬]\p{Nd}+)*/gu)) {
            if (m.index > 0 && m.index < end && end < m.index + m[0].length) {
              end = m.index;
              break;
            }
          }
        }
        parts.push({ text: text.slice(0, end), passage });
        text = text.slice(end).trimStart();
      }
      if (text) parts.push({ text, passage });
      return parts;
    }

    // Both faces occupy the same grid cell. The taller text sets the height,
    // so a longer translation cannot cover the next paragraph. The slot keeps
    // the real nodes (including links), and the shadow text stays out of scans.
    function cover(passage) {
      let { node, last } = passage;
      if (!node.isConnected || !last.isConnected) throw new Error("The page changed. Clear the translation and try again.");
      const range = doc.createRange();
      range.setStartBefore(node);
      range.setEndAfter(last);
      const parent = range.commonAncestorContainer;
      while (node.parentNode !== parent) node = node.parentNode;
      while (last.parentNode !== parent) last = last.parentNode;
      range.setStartBefore(node);
      range.setEndAfter(last);
      const host = doc.createElement("span");
      host.className = "ark-tr-layer";
      const shadow = host.attachShadow({ mode: "open" });
      const style = doc.createElement("style");
      style.textContent = !frame ? `
        :host { display: contents; pointer-events: none; }
        .translation > div { display: inline; }
        :host([data-original]) .translation, :host(:not([data-original])) .source:has(+ .translation:not(:empty)) { display: none; }
        @media print { .translation { display: none; } .source { display: inline !important; } }
      ` : `
        :host { display: inline-grid; vertical-align: top; max-width: 100%; grid-template-columns: minmax(0, 1fr); }
        span { grid-area: 1 / 1; }
        .translation { white-space: pre-wrap; overflow-wrap: anywhere; border-radius: 4px; filter: var(--tr-filter, none);
          padding: 0 .3em; background: var(--tr-bg); color: var(--tr-text); border-inline-start: 3px solid var(--tr-accent); }
        .translation:empty, :host([data-original]) .translation { visibility: hidden; }
        :host(:not([data-original])) .source:has(+ .translation:not(:empty)) { visibility: hidden; }
        @media print { :host { display: contents; } .translation { display: none; } .source { visibility: visible !important; } }
      `;
      const original = doc.createElement("span");
      original.className = "source";
      original.append(doc.createElement("slot"));
      const target = doc.createElement("span");
      target.className = "translation";
      target.dir = "auto";
      target.setAttribute("role", "group");
      target.setAttribute("aria-label", to.value + " machine translation");
      shadow.append(style, original, target);
      // Model input is trimmed. Keep the spaces around inline links and emphasis.
      if (!frame) {
        if (/^\s/.test(passage.text)) target.before(" ");
        if (/\s$/.test(passage.text)) target.after(" ");
      }
      host.toggleAttribute("data-original", compare.getAttribute("aria-pressed") === "true");
      const after = last.nextSibling;
      host.append(range.extractContents());
      parent.insertBefore(host, after);
      layers.push({ host, target, node: passage.node });
      return target;
    }

    function result(container, passage) {
      const target = document.createElement("div");
      target.className = "tr-target";
      if (!passage) { container.append(target); return target; }
      const pair = document.createElement("div");
      pair.className = "tr-pair";
      const original = document.createElement("div");
      original.className = "tr-source";
      original.dir = "auto";
      original.textContent = passage.text;
      target.dataset.label = to.value + " · Machine translation";
      target.setAttribute("role", "group");
      target.setAttribute("aria-label", target.dataset.label);
      pair.append(original, target);
      container.append(pair);
      return target;
    }

    async function run(keep, parts, viewport = false, choice) {
      retry = null;
      const overlay = viewport || !!parts[0]?.passage?.el;
      removeLayers(keep);
      overlayMode(overlay);
      if (!keep) warning.textContent = disclaimer;
      while (output.childElementCount > keep) output.lastElementChild.remove();
      next.hidden = true;
      if (!parts.length) {
        status.textContent = layers.length ? "Translation complete." : "No readable text in view. Scroll or select text in the original.";
        controls();
        return;
      }
      const job = view.job = new AbortController();
      const container = document.createElement("div");
      if (!overlay) output.append(container);
      controls();
      if (!viewport) {
        if (overlay) align(parts[0].passage.node, parts[0].passage.top);
        else if (keep) container.scrollIntoView({ block: "start" });
        else output.parentElement.scrollTop = 0;
      }
      status.textContent = "Preparing translation…";
      let block, target, finishedLayers = keep;
      try {
        for (let i = 0; i < parts.length; i++) {
          const { passage, ...part } = parts[i];
          // A live screen can redraw while earlier labels are translating.
          if (doc === document && passage && !main.contains(passage.node)) continue;
          if (!target || passage !== parts[i - 1].passage) {
            target = overlay ? cover(passage) : result(container, passage);
          }
          let done = false;
          for await (const ev of modelEvents("/api/translate", { ...part, from: from.value, to: to.value, ...choice }, job.signal)) {
            if (job.signal.aborted) throw new Error("Stopped.");
            if (ev.type === "status") status.textContent = (!viewport && parts.length > 1 ? `Part ${i+1} of ${parts.length} · ` : "") + ev.text;
            if (ev.type === "delta") {
              if (!block) {
                block = document.createElement("div");
                block.dir = "auto";
                block.append(document.createTextNode(""));
                target.append(block);
                copy.disabled = false;
              }
              block.firstChild.appendData(ev.text);
            }
            if (ev.type === "part") block = null;
            if (ev.type === "reset") { block?.remove(); block = null; }
            if (ev.type === "notice") warning.textContent = ev.text;
            if (ev.type === "error") throw Object.assign(new Error(ev.text), { memory: ev.memory });
            if (ev.type === "done") done = true;
          }
          if (job.signal.aborted || !done) throw new Error("Translation interrupted.");
          choice = undefined; // approval covers only the load we just requested
          block = null;
          if (viewport && passage !== parts[i + 1]?.passage) {
            finishedLayers = layers.length;
            // Finish the current passage before choosing work for the new viewport.
            if (viewportChanged) {
              viewportChanged = false;
              parts = viewportRequests().parts;
              i = -1;
              target = null;
            }
          }
        }
        status.textContent = "Translation complete.";
        next.hidden = !pick || !sections[+pick.value + 1];
      } catch (e) {
        if (view.job !== job) return;
        if (viewport) {
          removeLayers(finishedLayers);
          if (!job.signal.aborted) retry = { viewport: true };
          status.textContent = job.signal.aborted ? "Translation paused." : e.message;
        } else {
          retry = { keep, parts };
          status.textContent = job.signal.aborted ? "Stopped. Translation may be incomplete." : e.message;
        }
        if (retry && e.memory) {
          retry.memory = e.memory;
          status.innerHTML = memoryNotice(e.memory);
        }
      } finally {
        if (view.job === job) {
          view.job = null;
          controls();
          if (viewport && viewportChanged) queueViewport();
        }
      }
    }
  }
  return { screen, reader, bind, close, always, drawSettings };
})();
