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
    window, localStorage: {}, sessionStorage: { getItem() {} }, document: { documentElement: $("root"), createElement: () => ({}) },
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
