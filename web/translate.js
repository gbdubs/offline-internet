"use strict";

// Translation lives only in the open screen or reader. The target language
// is the only preference we keep, independent of the search language.
const arkTranslate = (() => {
  const preference = "ark.translateTo";
  let active = null;

  function close() {
    if (!active) return;
    active.job?.abort();
    active.root.remove();
    active.button?.classList.remove("on");
    active.button?.setAttribute("aria-expanded", "false");
    active = null;
  }

  async function screen() {
    main.innerHTML = '<section class="translator" id="translator"></section>';
    await open($("#translator"));
  }

  // Snapshot the selection and section before narrowing the original page.
  function article(doc) {
    const selection = doc?.getSelection()?.toString().trim();
    const sections = [];
    let current = -1;
    if (doc?.body) {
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
        if (current < 0 && el.getBoundingClientRect().bottom > 8) current = sections.length - 1;
        sections.at(-1).blocks.push(text);
      }
    }
    return { selection, sections, current: Math.max(0, current) };
  }

  function reader(frame, link, page) {
    if (active) { close(); return; }
    const pdf = /\.pdf(?:[?#]|$)/i.test(link) ? link.split(/[?#]/)[0] : "";
    const source = pdf ? { pdf, page } : article(frame.contentDocument);
    const root = document.createElement("aside");
    root.className = "translator tr-pane";
    root.setAttribute("aria-label", "Translate");
    frame.after(root);
    open(root, source);
  }

  async function open(root, source) {
    const find = sel => $(sel, root);
    const button = $("#translate-page");
    const view = active = { root, button };
    button?.classList.add("on");
    button?.setAttribute("aria-expanded", "true");
    root.innerHTML = source ? `<div class="row tr-head"><h2 class="ttl">${ic("translate")}Translate</h2>
      <span class="spacer"></span><button class="btn small tr-original">Original</button>
      <button class="icon-btn tr-close" aria-label="Close translation">${ic("x")}</button></div>
      <div class="tr-form"></div><button class="btn tr-return" hidden>Show translation</button>`
      : `<h1 class="ttl">${ic("translate", "lg")}Translate</h1><div class="tr-form"></div>`;
    if (source) {
      find(".tr-close").onclick = close;
      const toggle = () => { find(".tr-return").hidden = !root.classList.toggle("show-original"); };
      find(".tr-original").onclick = find(".tr-return").onclick = toggle;
    }
    const form = find(".tr-form");
    let llm;
    try { llm = await api("/api/llm"); }
    catch (e) { form.textContent = e.message; return; }
    if (view !== active) return;
    if (llm.unsupported || !llm.models.some(m => m.fits)) {
      form.innerHTML = `<div class="notice warn">${esc(llm.unsupported || "Translation needs an installed AI model that fits this Mac.")}</div>
        ${llm.unsupported ? "" : state.status?.local ? '<a class="btn primary" href="#/manage?cat=ai">Get Content</a>' : "Add a model on the Mac running Ark."}`;
      return;
    }
    const { sections = [], selection, current, pdf } = source || {};
    if (source && !pdf && !sections.length && !selection) {
      form.innerHTML = '<p>No readable article text found. Select text and reopen this panel, or paste it into <a href="#/translate">Translate</a>.</p>';
      return;
    }
    const options = llm.languages.map(lang => `<option>${esc(lang)}</option>`).join("");
    const scope = pdf ? `<label class="row">PDF page <input id="tr-page" type="number" min="1" value="${esc(source.page)}"></label>`
      : source ? `<select id="tr-scope" aria-label="Text to translate">
        ${selection ? '<option value="selection">Selected text</option>' : ""}
        ${sections.length ? '<option value="all">Whole article</option>' : ""}
        ${sections.map((s, i) => `<option value="${i}">${i + 1}. ${esc(s.title.slice(0, 100))}</option>`).join("")}</select>` : "";
    form.innerHTML = `<p class="small muted">${state.status?.local ? "Runs on this Mac. Ark doesn’t save your translation." : "Text travels over your local connection to the Mac running Ark."}</p>
      ${scope}
      <div class="tr-langs">
        <label>From<select id="tr-from"><option value="">Detect language</option>${options}</select></label>
        <button class="icon-btn" id="tr-swap" aria-label="Swap languages">${ic("swap")}</button>
        <label>To<select id="tr-to">${options}</select></label>
      </div>
      <div class="tr-texts">
        ${source ? "" : '<textarea id="tr-input" rows="9" dir="auto" autocomplete="off" spellcheck="false" aria-label="Original text" placeholder="Type or paste text here"></textarea>'}
        <div class="tr-result"><div id="tr-output" role="region" aria-label="Translation" dir="auto"></div></div>
      </div>
      <div class="row wrap tr-actions">
        <button class="btn primary" id="tr-start">Translate</button>
        <button class="btn" id="tr-stop" hidden>${ic("stop", "sm")}Stop</button>
        <button class="btn small" id="tr-next" hidden>Next section</button>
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
    let retryFrom = 0, failed = false;
    const saved = localStorage.getItem(preference);
    to.value = llm.languages.includes(saved) ? saved : "English";
    if (pick) pick.value = selection ? "selection" : String(current);
    const original = () => input?.value.trim() || "";
    function controls() {
      const busy = !!view.job;
      for (const el of [from, to, pick, page]) if (el) el.disabled = busy;
      if (input) input.readOnly = busy;
      swap.disabled = busy || !from.value;
      swap.title = from.value ? "Swap languages" : "Choose a source language to swap";
      start.hidden = busy;
      stop.hidden = !busy;
      start.disabled = (input && !original()) || from.value === to.value || (page && (!page.value || !page.validity.valid));
      copy.disabled = !output.textContent;
    }
    function reset() {
      retryFrom = 0;
      failed = false;
      view.job?.abort();
      view.job = null;
      output.replaceChildren();
      warning.textContent = disclaimer;
      start.textContent = "Translate";
      status.textContent = from.value === to.value ? "Choose two different languages." :
        /^\S{1,24}$/u.test(pick?.value === "selection" ? selection : original()) ? "For a single word, choose its language or include a sentence for context." : "";
      next.hidden = true;
      controls();
    }
    for (const el of [from, to, pick, page, input]) if (el) el.oninput = reset;
    to.onchange = () => localStorage.setItem(preference, to.value);
    if (pick) pick.onchange = () => {
      const section = sections[pick.value === "all" ? 0 : +pick.value];
      section?.el.scrollIntoView();
    };
    swap.onclick = () => {
      [from.value, to.value] = [to.value, from.value];
      if (input && output.textContent && !failed) input.value = output.innerText;
      localStorage.setItem(preference, to.value);
      reset();
    };
    if (input) {
      find("#tr-clear").onclick = () => { input.value = ""; reset(); input.focus(); };
      input.onkeydown = e => { if ((e.ctrlKey || e.metaKey) && e.key === "Enter" && !view.job) start.click(); };
      input.focus();
    }
    copy.onclick = async () => { if (await copyText(output.innerText)) flashCopied(copy); };
    stop.onclick = () => view.job?.abort();
    start.onclick = () => run(failed ? retryFrom : 0);
    next.onclick = () => {
      pick.value = String(+pick.value + 1);
      pick.onchange();
      run(output.childElementCount);
    };
    reset();

    // Keep each POST small, including for books that have no headings.
    // The server splits further to fit the running model's context.
    function requests() {
      if (pdf) return [{ pdf, page: +page.value }];
      let text = input ? original() : pick.value === "selection" ? selection :
        (pick.value === "all" ? sections : [sections[+pick.value]]).flatMap(s => s.blocks).join("\n\n");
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
        parts.push({ text: text.slice(0, end) });
        text = text.slice(end).trimStart();
      }
      if (text) parts.push({ text });
      return parts;
    }

    async function run(keep) {
      retryFrom = keep;
      if (!keep) warning.textContent = disclaimer;
      while (output.childElementCount > keep) output.lastElementChild.remove();
      let scrollToNext = keep > 0;
      const job = view.job = new AbortController();
      next.hidden = true;
      controls();
      const parts = requests();
      status.textContent = "Preparing translation…";
      let block;
      try {
        for (const [i, part] of parts.entries()) {
          let done = false;
          for await (const ev of modelEvents("/api/translate", { ...part, from: from.value, to: to.value }, job.signal)) {
            if (job.signal.aborted) throw new Error("Stopped.");
            if (ev.type === "status") status.textContent = (parts.length > 1 ? `Part ${i+1} of ${parts.length} · ` : "") + ev.text;
            if (ev.type === "delta") {
              if (!block) {
                block = document.createElement("div");
                block.dir = "auto";
                block.append(document.createTextNode(""));
                output.append(block);
                copy.disabled = false;
              }
              block.firstChild.appendData(ev.text);
              if (scrollToNext) {
                block.scrollIntoView({ block: "nearest" });
                scrollToNext = false;
              }
            }
            if (ev.type === "part") block = null;
            if (ev.type === "reset") { block?.remove(); block = null; }
            if (ev.type === "notice") warning.textContent = ev.text;
            if (ev.type === "error") throw new Error(ev.text);
            if (ev.type === "done") done = true;
          }
          if (!done) throw new Error("Translation interrupted.");
        }
        failed = false;
        start.textContent = "Translate";
        status.textContent = "Translation complete.";
        if (pick && sections[+pick.value + 1]) next.hidden = false;
      } catch (e) {
        if (view.job !== job) return;
        failed = true;
        start.textContent = "Retry";
        status.textContent = job.signal.aborted ? "Stopped. Translation may be incomplete." : e.message;
      } finally {
        if (view.job === job) { view.job = null; controls(); }
      }
    }
  }
  return { screen, reader, close };
})();
