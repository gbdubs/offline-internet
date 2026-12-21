const assert = require("node:assert/strict");
const fs = require("node:fs");
const test = require("node:test");
const vm = require("node:vm");

const ctx = vm.createContext({
  document: { addEventListener() {} }, usesMiles: false,
  api: async path => JSON.parse(fs.readFileSync("web" + path, "utf8")),
  state: {}, esc: String, ic: () => "", profileLocal: { setItem() {}, removeItem() {} },
  catInfo: () => ({ icon: "folder" }), fmtBytes: String,
});
for (const file of ["maptools", "coverage", "geography", "presets"]) {
  vm.runInContext(fs.readFileSync("web/" + file + ".js", "utf8"), ctx);
}

test("bundled lookup finds leading-zero ZIPs, disambiguates towns and uses the world atlas", async () => {
  const find = ctx.findPresetPlaces;
  const [place] = await find("02139");
  assert.match(place.name, /Cambridge, MA/);
  assert.ok(Math.abs(place.lat - 42.36) < .05 && Math.abs(place.lon + 71.1) < .05);
  assert.equal((await find("0213")).length, 0);
  assert.equal((await find("00000")).length, 0);
  assert.ok((await find("Springfield")).length > 1);
  assert.ok((await find("Portland")).some(p => p.name === "Portland, OR"));
  assert.equal((await find("springfield, il"))[0].name, "Springfield, IL");
  assert.equal((await find("St. Louis MO"))[0].name, "Saint Louis, MO");
  assert.equal((await find("boulder co")).length, 1);
  assert.equal((await find("Toronto, Canada"))[0].country, "Canada");
});

const GB = 1e9;
const item = (id, size, options) => ({ id, size: size * GB, ...options });
const presets = [
  { id: "pocket", budget: 56 * GB, items: ["wikipedia-top1m", "maps-usa", "qa-repair", "docs-field-medicine"] },
  { id: "standard", budget: 240 * GB, items: ["wikipedia-nopic", "maps-usa", "qa-repair", "docs-field-medicine", "ifixit", "docs-openstax"] },
  { id: "complete", budget: 930 * GB, items: ["wikipedia-maxi", "maps-north-america", "qa-repair", "docs-field-medicine", "ifixit"] },
];
const catalog = { presets, items: [
  item("tools", 1, { required: true }),
  item("maps-usa", 10, { group: "maps" }),
  item("maps-north-america", 15, { group: "maps", covers: ["maps-usa"] }),
  item("maps-world", 120, { group: "maps", covers: ["maps-usa", "maps-north-america"] }),
  item("wikipedia-top1m", 30, { group: "wiki", covers: ["wikipedia-top"] }),
  item("wikipedia-top", 3, { group: "wiki" }),
  item("wikipedia-nopic", 95, { group: "wiki", covers: ["wikipedia-top1m", "wikipedia-top"] }),
  item("wikipedia-maxi", 180, { group: "wiki", covers: ["wikipedia-nopic", "wikipedia-top1m", "wikipedia-top"] }),
  item("docs-field-medicine", 1),
  item("qa-repair", 5),
  item("ifixit", 6),
  item("docs-openstax", 8),
] };
const planFor = (gb, { cat = catalog, places = [], coverage = {}, status = {} } = {}) =>
  ctx.recommendContent(cat, places, coverage, { disk: { free: 1e12 }, ...status }, gb * GB);

test("every setup heading links to each step in order, with AI after individual picks", () => {
  const steps = ["color", "storage", "preset", "maps", "individual", "model", "review"];
  for (const step of steps) {
    const html = ctx.contentSetupHeading(step).split("<ol")[1];
    assert.deepEqual([...html.matchAll(/href="#\/manage\?setup=(\w+)"/g)].map(m => m[1]), steps);
    assert.equal(html.match(/aria-current="step">\s*<a href="#\/manage\?setup=(\w+)"/)[1], step);
  }
  assert.doesNotMatch(ctx.geographyControls(true), /actionbar/);
  assert.match(ctx.geographyControls(false), /actionbar/);
});

test("the library size slider reaches every whole GB between its labeled sizes", () => {
  for (const [position, gb] of [16, 32, 64, 128, 256, 512, 1000].entries()) {
    assert.equal(ctx.presetBudget(position), gb * GB);
  }
  assert.equal(ctx.presetBudget(2.5), 96 * GB);
  for (let gb = 16; gb <= 1000; gb++) {
    assert.equal(ctx.presetBudget(ctx.presetPosition(gb * GB)), gb * GB);
  }
});

test("preset preview leads with Wikipedia and maps and reveals only the remaining collections", () => {
  const ids = ["water", "books", "repair", "maps-usa", "wikipedia-top"];
  const byId = Object.fromEntries(ids.map(id => [id, { title: id, size: GB }]));
  const [preview, rest] = ctx.presetContents(ids, byId, true).split("<details");
  const titles = html => [...html.matchAll(/<span class="grow">([^<]+)<\/span>/g)].map(m => m[1]);
  assert.deepEqual(titles(preview), ["wikipedia-top", "maps-usa", "water"]);
  assert.match(rest, /^ open>.*Show 2 more collections.*Show fewer/s);
  assert.deepEqual(titles(rest), ["books", "repair"]);
  assert.match(ctx.presetContents(ids.slice(0, 4), byId), /Show 1 more collection</);
  assert.doesNotMatch(ctx.presetContents(ids.slice(0, 3), byId), /<details/);
  assert.equal(ctx.presetContents([], byId), "");
});

test("setup restores intermediate sizes and falls back to 64 GB for invalid values", () => {
  let saved;
  const ui = vm.createContext({
    state: { status: { root: "library" } },
    profileSession: { getItem: key => key === "ark.presetTarget:library" ? saved : null },
  });
  vm.runInContext(fs.readFileSync("web/presets.js", "utf8"), ui);
  saved = String(91 * GB);
  assert.equal(ui.savedPresetBudget(), 91 * GB);
  for (saved of [null, "bad", "Infinity", 15 * GB, 91.5 * GB, 1001 * GB]) {
    assert.equal(ui.savedPresetBudget(), 64 * GB);
  }
});

// Resolve the bundled sources as in catalog.Resolve and include the default
// deep index allowance from findex.EstimateBytes in each simulated download.
function bundledCatalog(block) {
  const cat = require("../catalog/catalog.json");
  const snapshot = require("../catalog/kiwix-snapshot.json");
  const entries = new Map(snapshot.entries.map(e => [e.n + "|" + (e.f || ""), e]));
  const items = cat.items.map(item => {
    let size = 0, indexBytes = 0, overheadBytes = 0;
    const padding = bytes => Math.ceil(bytes / block) * block - bytes;
    for (const src of item.sources) {
      const e = entries.get(src.kiwix + "|" + (src.flavour || ""));
      const bytes = e?.z ?? src.size ?? 0;
      size += bytes;
      overheadBytes += padding(bytes);
      if (item.kind === "zim" || item.kind === "places") {
        const streets = src.kiwix?.startsWith("maps_") || src.name?.startsWith("maps_");
        const index = Math.floor(streets ? bytes / 64 : Math.max(bytes / 100, (e?.a || 0) * 256)) + 8 * 2**20;
        indexBytes += index;
        overheadBytes += padding(index);
      }
    }
    return { ...item, size, indexBytes, overheadBytes };
  });
  for (const item of items.filter(i => ["maps-usa", "maps-north-america", "maps-world"].includes(i.id))) {
    items.push({ ...item, id: "major-" + item.id, majorOf: item.id, group: "major-streets", covers: [] });
  }
  return { ...cat, items, bundledRuntime: true };
}

test("AI setup introduces the chosen reading collections without counting maps or models", () => {
  const cat = bundledCatalog(4096);
  const intro = (...ids) => ctx.setupModelIntro(cat.items.filter(i => ids.includes(i.id)));
  assert.match(intro("wikipedia-top", "docs-homestead", "maps-usa", "llm-small"), /2 collections, including Wikipedia .*50,000 articles.*tomato seeds/);
  assert.match(intro("wikipedia-top1m"), /top 1 million articles/);
  assert.doesNotMatch(intro("maps-usa"), /picked|Wikipedia|collections/);
  assert.match(ctx.setupModelIntro([{ id: "kiwix:example", title: "Local history" }]), /Local history/);
});

test("AI setup recommends within the remaining target and distinguishes the drive limit", () => {
  const { items } = bundledCatalog(4096);
  const status = { ramGB: 64, disk: { free: 100 * GB } };
  const plan = target => ctx.setupModelOptions(items, status, { scope: "here" }, { target, available: 10 * GB });
  const { options, recommended } = plan(5 * GB);
  assert.equal(recommended.item.id, "llm-small");
  const medium = options.find(o => o.item.id === "llm-medium");
  assert.equal(medium.over, true);
  assert.equal(medium.reason, "");
  assert.match(options.find(o => o.item.id === "llm-xl").reason, /storage/);
  assert.equal(plan(GB).recommended, undefined);
});

test("Skip AI offers a fitting model and only adds it with explicit consent", async () => {
  const state = { catalog: bundledCatalog(4096), selection: new Set(), status: { ramGB: 16, disk: { free: 100 * GB } } };
  const location = { hash: "" }, link = { hash: "#/manage?setup=review", focus() {} };
  const saved = new Map();
  let answer, prompts = 0;
  const ui = vm.createContext({
    state, location, onScreen: () => () => true, $: () => link, esc: String, downloadSize: String,
    modal: () => { prompts++; return answer; },
    toggleItem: (id, checked) => checked ? state.selection.add(id) : state.selection.delete(id),
    profileLocal: { getItem: key => saved.get(key), setItem: (key, value) => saved.set(key, value), removeItem: key => saved.delete(key) },
  });
  vm.runInContext(fs.readFileSync("web/presets.js", "utf8"), ui);
  const event = { target: { closest: () => link }, preventDefault() {} };
  const skip = (target = 5 * GB) => ui.offerSetupModel(event, { scope: "here" }, { target });
  answer = false;
  await skip();
  assert.equal(location.hash, "");
  answer = "extra";
  state.selection.add("passage-models");
  ui.markSetupPresetPassages({ items: ["passage-models"] });
  await skip();
  assert.equal(location.hash, link.hash);
  assert.equal(state.selection.size, 0);
  answer = true;
  await skip();
  assert.deepEqual([...state.selection], ["llm-small"]);
  await skip(); // Already selected.
  state.selection.clear();
  location.hash = "";
  await skip(GB); // Nothing fits the target.
  assert.equal(location.hash, "");
  assert.equal(state.selection.size, 0);
  answer = "extra";
  state.selection.add("passage-models");
  ui.markSetupPresetPassages({ items: [] });
  await skip(GB);
  assert.equal(location.hash, link.hash);
  assert.deepEqual([...state.selection], ["passage-models"]);
  state.status.downloads = { pending: ["llm-small"] };
  await skip();
  assert.equal(prompts, 5);
});

test("AI setup uses catalog RAM thresholds and only offers answer models", () => {
  const { items } = bundledCatalog(4096);
  const status = { disk: { free: 100 * GB }, llm: { minMacOS: "13.3" } };
  for (const [ramGB, id] of [[4, undefined], [8, "llm-small"], [15, "llm-small"], [16, "llm-medium"],
    [32, "llm-qwen38-27b"], [47, "llm-qwen38-27b"], [48, "llm-qwen4-35b"]]) {
    const { options, recommended } = ctx.setupModelOptions(items, { ...status, ramGB }, { scope: "here" });
    assert.equal(recommended?.item.id, id);
    assert.ok(options.some(o => o.item.id === "llm-gemma-12b"));
    assert.ok(options.some(o => o.item.id === "llm-inkling-mini"));
    for (const { item, reason } of options) {
      assert.ok(item.model && !item.model.role);
      assert.equal(!reason, item.model.minRamGB <= ramGB);
    }
  }
  const unknown = ctx.setupModelOptions(items, status, { scope: "here" });
  assert.ok(unknown.options.every(o => o.reason));
  assert.equal(ctx.setupModelOptions(items, status, { scope: "here", hereGB: 16 }).recommended.item.id, "llm-medium");
  const smallDrive = { ...status, ramGB: 32, disk: { free: 5 * GB } };
  assert.equal(ctx.setupModelOptions(items, smallDrive, { scope: "here" }).recommended.item.id, "llm-small");
});

test("portable setup checks only the selected Macs and requires confirmed macOS and memory", () => {
  const { items } = bundledCatalog(4096);
  const status = { ramGB: 16, disk: { free: 100 * GB }, llm: { minMacOS: "14.0" } };
  const pick = (scope, otherGB, confirmedOS) =>
    ctx.setupModelOptions(items, status, { scope, otherGB, confirmedOS }).recommended?.item.id;
  assert.equal(pick("both", 8, "14.0"), "llm-small");
  assert.equal(pick("both", 64, "14.0"), "llm-medium");
  assert.equal(pick("both", 64, "13.3"), undefined);
  assert.equal(pick("other", 16), undefined);
  assert.equal(pick("other", null, "14.0"), undefined);
  status.llm.unsupported = "Requires newer macOS";
  assert.equal(pick("here"), undefined);
  assert.equal(pick("both", 64, "14.0"), undefined);
  assert.equal(pick("other", 64, "14.0"), "llm-qwen4-35b");
});

test("large assistant picks account for every shard, projector and drive file limit", () => {
  const cat = bundledCatalog(4096);
  const status = { ramGB: 48, disk: { free: 1e12 } };
  const pick = target => ctx.setupModelOptions(cat.items, status, { scope: "here" }, { target }).recommended.item.id;
  assert.equal(pick(37 * GB), "llm-qwen4-35b");
  assert.equal(pick(36 * GB), "llm-xl");
  assert.equal(pick(20 * GB), "llm-qwen38-27b");
  assert.ok(planFor(512, { cat, status }).items.includes("llm-qwen4-35b"));
  status.disk.maxFileSize = 22 * GB;
  assert.equal(pick(37 * GB), "llm-qwen38-27b");
  assert.ok(planFor(512, { cat, status }).items.includes("llm-qwen38-27b"));
});

test("changing Macs clears incompatible picks while preserving installed, queued and unrelated items", () => {
  const cat = bundledCatalog(4096);
  cat.items.find(i => i.id === "llm-large").installed = true;
  const state = {
    catalog: cat, status: { ramGB: 8, disk: { free: 50 * GB }, downloads: { pending: ["llm-medium"] } },
    selection: new Set(["llm-xl", "llm-large", "llm-medium", "llm-small", "passage-models", "qa-repair"]),
  };
  let saved = false;
  const ui = vm.createContext({ state, profileLocal: { getItem: () => null }, toast() {}, saveSelection() { saved = true; } });
  vm.runInContext(fs.readFileSync("web/presets.js", "utf8"), ui);
  ui.checkSetupModels();
  assert.ok(saved);
  assert.deepEqual(state.selection, new Set(["llm-large", "llm-medium", "llm-small", "passage-models", "qa-repair"]));
  assert.deepEqual(Array.from(ui.setupModelPicks(), i => i.id), ["llm-small"]);
});

test("setup recommendations reserve explicit model picks and respect Skip AI across place changes", () => {
  const cat = bundledCatalog(4096);
  const model = cat.items.find(i => i.id === "llm-large");
  const status = { ramGB: 8, disk: { free: 100 * GB } };
  const plan = (places, models) => ctx.recommendContent(cat, places, {}, status, 64 * GB, models);
  const assistants = plan => cat.items.filter(i => ctx.isAssistant(i) && plan.items.includes(i.id));
  assert.equal(assistants(plan([]))[0].id, "llm-small");
  for (const places of [[], [west]]) {
    assert.deepEqual(assistants(plan(places, [])), []);
    const withModel = plan(places, [model]);
    assert.deepEqual(assistants(withModel), [model]);
    const selected = cat.items.filter(i => withModel.items.includes(i.id));
    assert.equal(withModel.bytes, selected.reduce((n, i) => n + ctx.retainedBytes(i), 0));
    assert.ok(withModel.bytes + withModel.overheadBytes + withModel.indexBytes <= .9 * 64 * GB);
  }
});

test("Setup sets aside space for a compatible assistant and prioritizes Passage finder", () => {
  const cat = bundledCatalog(4096);
  const status = { ramGB: 48, disk: { free: 200 * GB, allocationBlockSize: 4096 }, llm: { minMacOS: "13.3" } };
  const plan = (gb, hardware, { mac = status, skip = false } = {}) =>
    ctx.recommendContent(cat, [west], {}, mac, gb * GB, [], { hardware, skipAI: skip });
  const roomy = plan(128, { scope: "here" });
  assert.equal(roomy.assistant.id, "llm-qwen4-35b");
  assert.ok(roomy.assistantBytes >= roomy.assistant.size);
  assert.ok(!roomy.items.includes(roomy.assistant.id));
  assert.ok(roomy.items.includes("passage-models"));
  assert.ok(roomy.used + roomy.bytes + roomy.indexBytes + roomy.overheadBytes + roomy.assistantBytes <= roomy.target - roomy.reserved);
  const portable = plan(128, { scope: "other", otherGB: 8, confirmedOS: "13.3" });
  assert.equal(portable.assistant.id, "llm-small");
  assert.ok(portable.items.includes("passage-models"));
  assert.equal(plan(32, { scope: "here" }).assistant.id, "llm-medium");
  for (const noAI of [
    plan(128, { scope: "here" }, { skip: true }),
    plan(128, { scope: "here" }, { mac: { ...status, ramGB: 4 } }),
    plan(128, { scope: "other", otherGB: 8 }),
  ]) {
    assert.equal(noAI.assistantBytes, 0);
    assert.ok(!noAI.items.includes("passage-models"));
  }
});

test("Review allocation reconciles with the download and disk space totals", () => {
  const app = fs.readFileSync("web/app.js", "utf8");
  const state = { status: { disk: {} }, catalog: { items: [{ id: "tools", required: true, size: 50 }] } };
  const ui = vm.createContext({ state, sharedMapBytes: ctx.sharedMapBytes, cachedMapSavings: ctx.cachedMapSavings,
    regionalWarning: ctx.regionalWarning, retainedBytes: ctx.retainedBytes });
  vm.runInContext(fs.readFileSync("web/presets.js", "utf8"), ui);
  vm.runInContext(app.slice(app.indexOf("function selectionSpace("), app.indexOf("function drawStorage(")), ui);
  const items = [
    { id: "books", size: 300, indexBytes: 40, overheadBytes: 8 },
    { id: "full-map", category: "maps", size: 150 },
    { id: "main-map", category: "maps", majorOf: "full-map", size: 150 },
    { id: "llm", kind: "model", model: {}, size: 400 },
    { id: "passage-models", kind: "model", model: { role: "passages" }, size: 100 },
  ];
  const files = [{ id: "routing", size: 60 }];
  const space = ui.selectionSpace(items, files, new Set());
  const allocation = ui.reviewAllocation(items, files, space);
  assert.deepEqual(Object.fromEntries(allocation), {
    Collections: 300, "Maps and routing": 360, "AI models and Passage finder": 500, "Required tools": 50,
    "Search index": 40, "Filesystem overhead": 8,
  });
  assert.equal(allocation.reduce((sum, [, bytes]) => sum + bytes, 0), space.stored);
  assert.equal(space.stored - space.needed, 150);
});

test("all seven targets fill 80–90% with useful, compatible, non-overlapping collections", () => {
  const targets = Array.from(vm.runInContext("presetTargets", ctx), n => n / GB);
  assert.deepEqual(targets, [16, 32, 64, 128, 256, 512, 1000]);
  const cat = bundledCatalog(131072);
  for (const gb of targets) {
    for (const ramGB of [8, 64]) {
      const status = { ramGB, disk: { free: 2e12, allocationBlockSize: 131072 } };
      const plan = planFor(gb, { cat, status });
      const selected = cat.items.filter(i => plan.items.includes(i.id));
      const fraction = (plan.bytes + plan.indexBytes + plan.overheadBytes) / (gb * GB);
      assert.equal(plan.overheadBytes, selected.reduce((n, i) => n + i.overheadBytes, 0));
      assert.ok(fraction >= .8 && fraction <= .9, `${gb} GB uses ${fraction * 100}%`);
      assert.ok(plan.bytes >= .8 * gb * GB);
      for (const id of ["docs-field-medicine", "water-treatment", "docs-homestead", "qa-repair", "docs-openstax", "papergames"]) {
        assert.ok(plan.items.includes(id), `${gb} GB missing ${id}`);
      }
      assert.ok(plan.items.includes(gb >= 256 ? "wikipedia-maxi" : gb >= 128 ? "wikipedia-nopic" : gb >= 64 ? "wikipedia-top1m" : "wikipedia-top"));
      if (gb >= 32) assert.ok(plan.street);
      if (gb >= 512) assert.ok(plan.items.includes("gutenberg-all"));
      if (gb === 1000) assert.ok(plan.items.includes("survivor-library"));
      for (const i of selected) {
        assert.ok(!i.model || i.model.minRamGB <= ramGB);
        assert.ok(!i.covers?.some(id => plan.items.includes(id)));
      }
    }
  }
});

test("recommendations use remaining space and account for installed and queued collections", () => {
  const kept = { ...catalog, items: catalog.items.map(i => i.id === "wikipedia-nopic" ? { ...i, installed: true } : i) };
  const plan = planFor(128, { cat: kept, status: {
    installedBytes: 100 * GB, downloads: { pending: ["docs-field-medicine"], promised: 1 * GB, available: 26 * GB },
    disk: { maxFileSize: 8 * GB },
  } });
  assert.equal(plan.used, 101 * GB);
  for (const id of ["wikipedia-nopic", "wikipedia-top1m", "wikipedia-top", "maps-usa", "docs-field-medicine"]) {
    assert.ok(!plan.items.includes(id), id);
  }
  assert.deepEqual(new Set(plan.items), new Set(["qa-repair", "ifixit"]));
  assert.equal(plan.bytes, 12 * GB);
  assert.equal(planFor(80, { status: { installedBytes: 100 * GB } }).bytes, 0);
});

const west = { name: "West", lat: 2, lon: 2, country: "US", priority: "primary" };
const east = { name: "East", lat: 2, lon: 12, country: "US", priority: "secondary" };
const coast = { name: "Coast", lat: 2, lon: 22, country: "US", priority: "occasional" };
const tiles = [
  { id: "west", layer: "rd5", bounds: [0, 0, 5, 5], size: 2 * GB },
  { id: "east", layer: "rd5", bounds: [0, 10, 5, 15], size: 2 * GB },
  { id: "coast", layer: "rd5", bounds: [0, 20, 5, 25], size: 2 * GB },
  { id: "far", layer: "roads", bounds: [3, 2, 3.1, 2.1], size: 4 * GB },
];
test("the observed space cap counts queued overhead once and respects Ark's reserves", () => {
  const status = {
    disk: { mediaType: "USB SSD", total: 62 * GB, free: 55 * GB, allocationBlockSize: 131072 },
    installedBytes: 2 * GB,
    downloads: { promised: GB, overheadReserve: 12345, availableForContent: 53 * GB - 12345 },
  };
  const plan = planFor(64, { cat: bundledCatalog(131072), status });
  assert.equal(plan.used, 3 * GB + 12345);
  assert.equal(plan.target, 56 * GB);
  const occupied = plan.used + plan.bytes + plan.indexBytes + plan.overheadBytes;
  assert.ok(occupied <= .9 * plan.target);
  assert.ok(plan.download + plan.indexBytes + plan.overheadBytes <= status.downloads.availableForContent);
  assert.ok(plan.download > plan.bytes);
});

test("allocation units change what fits, while download sizes stay unchanged", () => {
  const cat = { items: [
    { id: "tools", required: true, size: 4097 },
    { id: "docs-field-medicine", size: 1000000000, indexBytes: 4097 },
  ] };
  const onDrive = allocationBlockSize => planFor(16, { cat, status: {
    disk: { allocationBlockSize }, downloads: { availableForContent: 1111200000 },
  } });
  assert.equal(onDrive().overheadBytes, 0);
  assert.equal(onDrive(4096).bytes, 1000004097);
  assert.equal(onDrive(4096).overheadBytes, 4095 * 2 + 1536);
  assert.equal(onDrive(131072).bytes, 0);
  assert.equal(onDrive(131072).overheadBytes, 0);
  const tile = { ...tiles[0], size: 131073 };
  const plan = planFor(16, { cat: { items: [] }, places: [west, west], coverage: { tiles: [tile] },
    status: { disk: { free: 16 * GB, allocationBlockSize: 131072 } } });
  assert.equal(plan.tileBytes, tile.size);
  assert.equal(plan.overheadBytes, 131071);
});

test("place priority affects radius, shared tiles count once, and older places keep primary coverage", () => {
  const legacy = { ...west, name: "Nearby", lat: 2.1, priority: undefined };
  const coverage = { tiles, active: [tiles[0]] };
  const plan = planFor(240, { places: [east, coast, west, legacy], coverage });
  assert.deepEqual(Array.from(plan.zones, z => [z.name, z.km]), [
    ["West", 150], ["Nearby", 150], ["East", 50], ["Coast", 25],
  ]);
  assert.equal(plan.files.length, 4);
  assert.equal(plan.tileBytes, 8 * GB);
  assert.equal(plan.used, 2 * GB);
  const draft = ctx.presetCoverage(plan);
  const { rows } = ctx.coverageChoices(draft.zones, tiles, draft.plan);
  assert.deepEqual(new Set(Object.entries(rows).flatMap(([k, row]) => row[draft.plan.scopes[k]] || [])), new Set(plan.files));
  ctx.saveCoverageDraft(draft);
  ctx.state.coverageData = coverage;
  assert.equal(ctx.selectedCoverage().files.length, 3);
  ctx.saveCoverageDraft({ zones: [] });
  assert.equal(ctx.selectedCoverage().files.length, 0);
});

test("tight budgets serve primary places first while broad street maps require enough space", () => {
  const limited = planFor(12, { places: [east, west], coverage: { tiles } });
  assert.deepEqual(Array.from(limited.files, t => t.id), ["west"]);
  const france = { ...east, country: "France" };
  const pocket = planFor(56, { places: [west, france] });
  assert.equal(pocket.street.id, "maps-usa");
  const standard = planFor(240, { places: [west, france] });
  assert.equal(standard.street.id, "maps-world");
  assert.ok(!standard.items.includes("maps-usa"));
});

test("setup recommendations leave a tenth for individual picks after counting existing content", () => {
  const status = { installedBytes: 2 * GB, downloads: { promised: 1 * GB, available: 1e12 } };
  const coverage = { tiles, active: [tiles[0]] };
  const plan = planFor(56, { places: [west, east], coverage, status });
  assert.equal(plan.used, 5 * GB);
  assert.equal(plan.reserved, 5.6 * GB);
  assert.ok(plan.used + plan.bytes <= plan.target - plan.reserved);
  const smallerDrive = planFor(56, { status: { disk: { free: 30.256 * GB } } });
  assert.equal(smallerDrive.target, 30 * GB);
  assert.equal(smallerDrive.reserved, 3 * GB);
  assert.ok(smallerDrive.bytes <= 27 * GB);
  assert.equal(planFor(56, { status: { installedBytes: 51 * GB } }).bytes, 0);
});

test("setup budgets for each selected index as well as completed and pending indexes", () => {
  const indexed = { ...catalog, items: catalog.items.map(i =>
    i.id === "wikipedia-top1m" ? { ...i, size: 37 * GB, indexBytes: 6 * GB } : i) };
  const status = { installedBytes: 1 * GB, downloads: {
    promised: 2 * GB, indexBytes: 1 * GB, indexReserve: 1 * GB, availableForContent: 100 * GB,
  } };
  const plan = planFor(56, { cat: indexed, status });
  assert.equal(plan.used, 5 * GB);
  assert.ok(!plan.items.includes("wikipedia-top1m"));
  const larger = planFor(92, { cat: indexed, status });
  assert.ok(larger.items.includes("wikipedia-top1m"));
  assert.equal(larger.indexBytes, 6 * GB);
  assert.ok(larger.used + larger.bytes + larger.indexBytes <= larger.target - larger.reserved);
});

test("edition grids align sizes by format and keep every catalog choice", () => {
  const app = fs.readFileSync("web/app.js", "utf8");
  const layout = vm.runInNewContext(app.slice(app.indexOf("function editionLayout("), app.indexOf("function editionRow(")) + "\neditionLayout");
  const items = JSON.parse(fs.readFileSync("catalog/catalog.json", "utf8")).items;
  for (const full of items.filter(i => i.edition && i.group === i.id)) {
    const options = items.filter(i => i.group === full.id && i !== full).concat(full);
    const { rows, columns } = layout(options);
    assert.deepEqual(new Set(rows.flatMap(([, choices]) => choices)), new Set(options));
    if (full.id === "wikipedia-maxi") {
      assert.deepEqual([...columns], ["Intros only", "Text only", "With images"]);
      assert.deepEqual(Array.from(rows, ([scope]) => scope), ["Best 50k", "Top 1M", "All"]);
      assert.equal(rows[1][1][2].id, "wikipedia-top1m-maxi");
    }
  }
  const books = ["Small minus illustrations", "Small", "Full minus illustrations", "Full"]
    .map(edition => ({ group: "gutenberg-all", edition }));
  const { rows } = layout(books);
  assert.deepEqual(Array.from(rows, ([size]) => size), ["Small", "Full"]);
  assert.equal(rows[1][1][0], books[2]);
  assert.equal(rows[1][1][1], books[3]);
});

test("download labels distinguish units and keep map controls readable aloud", () => {
  const app = fs.readFileSync("web/app.js", "utf8");
  const ui = vm.createContext({});
  vm.runInContext(app.slice(app.indexOf("function ic("), app.indexOf("function fmtDuration(")), ui);
  vm.runInContext(fs.readFileSync("web/geography.js", "utf8"), ui);
  const { button } = ui.geographicTable(false);
  for (const [bytes, unit] of [[2000, "KB"], [23e6, "MB"], [12e9, "GB"], [1e12, "TB"]]) {
    const html = button("map", "Map", bytes, false);
    assert.ok(html.includes(`class="size-unit ${unit}">${unit}</span>`));
    assert.ok(html.includes(`aria-label="Map, ${ui.fmtBytes(bytes)}"`));
  }
  assert.match(button("map", "Map", "Installed", false), />Installed<\/button>/);
});

test("Computing groups both OpenStreetMap Wiki editions outside Maps", () => {
  const ui = vm.createContext({
    usesMiles: false,
    state: { catalog: bundledCatalog(131072) },
    selectionInfo: () => ({ pending: new Set(), toInstall: [] }),
    manageChosen: () => new Set(), includedBy: () => null,
    ic: () => "", esc: String, fmtBytes: String, downloadSize: String,
  });
  vm.runInContext(fs.readFileSync("web/geography.js", "utf8"), ui);
  const packs = ui.geographicPacks(false, true);
  assert.doesNotMatch(packs, /osm-wiki|OpenStreetMap Wiki/);
  assert.match(packs, /Major streets/);
  for (const id of ["osm-wiki", "osm-wiki-maxi"]) {
    const item = ui.state.catalog.items.find(i => i.id === id);
    assert.equal(item.category, "computing");
    assert.equal(item.group, "osm-wiki-maxi");
    assert.ok(item.edition);
  }
});

test("Maps setup starts with broad choices and reveals local sizes on request", () => {
  const ui = vm.createContext({
    usesMiles: false,
    state: { catalog: bundledCatalog(131072) },
    selectionInfo: () => ({ pending: new Set() }),
    manageChosen: () => new Set(["maps-usa"]), includedBy: () => null,
    ic: () => "", esc: String, fmtBytes: String, downloadSize: String,
  });
  vm.runInContext(fs.readFileSync("web/geography.js", "utf8"), ui);
  const packs = ui.geographicPacks(false, true);
  for (const id of ["maps-world", "maps-north-america", "maps-usa"]) assert.ok(packs.includes(`data-geo="${id}"`));
  assert.match(packs, /data-geo="maps-usa"[^>]*aria-pressed="true"/);
  assert.equal(packs.match(/data-action="regions"/g).length, 1);
  assert.match(packs, /class="geo-with-regions"><table>.*<\/table>\s*<div class="geo-region-action">.*data-action="regions" aria-controls="setup-regions"/s);
  assert.doesNotMatch(packs, /<th scope="col">My regions/);
  assert.match(packs, /class="geo-radii" hidden><tr><td colspan="4"/);
  assert.doesNotMatch(packs, /data-regional|data-group="regional"|Draw a circle/);
  const custom = ui.geographicPacks(false, true, [], null, false, true);
  assert.match(custom, /<th scope="col">My regions/);
  assert.match(custom, /class="geo-radii" hidden><tr><td colspan="5"/);
  assert.match(custom, /data-geo="maps-usa" data-regional/);
  assert.match(custom, /data-group="regional"/);
  assert.match(custom, /id="large" min="10" max="3000"/);
  ui.usesMiles = true;
  assert.match(ui.geographicPacks(false, true), /id="large" min="6" max="1864"/);
  assert.doesNotMatch(custom, /data-action="regions"/);
});

test("PaperGames has its own Games category and is included in every preset", () => {
  const cat = bundledCatalog(131072);
  assert.equal(cat.categories.find(c => c.id === "games").title, "Games");
  assert.equal(cat.items.find(i => i.id === "papergames").category, "games");
  for (const preset of cat.presets) assert.ok(preset.items.includes("papergames"), preset.id);
});

test("Maps and Review both count updates to installed tiles", () => {
  const coverage = { tiles: [tiles[0]], active: [{ ...tiles[0], version: "old" }] };
  const plan = planFor(32, { coverage, places: [west] });
  assert.equal(plan.tileBytes, tiles[0].size);
  ctx.state.coverageData = coverage;
  ctx.saveCoverageDraft(ctx.presetCoverage(plan));
  assert.equal(ctx.selectedCoverage().files.length, 1);
  ctx.saveCoverageDraft(null);
});

test("the coverage picker shows only available layers and prices the selected region", () => {
  const files = [
    { layer: "rd5", bounds: [0, 0, 5, 5], size: 48 },
    { layer: "roads", bounds: [3, 3, 3.1, 3.1], size: 12 },
  ];
  const region = { type: "circle", points: [[2, 2]], km: ctx.coverageKm(15), layers: ["rd5"] };
  const plan = { large: 500, small: 25, scopes: { rd5: "custom" } };
  ctx.fmtBytes = n => n + " bytes";
  ctx.downloadSize = ctx.fmtBytes;
  const render = (tiles, changed = () => true) => ctx.geographicTiles(ctx.coverageChoices([region], tiles, plan), plan, changed, false);
  const broad = ctx.geographicTiles(ctx.coverageChoices([], files, plan), plan, () => true, false, false);
  assert.match(broad, /data-route="rd5" value="world"/);
  for (const row of broad.split("</tr>").filter(Boolean)) assert.equal(row.match(/<td/g).length, 3);
  assert.doesNotMatch(broad, /value="custom"|data-scope=/);
  const html = render(files.slice(0, 1));
  assert.match(html, /<tr><th scope="row">Walking, cycling & trails/);
  assert.equal(html.match(/data-route="rd5"/g).length, 4);
  assert.match(html, /data-route="rd5" value="custom"[^>]*aria-pressed="true"[^>]*>48 bytes/);
  assert.match(html, /data-route="rd5" value="usa"[^>]*disabled/);
  assert.match(html, /data-scope="rd5"/);
  assert.match(html, /value="custom" selected[^>]*>As drawn/);
  assert.match(render(files, () => false), /value="custom"[^>]*>Installed/);
  plan.scopes.rd5 = "world";
  const world = render(files);
  assert.match(world, /value="world"[^>]*aria-pressed="true"[^>]*>48 bytes/);
  assert.doesNotMatch(world, /data-scope="rd5"/);
  plan.scopes.rd5 = "large";
  assert.match(render(files), /value="custom"[^>]*Large radius[^>]*aria-pressed="true"/);
  assert.doesNotMatch(html, /OSM roads|Addresses|No local packs/);
  assert.match(render(files), /data-route="roads"/);
  assert.match(render([{ ...files[1], layer: "places" }]), /data-route="places"/);
});

test("coverage controls convert at the boundary of saved kilometer plans", t => {
  t.after(() => { ctx.usesMiles = false; });
  assert.equal(ctx.coverageLabel(25), "25 km");
  assert.equal(ctx.coverageKm(100), 100);
  assert.equal(ctx.circleRadius([0, 0], [1, 0]), 111.2);
  assert.equal(ctx.defaultRadiusKm(), 25);
  ctx.usesMiles = true;
  assert.equal(ctx.coverageLabel(25), "15.5 mi");
  assert.equal(ctx.coverageLabel(ctx.defaultRadiusKm()), "15 mi");
  assert.equal(ctx.coverageValue(25), 15.5);
  assert.equal(ctx.coverageValue(ctx.coverageKm(15)), 15);
  assert.equal(ctx.coverageKm(100), 160.9344);
  assert.equal(ctx.coverageValue(ctx.circleRadius([0, 0], [1, 0])), 69.1);
  assert.equal(ctx.circleRadius([0, 0], [0, 0]), 1);
  assert.equal(ctx.circleRadius([0, 0], [0, 90]), 3000);
});

test("regional requests keep full collections separate and omit planner details", () => {
  const ids = ["maps-usa", "places-lands", "osm-wiki"];
  const zone = { type: "circle", points: [[40, -105]], km: 10 };
  const draft = {
    regional: ["maps-usa", "places-lands", "terrain-us"],
    zones: [{ ...zone, name: "Home", layers: ["rd5"] }, { type: "corridor", points: [] }],
  };
  const request = ctx.collectionRequest(ids, draft);
  assert.deepEqual(JSON.parse(JSON.stringify(request)), { ids, regional: ids.slice(0, 2), zones: [zone] });
  assert.deepEqual(Object.keys(ctx.collectionRequest(["osm-wiki"], draft)), ["ids"]);
  draft.zones[0].exclude = true;
  assert.throws(() => ctx.collectionRequest(ids, draft), /Draw a circle or polygon/);
});

test("major streets and regional street maps share one download and keep both choices", () => {
  const map = { id: "maps-usa", category: "maps", title: "United States map", size: 16.6e9 };
  const major = { ...map, id: "major-maps-usa", majorOf: map.id };
  const items = [map, major], ids = items.map(i => i.id);
  const selection = { pending: new Set(), toInstall: ids, download: map.size };
  const ui = vm.createContext({
    usesMiles: false,
    state: { catalog: { items } }, ic: () => "", esc: String, fmtBytes: String, downloadSize: String,
    selectionInfo: () => selection, manageChosen: () => new Set(ids), includedBy: () => null,
  });
  vm.runInContext(fs.readFileSync("web/geography.js", "utf8"), ui);
  const projection = { map, area: 1, bytes: () => 180e6 };
  const render = () => ui.geographicPacks(false, false, [map.id], projection);
  const html = render();
  const rows = html.split("</tr>").filter(row => row.includes('aria-pressed="true"'));
  assert.equal(rows.length, 2);
  assert.match(rows[0], /Street maps/);
  assert.match(rows[1], /Major streets/);
  assert.match(html, /data-geo="major-maps-usa" data-major [^>]*aria-pressed="true"[^>]*>≈ 1732000000/);
  assert.match(html, /data-geo="maps-usa" data-regional [^>]*aria-pressed="true"[^>]*>≈ 180000000/);
  const order = ui.geographicOrder(items, selection, [], true, true);
  assert.equal(order.bytes, map.size);
  assert.equal(order.readyBytes, map.size);
  assert.equal(order.other, 0);
  const zones = [{ type: "circle", points: [[40, -105]], km: 10 }];
  const draft = { regional: [map.id], zones };
  assert.deepEqual(JSON.parse(JSON.stringify(ui.collectionRequest(ids, draft))), { ids, ...draft });
  major.installed = true;
  assert.match(render(), /data-major .*disabled>Installed/);
  assert.match(render(), /data-geo="maps-usa" data-regional [^>]*aria-pressed="true"/);
});

test("setup counts the retained map sizes toward the target and checks space for the source", () => {
  const map = { id: "maps-usa", category: "maps", size: 16.6 * GB, indexBytes: 200e6 };
  const major = { ...map, id: "major-maps-usa", majorOf: map.id, indexBytes: 100e6 };
  const items = [map, major];
  const zones = [{ type: "circle", points: [[40, -105]], km: 100 }];
  const bar = { classList: { contains: () => true } };
  const ui = vm.createContext({
    state: {
      catalog: { items, bundledRuntime: true }, selection: new Set([major.id]),
      status: { disk: { free: 100 * GB }, downloads: { availableForContent: 100 * GB } },
    },
    $: selector => selector === "#actionbar" ? bar : null, onScreen: () => () => true,
    document: { addEventListener() {} },
    profileSession: { getItem: () => String(16 * GB) },
  });
  for (const file of ["maptools", "geography", "presets"]) {
    vm.runInContext(fs.readFileSync(`web/${file}.js`, "utf8"), ui);
  }
  const app = fs.readFileSync("web/app.js", "utf8");
  for (const [start, end] of [["function ic(", "function fmtDuration("],
    ["function itemsById(", "// The item that already provides"], ["function selectionSpace(", "async function drawJobs("]]) {
    vm.runInContext(app.slice(app.indexOf(start), app.indexOf(end)), ui);
  }
  ui.drawStorage();
  assert.match(bar.innerHTML, /14\.2 GB left to use/);
  assert.match(bar.innerHTML, /1\.8 GB planned \/ 16 GB target/);
  assert.match(bar.innerHTML, /setup-capacity-fill" style="width:11\.45%"/);

  ui.state.selection.add(map.id);
  ui.state.geographicDraft = JSON.stringify({ regional: [map.id], zones });
  const kept = ui.retainedBytes(major) + ui.regionalProjection(zones, items).bytes(map) + 300e6;
  ui.drawStorage();
  assert.ok(bar.innerHTML.includes(`${ui.fmtBytes(kept)} planned / 16 GB target`));
  assert.ok(bar.innerHTML.includes(`${ui.fmtBytes(16 * GB - kept)} left to use`));

  ui.state.status.downloads.availableForContent = 15 * GB;
  ui.drawStorage();
  assert.match(bar.innerHTML, /1\.9 GB more than fits on this drive/);
  assert.doesNotMatch(bar.innerHTML, /setup-capacity-over/);

  ui.state.status.downloads.availableForContent = 100 * GB;
  ui.state.geographicDraft = null;
  ui.state.selection = new Set([map.id]);
  ui.drawStorage();
  assert.match(bar.innerHTML, /800 MB over your target/);
  assert.match(bar.innerHTML, /16\.8 GB planned \/ 16 GB target/);
  assert.match(bar.innerHTML, /setup-capacity-over/);

  major.installed = map.cachedDetail = true;
  ui.state.geographicDraft = JSON.stringify({ regional: [map.id], zones });
  const cached = ui.selectionSpace([map], [], new Set(), { regional: [map.id], zones });
  assert.ok(cached.needed < GB && cached.needed >= cached.stored);
  const order = ui.geographicOrder(items, ui.selectionInfo(), [], false, true, [map.id], ui.regionalProjection(zones, items));
  assert.deepEqual([...order.ids], [map.id]);
  assert.ok(order.bytes < GB && order.readyBytes === order.bytes);
  assert.equal(ui.selectionSpace([map], [], new Set()).download, map.size);
  ui.state.geographicDraft = null;
  ui.state.selection.clear();
  ui.state.status.installedBytes = 12 * GB;
  ui.state.status.downloads.promised = 4 * GB;
  ui.drawStorage();
  assert.match(bar.innerHTML, /Storage target reached/);
  assert.match(bar.innerHTML, /setup-capacity-fill" style="width:100%"/);
  assert.doesNotMatch(bar.innerHTML, /setup-capacity-over/);

  ui.state.status.installedBytes = 0;
  ui.state.status.downloads.promised = 0;
  ui.state.status.downloads.availableForContent = 10 * GB;
  ui.drawStorage();
  assert.match(bar.innerHTML, /0 MB planned \/ 10\.0 GB drive limit/);
  assert.match(bar.innerHTML, /setup-capacity-fill" style="width:0%"/);

  ui.state.status.disk.readOnly = true;
  ui.drawStorage();
  assert.match(bar.innerHTML, /setup-drive-error">This drive is read-only/);
  assert.match(bar.innerHTML, /setup-capacity-fill" style="width:0%"/);
});

test("saved major street plans get the independent map ID", () => {
  const draft = { majorStreets: "maps-usa", regional: ["maps-usa"], packs: ["maps-usa","terrain-us"] };
  ctx.upgradeMapDraft(draft);
  assert.deepEqual(draft, { regional: ["major-maps-usa"], packs: ["major-maps-usa","terrain-us"] });
});

test("US place lists start collapsed and can be selected together with either scope", () => {
  const catalog = bundledCatalog(131072);
  const places = catalog.items.filter(i => i.category === "maps" && i.kind === "places").map(i => i.id);
  const ui = vm.createContext({
    usesMiles: false,
    state: { catalog }, ic: () => "", esc: String, fmtBytes: String, downloadSize: String,
    selectionInfo: () => ({ pending: new Set(), toInstall: places }),
    manageChosen: () => new Set(places), includedBy: () => null,
  });
  vm.runInContext(fs.readFileSync("web/geography.js", "utf8"), ui);
  const full = ui.geographicPacks(false, false);
  assert.match(full, /id="geo-lists" hidden/);
  assert.match(full, /data-group="us" [^>]*aria-pressed="true"/);
  assert.match(full, /data-group="regional" [^>]*aria-pressed="false"\s+disabled/);
  const projection = ctx.regionalProjection([{ type: "circle", points: [[40, -105]], km: 100 }], catalog.items);
  const trimmed = ui.geographicPacks(false, false, places, projection, true);
  assert.doesNotMatch(trimmed, /Source size|data-map-source|Trim all/);
  const group = trimmed.split("<tr>").find(row => row.includes('data-action="places"')).split("</tr>")[0];
  assert.doesNotMatch(group, /colspan/);
  assert.equal(group.match(/<td/g).length, 4);
  assert.match(trimmed, /data-group="regional"[^>]*>≈ [0-9]+<\/button>/);
  assert.match(trimmed, /data-geo="maps-usa" data-regional [^>]*>≈ [0-9]+<\/button><small>US · [0-9]+ download/);
  assert.match(trimmed, /aria-expanded="true"/);
  assert.match(trimmed, /data-group="regional" [^>]*aria-pressed="true"/);
  assert.match(trimmed, /data-geo="places-lands" data-regional [^>]*aria-pressed="true"/);
});

test("regional projections count overlapping, excluded and distant areas once", () => {
  const project = (...zones) => ctx.regionalProjection(zones, catalog.items);
  const circle = { type: "circle", points: [[40, -105]], km: 100 };
  const square = { type: "polygon", points: [[35, -101], [36, -101], [36, -100], [35, -100]] };
  const one = project(circle);
  assert.ok(Math.abs(one.area / (Math.PI * 100 ** 2) - 1) < 0.01);
  assert.equal(one.map.id, "maps-usa");
  assert.equal(project(circle, circle).area, one.area);
  assert.equal(project(circle, { ...circle, exclude: true }).area, 0);
  assert.equal(project(circle, { ...square, exclude: true }).area, one.area);
  assert.ok(Math.abs(project(circle, { ...circle, km: 50, exclude: true }).area / one.area - .75) < .01);
  assert.ok(Math.abs(project(circle, square).area - one.area - 10090) < 50);
  assert.ok(one.bytes(one.map) > 80e6 && one.bytes(one.map) < one.map.size);
  assert.equal(one.bytes({ id: "terrain-us", kind: "terrain", size: 9.8e6 }), Math.round(one.us));
  assert.equal(project({ ...circle, type: "corridor" }), null);
});

test("regional streets automatically use the smallest suitable available map", () => {
  const circle = (lat, lon, km = 10) => ({ type: "circle", points: [[lat, lon]], km });
  const project = (...zones) => ctx.regionalProjection(zones, catalog.items);
  const denver = circle(39.74, -104.99), toronto = circle(43.65, -79.38), paris = circle(48.85, 2.35);
  assert.equal(project(circle(61.2, -149.9), circle(21.3, -157.8)).map.id, "maps-usa");
  assert.equal(project(denver, toronto).map.id, "maps-north-america");
  assert.equal(project(circle(48.9, -110, 40)).map.id, "maps-north-america");
  assert.equal(project(denver, { ...paris, exclude: true }).map.id, "maps-usa");
  assert.equal(project(denver, paris).map.id, "maps-world");
  assert.equal(project(paris).us, 0);
  assert.equal(project(circle(39.74, -104.99, ctx.coverageKm(1200))).map.id, "maps-north-america");
  assert.ok(project(circle(18.4, -66.1)).us > 0);
  assert.match(ctx.regionalWarning([{ kind: "terrain" }], project(paris)), /US region/);
  assert.equal(ctx.regionalProjection([denver], catalog.items.filter(i => i.id !== "maps-usa")).map.id, "maps-north-america");
  assert.ok(project(denver, paris).bytes(catalog.items[3]) >= project(denver).bytes(catalog.items[1]));
});

test("review removes only explicitly unchecked installed items and tiles", () => {
  const state = {
    catalog: { items: [item("kept", 1, { installed: true }), item("book", 3, { installed: true, installedSize: GB }),
      item("tool", 1, { installed: true, required: true }), item("new", 1)] },
    coverageData: { active: [item("tile", 1)] },
    status: { installedBytes: 3 * GB, downloads: { availableForContent: GB } },
    selection: new Set(["book", "kept"]), setupEdit: { removed: new Set(["tool", "new"]), tiles: new Set(["tile"]) },
  };
  const ui = vm.createContext({ state, saveSelection() {} });
  vm.runInContext(fs.readFileSync("web/presets.js", "utf8"), ui);
  const app = fs.readFileSync("web/app.js", "utf8");
  vm.runInContext(app.slice(app.indexOf("function itemsById("), app.indexOf("function welcome(")), ui);
  ui.toggleItem("book", false);
  assert.deepEqual(Array.from(ui.setupRemovals(state.setupEdit), i => i.id), ["book", "tile"]);
  assert.equal(ui.setupTargetSpace(16 * GB).available, 3 * GB);
  assert.equal(ui.setupTargetSpace(16 * GB).used, 2 * GB);
  ui.toggleItem("book", true);
  assert.deepEqual(Array.from(ui.setupRemovals(state.setupEdit), i => i.id), ["tile"]);
});

test("64 GB prefers Gemma 26B only above 24 GB on every selected Mac and when it fits", () => {
  const cat = bundledCatalog(131072);
  const medium = "llm-gemma-12b", large = "llm-large";
  const hardware = { scope: "here" };
  const status = { ramGB: 64, disk: { free: 200 * GB, allocationBlockSize: 131072 }, llm: { minMacOS: "13.3" } };
  const budget = 64 * GB;
  for (const [ramGB, id] of [[16, medium], [24, medium], [25, large], [32, large], [64, large]]) {
    const mac = { ...status, ramGB };
    const plan = ctx.recommendContent(cat, [], {}, mac, budget, [], { hardware });
    assert.equal(plan.assistant.id, id);
    const stored = plan.bytes + plan.indexBytes + plan.overheadBytes;
    assert.ok(stored + plan.assistantBytes <= .9 * budget);
    for (const key of ["major-maps-north-america", "passage-models", "wikipedia-top1m", "docs-openstax", "qa-repair"]) {
      assert.ok(plan.items.includes(key), key);
    }
    const room = { budget, target: budget - stored };
    assert.equal(ctx.setupModelOptions(cat.items, mac, hardware, room).recommended.item.id, id);
    assert.deepEqual([...planFor(64, { cat, status: mac }).items].filter(key => key.startsWith("llm-")), [id]);
  }
  const portable = { scope: "both", otherGB: 16, confirmedOS: "13.3" };
  assert.equal(ctx.recommendContent(cat, [], {}, status, budget, [], { hardware: portable }).assistant.id, medium);
  const pick = (mac, target) => ctx.setupModelOptions(cat.items, mac, hardware, { budget, target }).recommended.item.id;
  assert.equal(pick(status, 17 * GB), medium);
  assert.equal(pick({ ...status, downloads: { pending: [medium] } }, budget), medium);
  assert.equal(pick({ ...status, disk: { free: 60 * GB, maxFileSize: 10 * GB } }, budget), medium);
  const usb = ctx.recommendContent(cat, [], {}, { ...status, disk: { free: 60 * GB } }, budget, [], { hardware });
  assert.equal(usb.assistant.id, large);
  assert.ok(usb.items.includes("major-maps-north-america"));
  assert.ok(usb.download + usb.indexBytes + usb.assistantBytes + usb.overheadBytes +
    usb.retained.get("major-maps-north-america") <= 60 * GB - 256e6);
});

test("64 GB on a 16 GB Mac pairs Gemma 12B with broad reference coverage and major streets", () => {
  const cat = bundledCatalog(131072);
  const major = "major-maps-north-america", detail = "maps-north-america";
  const status = { ramGB: 16, disk: { free: 200 * GB, allocationBlockSize: 131072 } };
  const hardware = { scope: "here" };
  const gemma = "llm-gemma-12b";
  const plan = ctx.recommendContent(cat, [], {}, status, 64 * GB, [], { hardware });
  assert.equal(plan.assistant.id, gemma);
  assert.ok(!plan.items.includes(gemma));
  assert.equal(ctx.setupModelOptions(cat.items, status, hardware, { budget: 64 * GB, target: 37 * GB }).recommended.item.id, gemma);
  for (const id of [major, "passage-models", "wikipedia-top1m", "wikimed-maxi", "docs-openstax", "qa-repair", "ifixit", "qa-home", "terrain-us"]) {
    assert.ok(plan.items.includes(id), id);
  }
  assert.ok(!plan.items.some(id => id.startsWith("maps-")));
  const total = p => p.bytes + p.overheadBytes + p.indexBytes + p.assistantBytes;
  assert.ok(total(plan) <= 57.6 * GB && total(plan) > 54 * GB);
  assert.ok(planFor(64, { cat, status }).items.includes(gemma));
  const smaller = ctx.recommendContent(cat, [], {}, { ...status, ramGB: 8 }, 64 * GB, [], { hardware });
  assert.equal(smaller.assistant.id, "llm-small");
  const place = { name: "Denver", country: "US", lat: 39.74, lon: -104.99 };
  const local = ctx.recommendContent(cat, [place], {}, status, 64 * GB, [], { hardware });
  assert.deepEqual([...local.regional], [detail]);
  assert.ok(local.items.includes(major) && local.items.includes(detail));
  assert.ok(total(local) <= 57.6 * GB);
  assert.ok(local.retained.get(detail) < GB);
  const items = cat.items.filter(i => local.items.includes(i.id));
  assert.equal(local.download, items.reduce((n, i) => n + i.size, 0) - ctx.sharedMapBytes(items));
  const request = ctx.collectionRequest(local.items, ctx.presetCoverage(local));
  assert.deepEqual([...request.regional], [detail]);
  assert.equal(request.zones.length, 1);
  assert.equal(request.zones[0].km, 25);
  const cachedItems = cat.items.map(i => ({ ...i, cachedDetail: i.id === detail }));
  assert.equal(ctx.regionalProjection(local.zones, cachedItems).map.id, detail);
  const expensive = { id: "denver", layer: "rd5", size: 12 * GB, bounds: [39, -105, 40, -104] };
  const streetsOnly = ctx.recommendContent(cat, [place], { tiles: [expensive] }, status, 64 * GB, [], { hardware });
  assert.deepEqual([...streetsOnly.regional], [detail]);
  assert.equal(streetsOnly.files.length, 0);
  assert.equal(ctx.coverageTiles(streetsOnly.zones, [expensive]).length, 0);
  const tight = ctx.recommendContent(cat, [place], {}, { ...status, disk: {free: 62 * GB} }, 64 * GB, [], { hardware });
  assert.equal(tight.assistant.id, gemma);
  assert.ok(tight.items.includes(major) && tight.items.includes(detail));
  assert.ok(tight.download + tight.indexBytes + tight.overheadBytes + tight.assistantBytes +
    tight.retained.get(major) + tight.retained.get(detail) <= 62 * GB - 256e6);
  for (const id of ["wikimed-maxi", "docs-openstax", "qa-repair"]) assert.ok(tight.items.includes(id));
});

test("Maps offers location entry or an explicit skip only without detailed streets", async () => {
  const chosen = new Set(["major-maps-north-america"]);
  const status = { downloads: { pending: [] } };
  const location = { hash: "" };
  let opened = 0, prompts = 0, answer = true;
  const ui = vm.createContext({
    state: { catalog: bundledCatalog(4096), status }, location, manageChosen: () => chosen,
    onScreen: () => () => true, modal() { prompts++; return answer; },
    $: () => ({ focus() {}, click() { opened++; } }),
  });
  vm.runInContext(fs.readFileSync("web/presets.js", "utf8"), ui);
  const next = async (step = "individual") => {
    let prevented = false;
    await ui.offerStreetDetail({ target: { closest: () => ({ hash: "#/manage?setup=" + step }) },
      preventDefault() { prevented = true; } });
    return prevented;
  };
  assert.equal(await next("preset"), false);
  assert.equal(await next(), true);
  assert.equal(opened, 1);
  assert.equal(location.hash, "");
  answer = "extra";
  assert.equal(await next("review"), true);
  assert.equal(location.hash, "#/manage?setup=review");
  chosen.add("maps-usa");
  assert.equal(await next(), false);
  chosen.delete("maps-usa");
  status.downloads.pending.push("maps-world");
  assert.equal(await next(), false);
  assert.equal(prompts, 2);
});

test("overview map ranks nearby towns before the suggestion cutoff and keeps worldwide searches neutral", async () => {
  const calls = [];
  const map = vm.createContext({ document: { addEventListener() {} }, URLSearchParams,
    api: ctx.api, requestJSON: async path => { calls.push(new URL(path, "http://localhost").searchParams); return { pins: [] }; } });
  for (const file of ["maptools", "coverage", "presets"])
    vm.runInContext(fs.readFileSync("web/" + file + ".js", "utf8"), map);
  const query = (center, zoom) => map.localLocations("Springfield", center, "", {}, true, true, zoom, 120);
  const west = [44.05, -123.02], east = [42.1, -72.59];
  assert.equal((await query(west, 12))[0].title, "Springfield, OR");
  assert.equal((await query(east, 12))[0].title, "Springfield, MA");
  assert.equal(calls[0].get("zoom"), "12");
  assert.equal(calls[0].get("limit"), "120");
  const world = await query(west, 2);
  assert.ok(world.length > 12);
  assert.deepEqual(world, await query(east, 2));
});
