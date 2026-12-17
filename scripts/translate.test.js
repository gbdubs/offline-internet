"use strict";
const test = require("node:test");
const assert = require("node:assert/strict");
const vm = require("node:vm");
const fs = require("node:fs");

test("translation defaults and automatic translation stay with the profile", async () => {
  const saved = new Map([["ark.translateTo", "French"]]);
  const localStorage = { getItem: k => saved.get(k), setItem: (k, v) => saved.set(k, v) };
  async function tab(id) {
    const target = { focus() {} }, auto = {};
    let save, started = 0;
    const ctx = vm.createContext({
      localStorage, sessionStorage: { getItem: () => id }, window: { addEventListener() {} },
      api: async () => ({ languages: ["English", "French", "Spanish"], models: [{ fits: true }] }),
      onScreen: () => () => true, esc: String,
      $: selector => ({ "#tr-default": target, "#tr-always": auto })[selector],
      modal: opts => { save = opts.onOk; },
    });
    for (const file of ["profiles", "translate"]) vm.runInContext(fs.readFileSync("web/" + file + ".js", "utf8"), ctx);
    const translate = vm.runInContext("arkTranslate", ctx);
    await translate.drawSettings(null, () => started++);
    return { target, auto, save, always: translate.always, started: () => started };
  }
  const first = await tab("default"), second = await tab("p1234");
  assert.equal(first.target.value, "French");
  assert.equal(second.target.value, "English");
  second.target.value = "Spanish";
  second.auto.checked = true;
  assert.equal(second.always(), false);
  second.save();
  assert.equal(second.started(), 1);
  assert.equal(first.always(), false);
  assert.equal((await tab("default")).target.value, "French");
  const reopened = await tab("p1234");
  assert.equal(reopened.target.value, "Spanish");
  assert.equal(reopened.auto.checked, true);
  reopened.auto.checked = false;
  reopened.save();
  assert.equal(second.always(), false);
  assert.equal(reopened.started(), 0);
});
