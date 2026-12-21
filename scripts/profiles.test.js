"use strict";
const test = require("node:test");
const assert = require("node:assert/strict");
const vm = require("node:vm");
const fs = require("node:fs");

function profiles() {
  const rows = [{ id: "default", name: "Alba", color: "#fcfcfc" }];
  const nodes = {};
  const $ = key => nodes[key] ??= { style: { setProperty(key, value) { this[key] = value; } }, replaceChildren() {}, setAttribute() {}, focus() {} };
  const messages = [];
  const window = { addEventListener() {}, arkWindowControls: true, webkit: { messageHandlers: {
    ark: { postMessage: m => messages.push(m) },
    arkProfile: { postMessage: m => { messages.push(m); } },
  } } };
  const ctx = vm.createContext({
    state: { status: {} }, window, localStorage: {}, sessionStorage: { getItem() {} }, document: { documentElement: $("root"), createElement: () => ({}) },
    $, esc: String, ic: String, showMore() {}, modal: async () => "extra", askName: async () => "Sam",
    api: async (_, body) => body ? { id: "p2" } : rows,
  });
  vm.runInContext(fs.readFileSync("web/profiles.js", "utf8"), ctx);
  return { $, rows, messages, ctx };
}

test("a single renamed profile keeps the Ark mark until a second profile is created through More", async () => {
  const { $, messages, ctx } = profiles();
  await ctx.refreshProfiles();
  assert.equal($("#profile").hidden, true);
  assert.equal(messages.at(-1).multipleProfiles, false);
  await $("#profiles").onclick({ currentTarget: $("#profiles") });
  assert.equal(messages.at(-2).profileSaved, true);
  assert.equal(messages.at(-2).multipleProfiles, true);
  assert.equal(messages.at(-1).id, "p2");
});

test("the browser toolbar follows the profile count even on the default profile", async () => {
  const { $, rows, ctx } = profiles();
  ctx.window.arkWindowControls = false;
  await ctx.refreshProfiles();
  assert.equal($("#profile").hidden, true);
  rows.push({ id: "p2", name: "Sam" });
  await ctx.window.arkRefreshProfile();
  assert.equal($("#profile").hidden, false);
  assert.equal($("#profile").title, "Switch profile · Alba");
});

test("white text remains readable across binding colors", () => {
  const { ctx } = profiles();
  assert.equal(ctx.bindingColor("", false), "#11574a");
  for (const color of ["#ffffff", "#000000", "#ff0000", "#00ff00", "#0000ff", "#7054bb"]) {
    for (const dark of [true, false]) {
      const rgb = ctx.profileRGB(ctx.bindingColor(color, dark));
      assert.ok(1.05 / (ctx.relativeLuminance(rgb) + 0.05) >= 4.5);
    }
  }
});

test("the profile sets both accent shades and the default Mac window binding", async () => {
  const { $, rows, messages, ctx } = profiles();
  const style = $("root").style;
  const color = "#554ba9";
  rows[0].color = color;
  await ctx.refreshProfiles();
  assert.equal(style["--profile-light"], color);
  assert.equal(style["--profile-dark"], ctx.profileAccent(color, true));
  assert.equal(messages.at(-1).bindingLight, ctx.bindingColor(color, false));
  assert.equal(messages.at(-1).bindingDark, ctx.bindingColor(color, true));
  ctx.windowTile = () => "";
  rows[0].window = { color: "#006644", pattern: "solid", shade: "bold" };
  await ctx.refreshProfileAppearance();
  assert.equal(messages.at(-1).bindingLight, ctx.bindingColor("#006644", false));
  assert.equal(style["--profile-light"], color);
  delete rows[0].color;
  await ctx.refreshProfileAppearance();
  assert.equal(style["--profile-light"], "");
  assert.equal(style["--profile-dark"], "");
});

test("setup previews the newest color in the page and Mac window while saves are pending", async () => {
  const { $, rows, messages, ctx } = profiles();
  const style = $("root").style;
  const choices = $("#setup-colors"), custom = $("input[type=color]");
  const input = value => ({ value, parentElement: { classList: { toggle() {} } } });
  Object.assign(custom, input("#000000"), { nextElementSibling: $("#custom-swatch") });
  const blue = input("#285fa8");
  const writes = [], errors = [];
  Object.assign(ctx, {
    $$: () => [blue, custom], main: {}, onScreen: () => () => true,
    contentSetupHeading: () => "", toast: message => errors.push(message),
    api: async (_, body) => body
      ? new Promise((resolve, reject) => writes.push({ color: body.color, resolve, reject }))
      : rows,
  });
  vm.runInContext(fs.readFileSync("web/presets.js", "utf8"), ctx);
  await ctx.chooseSetupColor();
  const expectPreview = color => {
    assert.equal(style["--profile-light"], ctx.profileAccent(color, false));
    assert.equal(style["--profile-dark"], ctx.profileAccent(color, true));
    assert.equal($("#profile").style["--profile-fill"], color);
    assert.equal(messages.at(-1).profilePreview, true);
    assert.equal(messages.at(-1).bindingLight, ctx.bindingColor(color, false));
    assert.equal(messages.at(-1).bindingDark, ctx.bindingColor(color, true));
  };
  const nextTick = () => new Promise(resolve => setImmediate(resolve));

  choices.oninput({ target: blue });
  expectPreview(blue.value);
  const first = choices.onchange({ target: blue });
  await nextTick();
  custom.value = "#ab385f";
  choices.oninput({ target: custom });
  expectPreview(custom.value);
  writes[0].resolve();
  await first;
  assert.equal(custom.value, "#ab385f");
  expectPreview(custom.value);

  const second = choices.onchange({ target: custom });
  await nextTick();
  assert.deepEqual(writes.map(write => write.color), [blue.value, "#ab385f"]);
  writes[1].resolve();
  await second;
  assert.equal(style["--profile-light"], ctx.profileAccent("#ab385f", false));
  assert.equal(messages.filter(message => message.profileSaved).at(-1).profileColor, "#ab385f");
  assert.equal(messages.at(-1).profileColor, undefined);

  const failed = choices.onchange({ target: blue });
  expectPreview(blue.value);
  await nextTick();
  writes[2].reject(Error("Couldn't save the color"));
  await failed;
  assert.equal(style["--profile-light"], ctx.profileAccent("#ab385f", false));
  assert.deepEqual(errors, ["Couldn't save the color"]);
});

test("setup's color also recolors a custom window, so the profile sidebar follows it", async () => {
  const { $, rows, messages, ctx } = profiles();
  rows[0].window = { color: "#0061ff", shade: "medium", pattern: "solid", hideOutline: true };
  const choices = $("#setup-colors"), custom = $("input[type=color]");
  const input = value => ({ value, parentElement: { classList: { toggle() {} } } });
  Object.assign(custom, input("#000000"), { nextElementSibling: $("#custom-swatch") });
  const plum = input("#864291");
  const writes = [];
  Object.assign(ctx, {
    $$: () => [plum, custom], main: {}, onScreen: () => () => true,
    contentSetupHeading: () => "", toast() {}, windowTile: () => "",
    api: async (_, body) => { if (body) { writes.push(body); return {}; } return rows; },
  });
  vm.runInContext(fs.readFileSync("web/presets.js", "utf8"), ctx);
  await ctx.chooseSetupColor();

  choices.oninput({ target: plum });
  assert.equal(messages.at(-1).profilePreview, true);
  assert.equal(messages.at(-1).bindingLight, ctx.bindingColor(plum.value, false));
  await choices.onchange({ target: plum });
  assert.equal(writes.length, 1);
  assert.equal(writes[0].color, plum.value);
  assert.deepEqual({ ...writes[0].window }, { color: plum.value, shade: "medium", pattern: "solid", hideOutline: true });
  const saved = messages.filter(message => message.profileSaved).at(-1);
  assert.equal(saved.bindingLight, ctx.bindingColor(plum.value, false));
  assert.equal(saved.bindingDark, ctx.bindingColor(plum.value, true));

  // Choosing the same color again writes nothing.
  await choices.onchange({ target: plum });
  assert.equal(writes.length, 1);
});

test("custom accents contrast with buttons and selected rows in both themes", () => {
  const { ctx } = profiles();
  for (const color of ["#ffffff", "#000000", "#ffff00", "#0000ff", "#ff0000", "#00ff00", "#2f6b4f", "#ab385f"]) {
    for (const dark of [true, false]) {
      const accent = ctx.profileRGB(ctx.profileAccent(color, dark));
      const panel = ctx.profileRGB(dark ? "#1f201d" : "#ffffff");
      const tint = dark ? .12 : .1;
      const selected = panel.map((c, i) => Math.round(c * (1 - tint) + accent[i] * tint));
      for (const background of [panel, selected]) {
        const a = ctx.relativeLuminance(accent) + .05, b = ctx.relativeLuminance(background) + .05;
        assert.ok(Math.max(a, b) / Math.min(a, b) >= 4.5, color);
      }
    }
  }
});

test("gift setup starts with five prepared steps and requires an explicit color", async () => {
  const { $, rows, ctx } = profiles();
  rows[0] = { id: "default", name: "Default" };
  const forest = { value: "#2f6b4f", parentElement: { classList: { toggle() {} } } };
  const custom = $("input[type=color]");
  Object.assign(custom, { parentElement: forest.parentElement, nextElementSibling: $("#custom-swatch") });
  Object.assign(ctx, {
    state: { status: { gift: "pending" }, setupEdit: {} }, main: {}, location: {},
    $$: () => [forest, custom], onScreen: () => () => true,
    api: async (_, body) => body ? Object.assign(rows[0], body) : rows,
  });
  vm.runInContext(fs.readFileSync("web/presets.js", "utf8"), ctx);
  await ctx.chooseSetupColor();
  const next = $(".setup-color-footer button");
  assert.equal(forest.checked, false);
  assert.equal(next.disabled, true);
  assert.equal(ctx.main.innerHTML.match(/class="done"/g).length, 5);
  assert.doesNotMatch(ctx.main.innerHTML, /href="#\/manage\?setup=review"/);
  await $("#setup-colors").onchange({ target: forest });
  assert.equal(rows[0].color, forest.value);
  assert.equal(next.disabled, false);
  await next.onclick();
  assert.equal(ctx.location.hash, "#/manage?setup=review");
});

test("unit choices mix independently, survive reload and reset only the active profile", () => {
  const saved = new Map(), app = fs.readFileSync("web/app.js", "utf8");
  const open = (id, language) => {
    const events = {};
    const ctx = vm.createContext({
      navigator: { language }, window: { addEventListener() {} },
      document: { addEventListener(type, handler) { events[type] = handler; } },
      sessionStorage: { getItem: () => id },
      localStorage: { getItem: k => saved.get(k), setItem: (k,v) => saved.set(k,v), removeItem: k => saved.delete(k) },
      $$: () => [], esc: String, ic: String,
    });
    vm.runInContext(fs.readFileSync("web/profiles.js", "utf8"), ctx);
    vm.runInContext(fs.readFileSync("web/maptools.js", "utf8"), ctx);
    vm.runInContext(fs.readFileSync("web/mapedit.js", "utf8"), ctx);
    vm.runInContext(app.slice(app.indexOf("function unitPreferences("), app.indexOf("// ---------- Maps ----------")), ctx);
    return {
      choose: (name, imperial) => events.change({ target: { matches: () => true, name, value: imperial ? "imperial" : "metric" } }),
      reset: () => events.click({ target: { closest: () => true } }),
      selected: () => Array.from(ctx.unitSettings().matchAll(/value="(metric|imperial)" checked/g), m => m[1]),
      distance: () => ctx.fmtDistance(5), area: () => ctx.fmtArea(10000),
    };
  };
  assert.deepEqual(open("default", "en-GB").selected(), ["metric", "imperial", "metric"]);
  const us = open("default", "en-US");
  const keys = ["temperature", "distance", "other"];
  for (let mask = 0; mask < 8; mask++) {
    keys.forEach((key, i) => us.choose(key, mask & (1 << i)));
    const reloaded = open("default", "en-US");
    assert.deepEqual(reloaded.selected(), keys.map((_, i) => mask & (1 << i) ? "imperial" : "metric"));
    assert.equal(reloaded.distance(), mask & 2 ? "3.1 mi" : "5.0 km");
    assert.match(reloaded.area(), mask & 4 ? / acres$/ : / ha$/);
  }
  const ca = open("p2", "en-CA");
  assert.deepEqual(ca.selected(), ["metric", "metric", "metric"]);
  ca.choose("temperature", true);
  us.choose("distance", false);
  us.reset();
  assert.deepEqual(us.selected(), ["imperial", "imperial", "imperial"]);
  assert.deepEqual(open("p2", "en-CA").selected(), ["imperial", "metric", "metric"]);
});
