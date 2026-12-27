// Run with node --test scripts/calculators.test.js. No Ark server or packages needed.
"use strict";
const test = require("node:test");
const assert = require("node:assert/strict");
const { evaluate, evaluateSheet, equivalents, display, convert, units, highlight } = require("../web/units.js");
const { starters, guide } = require("../web/calculators.js");

const now = "2026-12-16T10:00:00";
function near(actual, expected) {
  assert.ok(Math.abs(actual - expected) < 1e-9 * Math.max(1, Math.abs(expected)), `${actual} ≠ ${expected}`);
}
// Every line's first result as text, with errors prefixed by "!".
function sheet(text) {
  return evaluateSheet(text, { now }).lines.map(l => l.kind === "error" ? "! " + l.error : l.values ? display(l.values[0]) : "");
}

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
    ["1 L / 2 h to mL/min", 1000 / 120, "mL/min"],
    ["(2 + 3) * 2 m * 2 m to m²", 20, "m²"],
    ["1 ft - 12 inches", 0, "ft"],
    ["1 / 3 * 3", 1, ""],
    ["5 kg * 2 m / s^2", 10, "N"],
    ["60 mph to km/h", 96.56064, "km/h"],
    ["2 kPa to Pa", 2000, "Pa"],
    ["3 GiB to MiB", 3072, "MiB"],
    ["1 kwh to Wh", 1000, "Wh"],
    ["30 mpg to L/100 km", 7.840486111, "L/100 km"],
  ]) {
    const out = evaluate(input, { now });
    assert.equal(out.unit, unit, input);
    near(out.value, value);
  }
});

test("each glossary unit converts both ways and every alias is unique", () => {
  const names = new Set();
  for (const u of units) {
    const other = units.find(v => v.group === u.group && v !== u);
    assert.ok(other && u.example, u.symbol);
    for (const name of [u.symbol, ...u.aliases]) {
      assert.ok(!names.has(name), name);
      names.add(name);
    }
    const n = u.kind ? 300 : 1;
    near(convert(convert(n, u.symbol, other.symbol), other.symbol, u.symbol), n);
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
  assert.throws(() => evaluate("2 mw"), /mW or MW/);
  assert.throws(() => evaluate("1 kg to h"), /mass and time/);
});

test("parser rejects zero divisors, malformed, nonfinite and unbounded input", () => {
  assert.throws(() => evaluate("1 / (1 ft - 12 in)"), /zero/);
  for (const s of ["1 / 0", "1e309", "1e308 * 10", "alert(1)", "1 +", "1 to", "(2", "2)", "1 2", "2 m to m /", "2027-02-30"]) {
    assert.throws(() => evaluate(s, { strict: true }), Error, s);
  }
  assert.throws(() => evaluate("(".repeat(17) + "1" + ")".repeat(17)), /16 levels/);
  assert.throws(() => evaluate("1+".repeat(200) + "1"), /256/);
  assert.throws(() => evaluate("1".repeat(1001)), /1,000/);
});

test("variables carry down a sheet and errors name the line that failed", () => {
  assert.deepEqual(sheet("stock = 36 L\nuse = 13 L/day\nstock / use to days\nx = 1 +\nx * 2\nstok"), [
    "36 L", "13 L/day", "2.76923 days", "! The line ends early. Finish the expression.",
    "! “x” has a problem on line 4.", "! Unknown name “stok”. Define it first, like stok = 5 kg.",
  ]);
  assert.deepEqual(sheet("Runtime: 1200 Wh / 60 W\n# Notes\nh = 2 m\nh * 3\n10 h"), ["20 h", "", "2 m", "6 m", "10 h"]);
});

test("counted things become their own units and cancel, but never convert", () => {
  assert.deepEqual(sheet("eggs = 3 dozen eggs\nuse = 2 eggs/day\neggs / use\n1 egg\nuse to g/day"), [
    "36 eggs", "2 eggs/day", "18 days", "1 egg", "! “eggs” is counted on one side only (eggs/day and g/day). Leave it out, or divide by it.",
  ]);
  assert.deepEqual(sheet("people = 3 people\ndrink = 2 L/person/day\npeople * drink\nstock = 36 L\nstock / people"), [
    "3 people", "2 L/person/day", "6 L/day", "36 L", "12 L/person",
  ]);
  const r = evaluateSheet("3 tablets", { strict: true }).lines[0];
  assert.equal(r.kind, "error", "search must not invent units");
});

test("defined units have a size, and names can't shadow built-ins", () => {
  assert.deepEqual(sheet("unit cup_rice = 185 g\n2 cup_rice to kg\n1 kg to cup_rice\nunit serving\n3 servings + 1 serving\nunit kg = 2 g\npi = 3"), [
    "1 cup_rice", "0.37 kg", "5.40541 cup_rice", "1 serving", "4 servings",
    "! “kg” is already a unit. Choose another name.", "! “pi” is a built-in name. Choose another variable name.",
  ]);
});

test("percentages, dates, lists, functions and totals", () => {
  assert.deepEqual(sheet([
    "25% of 80 kg", "80 kg + 15%", "80 kg - 25%", "3 / 4 as %", "30 cm as % of 1 m",
    "today + 90 days", "2027-03-01 - today", "2027-01-31 + 1 month", "2028-02-29 + 1 year",
    "x = [128, 132, 125] mmHg", "mean(x)", "median(x)", "range(x)", "count(x)", "x + 2 mmHg",
    "sqrt(9 m^2)", "round(2.6 days)", "round(1.234 kg, 0.05 kg)", "sin(30°)", "asin(0.5)", "max(2 m, 150 cm)",
    "", "4.50 USD", "3 USD", "total", "ans * 2", "1/2 cup + 1 ½ cups to mL", "170 cm to ft in",
  ].join("\n")), [
    "20 kg", "92 kg", "60 kg", "75%", "30%",
    "Tue, Mar 16, 2027", "75 days", "Sun, Feb 28, 2027", "Wed, Feb 28, 2029",
    "[128, 132, 125] mmHg", "128.333 mmHg", "128 mmHg", "7 mmHg", "3", "[130, 134, 127] mmHg",
    "3 m", "3 days", "1.25 kg", "0.5", "30°", "2 m",
    "", "4.5 USD", "3 USD", "7.5 USD", "15 USD", "473.176 mL", "5 ft 6.92913 in",
  ]);
});

test("a unit that is one thing per another leaves the first when the other cancels", () => {
  assert.deepEqual(sheet("rho = 0.997 g/cm3\nvol = 2000 mL\nvol * rho\n1 US gal * rho to g\nspeed = 60 km/h\nspeed * 2 h\n5 m/s * 10 s\n100 km / speed").slice(2),
    ["1.994 kg", "3,774.06 g", "60 km/h", "120 km", "50 m", "1.66667 h"]);
  assert.deepEqual(sheet("loss = 12 W/°C\nloss * 20 Δ°C\n0.07 kg/m3 per °C * 5 Δ°C"), ["12 W/Δ°C", "240 W", "0.35 kg/m³"], "per degree is per degree of difference");
});

test("a unit name written as one word is the unit, as tables print it", () => {
  assert.deepEqual(sheet("fuel = 10 US gal\nfuel * 91600 BTU/USgal\n2 impgal to L\n12 sqft * 3\n4 usgals"),
    ["10 US gal", "916,000 BTU", "9.09218 L", "36 ft²", "4 usgals"]);
});

test("a conversion done by hand as well as by “to” is pointed out", () => {
  const notes = text => evaluateSheet(text, { now }).lines.map(l => l.note || "");
  const twice = notes("fuel = 3000 BTU/day\nburner = 10000 BTU/h\n(fuel / burner) * 60 to min\nfuel / burner to min\n3 h * 60 to min\n90 min / 60 to h\n5 US gal * 3.785 to L\nx = (fuel / burner) * 60\nx to min\n2 days * 24");
  assert.match(twice[2], /× 60 in it and then converts h\/day to min\/day.*Leave out the × 60/);
  assert.equal(twice[3], "");
  assert.match(twice[4], /converts h to min/);
  assert.match(twice[5], /÷ 60 in it and then converts min to h/);
  assert.match(twice[6], /× 3\.785 in it and then converts US gal to L/);
  assert.match(twice[7], /still counted in h\/day, so it is 60 times off/, "without “to” the unit never changed");
  assert.match(twice[8], /conversion is done twice/, "and converting that later converts it twice");
  assert.match(twice[9], /× 24 in it.*If 24 counts something, give it a unit/);
  assert.deepEqual(notes("4 * 60 min to h\n30 min/day * 7 days\n45 min * 3\n60 drops/min * 60 min to drops\nt = 3 h * 60 to min\nt / 2 to h\n2 kg * 60\n12 V * 100 Ah to Wh\n250 mL * 4 to L"),
    ["", "", "", "", twice[4], "", "", "", ""], "a count, a factor with its unit, or another unit's factor is left alone");
});

test("results show in the units people wrote and offer convertible alternatives", () => {
  assert.equal(evaluate("60 W * 24 h/day").text, "1,440 Wh/day");
  assert.equal(evaluate("5 h/day * 8 W").text, "40 Wh/day", "a rate written with a unit word stays a rate");
  assert.deepEqual(sheet("burner = 10000 BTU/h\ncook = 45 min/day\nburner * cook\ncook * burner\nflow = 2 L/min\nflow * 10 min/day").slice(2),
    ["7,500 BTU/day", "7,500 BTU/day", "2 L/min", "20 L/day"], "minutes a day of an hourly rate is an amount a day");
  assert.deepEqual(sheet("fuel = 2400 BTU/day\nburner = 1200 BTU/h\nfuel / burner\nfuel / burner to min\n1200 Wh/day / 60 W\n40 h/week / (8 h/day)\n100 h / (fuel / burner)\n90 min / 3 days\n90 min / 3 days * 1 week").slice(2),
    ["2 h/day", "120 min/day", "20 h/day", "5 days/week", "50 days", "30 min/day", "210 min"], "time out of a day is a rate, not a share of the day");
  for (const [input, text] of [["100 km/h / (30 m/s)", "0.925926"], ["7 L/day / (14 L/week)", "3.5"], ["90 min / 2 h", "0.75"], ["3 days / 1 week", "0.428571"], ["8 h / 1 day to %", "33.3333%"]]) {
    assert.equal(evaluate(input).text, text, "other like quantities still cancel to a number");
  }
  assert.match(evaluateSheet("spare = 90 min / 3 days\nspare - 20 min").lines[1].error, /per day and the other is not \(min\/day and min\).*like 20 min\/day/);
  const failed = evaluateSheet("coffee = 750 BTU\nfood = 2400 BTU/day\nuse = coffee + food\n30000 BTU / use\nuse").lines;
  assert.match(failed[2].error, /\(BTU and BTU\/day\)/);
  assert.match(failed[2].error, /An amount used every day needs \/day as well, like 750 BTU\/day/);
  assert.match(failed[3].error, /“use” has a problem on line 3/, "a name that failed is not taken for a thing to count by");
  assert.match(failed[4].error, /“use” has a problem on line 3/);
  assert.equal(evaluate("12 h/day to %").text, "50%");
  assert.equal(evaluate("2 weeks / 3 days").text, "4.66667", "dividing by an amount cancels");
  assert.match(evaluateSheet("light = 4 lights * 8 W\nlight + 1 W").lines[1].error, /“lights” is counted on one side only/);
  assert.equal(evaluate("2 L/person/day * 3 people").text, "6 L/day");
  assert.ok(equivalents(evaluate("1000 BTU / 100 W").quantity).some(e => e.text === "2.93071 h"));
  for (const [input, text] of [["1650 kcal/lb", "1,650 kcal/lb"], ["2 mg/L", "2 mg/L"], ["25 lb * 1650 kcal/lb", "41,250 kcal"],
    ["41250 kcal / (5 people * 2000 kcal/person/day)", "4.125 days"], ["150 Wh/km", "150 Wh/km"]]) assert.equal(evaluate(input).text, text, input);
  assert.equal(evaluate("340 mi / 28 mpg * 3.8 USD/US gal").text, "46.1429 USD");
  assert.equal(evaluate("3.80 USD/US gal").text, "3.8 USD/US gal");
  const eq = equivalents(evaluate("2.76923 days").quantity).map(e => e.text);
  assert.ok(eq.includes("66.4615 h") && eq.some(t => /^2 days 18 h/.test(t)), eq.join(", "));
  const temps = equivalents(evaluate("100 °C").quantity).map(e => e.text);
  assert.deepEqual(temps, ["212 °F", "373.15 K"]);
  for (const e of equivalents(evaluate("13 L/day").quantity)) assert.match(e.text, /\/(day|h|min|week|month|year|s)$/, e.text);
  assert.ok(!equivalents(evaluate("2 per day").quantity).some(e => /Hz|rpm/.test(e.text)), "a rate per day isn't a frequency");
  assert.deepEqual(equivalents(evaluate("50 Hz").quantity).map(e => e.text), ["3,000 rpm"]);
  const doses = evaluateSheet("dose = 5 mL\nn = 2 per day\nlasts = 100 mL / (dose * n)\ntoday + lasts\ntoday + 10\ntoday + lasts to days");
  assert.equal(display(doses.lines[2].values[0]), "10 days");
  assert.match(doses.lines[4].error, /plain number to a date/);
  assert.match(doses.lines[5].error, /Leave out the “to …” part/);
});

test("highlighting reads each word the way the line is worked out", () => {
  const text = [
    "# Food", "eggs = 3 dozen eggs # a note", "m = 3 kg", "Lasts: eggs / (2 eggs/day) to weeks", "2 m + m", "170 cm to ft in",
    "5 ft 6 in in cm", "unit cup_rice = 185 g", "sqrt(9 m^2) + 30 min", "today + 2 US gal / (1 L/day)",
  ].join("\n");
  const lines = highlight(text, evaluateSheet(text));
  const kinds = lines.map(l => l.filter(([k]) => k).map(([k, t]) => `${t.trim()}:${k}`).join(" "));
  assert.deepEqual(kinds, [
    "# Food:head",
    "eggs:var =:op 3:num dozen:unit eggs:own # a note:note",
    "m:var =:op 3:num kg:unit",
    "Lasts::label eggs:var /:op (:op 2:num eggs:own /:op day:unit ):op to:kw weeks:unit",
    "2:num m:unit +:op m:var",
    "170:num cm:unit to:kw ft:unit in:unit",
    "5:num ft:unit 6:num in:unit in:kw cm:unit",
    "unit:kw cup_rice:own =:op 185:num g:unit",
    "sqrt:fn (:op 9:num m:unit ^:op 2:num ):op +:op 30:num min:unit",
    "today:const +:op 2:num US gal:unit /:op (:op 1:num L:unit /:op day:unit ):op",
  ]);
  lines.forEach((l, n) => assert.equal(l.map(([, t]) => t).join(""), text.split("\n")[n], "pieces rebuild the line exactly"));
  assert.deepEqual(highlight("1 + @", null)[0].map(([, t]) => t).join(""), "1 + @", "unreadable text still shows");
});

test("every guide example works, and fails only where it means to", () => {
  assert.equal(new Set(guide.map(g => g.id)).size, guide.length);
  for (const g of guide) {
    assert.ok(g.title && g.intro && g.example, g.id);
    evaluateSheet(g.example).lines.forEach((l, n) => {
      assert.equal(l.kind === "error", (g.errors || []).includes(n), `${g.id} line ${n + 1}: ${l.error || "works but should fail"}`);
    });
    for (const t of [g.intro, ...(g.notes || [])]) assert.equal((t.match(/`/g) || []).length % 2, 0, `${g.id}: unpaired backtick`);
  }
});

test("every starter sheet works out without errors", () => {
  const ids = new Set();
  for (const s of starters) {
    assert.ok(!ids.has(s.id) && s.title && s.purpose && s.icon, s.id);
    ids.add(s.id);
    const lines = evaluateSheet(s.text, { now }).lines;
    lines.forEach((l, n) => assert.notEqual(l.kind, "error", `${s.id} line ${n + 1}: ${l.error}`));
    assert.ok(lines.filter(l => l.values).length >= 5, s.id);
  }
  const water = sheet(starters.find(s => s.id === "water").text).filter(Boolean);
  assert.ok(water.includes("2.76923 days") && water.includes("29 L") && water.includes("17.1712 US gal"), water.join(" | "));
  const power = evaluateSheet(starters.find(s => s.id === "power").text, { now }).lines.find(l => l.label === "Runtime");
  assert.deepEqual(power.values.map(v => display(v)), ["13.6 h", "0.566667 days"]);
});

test("independent unit defaults affect displayed answers without rewriting the calculation", () => {
  const imperial = { temperature: true, distance: false, other: true };
  const answer = text => evaluate(text, { imperial, strict: true }).text;
  assert.equal(answer("20 °C"), "68 °F");
  assert.equal(answer("20 °C - 10 °C"), "18 Δ°F");
  assert.equal(answer("1 mi"), "1.60934 km");
  assert.equal(answer("60 mph"), "96.5606 km/h");
  assert.equal(answer("1 kg"), "2.20462 lb");
  assert.equal(answer("4.54609 L"), "1 imp gal");
  assert.equal(answer("4.54609 L to US gal"), "1.20095 US gal");
  assert.equal(answer("32 °F to °C"), "0 °C");
  assert.equal(answer("1 kg as g"), "1,000 g");
  assert.equal(answer("5 km to mi"), "3.10686 mi");
  const sheet = evaluateSheet("load = 1 kg\nload + 1 kg\nans to kg, g\nunit crate = 2 kg\n3 crate", { imperial });
  assert.equal(display(sheet.vars.get("load")), "1 kg");
  assert.equal(display(sheet.lines[1].value), "4.40925 lb");
  assert.deepEqual(sheet.lines[2].values.map(q => display(q)), ["2 kg", "2,000 g"]);
  assert.equal(display(sheet.lines[4].value), "3 crates");
  imperial.temperature = imperial.other = false;
  imperial.distance = true;
  assert.equal(answer("32 °F"), "0 °C");
  assert.equal(answer("1609.344 m"), "5,280 ft");
  assert.equal(answer("1 lb"), "0.453592 kg");
  assert.equal(answer("3 ft * 5 ft"), "1.39355 m²");
});
