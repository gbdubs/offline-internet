"use strict";
const test = require("node:test");
const assert = require("node:assert/strict");
const vm = require("node:vm");
const fs = require("node:fs");

function profiles() {
  const rows = [{ id: "default", name: "Alba", color: "#fcfcfc" }];
  const nodes = {};
  const $ = key => nodes[key] ??= { style: { setProperty() {} }, replaceChildren() {}, setAttribute() {}, focus() {} };
  const messages = [];
  const window = { addEventListener() {}, arkWindowControls: true, webkit: { messageHandlers: {
    ark: { postMessage: m => messages.push(m) },
    arkProfile: { postMessage: m => { messages.push(m); } },
  } } };
  const ctx = vm.createContext({
    window, localStorage: {}, sessionStorage: { getItem() {} }, document: { createElement: () => ({}) },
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
