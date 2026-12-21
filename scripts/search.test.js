const assert = require("node:assert/strict");
const fs = require("node:fs");
const test = require("node:test");
const vm = require("node:vm");

// Run the browser helper with a manual clock so requests can finish out of order.
function setup(options) {
  const timers = new Set(), calls = [], box = {};
  const ctx = vm.createContext({
    AbortController, URLSearchParams,
    setTimeout(fn) { timers.add(fn); return fn; },
    clearTimeout(fn) { timers.delete(fn); },
  });
  for (const file of ["units", "search", "coverage", "discovery"]) {
    vm.runInContext(fs.readFileSync("web/" + file + ".js", "utf8"), ctx);
  }
  const input = { form: {}, isConnected: true, minLength: -1, addEventListener(k, fn) { this[k] = fn; } };
  const load = (q, signal, live) => new Promise((resolve, reject) => calls.push({ q, signal, live, resolve, reject }));
  const cancel = ctx.liveSearch(input, box, load, value => box.textContent = value, options);
  return {
    ctx, calls, box, input, cancel,
    type(value) { input.value = value; input.input(); },
    submit() { input.form.onsubmit({ preventDefault() {} }); },
    tick() { for (const fn of timers) fn(); timers.clear(); },
  };
}
const flush = () => new Promise(resolve => setImmediate(resolve));

test("typing cancels immediately and only the latest response can paint", async () => {
  const s = setup();
  s.type("f"); s.type("fu"); s.tick();
  assert.deepEqual(s.calls.map(c => c.q), ["fu"]);
  s.type("fue");
  assert.ok(s.calls[0].signal.aborted);
  s.tick();
  s.type(" fuel "); s.tick();
  s.calls[2].resolve("current");
  await flush();
  s.calls[0].resolve("obsolete");
  s.calls[1].reject(new Error("late failure"));
  await flush();
  assert.equal(s.box.textContent, "current");
  assert.equal(s.calls[2].q, "fuel");
  assert.ok(s.calls[2].live);
});

test("submit skips the delay, clear and close discard outstanding work", async () => {
  const s = setup();
  s.input.minLength = 2;
  s.type("w"); s.tick();
  assert.match(s.box.textContent, /2 characters/);
  s.type("water"); s.submit(); s.tick();
  assert.equal(s.calls.length, 1);
  assert.equal(s.calls[0].live, false);
  s.type("");
  assert.ok(s.calls[0].signal.aborted);
  s.calls[0].resolve("old");
  await flush();
  assert.equal(s.box.textContent, "");
  s.type("water"); s.cancel(); s.tick();
  assert.equal(s.calls.length, 1);
});

test("clearing an inline filter reloads its first page and ignores detached results", async () => {
  const s = setup({ allowEmpty: true });
  s.type("");
  assert.equal(s.calls[0].q, "");
  s.calls[0].resolve("first page");
  await flush();
  assert.equal(s.box.textContent, "first page");
  s.type("x"); s.tick();
  s.input.isConnected = false;
  s.calls[1].resolve("detached");
  await flush();
  assert.notEqual(s.box.textContent, "detached");
});

test("location suggestions use the live index and require complete coordinates", async () => {
  const { ctx } = setup(), calls = [];
  ctx.api = async () => ({ cities: [["Denver", 39.74, -104.99, "US"]] });
  ctx.requestJSON = async (url, body, signal) => {
    calls.push({ params: new URL(url, "http://localhost").searchParams, signal });
    return { pins: [] };
  };
  const { signal } = new AbortController();
  const search = (q, live = true) => ctx.localLocations(q, [0, 0], "", signal, live);
  assert.equal((await search("40,")).length, 0);
  assert.equal((await search("40, -105"))[0].lon, -105);
  assert.equal((await search("den"))[0].title, "Denver, US");
  assert.equal(calls[1].signal, signal);
  assert.equal(calls[1].params.get("live"), "1");
  await search("den", false);
  assert.equal(calls[2].params.has("live"), false);
});

test("route preview samples the selected path including both endpoints", () => {
  const { ctx } = setup();
  const points = Array.from({ length: 1051 }, (_, i) => [40, -105 + i / 1000]);
  const sampled = ctx.previewPath(points);
  assert.equal(sampled.length, 200);
  assert.deepEqual(sampled[0], points[0]);
  assert.deepEqual(sampled.at(-1), points.at(-1));
});

test("Ask mode suppresses indexed suggestions and still accepts questions", async () => {
  let ai = false, question;
  const s = setup({ enabled: () => !ai, submit: q => { question = q; } });
  s.type("bakery");
  ai = true; s.tick();
  assert.equal(s.calls.length, 0);
  ai = false;
  s.type("bread"); s.tick();
  ai = true;
  s.calls[0].resolve("late library result");
  await flush();
  assert.notEqual(s.box.textContent, "late library result");
  s.type("How do I bake bread?"); s.tick();
  assert.equal(s.calls.length, 1);
  s.submit();
  assert.equal(question, "How do I bake bread?");
  ai = false;
  s.type("flour"); s.tick();
  assert.equal(s.calls[1].q, "flour");
});

test("search recognizes arithmetic and unit conversions without taking over library queries", () => {
  const { ctx } = setup();
  const calculate = q => ctx.searchCalculation(q, true);
  assert.equal(calculate("22 pounds in kg").text, "9.97903 kg");
  assert.equal(calculate("18 * 4").value, 72);
  assert.equal(calculate("100/4").value, 25);
  assert.equal(calculate("sqrt(16)").value, 4);
  for (const q of ["1984", "22 pounds in", "22 pounds in a bag", "22 lb", "2026-12-16", "1-800-555-0111", "title: 2+2", "2+"]) {
    assert.equal(calculate(q), null, q);
  }
  assert.equal(ctx.searchCalculation("22 lb", false).text, "22 lb");
});

function searchUI(prefs = {}, result = "") {
  const { ctx } = setup();
  const forms = ["tb-search", "sf"].map(id => {
    const form = { id, dataset: {}, ".search-action": { setAttribute() {} }, ".search-options": { setAttribute() {} },
      ".suggest-box": new EventTarget() };
    const value = id === "sf" ? result : "";
    form.input = Object.assign(new EventTarget(), {
      form, value, defaultValue: value, placeholder: "Search Ark", dataset: {}, setAttribute() {}, select() {},
      focus() { ctx.document.activeElement = this; this.dispatchEvent(new Event("focus")); },
      blur() { ctx.document.activeElement = null; this.dispatchEvent(new Event("blur")); },
    });
    return form;
  });
  const [bar, home] = forms;
  const page = { addEventListener() {}, children: [], append(b) { this.children.push(b); },
    get firstElementChild() { return this.children[0]; },
    insertBefore(b, next) {
      this.children.splice(this.children.indexOf(b), 1);
      this.children.splice(this.children.indexOf(next), 0, b);
    },
    set innerHTML(html) {
      this.children.length = 0;
      for (const [, tag, attrs, id] of html.matchAll(/<(button|a) ([^>]*?id="([^"]+)"[^>]*)>/g)) {
        this.append({ id, tag, disabled: attrs.includes(" disabled"), dataset: {}, classList: { remove() {} }, setAttribute() {},
          get nextElementSibling() { return page.children[page.children.indexOf(this) + 1]; } });
      }
    },
  };
  page.children.namedItem = id => page.children.find(b => b.id === id);
  const copy = {}, star = {}, restore = {}, mic = {};
  const elements = { "#tb-page": page, "#tb-search": bar, "#tq": bar.input, "#tqmic": mic, "#copy-address": copy, "#address-mark": star, "#restore-address": restore };
  const classes = new Set();
  let saved = JSON.stringify(prefs), menu;
  Object.assign(ctx, {
    Event, window: new EventTarget(), ic: name => name, esc: String,
    document: { body: { classList: { contains: k => classes.has(k), toggle: (k, on) => on ? classes.add(k) : classes.delete(k) } } },
    address: "ark://home", arkAddress: { format: () => ctx.address, hash: q => q === "ark://settings" ? "#/settings" : null },
    parseHash() {}, bookmarks: { paint() {} }, location: {}, toast(message) { ctx.message = message; },
    freshSearch: q => q, goSearch(q) { ctx.searched = q; }, currentRoute: "",
    state: { status: { llm: { models: [] } } },
    canDictate: () => !!ctx.speechAvailable,
    arkSpeech: {
      dictateInto(button, input) {
        button.click = () => {
          input.readOnly = true;
          input.dispatchEvent(new Event("input"));
        };
      },
      finishDictation(input, send) {
        if (!input.readOnly) return false;
        ctx.send = send;
        return true;
      },
      cancelDictation() { bar.input.readOnly = false; },
    },
    openSidebar: async q => { ctx.asked = q; return ctx.available; },
    $: (sel, form) => form ? form[sel] : elements[sel] || page.children.namedItem(sel.slice(1)) || {},
    $$: sel => sel === "#tb-search, #sf" ? forms : [],
    popMenu: (_, items) => { menu = items; },
    profileLocal: { key: name => name, getItem: () => saved, setItem: (_, value) => { saved = value; } },
  });
  vm.runInContext(fs.readFileSync("web/toolbar.js", "utf8"), ctx);
  ctx.toolbar = ctx.setupToolbar();
  const app = fs.readFileSync("web/app.js", "utf8");
  vm.runInContext(app.slice(app.indexOf("function attachSearch("), app.indexOf("async function home(")), ctx);
  for (const form of forms) {
    ctx.attachSearch(form);
    form.type = value => { form.input.value = value; form.input.dispatchEvent(new Event("input")); };
    form.submit = () => form.onsubmit({ preventDefault() {} });
    form.menu = () => { form[".search-options"].onclick(); return menu; };
    form.choose = label => form.menu().find(([name]) => name.startsWith(label))[1]();
  }
  return { ctx, bar, home, copy, star, restore, mic, toolbar: ctx.toolbar, saved: () => JSON.parse(saved) };
}

test("the toolbar offers dictation only in Ask with speech available", () => {
  const { ctx, bar, mic, toolbar } = searchUI({ searchMode: "search" });
  bar.choose("Ask");
  assert.equal(mic.hidden, true);
  ctx.speechAvailable = true;
  toolbar.refreshSearchMode(bar);
  assert.equal(mic.hidden, false);
  bar.choose("Search");
  assert.equal(mic.hidden, true);
  ctx.state.status.llm.models.push({});
  bar.type("");
  bar.type("Why?");
  assert.equal(mic.hidden, false);
  bar.type("2+2");
  assert.equal(mic.hidden, true);
  toolbar.resetBar();
  assert.equal(mic.hidden, true);
});

test("toolbar dictation keeps Ask selected and waits for the final words on submit", () => {
  const { ctx, bar, mic, toolbar } = searchUI();
  ctx.speechAvailable = true;
  toolbar.focusSearch();
  mic.click();
  assert.equal(bar[".search-action"].disabled, false);
  bar.type("2+2");
  assert.equal(bar.dataset.searchMode, "ask");
  bar.submit();
  assert.equal(ctx.asked, undefined);
  bar.input.readOnly = false;
  bar.type("2+2 equals what?");
  ctx.send();
  assert.equal(ctx.asked, "2+2 equals what?");
  mic.click();
  toolbar.resetBar();
  assert.equal(bar.input.readOnly, false);
  assert.equal(bar.input.value, ctx.address);
});

test("the default toolbar keeps the other actions hidden and available to customize", () => {
  const { ctx } = searchUI();
  const buttons = ctx.$("#tb-page").children;
  assert.deepEqual(buttons.filter(b => !b.hidden).map(b => b.id), ["mark", "speak", "translate-page", "save-article", "ask-side"]);
  assert.deepEqual(buttons.filter(b => b.hidden).map(b => b.id), ["resume", "print-article", "rel", "srcb", "newtab"]);
});

test("toolbar keeps configured actions in order and disables unavailable actions across pages", () => {
  const actions = ["ask-side", "newtab", "mark", "print-article", "resume"];
  const { ctx, toolbar } = searchUI({ actions });
  const buttons = () => ctx.$("#tb-page").children.filter(b => !b.hidden);
  const side = ctx.$("#ask-side");
  ctx.currentRoute = "read";
  toolbar.setPage({ "print-article": true, newtab: { href: "#/read" } });
  assert.deepEqual(buttons().map(b => b.id), actions);
  assert.equal(ctx.$("#newtab").tag, "a");
  assert.equal(ctx.$("#mark").disabled, true);
  toolbar.showAddress(false);
  assert.equal(ctx.$("#mark").disabled, false);
  assert.equal(ctx.$("#print-article").disabled, false);
  ctx.currentRoute = "ask";
  toolbar.setPage();
  assert.deepEqual(buttons().map(b => b.id), actions);
  assert.ok(buttons().every(b => b.tag === "button" && b.disabled));
  ctx.currentRoute = "settings";
  toolbar.setPage();
  assert.equal(ctx.$("#ask-side"), side);
  assert.deepEqual(buttons().filter(b => !b.disabled), [side]);
});

test("typing and deleting question cues changes the action, suggestions and checked mode together", () => {
  const { ctx, bar, saved } = searchUI({ searchMode: "search" });
  ctx.state.status.llm.models.push({});
  bar.input.focus();
  bar.type("How");
  assert.equal(bar.dataset.searchMode, "search");
  assert.equal(bar[".suggest-box"].textContent, "Searching…");
  bar.type("How do I bake bread");
  assert.equal(bar.dataset.searchMode, "ask");
  assert.equal(bar[".suggest-box"].textContent, "");
  assert.equal(bar.menu().find(item => item[2])[0], "Ask the assistant (auto)");
  bar.type("bread");
  assert.equal(bar.dataset.searchMode, "search");
  bar.type("bread?");
  bar.input.blur();
  bar.input.focus();
  assert.equal(bar.dataset.searchMode, "ask");
  bar.submit();
  assert.equal(ctx.asked, "bread?");
  assert.equal(saved().searchMode, "search");
});

test("search filters, quoted phrases and bare web URLs override the Ask default", () => {
  const { ctx, home } = searchUI();
  ctx.state.status.llm.models.push({});
  for (const query of ['"first aid"', "“first aid”", "title:compass", "tourn*", "bleeding -nose", "=mercury", "type:pdf what is water?", "https://example.org/"]) {
    home.type(query);
    assert.equal(home.dataset.searchMode, "search", query);
    home.type("bread");
    assert.equal(home.dataset.searchMode, "ask");
  }
  home.type("in:medical water");
  home.submit();
  assert.equal(ctx.searched, "in:medical water");
});

test("question cues leave ambiguous titles, measurements and unfinished math alone", () => {
  const { ctx } = setup();
  for (const q of ["Can I bake bread", "how much flour", "Where is London", "What is -x?", "¿Por qué?", "何ですか？"]) {
    assert.equal(ctx.typedSearchMode(q, "search", true), "ask", q);
  }
  for (const q of ["How", "WHO guidelines", "Doctor Who", "22 lb", "-10 C", "2*", "ph 7.5"]) {
    for (const mode of ["ask", "search"]) assert.equal(ctx.typedSearchMode(q, mode, true), mode, q);
  }
});

test("automatic Ask requires a model and never takes over an existing search or explicit choice", () => {
  const { ctx, bar, home } = searchUI({ searchMode: "search" }, "water");
  bar.type("What is water?");
  assert.equal(bar.dataset.searchMode, "search");
  ctx.state.status.llm.models.push({});
  bar.submit();
  assert.equal(ctx.searched, "What is water?");
  home.type("What is water?");
  assert.equal(home.dataset.searchMode, "search");
  bar.choose("Search");
  bar.type("What is water?");
  assert.equal(bar.dataset.searchMode, "search");
  bar.type("ark://settings");
  assert.equal(bar.dataset.searchMode, "search");
  bar.choose("Open");
  assert.equal(bar.dataset.searchMode, "address");
  bar.type("What is water?");
  assert.equal(bar.dataset.searchMode, "ask");
  bar.choose("Ask");
  bar.type("type:pdf water");
  assert.equal(bar.dataset.searchMode, "ask");
  bar.type("");
  assert.equal(bar.dataset.searchMode, "search");
});

test("the page address has its own checked entry and choosing a mode starts a fresh query", () => {
  const { bar, home, copy, star, restore, saved } = searchUI();
  assert.equal(bar.input.value, "ark://home");
  assert.equal(bar.dataset.searchMode, "page");
  assert.equal(copy.hidden || star.hidden, false);
  assert.equal(bar[".search-action"].hidden, true);
  assert.equal(bar.menu().length, 4);
  assert.equal(bar.menu().find(item => item[2])[0], "Current page address");
  bar.choose("Search");
  assert.equal(bar.input.value, "");
  assert.equal(bar.dataset.searchMode, "search");
  assert.equal(bar[".search-action"].disabled, true);
  assert.ok(copy.hidden && star.hidden && !restore.hidden);
  bar.type("bread");
  bar.input.blur();
  assert.equal(bar.input.value, "bread");
  bar.choose("Ask");
  assert.equal(bar.input.value, "bread");
  assert.equal(bar.dataset.searchMode, "ask");
  assert.equal(home.dataset.searchMode, "ask");
  assert.deepEqual(saved(), {});
});

test("in-place page updates preserve drafts and Escape restores the latest address", () => {
  const { ctx, bar, toolbar, restore } = searchUI({ searchMode: "search" });
  toolbar.focusSearch();
  assert.equal(bar.input.value, "");
  assert.equal(bar.dataset.searchMode, "search");
  bar.type("water");
  bar.input.blur();
  ctx.address = "ark://maps?zoom=3";
  toolbar.syncAddress();
  assert.equal(bar.input.value, "water");
  bar.input.dispatchEvent(Object.assign(new Event("keydown"), { key: "Escape" }));
  assert.equal(bar.input.value, ctx.address);
  bar.type("draft");
  restore.onclick();
  assert.equal(bar.input.value, ctx.address);
  bar.type("draft");
  toolbar.focusAddress();
  assert.equal(bar.input.value, ctx.address);
  bar.type("draft");
  ctx.address = "ark://help";
  toolbar.syncAddress(true);
  assert.equal(bar.input.value, ctx.address);
});

test("pasted addresses can be opened, corrected or searched literally", () => {
  const { ctx, bar, copy } = searchUI();
  bar.type("ark://bad");
  bar.input.blur();
  assert.equal(bar.dataset.searchMode, "address");
  assert.equal(copy.hidden, true);
  bar.submit();
  assert.match(ctx.message, /valid/);
  assert.equal(bar.input.value, "ark://bad");
  bar.type("ark://settings");
  bar.choose("Search");
  bar.submit();
  assert.equal(ctx.searched, "ark://settings");
  assert.equal(bar.dataset.searchMode, "page");
  bar.type("ark://settings");
  bar.submit();
  assert.equal(ctx.location.hash, "#/settings");
});

test("a manual mode holds through edits to a calculation and resets on clear", () => {
  const { home, bar, saved } = searchUI({ searchMode: "ask" });
  home.type("18 * 4");
  assert.equal(home.dataset.searchMode, "calculate");
  home.choose("Search");
  home.type("18 * 5");
  assert.equal(home.dataset.searchMode, "search");
  assert.equal(bar.dataset.searchMode, "page");
  assert.equal(saved().searchMode, "ask");
  home.type("");
  assert.equal(home.dataset.searchMode, "ask");
  assert.equal(home[".search-action"].disabled, true);
});

test("results stay in keyword mode and saved preferences still apply to new queries", () => {
  const { home, bar } = searchUI({ searchMode: "calculate" }, "18 * 4");
  assert.equal(home.dataset.searchMode, "search");
  home.type("18 * 5");
  assert.equal(home.dataset.searchMode, "search");
  bar.type("22 lb");
  assert.equal(bar.dataset.searchMode, "calculate");
  const legacy = searchUI({ ai: false, address: false });
  assert.equal(legacy.bar.input.value, "");
  assert.equal(legacy.home.dataset.searchMode, "search");
  legacy.toolbar.showAddress(true);
  assert.equal(legacy.bar.dataset.searchMode, "page");
});

test("a profile default changed in another window only affects new queries", () => {
  const { ctx, bar, home } = searchUI();
  bar.type("How do I make bread?");
  ctx.profileLocal.setItem("ark.toolbar", JSON.stringify({ searchMode: "search" }));
  ctx.window.dispatchEvent(Object.assign(new Event("storage"), { key: "ark.toolbar" }));
  assert.equal(home.dataset.searchMode, "search");
  assert.equal(bar.dataset.searchMode, "ask");
  bar.type("");
  assert.equal(bar.dataset.searchMode, "search");
});

test("the toolbar keeps an unsent question and respects edits while Ask opens", async () => {
  const { ctx, bar } = searchUI();
  bar.type("Why?");
  bar.submit();
  await flush();
  assert.equal(bar.input.value, "Why?");
  ctx.available = true;
  bar.submit();
  bar.type("How?");
  await flush();
  assert.equal(bar.input.value, "How?");
  bar.submit();
  await flush();
  assert.equal(bar.dataset.searchMode, "page");
});
