// Run with node --test scripts/calculators.test.js. No Ark server or packages needed.
"use strict";
const test = require("node:test");
const assert = require("node:assert/strict");
const { evaluate, convert, units } = require("../web/units.js");
const { tools, calculate, initial } = require("../web/calculators.js");

function solve(id, values) {
  const tool = tools.find(t => t.id === id);
  const data = Object.assign(initial(tool), values);
  return calculate(tool, data).results.map(r => r.value);
}
function near(actual, expected) {
  assert.ok(Math.abs(actual - expected) < 1e-10 * Math.max(1, Math.abs(expected)), `${actual} ≠ ${expected}`);
}

test("all worked examples have steps and can be edited without changing the defaults", () => {
  for (const tool of tools) {
    const example = initial(tool, true), before = structuredClone(example);
    const output = calculate(tool, example);
    assert.ok(output.results.length && output.steps.length, tool.id);
    assert.deepEqual(example, before);
    if (example.rows) example.rows[0] = {};
    assert.deepEqual(initial(tool, true), before);
  }
});

test("battery energy, runtime, mixed prefixes and conversions", () => {
  for (const [input, value, unit] of [
    ["12 V × 100 Ah", 1200, "Wh"],
    ["(12 V × 100 Ah × 0.85) / 60 W", 17, "h"],
    ["1 kWh + 250 Wh", 1.25, "kWh"],
    ["32 °F to °C", 0, "°C"],
    ["1 US gal to L", 3.785411784, "L"],
    ["1 imp gal to L", 4.54609, "L"],
    ["2500 mAh * 5 V to Wh", 12.5, "Wh"],
    ["1 MW + 1 mW to W", 1000000.001, "W"],
    ["1 h 30 min / 3 to min", 30, "min"],
    ["-5 ft 6 in -> cm", -167.64, "cm"],
    ["1 L / 2 h to mL/min", 1000/120, "mL/min"],
    ["(2 + 3) * 2 m * 2 m to m²", 20, "m²"],
    ["1 ft - 12 inches", 0, "ft"],
    ["1 / 3 * 3", 1, ""],
  ]) {
    const out = evaluate(input);
    assert.equal(out.unit, unit);
    near(out.value, value);
  }
  assert.deepEqual(solve("convert", { amount: 32, from: "°F", to: "°C" }), [0]);
});

test("each glossary group has equivalents and unambiguous aliases", () => {
  const names = new Set();
  for (const u of units) {
    const other = units.find(v => v.group === u.group && v !== u);
    assert.ok(other && u.example, u.symbol);
    for (const name of [u.symbol, ...u.aliases]) {
      assert.ok(!names.has(name), name);
      names.add(name);
      const value = evaluate("1 " + name + " to " + other.symbol).value;
      near(convert(value, other.symbol, u.symbol), 1);
    }
  }
});

test("absolute temperature and differences have distinct rules", () => {
  near(evaluate("-40 °C to °F").value, -40);
  near(evaluate("-459.67 °F to K").value, 0);
  near(evaluate("68 °F - 10 °C to Δ°F").value, 18);
  near(evaluate("18 Δ°F + 10 °C to °C").value, 20);
  near(evaluate("20 °C - 9 Δ°F to K").value, 288.15);
  assert.throws(() => convert(1, "°C", "Δ°F"), /differences/);
  assert.throws(() => evaluate("1 °C + 2 °F"), /readings/);
  assert.throws(() => evaluate("2 °C * 3"), /differences/);
  assert.throws(() => evaluate("-1 K"), /absolute zero/);
});

test("incompatible dimensions explain the missing quantity", () => {
  assert.throws(() => evaluate("1 W + 1 Wh"), /duration/);
  assert.throws(() => evaluate("100 Ah to Wh"), /voltage/);
  assert.throws(() => evaluate("2 cups to g"), /density/);
  assert.throws(() => evaluate("1 gal to L"), /US gal or imp gal/);
  assert.throws(() => evaluate("1 kwh"), /case/);
  assert.throws(() => evaluate("1 kg to h"), /dimensions/);
});

test("parser rejects zero divisors, malformed, nonfinite and unbounded input", () => {
  assert.throws(() => evaluate("1 / (1 ft - 12 in)"), /zero/);
  for (const s of ["1 / 0", "1e309", "1e308 * 10", "alert(1)", "1 +", "1 to", "(2", "2)", "1 2", "2 m to m /"]) {
    assert.throws(() => evaluate(s), Error, s);
  }
  assert.throws(() => evaluate("(".repeat(17) + "1" + ")".repeat(17)), /16 levels/);
  assert.throws(() => evaluate("1+".repeat(64) + "1"), /128/);
  assert.throws(() => evaluate("1".repeat(513)), /512/);
});

test("pantry compares stock in the stated form and only totals supplied kcal", () => {
  const rows = [
    { name: "Oats", basis: "Dry", amount: 2, unit: "lb", portion: 2, per: "oz", daily: 1, kcal: 210 },
    { name: "Soup", basis: "Prepared", amount: 1.5, unit: "L", portion: 250, per: "mL", daily: 1 },
  ];
  const pantry = () => solve("pantry", { people: 2, days: 5, rows });
  assert.deepEqual(pantry(), ["Soup (prepared)", 3, 16, 8, 0, 6, 3, 1]);
  rows[1].kcal = 100;
  assert.equal(pantry().at(-1), 3960);
  rows[1].per = "g";
  assert.throws(pantry, /density/);
  rows[0].portion = 0;
  assert.throws(pantry, /greater than zero/);
});

test("matching depletion times and exact stock avoid phantom shortfalls", () => {
  const row = { name: "Flour", basis: "Dry", amount: 0.3, unit: "kg", portion: 100, per: "g", daily: 1 };
  const results = solve("pantry", { days: 3, rows: [row, { ...row, name: "Oats", amount: 300, unit: "g" }] });
  assert.equal(results[0], "Flour (dry), Oats (dry)");
  assert.equal(results[4], 0);
});

test("power accounts for duty, reserve, efficiency and daily production", () => {
  const row = { name: "Fan", watts: 40, duty: 25 };
  const power = rows => solve("power", { volts: 24, ah: 50, reserve: 20, eff: 75, panel: 300, sun: 3, solarEff: 80, rows });
  assert.deepEqual(power([row, { name: "Lamp", watts: 10, duty: 100 }]), [36,1200,720,20,480,720,240]);
  for (const duty of [-1, 0, 101]) assert.throws(() => power([{ ...row, duty }]), /duty cycle/i);
});

test("water keeps household pet use separate and adds reserve to storage", () => {
  const water = { people: 4, days: 5, drink: 0.5, cook: 0.25, wash: 0.5, pets: 1, reserve: 10, unit: "US gal", stock: 18 };
  assert.deepEqual(solve("water", water), [3, 6, 3, 33, 15]);
  assert.throws(() => solve("water", { stock: 10, drink: 0 }), /daily water use/);
  assert.throws(() => solve("water", { ...water, people: 1.5 }), /whole number/);
  assert.throws(() => solve("water", { ...water, stock: -1 }), /at least/);
});

test("temperature display and elapsed minutes across dates", () => {
  assert.deepEqual(solve("temperature", { reading: 37.1, unit: "°C" }), ["98.8"]);
  const start = "2024-02-28T23:55";
  assert.deepEqual(solve("elapsed", { start, end: "2024-03-01T00:10" }), ["24 h 15 min"]);
  assert.throws(() => solve("elapsed", { start, end: "2024-02-28T01:00" }), /after/);
  assert.throws(() => solve("elapsed", { start, end: "2024-02-30T00:10" }), /valid dates/);
});

test("fixed prescription counts only complete doses and complete days", () => {
  const supply = (stock, amount, times) => solve("supply", { unit: "mL", stock, amount, times });
  assert.deepEqual(supply(19, 2, 2), [4, 1]);
  assert.deepEqual(supply(0.3, 0.1, 3), [1, 0]);
  assert.throws(() => supply(12, 0, 1), /greater than zero/);
  assert.throws(() => supply(12, 1, 0), /greater than zero/);
  assert.throws(() => supply(12, 0.0005, 1), /decimal places/);
});

test("blood pressure log summarizes each column independently", () => {
  const rows = [{ top: 111, bottom: 80 }, { top: 120, bottom: 73 }, { top: 121, bottom: 72 }];
  assert.deepEqual(solve("pressure", { rows }), [117, "111–121", 75, "72–80"]);
  assert.throws(() => solve("pressure", { rows: [] }), /Add/);
});
