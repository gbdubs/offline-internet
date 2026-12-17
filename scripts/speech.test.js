"use strict";
const test = require("node:test");
const assert = require("node:assert/strict");
const vm = require("node:vm");
const fs = require("node:fs");
const { setImmediate: tick } = require("node:timers/promises");

// Finish synthesis and playback independently, in any order.
function reader(saved = new Map()) {
  const requests = [], played = [], revoked = [], states = [], errors = [];
  let audio;
  class Audio {
    constructor() { audio = this; }
    async play() { played.push(this.src); this.onplaying(); }
    pause() {}
    removeAttribute() {}
  }
  const speech = vm.runInNewContext(fs.readFileSync(require.resolve("../web/speech.js"), "utf8") + "\narkSpeech", {
    Audio, AbortController, queueMicrotask, CustomEvent: class {},
    state: { status: { speech: { voice: "system:", rate: 1, voices: [{ id: "system:" }, { id: "system:Sam" }] } } },
    profileLocal: { getItem: key => saved.get(key) },
    window: { addEventListener() {} },
    document: { addEventListener() {}, dispatchEvent() {}, getElementById: () => ({}) },
    URL: { createObjectURL: text => text, revokeObjectURL: url => revoked.push(url) },
    fetch: (_, { body, signal }) => new Promise((resolve, reject) => {
      const { text: raw, voice, rate } = JSON.parse(body), text = raw.trim();
      requests.push({ text, voice, rate, signal, ready: () => resolve({ ok: true, blob: () => text }), reject });
    }),
  });
  function read(...texts) {
    speech.read(texts.map(text => ({ text })), {
      onState: (on, waiting) => states.push(on ? waiting : "stopped"),
      onError: e => errors.push(e.message),
    });
  }
  return { read, stop: speech.stop, end: () => audio.onended(), requests, played, revoked, states, errors };
}

test("speech prepares two passages immediately and stays up to four ahead in reading order", async () => {
  const { read, requests, played, end, states, revoked } = reader();
  const texts = ["Heading", "First.", "Next. Still next.", "Another heading", "More.", "Last."];
  read(...texts);
  assert.deepEqual(requests.map(r => r.text), texts.slice(0, 2));
  for (let i = 1; i < 5; i++) {
    requests[i].ready();
    await tick();
    assert.equal(requests.length, Math.min(5, i + 2));
  }
  assert.deepEqual(played, []);
  requests[0].ready();
  await tick();
  assert.equal(requests.length, 5);
  end();
  await tick();
  assert.deepEqual(requests.map(r => r.text), texts);
  requests[5].ready();
  await tick();
  for (let i = 1; i < texts.length; i++) { end(); await tick(); }
  assert.deepEqual(played, texts);
  assert.deepEqual(revoked, texts);
  assert.deepEqual(states, ["Preparing audio…", "", "stopped"]);
});

test("stopping while waiting cancels pending speech and discards late results", async () => {
  const { read, requests, played, end, states, stop, revoked } = reader();
  read("Heading", "Slow.", "Third.", "Fourth.");
  requests[0].ready();
  await tick();
  end();
  assert.equal(states.at(-1), "Generating next passage…");
  stop();
  assert.ok(requests[1].signal.aborted && requests[2].signal.aborted);
  requests[1].ready();
  requests[2].reject(new Error("cancelled"));
  await tick();
  assert.equal(requests.length, 3);
  assert.deepEqual(played, ["Heading"]);
  assert.deepEqual(revoked, ["Heading", "Slow."]);
  assert.equal(states.at(-1), "stopped");
});

test("a failed prefetch lets earlier audio finish and stops further requests", async () => {
  const { read, requests, played, end, errors } = reader();
  read("First. Second.", "Third.");
  requests[1].reject(new Error("voice failed"));
  requests[0].ready();
  await tick();
  assert.deepEqual(played, ["First."]);
  assert.deepEqual(errors, []);
  end();
  await tick();
  assert.equal(requests.length, 2);
  assert.deepEqual(errors, ["voice failed"]);
});

test("speech keeps profile preferences for the whole queue and falls back for missing voices", async () => {
  const saved = new Map([["ark.voice", "system:Sam"], ["ark.speechRate", "1.25"]]);
  const { read, requests, stop } = reader(saved);
  read("Heading", "First.", "Second.");
  saved.set("ark.voice", "removed:0");
  saved.set("ark.speechRate", "9");
  requests[0].ready();
  await tick();
  assert.equal(requests[2].voice, "system:Sam");
  assert.equal(requests[2].rate, 1.25);
  read("New reading.");
  assert.equal(requests[3].voice, "system:");
  assert.equal(requests[3].rate, 1);
  stop();
});
