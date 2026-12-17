// Reading aloud and dictation. Both run on the Mac that runs Ark: text is
// sent to /api/speech/say and comes back as audio, and recordings are sent to
// /api/speech/transcribe and come back as text. Nothing leaves the Mac.
"use strict";

const arkSpeech = (() => {
  // ---------- Reading aloud ----------
  // Keep the first part short so it can play quickly.
  const PART = 360; // characters
  const PARALLEL = 2; // matches the speech engine's two helper slots
  const AHEAD = 4; // passages beyond the current one, including work in flight
  let reading = null;
  // Others (the music player) hear when Ark starts and stops speaking.
  const announce = on => document.dispatchEvent(new CustomEvent("ark-speech", { detail: { on } }));
  const ended = () => queueMicrotask(() => { if (!reading) announce(false); });
  function report(onState, active, waiting = "") {
    const status = document.getElementById("speech-status");
    if (status.textContent !== waiting) status.textContent = waiting;
    onState?.(active, waiting);
  }

  // Only isolate the first sentence for a quick start. Later passages can
  // fit several sentences into one run of the speech program.
  function parts(text, quickStart = true) {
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
      if (cur && (cur.length + s.length > PART || (quickStart && !out.length))) { out.push(cur); cur = ""; }
      cur += s;
    }
    if (cur.trim()) out.push(cur.trim());
    return out.filter(p => /[\p{L}\p{N}]/u.test(p));
  }

  // Keep the library defaults for profiles without a choice or a removed voice.
  function preferences(sp = state.status?.speech) {
    const voice = profileLocal.getItem("ark.voice"), rate = +profileLocal.getItem("ark.speechRate");
    return {
      voice: sp?.voices.some(v => v.id === voice) ? voice : sp?.voice || "",
      rate: rate >= 0.5 && rate <= 2 ? rate : sp?.rate || 1,
    };
  }

  async function fetchAudio(text, signal, voice, rate) {
    const r = await fetch("/api/speech/say", { method: "POST", signal, headers: { "Content-Type": "application/json", "X-Ark": "1" }, body: JSON.stringify({ text, voice, rate }) });
    if (!r.ok) throw new Error((await r.json().catch(() => ({}))).error || r.statusText);
    return URL.createObjectURL(await r.blob());
  }

  // read speaks blocks of text in turn: [{ text, el }], where el (optional) is
  // shown as being read. onState(active, waiting) also reports when playback
  // needs to wait for audio.
  function read(blocks, { onState, onBlock, voice, rate, onError } = {}) {
    stop();
    // Use the same voice and speed for the entire queue.
    const defaults = preferences();
    voice ??= defaults.voice;
    rate ??= defaults.rate;
    const queue = [];
    blocks.forEach((b, i) => parts(b.text, queue.length < PARALLEL).forEach(t => queue.push({ text: t, block: i })));
    if (!queue.length) { toast("There is nothing to read here"); return; }
    const ctl = new AbortController(), audio = new Audio();
    const me = reading = { audio, stop: null };
    const buffer = [];
    // Start the passage after a short heading immediately. Refill as soon
    // as a voice finishes, even if earlier passages are still being made.
    let next = 0, pending = 0;
    const fill = () => {
      while (reading === me && pending < PARALLEL && buffer.length <= AHEAD && next < queue.length) {
        pending++;
        const part = { ready: false, url: fetchAudio(queue[next++].text, ctl.signal, voice, rate) };
        buffer.push(part);
        part.url.then(() => {
          part.ready = true;
          pending--;
          fill();
        }, () => {
          // Stop fetching beyond a failure. Report it when playback gets there.
          pending--;
          next = queue.length;
        });
      }
    };
    let shown = -1, waiting;
    const waitFor = message => {
      if (reading !== me || message === waiting) return;
      waiting = message;
      report(onState, true, waiting);
    };
    const finish = err => {
      if (reading !== me) return;
      reading = null;
      ctl.abort(); audio.pause(); audio.removeAttribute("src");
      for (const part of buffer) part.url.then(u => URL.revokeObjectURL(u), () => {});
      onBlock?.(null);
      report(onState, false);
      ended();
      if (err && err.name !== "AbortError") { if (onError) onError(err); else toast(err.message, 6000); }
    };
    me.stop = () => finish();
    const play = async i => {
      if (reading !== me) return;
      if (i >= queue.length) return finish();
      fill();
      const part = buffer[0];
      if (!i || !part.ready) waitFor(i ? "Generating next passage…" : "Preparing audio…");
      let url;
      try { url = await part.url; } catch (e) { return finish(e); }
      if (reading !== me) return;
      audio.src = url;
      audio.onplaying = () => {
        if (reading !== me) return;
        waitFor("");
        if (queue[i].block !== shown) { shown = queue[i].block; onBlock?.(blocks[shown].el || null); }
      };
      audio.onended = () => { URL.revokeObjectURL(url); buffer.shift(); play(i + 1); };
      audio.onerror = () => finish(new Error("The audio couldn't be played"));
      audio.play().catch(finish);
    };
    announce(true);
    play(0);
  }

  // play plays a recording, such as a voice sample, in place of any reading.
  function play(url, { onState } = {}) {
    stop();
    const audio = new Audio(url), me = reading = { audio, stop: null };
    const finish = err => {
      if (reading !== me) return;
      reading = null;
      audio.pause(); audio.removeAttribute("src"); audio.load();
      report(onState, false);
      ended();
      if (err) toast("The sample couldn't be played");
    };
    me.stop = () => finish();
    audio.onended = () => finish();
    audio.onerror = () => finish(true);
    audio.onplaying = () => { if (reading === me) report(onState, true); };
    report(onState, true, "Loading sample…");
    announce(true);
    audio.play().catch(e => finish(e.name !== "AbortError"));
  }

  function stop() { reading?.stop(); }
  const isReading = () => !!reading;
  // Space pauses and resumes while something is being read, Escape stops.
  function playbackKeys(e) {
    if (!reading || e.metaKey || e.ctrlKey || e.altKey) return;
    const active = e.currentTarget.activeElement;
    const typing = /^(INPUT|TEXTAREA|SELECT)$/.test(active?.tagName || "") || active?.isContentEditable;
    if (typing || document.querySelector(".modal-bg, .findbar:not([hidden])")) return;
    if (e.key === "Escape") { stop(); e.preventDefault(); }
    else if (e.key === " " && !e.target.closest?.("button, a, [role=button]")) {
      const { audio } = reading;
      if (audio.readyState < 2 || audio.ended) return;
      e.preventDefault();
      if (audio.paused) audio.play().catch(() => {});
      else audio.pause();
    }
  }
  document.addEventListener("keydown", playbackKeys);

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
    // Preserving the selection leaves keyboard focus inside the article.
    doc.addEventListener("keydown", playbackKeys);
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
  const CHUNK_MIN = 2.5, CHUNK_MAX = 12, PAUSE = 0.45; // seconds
  let dictation = null;
  const canRecord = () => !!(navigator.mediaDevices?.getUserMedia && window.isSecureContext);

  // record can deliver WAV chunks as it captures audio. stop() returns the
  // remaining audio, or the whole recording when there is no chunk callback.
  async function record(onLevel, onChunk) {
    const stream = await navigator.mediaDevices.getUserMedia({ audio: { channelCount: 1, echoCancellation: true, noiseSuppression: true, autoGainControl: true } });
    let ctx, src, proc;
    const end = () => { proc?.disconnect(); src?.disconnect(); stream.getTracks().forEach(t => t.stop()); ctx?.close(); };
    try {
      const Ctx = window.AudioContext || window.webkitAudioContext;
      ctx = new Ctx();
      src = ctx.createMediaStreamSource(stream);
      proc = ctx.createScriptProcessor(4096, 1, 1);
      src.connect(proc); proc.connect(ctx.destination); // the output stays silent
    } catch (err) {
      end();
      throw err;
    }
    const rate = ctx.sampleRate;
    let chunks = [], samples = 0, buffered = 0, quiet = 0, done;
    let ended = false;
    const drain = () => {
      // A wholly quiet chunk can advance progress without asking the model to decode silence.
      const blob = buffered && (!onChunk || quiet < buffered) ? wav(chunks, buffered, rate) : null;
      chunks = []; buffered = quiet = 0;
      return blob;
    };
    proc.onaudioprocess = e => {
      if (ended) return;
      const d = e.inputBuffer.getChannelData(0);
      chunks.push(new Float32Array(d)); samples += d.length; buffered += d.length;
      let sum = 0; for (let i = 0; i < d.length; i += 16) sum += d[i] * d[i];
      const rms = Math.sqrt(sum / (d.length / 16));
      quiet = rms < 0.004 ? quiet + d.length : 0;
      onLevel?.(Math.min(1, rms * 4), samples / rate);
      // Prefer a pause so a word doesn't get split. Bound the wait for
      // continuous speech so text can still appear before recording stops.
      if (onChunk && (buffered >= CHUNK_MAX * rate || (buffered >= CHUNK_MIN * rate && quiet >= PAUSE * rate))) {
        onChunk(drain(), samples / rate);
      }
      if (samples >= MAX_SECONDS * rate) done();
    };
    return {
      reachedLimit: new Promise(r => { done = r; }),
      stop() {
        if (ended) return null;
        ended = true; end();
        return drain();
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

  async function transcribe(blob, signal) {
    const r = await fetch("/api/speech/transcribe", { method: "POST", signal, headers: { "Content-Type": "audio/wav", "X-Ark": "1" }, body: blob });
    const j = await r.json().catch(() => ({}));
    if (!r.ok) throw new Error(j.error || r.statusText);
    return j.text || "";
  }

  function cancelDictation() { dictation?.cancel(); }
  window.addEventListener("pagehide", cancelDictation);
  // A submit during dictation waits for the final words before using the field.
  function finishDictation(input, onText) {
    if (!dictation || dictation.input !== input) return false;
    if (onText) dictation.onText = onText;
    dictation.finish();
    return true;
  }

  // Write each recognized chunk at the original selection. Escape can restore
  // the draft until recording and transcription finish.
  function dictateInto(btn, input, { onText } = {}) {
    const field = document.createElement("div");
    field.className = "dictation-field";
    const status = document.createElement("div");
    status.className = "dictation-status";
    status.innerHTML = `<div class="dictation-state"><span role="status"></span><span class="dictation-time" aria-hidden="true"></span></div>
      <progress aria-label="Audio transcribed" hidden></progress>`;
    input.before(field);
    field.append(input, status);
    const state = status.querySelector('[role="status"]'), time = status.querySelector(".dictation-time");
    const progress = status.querySelector("progress");
    const changed = () => input.dispatchEvent(new Event("input", { bubbles: true }));
    const label = btn.getAttribute("aria-label") || "Dictate";
    const mic = btn.innerHTML;
    const paint = (phase = "") => {
      const on = phase === "recording", wait = phase === "starting" || phase === "finishing";
      btn.classList.toggle("rec", on); btn.classList.toggle("busy", wait);
      btn.setAttribute("aria-pressed", String(on));
      btn.setAttribute("aria-disabled", String(wait));
      btn.innerHTML = on ? ic("stop") : mic;
      const tip = on ? "Stop dictation (Escape to cancel)" : wait ? "Dictation in progress (Escape to cancel)" : label;
      btn.dataset.tip = tip; btn.setAttribute("aria-label", tip);
      state.textContent = { starting: "Starting…", recording: "Recording", finishing: "Transcribing" }[phase] || "";
      status.hidden = !phase;
      progress.hidden = phase !== "finishing";
      input.classList.toggle("dictating", !!phase);
      if (!on) btn.style.removeProperty("--level");
      if (!phase) time.textContent = "";
    };
    const close = (me, discard = false) => {
      dictation = null;
      me.ctl.abort();
      me.rec?.cancel();
      if (me.phase !== "finishing") announce(false);
      input.readOnly = me.readOnly;
      if (discard && me.text.length) {
        input.value = me.draft;
        input.setSelectionRange(me.start, me.end, me.direction);
      }
      paint();
      changed();
    };
    const enqueue = (me, blob, seconds) => {
      // Keep one request in flight and add completed text in recording order.
      me.queued = seconds;
      me.pending = me.pending.then(async () => {
        if (dictation !== me) return;
        const text = blob ? (await transcribe(blob, me.ctl.signal)).trim() : "";
        if (dictation !== me) return;
        me.processed = seconds;
        progress.value = seconds;
        if (text) {
          me.text.push(text);
          const before = me.draft.slice(0, me.start), after = me.draft.slice(me.end);
          const spoken = (before && !/\s$/.test(before) ? " " : "") + me.text.join(" ") + (after && !/^\s/.test(after) ? " " : "");
          input.value = before + spoken + after;
          const caret = before.length + spoken.length;
          input.setSelectionRange(caret, caret);
          changed();
        }
      }).catch(err => {
        if (dictation !== me) return;
        close(me);
        toast(err.message, 6000);
      });
    };
    const finish = async me => {
      if (me.phase !== "recording") return;
      const tail = me.rec.stop();
      me.rec = null;
      me.phase = "finishing";
      announce(false);
      paint(me.phase);
      progress.max = me.seconds || 1;
      progress.value = me.processed;
      if (me.seconds >= 0.25 && me.seconds > me.queued) enqueue(me, tail, me.seconds);
      await me.pending;
      if (dictation !== me) return;
      const text = me.text.join(" ");
      close(me);
      if (document.activeElement === btn || document.activeElement === document.body) input.focus();
      if (text) me.onText?.(text);
      else toast("Nothing was heard. Check the microphone and try again.");
    };
    btn.addEventListener("click", async e => {
      e.preventDefault();
      if (dictation?.button === btn) {
        if (dictation.phase === "recording") await finish(dictation);
        return;
      }
      cancelDictation();
      stop(); // don't record Ark reading aloud, or music
      const me = dictation = {
        button: btn, input, onText, phase: "starting", ctl: new AbortController(), rec: null,
        pending: Promise.resolve(), seconds: 0, queued: 0, processed: 0, text: [],
        draft: input.value, start: input.selectionStart, end: input.selectionEnd, direction: input.selectionDirection, readOnly: input.readOnly,
        cancel: () => close(me, true), finish: () => finish(me),
      };
      input.readOnly = true;
      paint(me.phase);
      changed();
      input.focus({ preventScroll: true });
      announce(true);
      let rec;
      try {
        rec = await record((level, seconds) => {
          btn.style.setProperty("--level", level.toFixed(2));
          const sec = Math.floor(seconds);
          if (sec !== Math.floor(me.seconds) || !time.textContent) {
            time.textContent = `${Math.floor(sec / 60)}:${String(sec % 60).padStart(2, "0")}`;
          }
          me.seconds = seconds;
        }, (blob, seconds) => enqueue(me, blob, seconds));
      } catch (err) {
        if (dictation !== me) return;
        close(me);
        toast(err.name === "NotAllowedError" ? "Ark isn't allowed to use the microphone. Allow it in System Settings → Privacy & Security → Microphone." : "The microphone couldn't be started: " + err.message, 7000);
        return;
      }
      if (dictation !== me) { rec.cancel(); return; }
      me.rec = rec;
      me.phase = "recording";
      time.textContent = "0:00";
      paint(me.phase);
      rec.reachedLimit.then(() => {
        if (dictation !== me || me.phase !== "recording") return;
        toast("Stopped after five minutes");
        finish(me);
      });
    });
    const escape = e => {
      if (e.key !== "Escape" || dictation?.button !== btn) return;
      e.preventDefault(); e.stopPropagation();
      cancelDictation();
      input.focus({ preventScroll: true });
      toast("Dictation cancelled");
    };
    btn.addEventListener("keydown", escape);
    input.addEventListener("keydown", escape);
    paint();
  }

  return { preferences, read, articleBlocks, readDocument, readElement, play, stop, isReading, parts, canRecord, record, transcribe, dictateInto, finishDictation, cancelDictation, wav };
})();
