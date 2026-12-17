const assert = require("node:assert/strict");
const fs = require("node:fs");
const test = require("node:test");
const vm = require("node:vm");

const ctx = vm.createContext({
  document: { addEventListener() {} }, usesMiles: false,
  api: async path => JSON.parse(fs.readFileSync("web" + path, "utf8")),
  state: {}, profileLocal: { setItem() {}, removeItem() {} },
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
const planFor = (gb, { cat = catalog, places = [], coverage = {}, status = {}, leaveRoom = false } = {}) =>
  ctx.recommendContent(cat, places, coverage, { disk: { free: 1e12 }, ...status }, gb * GB, leaveRoom);

test("the slider includes all three presets and recommends different collections between them", () => {
  const at = position => ctx.presetBudget(presets, position) / GB;
  assert.deepEqual([0, 100, 200, 300].map(at), [1, 56, 240, 930]);
  assert.ok(at(140) > 56 && at(140) < 240);
  const small = planFor(9);
  assert.deepEqual([...small.items], ["docs-field-medicine", "wikipedia-top"]);
  const pocket = planFor(56);
  assert.ok(pocket.items.includes("wikipedia-top1m"));
  const middle = planFor(70);
  assert.ok(middle.items.includes("ifixit"));
  assert.ok(middle.items.includes("docs-openstax"));
  const standard = planFor(240);
  assert.ok(standard.items.includes("wikipedia-nopic"));
  assert.ok(!standard.items.includes("wikipedia-top1m"));
  const complete = planFor(930);
  assert.ok(complete.items.includes("wikipedia-maxi"));
  assert.ok(!complete.items.includes("wikipedia-nopic"));
  assert.ok(complete.bytes <= 930 * GB);
});

test("recommendations use remaining space and account for installed and queued collections", () => {
  const kept = { ...catalog, items: catalog.items.map(i => i.id === "wikipedia-nopic" ? { ...i, installed: true } : i) };
  const plan = planFor(120, { cat: kept, status: {
    installedBytes: 100 * GB, downloads: { pending: ["docs-field-medicine"], promised: 1 * GB, available: 14 * GB },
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
  const plan = planFor(56, { places: [west, east], coverage, status, leaveRoom: true });
  assert.equal(plan.used, 5 * GB);
  assert.equal(plan.reserved, 5.6 * GB);
  assert.ok(plan.used + plan.bytes <= plan.target - plan.reserved);
  assert.equal(planFor(56).reserved, 0);
  const smallerDrive = planFor(56, { status: { disk: { free: 30.256 * GB } }, leaveRoom: true });
  assert.equal(smallerDrive.target, 30 * GB);
  assert.equal(smallerDrive.reserved, 3 * GB);
  assert.ok(smallerDrive.bytes <= 27 * GB);
  assert.equal(planFor(56, { status: { installedBytes: 51 * GB }, leaveRoom: true }).bytes, 0);
});

test("setup budgets for each selected index as well as completed and pending indexes", () => {
  const indexed = { ...catalog, items: catalog.items.map(i =>
    i.id === "wikipedia-top1m" ? { ...i, size: 37 * GB, indexBytes: 6 * GB } : i) };
  const status = { installedBytes: 1 * GB, downloads: {
    promised: 2 * GB, indexBytes: 1 * GB, indexReserve: 1 * GB, availableForContent: 100 * GB,
  } };
  const plan = planFor(56, { cat: indexed, status, leaveRoom: true });
  assert.equal(plan.used, 5 * GB);
  assert.ok(!plan.items.includes("wikipedia-top1m"));
  const larger = planFor(92, { cat: indexed, status, leaveRoom: true });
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
