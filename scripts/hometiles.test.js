"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");

const context = vm.createContext({ window: { addEventListener() {} } });
vm.runInContext(fs.readFileSync("web/hometiles.js", "utf8"), context);
const { layout, move } = vm.runInContext("homeTiles", context);
const plain = x => JSON.parse(JSON.stringify(x));

test("older and invalid Home preferences preserve valid choices and append missing tiles", () => {
  const defaults = plain(layout());
  assert.equal(defaults.order[2], "music");
  assert.deepEqual(defaults.hidden, []);
  assert.equal(defaults.ghosts, false);
  assert.deepEqual(plain(layout({ order: ["ask", "fake", "ask", "maps"], hidden: ["maps", "gone", "maps"], ghosts: true })), {
    order: ["ask", "maps", ...defaults.order.filter(id => !["ask", "maps"].includes(id))],
    hidden: ["maps"],
    ghosts: true,
  });
});

test("a profile can hide every tile and keep the positions when ghost tiles are enabled", () => {
  const order = [...layout().order];
  const saved = plain(layout({ order, hidden: order, ghosts: true }));
  assert.deepEqual(saved.hidden, order);
  assert.deepEqual(saved.order, order);
  assert.equal(saved.ghosts, true);
});

test("reordering inserts at the destination from either direction without changing the source array", () => {
  const order = ["library", "maps", "music", "ask"];
  const moved = move(order, "library", "music");
  assert.deepEqual([...moved], ["maps", "music", "library", "ask"]);
  assert.deepEqual([...move(moved, "ask", "maps")], ["ask", "maps", "music", "library"]);
  assert.deepEqual(order, ["library", "maps", "music", "ask"]);
  assert.equal(move(order, "library", "gone"), order);
});
