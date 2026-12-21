// Offline regression tests for the route calculations shared by all displays.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");
const ctx = vm.createContext({ document: { addEventListener() {} }, usesMiles: false });
for (const file of ["maptools", "navigation", "discovery", "geography", "coverage"]) vm.runInContext(fs.readFileSync("web/" + file + ".js", "utf8"), ctx);

// Both rulers measure the same map, with a separate round length for each.
{
  const labels = meters => Array.from(ctx.mapScaleBars(meters), bar => bar.label);
  assert.deepEqual(labels(400), ["200 m", "1000 ft"]);
  assert.deepEqual(labels(1000), ["1 km", "2000 ft"]);
  assert.deepEqual(labels(1609.344), ["1 km", "1 mi"]);
  assert.deepEqual(labels(0), []);
  for (const meters of [0.8, 40, 400, 2500, 6000000]) {
    for (const { label, fraction } of ctx.mapScaleBars(meters)) {
      const [value, unit] = label.split(" ");
      const length = value * { m: 1, km: 1000, ft: 0.3048, mi: 1609.344 }[unit];
      assert.ok(fraction > 0 && fraction <= 1);
      assert.ok(Math.abs(length / meters - fraction) < 1e-9);
    }
  }
  ctx.usesMiles = true;
  assert.deepEqual(labels(400), ["1000 ft", "200 m"]);
  ctx.usesMiles = false;
}

// A broad routing region and a small place search area can overlap. A second
// town should add its own files without expanding either layer everywhere.
{
  const tiles = [
    { id: "west", layer: "rd5", bounds: [0, 0, 5, 5] },
    { id: "center", layer: "places", bounds: [2, 2, 2.1, 2.1] },
    { id: "edge", layer: "places", bounds: [3, 3, 3.1, 3.1] },
    { id: "east", layer: "rd5", bounds: [0, 10, 5, 15] },
  ];
  const wide = { type: "circle", points: [[2, 2]], km: 170, layers: ["rd5"] };
  const local = { type: "circle", points: [[2, 2]], km: 10, layers: ["places", "rd5"] };
  const town = { type: "polygon", points: [[1, 11], [2, 11], [2, 12]], km: 0, layers: ["rd5"] };
  const regions = [wide, local, town];
  const files = areas => ctx.coverageTiles(areas, tiles).map(t => t.id);
  assert.deepEqual(files(regions), ["west", "center", "east"]);
  assert.deepEqual(files([...regions, { ...local, layers: ["places"], exclude: true }]), ["west", "east"]);
  const [south, west, north, east] = ctx.coverageBounds(regions);
  assert.ok(south < 0.5 && west < 0.5 && north > 3.5 && east === 12);
}
// Scope prices and installs use the same file lists. Shared radii use all
// focal points, while custom regions retain their own layer choices.
{
  const tile = (id, y, x, layer = "rd5") => ({ id, layer, bounds: [y, x, y + .1, x + .1] });
  const files = [
    tile("Denver", 39.7, -105), tile("north", 40.7, -105), tile("SF", 37.7, -122.4),
    tile("Laredo", 27.5, -99.5), tile("Toronto", 43.6, -79.4), tile("Mexico", 19.4, -99.2),
    tile("London", 51.5, -.1), tile("address", 39.7, -105, "places"),
  ];
  const denver = { type: "circle", points: [[39.75, -104.95]], km: 5, layers: ["places"] };
  const sf = { ...denver, points: [[37.75, -122.35]], layers: ["rd5"] };
  const areas = [denver, { ...denver, km: 10 }, sf];
  const scope = (zones, large = 150) => ctx.coverageChoices(zones, files, { small: 10, large });
  const ids = list => Array.from(list, f => f.id);
  const { rows, small } = scope(areas);
  assert.equal(small.length, 2);
  assert.deepEqual(ids(rows.rd5.custom), ["SF"]);
  assert.deepEqual(ids(rows.places.custom), ["address"]);
  assert.deepEqual(ids(rows.rd5.small), ["Denver", "SF"]);
  assert.deepEqual(ids(rows.rd5.large), ["Denver", "north", "SF"]);
  assert.deepEqual(ids(scope(areas, 50).rows.rd5.large), ["Denver", "SF"]);
  assert.deepEqual(ids(rows.rd5.usa), ["Denver", "north", "SF", "Laredo"]);
  assert.deepEqual(ids(rows.rd5.na), ["Denver", "north", "SF", "Laredo", "Toronto", "Mexico"]);
  assert.equal(rows.rd5.world.length, 7);
  const excluded = scope([...areas, { ...denver, exclude: true, layers: ["rd5"] }]).rows;
  assert.deepEqual(ids(excluded.rd5.large), ["north", "SF"]);
  assert.equal(excluded.rd5.world.length, 6);
  assert.equal(excluded.places.small.length, 1);
  assert.equal(scope([]).rows.rd5.large.length, 0);
}
// The geographic action excludes unrelated and already queued catalog files.
{
  const items = [
    { id: "maps-usa", category: "maps", size: 100 },
    { id: "terrain-us", category: "maps", size: 200 },
    { id: "water", category: "maps", size: 5, sources: [{ bundled: "water" }] },
    { id: "books", category: "reference", size: 40 },
    { id: "tool", required: true, size: 10 },
  ];
  const selection = { toInstall: ["maps-usa", "books", "water"], pending: new Set(["terrain-us"]), download: 145 };
  const tiles = [{ id: "a", layer: "rd5", size: 50 }, { id: "b", layer: "roads", size: 3 }];
  const plan = ctx.geographicOrder(items, selection, tiles, true, false);
  assert.deepEqual(Array.from(plan.ids), ["maps-usa", "water"]);
  assert.equal(plan.bytes, 168);
  assert.equal(plan.other, 40);
  const offline = ctx.geographicOrder(items, selection, tiles, false, true);
  assert.equal(offline.waiting, true);
  assert.equal(offline.readyBytes, 8);
  assert.deepEqual(Array.from(offline.ids), ["water"]);
  assert.deepEqual(Array.from(offline.tiles), ["b"]);
}

const { navRoute, navProblem, navMatch, navFresh, navDistance, navReady, directionsSheet, directionsHTML, directionsMarkdown, directionsPage } = ctx;
const a = [0, 0], b = [.001, 0], c = [.001, .001], d = [.002, .001];
const road = { points: [a, b, c], guidance: "shape", parts: [{ index: 1, name: "Pine Street" }] };
const tail = { points: [c, d], guidance: "shape" };
const route = navRoute([road, tail]);
assert.equal(navProblem([road, tail], [a, c, d]), "");
for (const prop of [{ gap: true }, { blocked: true }, { inside: 1 }, { guidance: "none" }, { points: [a] }])
  assert.ok(navProblem([{ ...road, ...prop }], [a, c]));
assert.ok(navProblem([road], [a, d]));
assert.ok(navProblem([{ points: [a, a] }], [a, a]));
assert.ok(navProblem([road, { points: [[.0011, .001], d] }], [a, c, d]));
assert.equal(route.points.length, 4);
assert.ok(Math.abs(route.total - 333.6) < 1);
assert.equal(route.steps[0].text, "Route bends right · Pine Street");
assert.equal(route.steps[1].type, "left");
assert.equal(route.steps[1].at, route.ends[0]);
assert.equal(route.steps[2].type, "finish");
assert.equal(navRoute([{ ...road, guidance: "overview" }]).steps.length, 1);
const turns = navRoute([{ ...road, guidance: "turns", maneuvers: [{ index: 1, type: "exit", instruction: "Take exit 22" }] }]);
assert.equal(turns.steps[0].text, "Take exit 22");
assert.equal(turns.steps[0].at, turns.at[1]);

const fix = (lat, lon, course = 0) => ({ lat, lon, course, speed: 36, got: new Date().toISOString(), accuracy: 5 });
const first = navMatch(route, fix(.0005, .00004));
assert.ok(Math.abs(first.along - 55.6) < 1 && first.distance < 5);
assert.equal(first.center[0], 0);
assert.equal(navMatch(route, fix(.001, .00025, 90), first).index, 2);
assert.ok(navMatch(route, fix(.0005, .0008), first).distance > 40);
assert.ok(navMatch(route, fix(.0005, 0, 180), first).diff > 120);
const back = navRoute([{ points: [a, b, [.001, .0001], [0, .0001]] }]);
assert.equal(navMatch(back, fix(.0005, .00005, 180)).index, 3);
assert.ok(navFresh(fix(0, 0)));
assert.ok(!navFresh({ ...fix(0, 0), quality: 0 }));
assert.ok(!navFresh({ ...fix(0, 0), got: new Date(Date.now() - 6000).toISOString() }));
assert.ok(!navFresh({ ...fix(0, 0), accuracy: 100 }));
assert.equal(navReady(null), false);
for (const state of ["off", "searching", "waiting"]) assert.equal(navReady({ state, fix: fix(0, 0) }), false);
assert.equal(navReady({ state: "fix" }), false);
assert.equal(navReady({ state: "fix", fix: fix(0, 0) }), true);
assert.equal(navReady({ state: "fix", fix: { ...fix(0, 0), accuracy: 60 } }), false);
assert.equal(navReady({ state: "fix", fix: { ...fix(0, 0), got: new Date(0).toISOString() } }), false);

ctx.esc = value => String(value).replaceAll("<", "&lt;");
ctx.fmtCoords = ({ lat, lon }) => lat + ", " + lon;
// Overview and street maps share the same trip, detour and climb labels.
{
  const trip = { provider: "rd5", minutes: 25, meters: 5000, rough: 30, climb: 100 };
  assert.equal(ctx.routeSummary(trip), "5.0 km · 25 min · 100 m up · 30 m rough · BRouter");
  assert.equal(ctx.fmtSpeed(80), "80 km/h");
  assert.equal(navDistance(5000, true), "5.0 kilometers");
  ctx.usesMiles = true;
  assert.equal(ctx.routeSummary(trip), "3.1 mi · 25 min · 328 ft up · 98 ft rough · BRouter");
  assert.equal(ctx.fmtSpeed(80), "50 mph");
  assert.equal(navDistance(5000, true), "3.1 miles");
  ctx.usesMiles = false;
}
const draft = { mode: "drive", waypoints: [a, c, d], destination: "<Library>", segs: [road, tail] };
const estimated = directionsHTML(directionsSheet(draft));
assert.match(estimated, /Estimated directions/);
assert.match(estimated, /Head north/);
assert.match(estimated, /Route bends right · Pine Street/);
assert.match(estimated, /Stop 1[\s\S]*Then[\s\S]*Route bends left/);
assert.match(estimated, /End of route · &lt;Library>/);
const overviewData = directionsSheet({ ...draft, segs: [{ ...road, guidance: "overview" }, tail] });
const overview = directionsHTML(overviewData);
assert.match(overview, /Route overview/);
assert.doesNotMatch(overview, /Route bends/);
const data = directionsSheet({ ...draft, segs: [
  { ...road, guidance: "turns", minutes: 2, parts: [{ name: "<Oak>" }], maneuvers: [{ index: 1, instruction: "Take <exit>" }] },
  { ...tail, guidance: "turns", minutes: 3, maneuvers: [{ index: 0, instruction: "Turn left", lanes: "left|through" }] },
] });
const sheet = directionsHTML(data);
assert.match(sheet, /Turn-by-turn directions/);
assert.match(sheet, /about 5 min/);
assert.match(sheet, /Head north on &lt;Oak>/);
assert.match(sheet, /110 m[\s\S]*Take &lt;exit>[\s\S]*110 m[\s\S]*Stop 1[\s\S]*Then[\s\S]*Turn left[\s\S]*left\|through/);
assert.doesNotMatch(sheet, /<Oak>|<Library>|<exit>|Route bends/);
const page = directionsPage(data.title, sheet);
assert.ok(page.startsWith("<!doctype html>") && page.includes(sheet));
assert.doesNotMatch(page, /<script|<link|<button|<Library>/i);
const markdown = directionsMarkdown(data);
assert.ok(markdown.startsWith("# Turn-by-turn directions\n"));
for (const field of ["summary", "note", "credit"]) assert.ok(markdown.includes(data[field]));
assert.ok(markdown.includes("2. **After 110 m** · Take \\<exit\\>"));
assert.ok(markdown.includes("4. **Then** · Turn left (Lanes · left\\|through)"));
assert.ok(markdown.includes("5. **After 110 m** · End of route · \\<Library\\>"));
assert.match(directionsMarkdown(directionsSheet(draft)), /Bends are estimated/);
assert.match(directionsMarkdown(overviewData), /Turn directions are unavailable/);
assert.equal(navDistance(90, true), "90 meters");
ctx.usesMiles = true;
assert.equal(navDistance(90, true), "300 feet");

async function testReplan() {
  const controller = new AbortController(), requests = [];
  ctx.URLSearchParams = URLSearchParams;
  ctx.profileLocal = { getItem: key => key === "ark.avoid" ? "rough" : key === "ark.tripPriority" ? "short" : "" };
  ctx.requestJSON = async (path, body, signal) => {
    requests.push(new URL(path, "http://localhost").searchParams);
    assert.equal(signal, controller.signal);
    signal.throwIfAborted();
    return { segments: [
      { points: [b, c], guidance: "turns", maneuvers: [] },
      { points: [c, d], guidance: "turns", maneuvers: [{ index: 0, type: "left", instruction: "Turn left" }] },
    ] };
  };
  const replan = provider => ctx.navReplan("map", "bike", [b, c, d], provider, [a, b], controller.signal);
  const next = navRoute(await replan("roads"));
  assert.equal(requests.length, 1);
  assert.equal(requests[0].get("points"), [b, c, d].join(";"));
  assert.equal(requests[0].get("approach"), a.join(","));
  assert.equal(requests[0].get("provider"), "roads");
  assert.equal(requests[0].get("avoid"), "rough");
  assert.equal(requests[0].get("priority"), "short");
  assert.equal(next.steps[0].at, next.ends[0]);
  assert.equal(next.steps[0].text, "Turn left");
  await replan("zim");
  assert.equal(requests[1].has("approach"), false);
  controller.abort();
  await assert.rejects(replan("rd5"), { name: "AbortError" });

  // A slow first response must not replace a more recent route.
  ctx.AbortController = AbortController;
  let finish, firstSignal;
  ctx.requestJSON = (_, body, signal) => new Promise(resolve => { finish = resolve; firstSignal = signal; });
  const trip = { waypoints: [a, c] };
  const earlier = ctx.routeDraft(trip, "map", "bike", () => {});
  ctx.requestJSON = async () => ({ ...road, meters: 240, alternatives: [{ ...road, meters: 201 }] });
  await ctx.routeDraft(trip, "map", "walk", () => {});
  assert.equal(firstSignal.aborted, true);
  finish({ ...road, meters: 100 });
  await earlier;
  assert.equal(trip.mode, "walk");
  assert.equal(trip.choice, 1);
  assert.equal(trip.segs[0].meters, 201);
  assert.equal(trip.busy, false);
}
async function testTripMapSearch() {
  const center = { lat: 40, lon: -105, zoom: 10, bbox: "39,-106,41,-104" };
  const pins = Array.from({ length: 120 }, (_, i) => ({ title: "Main St " + i, kind: "street", lat: 40, lon: -105 + i / 1000 }));
  const signal = new AbortController().signal;
  ctx.requestJSON = async (path, body, requestSignal) => {
    const url = new URL(path, "http://localhost");
    assert.equal(url.pathname, "/api/find/map");
    assert.equal(requestSignal, signal);
    const params = url.searchParams;
    assert.equal(params.get("bbox"), center.bbox);
    assert.equal(params.get("book"), "map");
    assert.equal(params.get("q"), "12 Main St");
    if (params.get("live") === "1") return { pins: pins.slice(0, 8) };
    assert.equal(params.has("live"), false);
    assert.equal(params.get("limit"), "120");
    return { pins, streets: true, understood: { house: "12" } };
  };
  const lookup = live => ctx.tripMapSearch("map", center, "12 Main St", signal, live);
  assert.equal((await lookup(true)).places.length, 8);
  const full = await lookup(false);
  assert.equal(full.places.length, 120);
  assert.equal(full.places[119].title, pins[119].title);
  assert.match(full.places[119].approximate, /house number/);
}
testReplan().then(testTripMapSearch).catch(err => { console.error(err); process.exitCode = 1; });

// Grabbing a street pin by its head preserves the offset to its tip.
// The route only changes on release, never on a click or cancelled drag.
{
  const el = { classList: { add() {} }, style: {}, setPointerCapture() {} };
  const map = { stop() {}, project: ([x,y]) => ({ x,y }), unproject: ([lng,lat]) => ({ wrap: () => ({ lng,lat }) }) };
  const events = [];
  ctx.tripPinDrag(el, { lat: 40, lon: 60, pick: () => events.push("pick"), move: p => events.push(p.join(",")) },
    map, () => events.push("restore"));
  const down = { clientX: 60, clientY: 15, isPrimary: true, stopPropagation() {} };
  const moved = { ...down, clientX: 66, clientY: 22 };
  el.onpointerdown(down);
  el.onpointermove({ ...down, clientX: 61 });
  el.onpointerup(down);
  el.onpointerdown(down);
  el.onpointermove(moved);
  el.onpointercancel();
  el.onpointerup(moved);
  el.onpointerdown(down);
  el.onpointermove(moved);
  assert.deepEqual(events, ["pick", "restore"]);
  el.onpointerup(moved);
  assert.deepEqual(events, ["pick", "restore", "47,66"]);
}

// A destination can be specified before a start. Changing route priority must
// keep the provider's index for searching along an alternative.
{
  const trip = { mode: "walk" };
  const start = { name: "Station", point: a }, end = { name: "Library", point: c };
  ctx.setTripStops(trip, [null, end]);
  assert.equal(ctx.tripStops(trip)[0], null);
  assert.equal(ctx.tripStops(trip)[1].name, end.name);
  assert.equal(trip.waypoints.length, 1);
  ctx.setTripStops(trip, [start, end]);
  trip.routes = [{...road, meters: 205, minutes: 4}, {...road, meters: 230, minutes: 3},
    {...road, meters: 100, minutes: 1, gaps: [0]}];
  assert.equal(ctx.tripOrder(trip, "fast")[0].index, 1);
  assert.equal(ctx.tripOrder(trip, "short")[0].index, 0);
  ctx.selectTrip(trip, 1);
  assert.equal(trip.segs[0].meters, 230);
  assert.equal(trip.routes[0].meters, 205);
  const stops = ctx.tripStops(trip);
  stops.splice(1, 0, { point: b, name: "Lunch" });
  ctx.setTripStops(trip, stops.reverse());
  assert.equal(trip.destination, "Station");
  assert.equal(trip.names.join("/"), "Library/Lunch/Station");
  assert.equal(trip.waypoints.join(";"), [c, b, a].join(";"));
  const named = directionsHTML(directionsSheet({ ...draft, names: ["Start & <here>", "<Cafe>", "Library"] }));
  assert.match(named, /Start & &lt;here>/);
  assert.match(named, /Stop 1 · &lt;Cafe>/);
  const parse = stops => ctx.linkedTrip(new URLSearchParams({mode: "drive", stops: JSON.stringify(stops)}));
  assert.equal(parse([[0,0,"Start"],[1,2,"Finish"]]).destination, "Finish");
  const long = parse(Array.from({ length: 125 }, (_, i) => [0, i / 100, "Point " + i]));
  assert.equal(long.waypoints.length, 125);
  assert.equal(long.destination, "Point 124");
  ctx.toast = () => {};
  assert.equal(parse([[0,0,"Start"],[1,181,"Bad longitude"]]), undefined);
  assert.equal(parse([[0,0,"Start"]]), undefined);
  assert.equal(ctx.fmtMinutes(59.9), "1 h");
}

// Off-road pins retain their coordinates. Only matching snap distances
// supplied by the router justify showing guidance for a distant pin.
{
  const points = [a, c], stops = [a, d];
  const segs = ctx.tripSegments({ segments: [{ points, guidance: "shape" }], snapMeters: [0, 111.32] });
  assert.equal(navProblem(segs, stops), "");
  assert.ok(navProblem(segs, [a, [.005, .001]]));
  assert.ok(navProblem([{ ...segs[0], guidance: "none" }], stops));
  assert.match(ctx.tripOffsetNote(segs, stops), /Route ends .* from pin 2/);
  const sheet = directionsSheet({ segs, waypoints: stops, mode: "drive" });
  assert.match(sheet.rows.at(-1).detail, /0.001, 0.001 .*from pin 2 \(0.002, 0.001\)/);
  assert.equal(ctx.tripOffsets([{ ...segs[0], gap: true }], stops).length, 0);
}

// The line, not the chord between pins, determines which leg is dragged.
{
  const map = { project: ([x,y]) => ({ x:x*100000, y:y*100000 }) };
  const trip = { waypoints: [a,c,d], names:["Home","Lunch","Park"], segs:[road,tail] };
  assert.equal(ctx.tripLegAt(trip, map, 3, 50), 0);
  assert.equal(ctx.tripLegAt(trip, map, 100, 152), 1);
  assert.equal(ctx.tripLegAt(trip, map, 50, 50), -1);
  assert.equal(ctx.tripLegAt(trip, map, 100, 98), -1);
  assert.equal(ctx.bendTrip(trip, 1, c), false);
  assert.equal(ctx.bendTrip(trip, 1, b), true);
  assert.equal(trip.waypoints.join(";"), [a,c,b,d].join(";"));
  assert.equal(trip.names.join("/"), "Home/Lunch//Park");
  assert.equal(trip.destination,"Park");
  assert.equal(ctx.undoTripBend(trip), true);
  assert.equal(trip.names.join("/"), "Home/Lunch/Park");
  assert.equal(ctx.undoTripBend(trip), false);
}
