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

const catalog = { items: [
  { id: "tools", size: 1, required: true },
  { id: "maps-usa", size: 10 },
  { id: "maps-north-america", size: 15, covers: ["maps-usa"] },
  { id: "maps-world", size: 70, covers: ["maps-usa", "maps-north-america"] },
  { id: "places-health", size: 2 },
  { id: "wiki", size: 30, covers: ["short"] },
  { id: "short", size: 3 },
  { id: "qa-home", title: "Home", size: 6 },
] };
const pocket = { id: "pocket", budget: 56, items: ["maps-usa", "places-health", "wiki", "short", "qa-home"] };
const places = [{ name: "West", lat: 2, lon: 2, country: "US" }, { name: "East", lat: 2, lon: 12, country: "US" }];
const tiles = [
  { id: "west", layer: "rd5", bounds: [0, 0, 5, 5], size: 3 },
  { id: "east", layer: "rd5", bounds: [0, 10, 5, 15], size: 3 },
  { id: "far", layer: "roads", bounds: [3, 2, 3.1, 2.1], size: 4 },
];
test("personalized tiers count tools and shared tiles once and seed the coverage grid", () => {
  const both = [...places, { ...places[0], lat: 2.1 }];
  for (const [id, km, bytes] of [["pocket", 25, 55], ["standard", 150, 59], ["complete", 500, 64]]) {
    const p = ctx.contentPreset({ ...pocket, id, budget: id === "pocket" ? 56 : 100 }, catalog, both, tiles);
    assert.equal(p.bytes, bytes);
    assert.equal(p.zones[0].km, km);
    assert.equal(p.zones.length, 3);
    const draft = ctx.presetCoverage(p);
    const { rows } = ctx.coverageChoices(draft.zones, tiles, draft.plan);
    assert.deepEqual(Object.entries(rows).flatMap(([k, row]) => row[draft.plan.scopes[k]] || []), p.files);
    ctx.saveCoverageDraft(draft);
    ctx.state.coverageData = { tiles, active: [tiles[0]] };
    assert.deepEqual(ctx.selectedCoverage().files, p.files.slice(1));
    ctx.saveCoverageDraft({ zones: [] });
    assert.equal(ctx.selectedCoverage().files.length, 0);
  }
  assert.equal(ctx.contentPreset(pocket, catalog, [], tiles).bytes, 49);
  assert.equal(ctx.contentPreset(pocket, { ...catalog, bundledRuntime: true }, [], tiles).bytes, 48);
  assert.equal(pocket.items.length, 5);
});

test("larger files reduce radius or omit extras without losing a town", () => {
  const plan = ctx.contentPreset({ ...pocket, id: "standard" }, catalog, places, tiles);
  assert.equal(plan.zones[0].km, 25);
  const expanded = tiles.map(t => ({ ...t, size: 5 }));
  const p = ctx.contentPreset(pocket, catalog, places, expanded);
  assert.ok(p.bytes <= pocket.budget);
  assert.equal(p.files.length, 2);
  assert.equal(p.omitted[0], "Home");
  assert.ok(!p.items.includes("qa-home"));
  const impossible = ctx.contentPreset(pocket, catalog, places, tiles.map(t => ({ ...t, size: 100 })));
  assert.equal(impossible.files.length, 0);
  assert.ok(impossible.items.includes("qa-home"));
});

test("street maps match all countries where possible and US-only lists stay local", () => {
  const canada = { ...places[1], country: "Canada" }, france = { ...places[0], country: "France" };
  const mixed = ctx.contentPreset(pocket, catalog, [places[0], canada], tiles);
  assert.equal(mixed.street.id, "maps-north-america");
  assert.ok(mixed.items.includes("places-health"));
  assert.ok(!mixed.items.includes("maps-usa"));
  const abroad = ctx.contentPreset(pocket, catalog, [france], tiles);
  assert.equal(abroad.street, undefined);
  assert.ok(!abroad.items.includes("places-health"));
  assert.equal(abroad.files.length, 1);
  const standard = ctx.contentPreset({ ...pocket, id: "standard", budget: 240 }, catalog, [france], tiles);
  assert.equal(standard.street.id, "maps-world");
});
