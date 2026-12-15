// Offline regression tests for the route calculations shared by all displays.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");
const ctx = vm.createContext({ document: { addEventListener() {} }, usesMiles: false });
for (const file of ["maptools", "navigation", "discovery"]) vm.runInContext(fs.readFileSync("web/" + file + ".js", "utf8"), ctx);
const { navRoute, navProblem, navMatch, navFresh, navDistance } = ctx;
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
assert.equal(navDistance(90, true), "90 meters");
ctx.usesMiles = true;
assert.equal(navDistance(90, true), "300 feet");

async function testReplan() {
  const controller = new AbortController(), requests = [];
  ctx.URLSearchParams = URLSearchParams;
  ctx.profileLocal = { getItem: key => key === "ark.avoid" ? "rough" : "" };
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
  assert.equal(next.steps[0].at, next.ends[0]);
  assert.equal(next.steps[0].text, "Turn left");
  await replan("zim");
  assert.equal(requests[1].has("approach"), false);
  controller.abort();
  await assert.rejects(replan("rd5"), { name: "AbortError" });
}
testReplan().catch(err => { console.error(err); process.exitCode = 1; });
