// Reading aloud and dictation. Both run on the Mac that runs Ark: text is
// sent to /api/speech/say and comes back as audio, and recordings are sent to
// /api/speech/transcribe and come back as text. Nothing leaves the Mac.
"use strict";

const arkSpeech = (() => {
  // ---------- Reading aloud ----------
  // Text is read in short parts, so the first is heard quickly; the next part
  // is made while one plays.
  const PART = 360; // characters
  let reading = null;
  // Others (the music player) hear when Ark starts and stops speaking.
  const announce = on => document.dispatchEvent(new CustomEvent("ark-speech", { detail: { on } }));
  const ended = () => queueMicrotask(() => { if (!reading) announce(false); });

  // Splits text into parts of whole sentences, the first part one sentence.
  function parts(text) {
    const out = [];
    // A sentence ends at . ! ? followed by a space (so 3.5 and e.g. stay whole), or at 。！？
    const sentences = (text.replace(/\s+/g, " ").trim().match(/[^]*?(?:[.!?…]+["'”’)\]]*(?: |$)|[。！？]+|$)/g) || []).filter(Boolean);
    let cur = "";
    for (let s of sentences) {
      while (s.length > PART) { // a very long sentence breaks at a comma or a space
        let cut = s.lastIndexOf(", ", PART);
        if (cut < PART / 3) cut = s.lastIndexOf(" ", PART);
        if (cut < PART / 3) cut = PART;
        if (cur) { out.push(cur); cur = ""; }
        out.push(s.slice(0, cut + 1).trim()); s = s.slice(cut + 1);
      }
      if (cur && (cur.length + s.length > PART || out.length === 0)) { out.push(cur); cur = ""; }
      cur += s;
    }
    if (cur.trim()) out.push(cur.trim());
    return out.filter(p => /[\p{L}\p{N}]/u.test(p));
  }

  async function fetchAudio(text, signal, voice) {
    const r = await fetch("/api/speech/say", { method: "POST", signal, headers: { "Content-Type": "application/json", "X-Ark": "1" }, body: JSON.stringify({ text, voice: voice || "" }) });
    if (!r.ok) throw new Error((await r.json().catch(() => ({}))).error || r.statusText);
    return URL.createObjectURL(await r.blob());
  }

  // read speaks blocks of text in turn: [{ text, el }], where el (optional) is
  // shown as being read. onState(true/false) reports starting and stopping.
  function read(blocks, { onState, onBlock, voice, onError } = {}) {
    stop();
    const queue = [];
    blocks.forEach((b, i) => parts(b.text).forEach(t => queue.push({ text: t, block: i })));
    if (!queue.length) { toast("There is nothing to read here"); return; }
    const ctl = new AbortController(), audio = new Audio();
    const me = reading = { ctl, audio, onState, stop: null };
    const urls = new Map(); // part index → Promise of an audio URL
    const want = i => {
      if (i >= queue.length) return null;
      if (!urls.has(i)) { const p = fetchAudio(queue[i].text, ctl.signal, voice); p.catch(() => {}); urls.set(i, p); }
      return urls.get(i);
    };
    let shown = -1;
    const finish = err => {
      if (reading !== me) return;
      reading = null;
      ctl.abort(); audio.pause(); audio.removeAttribute("src");
      for (const p of urls.values()) p.then(u => URL.revokeObjectURL(u), () => {});
      onBlock?.(null);
      onState?.(false);
      ended();
      if (err && err.name !== "AbortError") { if (onError) onError(err); else toast(err.message, 6000); }
    };
    me.stop = () => finish();
    const play = async i => {
      if (reading !== me) return;
      if (i >= queue.length) return finish();
      want(i + 1); // make the next part while this one plays
      let url;
      try { url = await want(i); } catch (e) { return finish(e); }
      if (reading !== me) return;
      if (queue[i].block !== shown) { shown = queue[i].block; onBlock?.(blocks[shown].el || null); }
      audio.src = url;
      audio.onended = () => { URL.revokeObjectURL(url); urls.delete(i); play(i + 1); };
      audio.onerror = () => finish(new Error("The audio couldn't be played"));
      audio.play().catch(finish);
    };
    onState?.(true);
    announce(true);
    play(0);
  }

  // play plays a recording, such as a voice sample, in place of any reading.
  function play(url, { onState } = {}) {
    stop();
    const audio = new Audio(url), me = reading = { audio, stop: null };
    const finish = err => {
      if (reading !== me) return;
      reading = null; audio.pause();
      onState?.(false);
      ended();
      if (err) toast("The sample couldn't be played");
    };
    me.stop = () => finish();
    audio.onended = () => finish();
    audio.onerror = () => finish(true);
    onState?.(true);
    announce(true);
    audio.play().catch(e => finish(e.name !== "AbortError"));
  }

  function stop() { reading?.stop(); }
  const isReading = () => !!reading;
  // Space pauses and resumes while something is being read, Escape stops.
  document.addEventListener("keydown", e => {
    if (!reading || e.metaKey || e.ctrlKey || e.altKey) return;
    const typing = /^(INPUT|TEXTAREA|SELECT)$/.test(document.activeElement?.tagName || "") || document.activeElement?.isContentEditable;
    if (typing || document.querySelector(".modal-bg, .findbar:not([hidden])")) return;
    if (e.key === "Escape") { stop(); e.preventDefault(); }
    else if (e.key === " ") { e.preventDefault(); reading.audio.paused ? reading.audio.play() : reading.audio.pause(); }
  });

  // The blocks of an article worth reading: headings, paragraphs and list
  // items, from the given element onwards, skipping boxes, tables and notes,
  // and stopping at a page's references.
  const BLOCKS = "h1,h2,h3,h4,h5,h6,p,li,dt,dd,blockquote,figcaption";
  const SKIP = "nav,header,footer,table,pre,code,script,style,noscript,aside,.navbox,.infobox,.metadata,.mw-editsection,.reflist,.references,.mw-references-wrap,#toc,.toc,.noprint,[aria-hidden='true'],[hidden]";
  const STOP = /^(references|notes|citations|footnotes|external links|further reading|bibliography|sources)$/i;
  function blocksOf(root, fromVisible, asText = speakable) {
    const doc = root.ownerDocument || root, view = doc.defaultView;
    const out = [];
    for (const el of root.querySelectorAll(BLOCKS)) {
      if (el.parentElement?.closest(BLOCKS) || el.closest(SKIP)) continue;
      if (asText === speakable && /^H[1-6]$/.test(el.tagName) && out.length && STOP.test(el.textContent.trim())) break;
      if (view && view.getComputedStyle(el).display === "none") continue;
      const text = asText(el);
      if (text) out.push({ text, el });
    }
    if (!fromVisible) return out;
    const first = out.findIndex(b => b.el.getBoundingClientRect().bottom > 8);
    return first > 0 ? out.slice(first) : out;
  }
  // Text as it would be read: without citation marks like [12] or [edit].
  function speakable(el) {
    const c = el.cloneNode(true);
    c.querySelectorAll("sup.reference, a.cite, .mw-editsection, style, script, .katex-mathml").forEach(x => x.remove());
    return (c.innerText ?? c.textContent).replace(/\[(\d+|[a-z]|edit|citation needed)\]/gi, "").replace(/\s+/g, " ").replace(/ ([.,;:!?])/g, "$1").trim();
  }

  // Marks the block being read, and keeps it on screen.
  function follow(doc) {
    if (!doc.getElementById("ark-speech-style")) {
      const s = doc.createElement("style");
      s.id = "ark-speech-style";
      s.textContent = ".ark-reading{background:rgba(255,214,0,.22);box-shadow:0 0 0 4px rgba(255,214,0,.22);border-radius:3px}";
      (doc.head || doc.documentElement).append(s);
    }
    let last = null;
    return el => {
      last?.classList.remove("ark-reading");
      last = el;
      if (!el) return;
      el.classList.add("ark-reading");
      const r = el.getBoundingClientRect(), h = doc.defaultView?.innerHeight || 0;
      if (r.top < 0 || r.bottom > h) el.scrollIntoView({ block: "center", behavior: "smooth" });
    };
  }

  // Translation shares the article traversal but keeps the printed text.
  function articleBlocks(doc, fromVisible, asText) {
    const root = doc.querySelector("main, article, #content, #mw-content-text, .mw-body") || doc.body;
    return blocksOf(root, fromVisible, asText);
  }

  // readDocument reads a page: the selected text if there is some, otherwise
  // from the first paragraph on screen.
  function readDocument(doc, opts = {}) {
    const sel = doc.getSelection?.()?.toString().trim();
    if (sel) return read([{ text: sel }], opts);
    read(articleBlocks(doc, true), { ...opts, onBlock: follow(doc) });
  }

  // readElement reads rendered text, such as an answer, marking each block.
  function readElement(el, opts = {}) {
    const blocks = blocksOf(el, false);
    read(blocks.length ? blocks : [{ text: speakable(el), el: null }], { ...opts, onBlock: follow(el.ownerDocument) });
  }

  // ---------- Dictation ----------
  const RATE = 16000; // what dictation models expect
  const MAX_SECONDS = 300;
  const canRecord = () => !!(navigator.mediaDevices?.getUserMedia && window.isSecureContext);

  // record starts the microphone. It resolves to { stop() → WAV Blob, cancel() }.
  async function record(onLevel) {
    const stream = await navigator.mediaDevices.getUserMedia({ audio: { channelCount: 1, echoCancellation: true, noiseSuppression: true, autoGainControl: true } });
    const Ctx = window.AudioContext || window.webkitAudioContext;
    const ctx = new Ctx();
    const src = ctx.createMediaStreamSource(stream);
    const proc = ctx.createScriptProcessor(4096, 1, 1);
    const chunks = [];
    let samples = 0, done = null;
    proc.onaudioprocess = e => {
      const d = e.inputBuffer.getChannelData(0);
      chunks.push(new Float32Array(d)); samples += d.length;
      let sum = 0; for (let i = 0; i < d.length; i += 16) sum += d[i] * d[i];
      onLevel?.(Math.min(1, Math.sqrt(sum / (d.length / 16)) * 4));
      if (samples / ctx.sampleRate > MAX_SECONDS) done?.();
    };
    src.connect(proc); proc.connect(ctx.destination); // the output stays silent
    const end = () => { proc.disconnect(); src.disconnect(); stream.getTracks().forEach(t => t.stop()); ctx.close(); };
    let ended = false;
    return {
      reachedLimit: new Promise(r => { done = r; }),
      stop() {
        if (ended) return null;
        ended = true; end();
        return wav(chunks, samples, ctx.sampleRate);
      },
      cancel() { if (!ended) { ended = true; end(); } },
    };
  }

  // wav joins the recording, brings it to 16 kHz and stores it as 16-bit WAV.
  function wav(chunks, n, rate) {
    const all = new Float32Array(n);
    let at = 0;
    for (const c of chunks) { all.set(c, at); at += c.length; }
    const ratio = rate / RATE, len = Math.floor(n / ratio);
    const buf = new ArrayBuffer(44 + len * 2), v = new DataView(buf);
    const str = (o, s) => { for (let i = 0; i < s.length; i++) v.setUint8(o + i, s.charCodeAt(i)); };
    str(0, "RIFF"); v.setUint32(4, 36 + len * 2, true); str(8, "WAVE"); str(12, "fmt ");
    v.setUint32(16, 16, true); v.setUint16(20, 1, true); v.setUint16(22, 1, true);
    v.setUint32(24, RATE, true); v.setUint32(28, RATE * 2, true); v.setUint16(32, 2, true); v.setUint16(34, 16, true);
    str(36, "data"); v.setUint32(40, len * 2, true);
    for (let i = 0; i < len; i++) { // average the samples each output sample covers
      const a = Math.floor(i * ratio), b = Math.max(a + 1, Math.floor((i + 1) * ratio));
      let s = 0; for (let j = a; j < b && j < n; j++) s += all[j];
      s = Math.max(-1, Math.min(1, s / (b - a)));
      v.setInt16(44 + i * 2, s < 0 ? s * 0x8000 : s * 0x7fff, true);
    }
    return new Blob([buf], { type: "audio/wav" });
  }

  async function transcribe(blob) {
    const r = await fetch("/api/speech/transcribe", { method: "POST", headers: { "Content-Type": "audio/wav", "X-Ark": "1" }, body: blob });
    const j = await r.json().catch(() => ({}));
    if (!r.ok) throw new Error(j.error || r.statusText);
    return j.text || "";
  }

  // Puts dictated text where the cursor is, with spaces around it as needed.
  function insert(input, text) {
    const v = input.value, a = input.selectionStart ?? v.length, b = input.selectionEnd ?? v.length;
    const before = v.slice(0, a), after = v.slice(b);
    const t = (before && !/\s$/.test(before) ? " " : "") + text + (after && !/^\s/.test(after) ? " " : "");
    input.value = before + t + after;
    input.selectionStart = input.selectionEnd = before.length + t.length;
    input.dispatchEvent(new Event("input", { bubbles: true }));
  }

  // dictateInto makes a button start and stop dictation into a text box.
  // onText(text) runs after text is added (for example to send it).
  function dictateInto(btn, input, { onText } = {}) {
    let rec = null, busy = false;
    const label = btn.getAttribute("aria-label") || "Dictate";
    const paint = (on, wait) => {
      btn.classList.toggle("rec", on); btn.classList.toggle("busy", !!wait);
      btn.setAttribute("aria-pressed", on ? "true" : "false");
      const tip = wait ? "Typing what you said…" : on ? "Stop and type what I said (Escape to cancel)" : label;
      btn.dataset.tip = tip; btn.setAttribute("aria-label", tip);
      if (!on) btn.style.removeProperty("--level");
    };
    const finish = async () => {
      const r = rec; rec = null;
      if (!r) return;
      const blob = r.stop();
      announce(false);
      paint(false, true); busy = true;
      try {
        const text = blob && blob.size > 44 + RATE / 2 ? (await transcribe(blob)).trim() : ""; // under a quarter second is a misclick
        if (text) { insert(input, text); onText?.(text); }
        else toast("Nothing was heard. Check the microphone and try again.");
      } catch (e) { toast(e.message, 6000); }
      busy = false; paint(false); input.focus();
    };
    const cancel = () => { if (rec) { rec.cancel(); rec = null; paint(false); announce(false); toast("Dictation cancelled"); } };
    btn.addEventListener("click", async e => {
      e.preventDefault();
      if (busy) return;
      if (rec) return finish();
      stop(); // don't record Ark reading aloud, or music
      announce(true);
      try {
        rec = await record(level => btn.style.setProperty("--level", level.toFixed(2)));
      } catch (err) {
        announce(false);
        toast(err.name === "NotAllowedError" ? "Ark isn't allowed to use the microphone. Allow it in System Settings → Privacy & Security → Microphone." : "The microphone couldn't be started: " + err.message, 7000);
        return;
      }
      paint(true);
      rec.reachedLimit.then(() => { if (rec) { toast("Stopped after five minutes"); finish(); } });
    });
    btn.addEventListener("keydown", e => { if (e.key === "Escape" && rec) { e.stopPropagation(); cancel(); } });
    input.addEventListener("keydown", e => { if (e.key === "Escape" && rec) { e.stopPropagation(); cancel(); } });
    paint(false);
    return { cancel, get recording() { return !!rec; } };
  }

  return { read, articleBlocks, readDocument, readElement, play, stop, isReading, parts, canRecord, record, transcribe, dictateInto, wav };
})();
