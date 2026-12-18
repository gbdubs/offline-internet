const assert = require("node:assert/strict");
const fs = require("node:fs");
const test = require("node:test");
const vm = require("node:vm");

const ctx = vm.createContext({
  document: { addEventListener() {} }, usesMiles: false,
  api: async path => JSON.parse(fs.readFileSync("web" + path, "utf8")),
  state: {}, esc: String, ic: () => "", profileLocal: { setItem() {}, removeItem() {} },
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
  const steps = ["storage", "preset", "maps", "individual", "model", "review"];
  for (const step of steps) {
    const html = ctx.contentSetupHeading(step).split("<ol")[1];
    assert.deepEqual([...html.matchAll(/href="#\/manage\?setup=(\w+)"/g)].map(m => m[1]), steps);
    assert.equal(html.match(/aria-current="step">\s*<a href="#\/manage\?setup=(\w+)"/)[1], step);
  }
  assert.doesNotMatch(ctx.geographyControls(true), /actionbar/);
  assert.match(ctx.geographyControls(false), /actionbar/);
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
  let answer, prompts = 0;
  const ui = vm.createContext({
    state, location, onScreen: () => () => true, $: () => link, esc: String, downloadSize: String,
    modal: () => { prompts++; return answer; },
    toggleItem: id => state.selection.add(id),
  });
  vm.runInContext(fs.readFileSync("web/presets.js", "utf8"), ui);
  const event = { target: { closest: () => link }, preventDefault() {} };
  const skip = (target = 5 * GB) => ui.offerSetupModel(event, { scope: "here" }, { target });
  answer = false;
  await skip();
  assert.equal(location.hash, "");
  answer = "extra";
  await skip();
  assert.equal(location.hash, link.hash);
  assert.equal(state.selection.size, 0);
  answer = true;
  await skip();
  assert.deepEqual([...state.selection], ["llm-small"]);
  await skip(); // Already selected.
  state.selection.clear();
  await skip(GB); // Nothing fits the target.
  state.status.downloads = { pending: ["llm-small"] };
  await skip();
  assert.equal(prompts, 3);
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
    assert.equal(withModel.bytes, selected.reduce((n, i) => n + i.size, 0));
    assert.ok(withModel.bytes + withModel.overheadBytes + withModel.indexBytes <= .9 * 64 * GB);
  }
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
      for (const id of ["docs-field-medicine", "water-treatment", "docs-homestead", "qa-repair", "docs-openstax"]) {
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
  assert.ok(occupied >= .8 * plan.target && occupied <= .9 * plan.target);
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

test("Maps shows both OpenStreetMap Wiki editions under World", () => {
  const ui = vm.createContext({
    state: { catalog: bundledCatalog(131072) },
    selectionInfo: () => ({ pending: new Set(), toInstall: [] }),
    manageChosen: () => new Set(), includedBy: () => null,
    esc: String, fmtBytes: String, downloadSize: String,
  });
  vm.runInContext(fs.readFileSync("web/geography.js", "utf8"), ui);
  const packs = ui.geographicPacks(false, true);
  for (const id of ["osm-wiki", "osm-wiki-maxi"]) {
    assert.match(packs, new RegExp(`<td data-area="World"[^>]*><button data-geo="${id}"`));
  }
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
