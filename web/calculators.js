// Calculator definitions and arithmetic are independent of the screen and storage.
"use strict";
const arkCalculators = (({ units, convert, evaluate, format, difference }) => {
  const number = (key, label, value = "", limits = {}) => ({ key, label, value, type: "number", min: 0, ...limits });
  const positive = (key, label, value, limits) => number(key, label, value, { positive: true, ...limits });
  const count = (key, label, value) => positive(key, label, value, { integer: true });
  const choice = (key, label, options, value = options[0]) => ({ key, label, type: "select", options, value });
  const name = label => ({ key: "name", label, type: "text", value: "" });
  const people = count("people", "People", 1), days = count("days", "Days to cover", 7);
  const nist = "NIST Special Publication 811, Appendix B, conversion factors. US kitchen measures use the customary cup (1/16 US gallon).";
  const labelSource = "FDA, How to Understand and Use the Nutrition Facts Label.";
  const prescription = "FDA, Use Medicines Wisely. Follow your prescription label and ask your pharmacist about changes.";
  const fmt = n => format(n, 5);
  const result = (label, value, unit = "") => ({ label, value, unit });

  function defaults(fields) {
    return Object.fromEntries(fields.map(f => [f.key, f.value]));
  }
  function initial(tool, example = false) {
    const values = defaults(tool.fields);
    if (tool.rows) values.rows = [defaults(tool.rows.fields)];
    if (example) Object.assign(values, tool.example);
    if (values.rows) values.rows = values.rows.map(r => ({ ...defaults(tool.rows.fields), ...r }));
    return values;
  }
  function read(fields, raw, group, row) {
    const values = {};
    for (const f of fields) {
      const s = String(raw[f.key] ?? "").trim();
      const label = group ? `${group} ${row + 1} · ${f.label}` : f.label;
      const fail = message => { throw Object.assign(Error(message), { key: f.key, row }); };
      if (!s && !f.optional) fail(`Enter ${label}.`);
      if (f.options && !f.options.includes(s)) fail(`Choose ${label} from the list.`);
      if (f.type === "number" && s) {
        const n = Number(s);
        if (!/^[+-]?(?:\d+\.?\d*|\.\d+)(?:e[+-]?\d+)?$/i.test(s) || !Number.isFinite(n)) fail(`Check ${label}. Enter a finite number.`);
        if (f.integer && !Number.isSafeInteger(n)) fail(`${label} must be a whole number.`);
        if (f.positive && n <= 0) fail(`${label} must be greater than zero.`);
        if (n < f.min || n > f.max) fail(`${label} must be ${f.max == null ? "at least " + f.min : "between " + f.min + " and " + f.max}.`);
        values[f.key] = n;
      } else values[f.key] = s;
    }
    return values;
  }
  function calculate(tool, raw) {
    const values = read(tool.fields, raw);
    if (tool.rows) {
      if (!raw.rows?.length) throw Error(`Add a ${tool.rows.label.toLowerCase()}.`);
      values.rows = raw.rows.map((r,i) => read(tool.rows.fields, r, tool.rows.label, i));
    }
    const output = tool.solve(values);
    for (const r of output.results) if (typeof r.value === "number" && !Number.isFinite(r.value)) throw Error("Check the size of the numbers.");
    return output;
  }

  const foodUnits = ["g", "kg", "lb", "oz", "US cup", "metric cup", "mL", "L", "items"];
  const pantry = {
    id: "pantry", title: "Pantry", icon: "leaf", guide: "agriculture", guideTitle: "Growing food",
    terms: "groceries food rice stock meals shopping shortfall calories servings dry prepared",
    purpose: "Find the first staple to run out and how much to buy.",
    fields: [people, days],
    rows: { label: "Staple", fields: [name("Food"), choice("basis", "Measured as", ["Dry", "Prepared", "As sold"]),
      number("amount", "On hand"), choice("unit", "Stock unit", foodUnits),
      positive("portion", "Serving size"), choice("per", "Serving unit", foodUnits),
      positive("daily", "Servings/person/day", 1), number("kcal", "kcal/serving (optional)", "", { optional: true })] },
    example: { people: 2, days: 7, rows: [
      { name: "Rice", amount: 1, unit: "kg", portion: 50, daily: 2 },
      { name: "Beans", amount: 600, portion: 50 },
    ] },
    how: "Weigh usable stock or read the package. Match the serving and label Calories to the same form, dry or prepared. Enter each staple once, then round shopping amounts up to package sizes.",
    formula: "Servings = stock ÷ serving size. Days = servings ÷ daily household servings. Shopping shortfall = target quantity minus stock, with a minimum of zero.",
    interpretation: "The first staple to run out limits this menu. The shopping list assumes the same portions each day.",
    limits: "Cooking changes weight and volume. Keep dry and prepared stock separate. This ignores spoilage, substitutions and dietary needs. Total kcal appears only with every label filled in.",
    sources: [labelSource, nist],
    solve({ people, days, rows }) {
      const results = [], steps = [];
      let first, names = [], calories = 0;
      for (const r of rows) {
        const label = `${r.name} (${r.basis.toLowerCase()})`;
        if ((r.unit === "items") !== (r.per === "items")) throw Error(`${label} needs matching item counts or measured amounts.`);
        const portion = r.unit === r.per ? r.portion : convert(r.portion, r.per, r.unit);
        const servings = r.amount / portion, use = people * r.daily, left = servings / use;
        const need = days * use * portion, short = Math.max(0, difference(need, r.amount));
        const comparison = first == null ? -1 : difference(left, first);
        if (comparison < 0) { first = left; names = []; }
        if (comparison <= 0) names.push(label);
        results.push(result(label, servings, "servings"), result("Days left", left, "days"), result("Buy", short, r.unit));
        steps.push(`${label} · ${fmt(r.amount)} ${r.unit} ÷ ${fmt(r.portion)} ${r.per} per serving = ${fmt(servings)} servings`,
          `${people} × ${fmt(r.daily)} = ${fmt(use)} servings/day. ${fmt(servings)} ÷ ${fmt(use)} = ${fmt(left)} days`,
          `${days} days × ${fmt(use)} servings/day × ${fmt(portion)} ${r.unit}/serving = ${fmt(need)} ${r.unit}. Less ${fmt(r.amount)} ${r.unit} on hand leaves ${fmt(short)} ${r.unit} to buy.`);
        if (r.kcal !== "") {
          calories += servings * r.kcal;
          steps.push(`${fmt(servings)} servings × ${fmt(r.kcal)} kcal/serving = ${fmt(servings * r.kcal)} kcal`);
        }
      }
      results.unshift(result("First depleted", names.join(", ")), result("Menu lasts", first, "days"));
      if (rows.every(r => r.kcal !== "")) results.push(result("Total on hand", calories, "kcal"));
      return { results, steps };
    },
  };
  const power = {
    id: "power", title: "Power", icon: "bolt", guide: "power", guideTitle: "Power systems",
    terms: "battery watt amp voltage energy inverter solar loads power station runtime duty",
    purpose: "Estimate battery runtime and compare daily loads with solar output.",
    fields: [positive("volts", "Nominal voltage (V)"), positive("ah", "Capacity (Ah)"),
      positive("eff", "Output efficiency (%)", 85, { max: 100 }), number("reserve", "Keep in reserve (%)", 0, { max: 100 }),
      number("panel", "Solar array (W)", 0), number("sun", "Peak sun hours/day", 0, { max: 24 }),
      number("solarEff", "Solar to load (%)", 80, { max: 100 })],
    rows: { label: "Load", fields: [name("Device"), positive("watts", "Running power (W)"), number("duty", "Duty cycle (%)", 100, { max: 100 })] },
    example: { volts: 12, ah: 100, panel: 200, sun: 4, rows: [
      { name: "Light", watts: 10 }, { name: "Cooler", watts: 100, duty: 50 },
    ] },
    how: "Read V and Ah at the same battery voltage. Measure each running load and enter the percent of time it runs (6 h/day is 25%). Use local equivalent hours of full sun and estimate losses through to the devices. Leave solar watts at zero for no panels.",
    formula: "Usable Wh = V × Ah × efficiency × fraction outside reserve. Runtime = usable Wh ÷ average W. Solar Wh/day = panel W × peak sun hours/day × delivered fraction.",
    interpretation: "Runtime excludes charging. A negative daily balance draws down storage. A surplus may arrive when storage is full.",
    limits: "Assumes a full battery, repeating use and steady conditions. Efficiency defaults are examples. Cold, aging, shade, idle draw and short cycles can change the result.",
    caution: "Motors can briefly need much more power to start. Wh alone cannot confirm compatibility. Check the manuals for voltage, waveform, continuous watts and simultaneous startup surge watts and duration.",
    sources: ["US Department of Energy, Estimating Appliance and Home Electronic Energy Use.", "National Renewable Energy Laboratory, PVWatts Calculator documentation.", "Ready.gov, Power Outages. See also the battery and load manufacturers’ manuals."],
    solve({ volts, ah, eff, reserve, panel, sun, solarEff, rows }) {
      const energy = volts * ah, usable = energy * (1 - reserve / 100) * (eff / 100);
      const steps = [`${volts} V × ${ah} Ah = ${fmt(energy)} Wh`, `${fmt(energy)} Wh × (1 − ${reserve}%) × ${eff}% = ${fmt(usable)} Wh usable`];
      let avg = 0;
      for (const r of rows) {
        const load = r.watts * (r.duty / 100);
        avg += load;
        steps.push(`${r.name} · ${r.watts} W × ${r.duty}% = ${fmt(load)} W average`);
      }
      if (!avg) throw Error("At least one load must have a duty cycle above zero to estimate runtime.");
      const hours = usable / avg, daily = avg * 24, solar = panel * sun * (solarEff / 100);
      const balance = difference(solar, daily);
      steps.push(`${fmt(usable)} Wh ÷ ${fmt(avg)} W = ${fmt(hours)} h`, `${fmt(avg)} W × 24 h/day = ${fmt(daily)} Wh/day`,
        `${panel} W × ${sun} h/day × ${solarEff}% = ${fmt(solar)} Wh/day`,
        `${fmt(solar)} − ${fmt(daily)} = ${fmt(balance)} Wh/day`);
      return { results: [result("Battery runtime", hours, "h"), result("Nominal energy", energy, "Wh"),
        result("Usable energy", usable, "Wh"), result("Average load", avg, "W"), result("Daily use", daily, "Wh/day"),
        result("Solar delivered", solar, "Wh/day"), result("Daily balance", balance, "Wh/day")], steps };
    },
  };
  const water = {
    id: "water", title: "Water", icon: "droplet", guide: "water", guideTitle: "Water systems & filtration",
    terms: "drinking storage cooking hygiene washing gallons liters pets supply reserve",
    purpose: "Plan water storage and see how long your supply will last.",
    fields: [choice("unit", "All volumes in", ["L", "US gal", "imp gal"]), number("stock", "Stored volume"),
      people, days, number("drink", "Drinking/person/day"), number("cook", "Cooking/person/day", 0),
      number("wash", "Hygiene/person/day", 0), number("pets", "All pets/day", 0), number("reserve", "Extra reserve (%)", 0)],
    example: { people: 3, days: 4, stock: 36, drink: 2, cook: 1, wash: 1, pets: 1, reserve: 25 },
    how: "Measure usable containers in one unit. Estimate separate daily amounts for each person and a single total for pets. Add extra storage for uncertainty. Example volumes are for arithmetic only.",
    formula: "Daily use = people × (drinking + cooking + hygiene) + pets. Storage target = days × daily use × (1 + reserve %).",
    interpretation: "Days of supply uses all stored water. The reserve increases the storage target only. Fill the gap before relying on this plan.",
    limits: "Do not add washing or cooking twice if your starting estimate already covers them. Heat, illness and individual needs can change use.",
    caution: "Volume cannot establish water safety. Follow local drinking water advisories and check treatment guidance separately.",
    sources: ["Ready.gov, Water (ready.gov/water).", "CDC, How to Create and Store an Emergency Water Supply, and How to Make Water Safe in an Emergency."],
    solve({ unit, stock, people, days, drink, cook, wash, pets, reserve }) {
      const use = people * (drink + cook + wash) + pets;
      if (!use) throw Error("Enter some daily water use.");
      const base = days * use, extra = base * (reserve / 100), target = base + extra, gap = Math.max(0, difference(target, stock));
      return { results: [result("Supply lasts", stock / use, "days"), result("Daily use", use, unit + "/day"),
        result("Extra reserve", extra, unit), result("Storage target", target, unit), result("Still needed", gap, unit)],
        steps: [`${people} × (${drink} + ${cook} + ${wash}) + ${pets} = ${fmt(use)} ${unit}/day`,
          `${stock} ${unit} ÷ ${fmt(use)} ${unit}/day = ${fmt(stock/use)} days`,
          `${days} days × ${fmt(use)} ${unit}/day = ${fmt(base)} ${unit}`,
          `${fmt(base)} ${unit} + ${reserve}% of ${fmt(base)} ${unit} = ${fmt(target)} ${unit}`,
          `max(0, ${fmt(target)} − ${stock}) = ${fmt(gap)} ${unit}`] };
    },
  };

  const health = {
    category: "Health", icon: "medical", guide: "first-aid", guideTitle: "First aid",
    caution: "For record keeping only. Ask a health professional about symptoms or medication decisions.",
  };
  const temperature = {
    ...health, id: "temperature", title: "Body temperature", terms: "thermometer Fahrenheit Celsius fever",
    purpose: "Convert a thermometer reading between Celsius and Fahrenheit.",
    fields: [number("reading", "Reading", "", { min: -Infinity }), choice("unit", "Scale", ["°F", "°C"])],
    example: { reading: 98.6 },
    how: "Copy the displayed number and scale from your thermometer. Keep the time and measurement site with the converted reading.",
    formula: "°C = (°F − 32) × 5/9. °F = °C × 9/5 + 32.",
    interpretation: "The converted reading is rounded to a tenth of a degree.",
    limits: "Changing scale cannot correct for measurement site or instrument accuracy.",
    sources: [nist, "MedlinePlus Medical Encyclopedia, Temperature measurement."],
    solve({ reading, unit }) {
      const to = unit === "°F" ? "°C" : "°F", value = convert(reading, unit, to);
      const math = to === "°C" ? `(${reading} − 32) × 5/9` : `${reading} × 9/5 + 32`;
      return { results: [result("Converted reading", value.toFixed(1), to)], steps: [`${reading} ${unit} · ${math} ≈ ${value.toFixed(1)} ${to}`] };
    },
  };
  function minutes(s) {
    const ms = Date.parse(s + ":00Z");
    if (!/^\d{4}-\d\d-\d\dT\d\d:\d\d$/.test(s) || !Number.isFinite(ms) || new Date(ms).toISOString().slice(0,16) !== s) {
      throw Error("Use valid dates and times to the minute.");
    }
    return ms / 60000;
  }
  const elapsed = {
    ...health, id: "elapsed", title: "Elapsed time", icon: "clock", terms: "event interval hours minutes date time",
    purpose: "Measure the gap between two recorded events.",
    fields: ["Start", "End"].map(label => ({ key: label.toLowerCase(), label, type: "datetime-local", value: "" })),
    example: { start: "2026-04-11T22:40", end: "2026-04-12T01:15" },
    how: "Copy both dates and times from your notes. For travel or clock changes, convert both to UTC first.",
    formula: "Elapsed minutes = end − start. Each full hour is 60 minutes.",
    interpretation: "Use this interval alongside the original timestamps in your notes.",
    limits: "Both times must use the same UTC offset. Each day counts as 24 hours.",
    sources: ["NIST Special Publication 811, Table 6, units of time."],
    solve({ start, end }) {
      const total = minutes(end) - minutes(start);
      if (total < 0) throw Error("End must come after or at the start. Check the date for overnight events.");
      const interval = `${Math.floor(total/60)} h ${total%60} min`;
      return { results: [result("Elapsed time", interval)], steps: [`${end.replace("T"," ")} − ${start.replace("T"," ")} = ${total} min = ${interval}`] };
    },
  };
  const supply = {
    ...health, id: "supply", title: "Prescription supply", terms: "medicine medication refill tablets capsules doses schedule days",
    purpose: "Count full days covered by an existing prescription.",
    fields: [choice("unit", "Stock and dose unit", ["tablets", "capsules", "mL", "puffs"]),
      number("stock", "Remaining quantity"), positive("amount", "Prescribed quantity/dose"), count("times", "Prescribed doses/day")],
    example: { unit: "mL", stock: 80, amount: 2.5, times: 3 },
    how: "Check remaining stock and copy your existing fixed schedule from the label. Use the same product, strength and unit for both amounts. Contact your pharmacy early about refills.",
    formula: "Full doses = remaining quantity ÷ prescribed quantity per dose, rounded down. Full days = full doses ÷ doses per day, rounded down.",
    interpretation: "Only complete days count. Any extra full doses are shown separately.",
    limits: "Use up to three decimal places. Assumes identical doses every day. Unsuitable for changing or as-needed schedules. Never change your dose or timing based on this estimate.",
    sources: [prescription],
    solve({ unit, stock, amount, times }) {
      // Count in thousandths to avoid losing a dose to binary rounding (0.3/0.1).
      function thousandths(n) {
        const k = Math.round(n * 1000);
        if (!Number.isSafeInteger(k) || k / 1000 !== n) throw Error("Use quantities with at most three decimal places and check the unit.");
        return k;
      }
      const doses = Math.floor(thousandths(stock) / thousandths(amount)), full = Math.floor(doses / times);
      return { results: [result("Full days", full, "days"), result("Extra full doses", doses % times)],
        steps: [`${stock} ${unit} ÷ ${amount} ${unit}/dose gives ${doses} full doses`, `${doses} doses ÷ ${times} doses/day gives ${full} full days and ${doses%times} extra doses`] };
    },
  };
  const pressure = {
    ...health, id: "pressure", title: "Blood pressure log", terms: "blood pressure systolic diastolic log average measurements mmHg",
    purpose: "Summarize paired readings with averages and ranges.",
    fields: [], rows: { label: "Reading", fields: [count("top", "Systolic (mmHg)"), count("bottom", "Diastolic (mmHg)")] },
    example: { rows: [{ top: 118, bottom: 76 }, { top: 124, bottom: 82 }] },
    how: "Copy the upper and lower numbers from each monitor reading into one row. Keep comparable readings together. Share the original log with your clinician.",
    formula: "Mean = sum of each column ÷ number of readings. Range = lowest through highest.",
    interpretation: "Each entry has equal weight. Averages are rounded to whole mmHg.",
    limits: "A summary can hide individual changes and does not assess your health.",
    sources: ["American Heart Association, Home Blood Pressure Monitoring."],
    solve({ rows }) {
      const results = [], steps = [];
      for (const [key, label] of [["top","Systolic"], ["bottom","Diastolic"]]) {
        const values = rows.map(r => r[key]), sum = values.reduce((a,b) => a+b, 0), avg = Math.round(sum/rows.length);
        results.push(result(label + " mean", avg, "mmHg"), result(label + " range", Math.min(...values) + "–" + Math.max(...values), "mmHg"));
        steps.push(`${label} · (${values.join(" + ")}) ÷ ${rows.length} = ${sum} ÷ ${rows.length} ≈ ${avg} mmHg`);
      }
      return { results, steps };
    },
  };

  const symbols = units.map(u => u.symbol);
  const converter = {
    category: "Units", id: "convert", title: "Unit converter", icon: "sliders", terms: "convert conversion equivalents metric imperial US",
    purpose: "Convert a single measurement between compatible units.",
    fields: [number("amount", "Quantity", 1, { min: -Infinity }), choice("from", "From", symbols, "US gal"), choice("to", "To", symbols, "L")],
    example: { amount: 32, from: "°F", to: "°C" },
    how: "Read the unit printed next to the number. Select the matching symbol and a target unit. Use Δ for a change in temperature.",
    formula: "Subtract the source offset, multiply by the ratio of unit sizes, then add the target offset.",
    interpretation: "Use the converted quantity in place of the original. Only displayed numbers are rounded.",
    limits: "Plain cups, spoons and fluid ounces use US customary measures. Check the markings on your container.",
    sources: [nist],
    solve({ amount, from, to }) {
      const value = convert(amount, from, to);
      const a = units.find(u => u.symbol === from), b = units.find(u => u.symbol === to);
      const math = `(${amount} − ${a.offset}) × ${format(a.scale/b.scale)} + ${b.offset}`;
      return { results: [result("Converted quantity", value, to)], steps: [`${amount} ${from} = ${math} ≈ ${format(value)} ${to}`] };
    },
  };
  const scratch = {
    category: "Units", id: "scratch", title: "Unit scratchpad", icon: "pencil", terms: "arithmetic mixed units expression parentheses math",
    purpose: "Combine measurements and choose a target unit.",
    fields: [{ key: "expression", label: "Expression", type: "textarea", value: "", placeholder: "1 kWh + 250 Wh to kWh" }],
    example: { expression: "(12 V × 100 Ah × 0.85) / 60 W to h" },
    how: "Copy symbols from the glossary, preserving case (mW and MW differ). Try “5 ft 6 in to cm” or “1 L / 2 h to mL/min”. For a temperature change, try “72 °F − 68 °F to Δ°C”.",
    formula: "Use parentheses, then multiplication or division (* or /), then addition or subtraction (+ or -). To convert the result, end with “to” and a target unit.",
    interpretation: "Adjacent measures like 1 h 30 min form one quantity. The steps show how units combine and cancel.",
    limits: "Use listed units and explicit operators. Up to 512 characters, 128 tokens and 16 nested parentheses.",
    sources: [nist],
    solve({ expression }) {
      const { value, unit, steps } = evaluate(expression);
      return { results: [result("Answer", value, unit)], steps: [expression, ...steps] };
    },
  };
  const tools = [pantry, power, water, temperature, elapsed, supply, pressure, converter, scratch];
  return { tools, initial, defaults, calculate };
})(typeof module !== "undefined" ? require("./units.js") : arkUnits);
if (typeof module !== "undefined") module.exports = arkCalculators;
