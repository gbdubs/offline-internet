// Ark's calculator: unit-aware numbers, variables, your own units, dates,
// percentages and lists. Every quantity is stored in SI (or in a sheet's own
// counted units) and only converted when shown, so a result can always be
// shown in any unit it can actually be converted to.
"use strict";
const arkUnits = (() => {
  // ---------- Dimensions ----------
  // A dimension is a map of base names to powers: { m: 3, s: -1 } is a flow.
  // Counted things a sheet invents ("eggs", "people") get their own base.
  const parse = s => Object.fromEntries(s.split(" ").filter(Boolean).map(p => {
    const [, k, n] = /^([a-zA-Z]+)(-?\d*)$/.exec(p);
    return [k, +(n || 1)];
  }));
  const groups = {
    Length: "m", Area: "m2", Volume: "m3", Mass: "kg", Time: "s", Speed: "m s-1",
    Acceleration: "m s-2", Flow: "m3 s-1", Force: "kg m s-2", Pressure: "kg m-1 s-2",
    Energy: "kg m2 s-2", Power: "kg m2 s-3", Current: "A", Charge: "A s",
    Voltage: "kg m2 s-3 A-1", Resistance: "kg m2 s-3 A-2", Frequency: "s-1",
    Temperature: "K", Difference: "K", Density: "kg m-3", "Fuel economy": "m-2",
    Data: "bit", Angle: "", Number: "",
  };
  const dims = Object.fromEntries(Object.entries(groups).map(([g, s]) => [g, parse(s)]));
  const baseWords = { m: "length", kg: "mass", s: "time", A: "current", K: "temperature", bit: "data" };
  const empty = d => Object.keys(d).length === 0;
  const same = (a, b) => {
    const ka = Object.keys(a);
    return ka.length === Object.keys(b).length && ka.every(k => a[k] === b[k]);
  };
  function combine(a, b, sign = 1) {
    const d = { ...a };
    for (const [k, p] of Object.entries(b)) {
      d[k] = (d[k] || 0) + sign * p;
      if (!d[k]) delete d[k];
    }
    return d;
  }
  function power(d, n) {
    const out = {};
    for (const [k, p] of Object.entries(d)) {
      const q = p * n;
      if (Math.abs(q - Math.round(q)) > 1e-9) throw Error("That root leaves a fractional unit. Check the units inside.");
      if (Math.round(q)) out[k] = Math.round(q);
    }
    return out;
  }

  // ---------- Units ----------
  const units = [], exact = new Map();
  function unit(group, symbol, scale, aliases = "", example = "", o = {}) {
    const u = { group, symbol, scale, offset: o.offset || 0, aliases: aliases ? aliases.split("|") : [], example,
      d: o.d || dims[group], kind: group === "Temperature" ? "temp" : undefined,
      prefix: !!o.prefix, derived: !!o.derived, plural: o.plural, multiplier: group === "Number" };
    units.push(u);
    for (const name of [u.symbol, ...u.aliases]) exact.set(name, u);
    return u;
  }
  const gallon = 0.003785411784, inch = 0.0254, pound = 0.45359237, lbf = pound * 9.80665;
  unit("Length", "m", 1, "meter|meters|metre|metres", "A garden row", { prefix: true });
  unit("Length", "cm", 0.01, "centimeter|centimeters|centimetre|centimetres", "Seedling spacing");
  unit("Length", "mm", 0.001, "millimeter|millimeters|millimetre|millimetres", "Rainfall depth");
  unit("Length", "km", 1000, "kilometer|kilometers|kilometre|kilometres", "A walking route");
  unit("Length", "in", inch, "inch|inches", "A ruler mark");
  unit("Length", "ft", 12 * inch, "foot|feet", "A board length");
  unit("Length", "yd", 36 * inch, "yard|yards", "Fabric or a garden plot");
  unit("Length", "mi", 1609.344, "mile|miles", "A road distance");
  unit("Length", "nmi", 1852, "nautical mile|nautical miles", "A sea chart distance");
  unit("Area", "m²", 1, "m2|square meter|square meters|square metre|square metres", "A planting bed");
  unit("Area", "cm²", 1e-4, "cm2|square centimeter|square centimeters", "A wound dressing");
  unit("Area", "ft²", (12 * inch) ** 2, "ft2|sq ft|square foot|square feet", "A floor area");
  unit("Area", "in²", inch ** 2, "in2|sq in|square inch|square inches", "A gasket face");
  unit("Area", "yd²", (36 * inch) ** 2, "yd2|sq yd|square yard|square yards", "Carpet or tarp");
  unit("Area", "acre", 4046.8564224, "acres|ac", "A small farm field", { plural: "acres" });
  unit("Area", "ha", 1e4, "hectare|hectares", "A field or woodlot");
  unit("Area", "km²", 1e6, "km2|square kilometer|square kilometers", "A town's area");
  unit("Area", "mi²", 1609.344 ** 2, "mi2|sq mi|square mile|square miles", "A county's area");
  unit("Volume", "L", 0.001, "l|liter|liters|litre|litres", "A water bottle", { prefix: true });
  unit("Volume", "mL", 1e-6, "ml|milliliter|milliliters|millilitre|millilitres|cc|cm³|cm3", "A measuring jug mark");
  unit("Volume", "m³", 1, "m3|cubic meter|cubic meters|cubic metre|cubic metres", "A storage tank");
  unit("Volume", "ft³", (12 * inch) ** 3, "ft3|cu ft|cubic foot|cubic feet", "A chest freezer");
  unit("Volume", "in³", inch ** 3, "in3|cu in|cubic inch|cubic inches", "An engine size");
  unit("Volume", "US gal", gallon, "US gallon|US gallons|gal US|us gal", "A US water jug");
  unit("Volume", "imp gal", 0.00454609, "imperial gallon|imperial gallons|imperial gal|UK gal|Imp gal", "An imperial fuel measure");
  unit("Volume", "US qt", gallon / 4, "qt|quart|quarts", "A soup container");
  unit("Volume", "US pt", gallon / 8, "pt|pint|pints", "A US pint jar");
  unit("Volume", "US cup", gallon / 16, "cup|cups|US cups", "A US recipe cup", { plural: "US cups" });
  unit("Volume", "metric cup", 0.00025, "metric cups", "A 250 mL recipe cup", { plural: "metric cups" });
  unit("Volume", "US fl oz", gallon / 128, "fl oz|fluid ounce|fluid ounces", "A US drink label");
  unit("Volume", "imp fl oz", 0.00454609 / 160, "imperial fl oz|UK fl oz", "An imperial jug mark");
  unit("Volume", "tbsp", gallon / 256, "tablespoon|tablespoons|Tbsp", "A US tablespoon of oil");
  unit("Volume", "tsp", gallon / 768, "teaspoon|teaspoons", "A US teaspoon of salt");
  unit("Volume", "bbl", 42 * gallon, "barrel|barrels", "A rain barrel (42 US gal)");
  unit("Mass", "kg", 1, "kilogram|kilograms", "A bag of rice");
  unit("Mass", "g", 0.001, "gram|grams", "A serving of oats", { prefix: true });
  unit("Mass", "mg", 1e-6, "milligram|milligrams", "Sodium on a food label");
  unit("Mass", "µg", 1e-9, "mcg|ug|microgram|micrograms", "A vitamin dose");
  unit("Mass", "t", 1000, "tonne|tonnes|metric ton|metric tons", "A load of gravel");
  unit("Mass", "lb", pound, "lbs|pound|pounds", "A flour sack");
  unit("Mass", "oz", pound / 16, "ounce|ounces", "A dry weight");
  unit("Mass", "short ton", 2000 * pound, "short tons|US ton|US tons|ton|tons", "A US truck load", { plural: "short tons" });
  unit("Mass", "st", 14 * pound, "stone|stones", "A UK body weight");
  unit("Time", "s", 1, "sec|secs|second|seconds", "A short interval", { prefix: true });
  unit("Time", "ms", 0.001, "millisecond|milliseconds", "A timer setting");
  unit("Time", "min", 60, "mins|minute|minutes", "A cooking timer");
  unit("Time", "h", 3600, "hr|hrs|hour|hours", "Lamp runtime");
  unit("Time", "day", 86400, "d|days", "A 24-hour period", { plural: "days" });
  unit("Time", "week", 604800, "wk|wks|weeks", "A ration period", { plural: "weeks" });
  unit("Time", "month", 2629746, "mo|months", "An average month (30.44 days)", { plural: "months" });
  unit("Time", "year", 31556952, "yr|yrs|years", "An average year (365.2425 days)", { plural: "years" });
  unit("Speed", "km/h", 1000 / 3600, "kph|kmh", "A cycling speed", { derived: true });
  unit("Speed", "mph", 1609.344 / 3600, "", "A road speed limit", { derived: true });
  unit("Speed", "knot", 1852 / 3600, "kn|knots|kt", "A boat or wind speed", { plural: "knots", derived: true });
  unit("Speed", "m/s", 1, "", "A wind speed", { derived: true });
  unit("Flow", "gpm", gallon / 60, "", "A US pump or tap rate");
  unit("Flow", "L/min", 0.001 / 60, "", "A tap or pump rate");
  unit("Force", "N", 1, "newton|newtons", "A spring scale", { prefix: true, derived: true });
  unit("Force", "lbf", lbf, "pound-force|pounds-force", "A rope load");
  unit("Force", "kgf", 9.80665, "kilogram-force", "A scale reading as force");
  unit("Pressure", "Pa", 1, "pascal|pascals", "The SI unit of pressure", { prefix: true, derived: true });
  unit("Pressure", "kPa", 1000, "kilopascal|kilopascals", "A tire or pipe pressure", { derived: true });
  unit("Pressure", "bar", 1e5, "bars", "A pump or cylinder rating", { prefix: true });
  unit("Pressure", "psi", lbf / inch ** 2, "", "A US tire pressure");
  unit("Pressure", "atm", 101325, "atmosphere|atmospheres", "Sea-level air pressure");
  unit("Pressure", "mmHg", 133.322387415, "", "A blood pressure reading");
  unit("Pressure", "inHg", 3386.389, "", "A US barometer reading");
  unit("Energy", "Wh", 3600, "watt hour|watt hours|watt-hour|watt-hours", "Portable battery energy", { prefix: true, derived: true });
  unit("Energy", "mWh", 3.6, "milliwatt hour|milliwatt hours", "Small cell energy", { derived: true });
  unit("Energy", "kWh", 3.6e6, "kilowatt hour|kilowatt hours|kilowatt-hour|kilowatt-hours", "An electricity bill", { derived: true });
  unit("Energy", "MWh", 3.6e9, "megawatt hour|megawatt hours", "Grid storage", { derived: true });
  unit("Energy", "J", 1, "joule|joules", "Work done", { prefix: true, derived: true });
  unit("Energy", "kJ", 1000, "kilojoule|kilojoules", "Food energy", { derived: true });
  unit("Energy", "kcal", 4184, "kilocalorie|kilocalories|Cal|Calorie|Calories", "Food label Calories");
  unit("Energy", "cal", 4.184, "calorie|calories", "A small (gram) calorie");
  unit("Energy", "BTU", 1055.05585262, "btu|Btu|BTUs", "Heater or stove output");
  unit("Power", "W", 1, "watt|watts", "A lamp rating", { prefix: true, derived: true });
  unit("Power", "mW", 0.001, "milliwatt|milliwatts", "Sensor power", { derived: true });
  unit("Power", "kW", 1e3, "kilowatt|kilowatts", "Appliance power", { derived: true });
  unit("Power", "MW", 1e6, "megawatt|megawatts", "Power station output", { derived: true });
  unit("Power", "hp", 745.69987158227, "horsepower", "An engine or motor rating");
  unit("Current", "A", 1, "amp|amps|ampere|amperes", "Charger current", { prefix: true, derived: true });
  unit("Current", "mA", 0.001, "milliamp|milliamps", "Standby current", { derived: true });
  unit("Charge", "Ah", 3600, "amp hour|amp hours|amp-hour|amp-hours", "Battery capacity", { prefix: true, derived: true });
  unit("Charge", "mAh", 3.6, "milliamp hour|milliamp hours", "Phone battery capacity", { derived: true });
  unit("Voltage", "V", 1, "volt|volts", "Nominal battery voltage", { prefix: true, derived: true });
  unit("Voltage", "mV", 0.001, "millivolt|millivolts", "A meter reading", { derived: true });
  unit("Resistance", "Ω", 1, "ohm|ohms", "A resistor value", { prefix: true, derived: true });
  unit("Resistance", "kΩ", 1000, "kohm|kilohm|kilohms", "A pull-up resistor", { derived: true });
  unit("Frequency", "Hz", 1, "hertz", "Mains frequency", { prefix: true, derived: true });
  unit("Frequency", "rpm", 1 / 60, "RPM", "A motor or wheel speed");
  unit("Temperature", "°C", 1, "C|degC|Celsius|celsius", "A thermometer reading", { offset: 273.15 });
  unit("Temperature", "°F", 5 / 9, "F|degF|Fahrenheit|fahrenheit", "A thermometer reading", { offset: 273.15 - 32 * 5 / 9 });
  unit("Temperature", "K", 1, "kelvin", "An absolute scale");
  unit("Difference", "Δ°C", 1, "dC|delta C|ΔC", "A change in Celsius");
  unit("Difference", "Δ°F", 5 / 9, "dF|delta F|ΔF", "A change in Fahrenheit");
  unit("Difference", "ΔK", 1, "dK|delta K", "A change in kelvin");
  unit("Density", "kg/L", 1000, "", "Water is about 1 kg/L", { derived: true });
  unit("Density", "g/mL", 1000, "g/cm³", "A liquid's density");
  unit("Fuel economy", "mpg", 1609.344 / gallon, "MPG", "A US car's fuel use");
  unit("Fuel economy", "km/L", 1000 / 0.001, "", "A car's fuel use");
  unit("Data", "B", 8, "byte|bytes", "One character of text", { prefix: true });
  unit("Data", "bit", 1, "bits", "One binary digit", { prefix: true });
  unit("Data", "GB", 8e9, "gigabyte|gigabytes", "A phone's storage");
  unit("Data", "TB", 8e12, "terabyte|terabytes", "An external drive");
  unit("Angle", "°", Math.PI / 180, "deg|degree|degrees", "A compass bearing");
  unit("Angle", "rad", 1, "radian|radians", "Used by trigonometry");
  unit("Angle", "rev", 2 * Math.PI, "turn|turns|revolution|revolutions", "One full turn");
  unit("Number", "dozen", 12, "dozens", "Eggs by the dozen", { plural: "dozen" });
  unit("Number", "ppm", 1e-6, "", "Chlorine in water");

  // Prefixed forms (kPa, µm, GHz, MiB) are made on demand.
  const prefixes = [["T", 1e12, "tera"], ["G", 1e9, "giga"], ["M", 1e6, "mega"], ["k", 1e3, "kilo"], ["h", 100, "hecto"],
    ["c", 0.01, "centi"], ["m", 1e-3, "milli"], ["µ", 1e-6, "micro"], ["u", 1e-6, ""], ["n", 1e-9, "nano"],
    ["Ki", 1024, "kibi"], ["Mi", 1024 ** 2, "mebi"], ["Gi", 1024 ** 3, "gibi"], ["Ti", 1024 ** 4, "tebi"]];
  const made = new Map();
  for (const base of units.filter(u => u.prefix)) {
    for (const [p, scale, long] of prefixes) {
      if (p.endsWith("i") && base.group !== "Data") continue;
      const symbol = p + base.symbol;
      if (exact.has(symbol) || made.has(symbol)) continue;
      const u = { ...base, symbol, scale: base.scale * scale, aliases: [], example: "", prefix: false, generated: true };
      made.set(symbol, u);
      if (long) for (const a of base.aliases.filter(a => /^[a-z]{3,}$/.test(a))) made.set(long + a, u);
    }
  }
  const folded = new Map();
  for (const [name, u] of [...exact, ...made]) {
    const k = name.toLowerCase();
    if (!folded.has(k)) folded.set(k, new Set());
    folded.get(k).add(u);
  }
  // Longest first, so "US fl oz" is read as one unit rather than "US", "fl", "oz".
  const spaced = [...exact.keys()].filter(n => n.includes(" ")).sort((a, b) => b.length - a.length);
  // The same names written as one word, as tables print them: "USgal", "sqft".
  const joined = new Map();
  for (const n of spaced) {
    const k = n.replace(/ /g, "").toLowerCase();
    if (!folded.has(k) && !joined.has(k)) joined.set(k, exact.get(n));
  }

  function builtin(name) {
    if (exact.has(name)) return exact.get(name);
    if (made.has(name)) return made.get(name);
    if (/^gal(lons?)?$/i.test(name)) throw Error("Specify US gal or imp gal.");
    const lower = name.toLowerCase();
    const found = folded.get(lower) || (/^[a-z]{4,}s$/.test(lower) && folded.get(lower.slice(0, -1)));
    if (!found) return joined.get(lower) || null;
    const list = [...found];
    if (name.length < 2) return null;
    if (list.length === 1) return list[0];
    throw Error(`“${name}” could mean ${list.map(u => u.symbol).join(" or ")}. Check the case.`);
  }

  // ---------- Counted things and the words for them ----------
  const irregular = { people: "person", children: "child", men: "man", women: "woman", teeth: "tooth", geese: "goose",
    mice: "mouse", loaves: "loaf", knives: "knife", leaves: "leaf", halves: "half", shelves: "shelf", lives: "life" };
  const pluralOf = Object.fromEntries(Object.entries(irregular).map(([p, s]) => [s, p]));
  function singular(word) {
    const w = word.toLowerCase();
    if (irregular[w]) return irregular[w];
    if (/[^aeiou]ies$/.test(w)) return w.slice(0, -3) + "y";
    if (/(ss|x|ch|sh|zz)es$/.test(w)) return w.slice(0, -2);
    if (w.length > 3 && /[^su]s$/.test(w)) return w.slice(0, -1);
    return w;
  }
  function pluralize(word) {
    if (pluralOf[word]) return pluralOf[word];
    if (/[^aeiou]y$/.test(word)) return word.slice(0, -1) + "ies";
    if (/(s|x|ch|sh|z)$/.test(word)) return word + "es";
    return word + "s";
  }
  // The sheet being worked out names its counted things; results reuse those names.
  const counted = new Map();
  function countUnit(word, scale = 1, d) {
    const base = singular(word);
    const u = { group: "Your units", symbol: word, scale, offset: 0, aliases: [], example: "", custom: true,
      forms: new Set([word]), base, d: d || { ["#" + base]: 1 }, words: true };
    if (!d) counted.set(base, u);
    return u;
  }
  function unitName(u, n = 1) {
    const many = Math.abs(n) !== 1;
    if (u.custom) {
      const forms = [...u.forms];
      const pl = forms.find(f => singular(f) === u.base && f.toLowerCase() !== u.base);
      const sg = forms.find(f => f.toLowerCase() === u.base);
      if (many) return pl || (sg && /^[a-z]+$/.test(sg) ? pluralize(sg) : u.symbol);
      return sg || (u.base.length >= 3 && pl ? u.base : u.symbol);
    }
    return many && u.plural ? u.plural : u.symbol;
  }

  // ---------- Numbers ----------
  function finite(n) {
    if (!Number.isFinite(n)) throw Error("The result is too large. Use smaller numbers.");
    return n;
  }
  function format(n, sig = 6) {
    finite(n);
    if (n === 0 || Math.abs(n) < 1e-12 * 10 ** (6 - sig)) return "0";
    const a = Math.abs(n);
    if (a >= 1e15 || a < 1e-6) {
      const [m, e] = n.toExponential(sig - 1).split("e");
      return m.replace(/\.?0+$/, "") + "e" + e.replace("+", "");
    }
    if (a >= 10 ** sig) return Math.round(n).toLocaleString("en-US");
    return n.toLocaleString("en-US", { maximumSignificantDigits: sig });
  }
  // Unit conversions can leave a few bits of roundoff at an exact boundary.
  function difference(a, b) {
    const delta = finite(a - b);
    return Math.abs(delta) <= 8 * Number.EPSILON * Math.max(Math.abs(a), Math.abs(b)) ? 0 : delta;
  }

  // ---------- Quantities ----------
  // { v: SI value, d: dimension, u: [[unit, power]] to show it in,
  //   kind: "temp" | "date", pct: shown as a percentage, as: a chosen display }
  const plain = v => ({ v: finite(v), d: {}, u: [] });
  function measured(n, u) {
    if (u.kind === "temp") {
      const v = finite(n * u.scale + u.offset);
      if (v < 0) {
        if (v < -1e-9 * Math.max(1, u.offset)) throw Error("A temperature cannot be below absolute zero.");
        return { v: 0, d: u.d, u: [[u, 1]], kind: "temp" };
      }
      return { v, d: u.d, u: [[u, 1]], kind: "temp" };
    }
    return { v: finite(n * u.scale), d: u.d, u: [[u, 1]] };
  }
  const scaleOf = show => show.reduce((s, [u, p]) => s * u.scale ** p, 1);
  // Units of the same dimension cancel or merge: L/mL is a number, ft·m is an area.
  // keep: a rate written with a unit word, like h/day, stays a rate.
  function mergeShow(a, b, sign, keep) {
    const out = a.map(t => [...t]);
    // A unit that has cancelled takes no more: 10,000 BTU/h × 45 min/day comes out per day, not per hour.
    for (const [u, p] of b) {
      const like = t => t[1] && !empty(t[0].d) && same(t[0].d, u.d);
      // 30 min/day × 1 week: the week goes against the day, not onto the minutes.
      const against = same(u.d, dims.Time) && out.find(t => like(t) && t[1] * sign * p < 0 && (t[0].scale >= 86400) === (u.scale >= 86400));
      let hit = out.find(t => t[0] === u) || (!keep && !empty(u.d) && (against || out.find(like)));
      // Time out of a day or a longer period is a rate, not a share of it: 2,400 BTU/day ÷ 1,200 BTU/h
      // is 2 h/day, and 90 min ÷ 3 days is 30 min/day.
      if (hit && hit[0] !== u && sign < 0 && same(u.d, dims.Time)) {
        const perHour = p === -1 && hit[1] === -1 && hit[0].scale >= 86400 && hit[0].scale > u.scale;
        const perDay = p === 1 && hit[1] === 1 && u.scale >= 86400 && hit[0].scale < 86400;
        if (perHour || perDay) hit = null;
      }
      if (hit) hit[1] += sign * p;
      else out.push([u, sign * p]);
    }
    return out.filter(t => Math.abs(t[1]) > 1e-12);
  }
  function named(d, scale, derivedOnly) {
    return units.find(u => !u.kind && same(u.d, d) && (!derivedOnly || u.derived) && Math.abs(u.scale / scale - 1) < 1e-9)
      || [...made.values()].find(u => same(u.d, d) && Math.abs(u.scale / scale - 1) < 1e-9 && (!derivedOnly || u.derived));
  }
  function base(d) {
    const show = [];
    for (const [k, p] of Object.entries(d)) {
      if (k.startsWith("#")) show.push([counted.get(k.slice(1)) || countUnit(k.slice(1)), p]);
      else show.push([k === "K" ? exact.get("ΔK") : k === "bit" ? exact.get("bit") : exact.get(k), p]);
    }
    return show;
  }
  // 3 L × 0.9 kg/L is 2.7 kg and 60 km/h × 2 h is 120 km: a unit that is one thing per another leaves the
  // first when the other cancels.
  function opened(show) {
    for (const t of show) {
      const [top, bottom, more] = t[0].derived && !t[0].custom && Math.abs(t[1]) === 1 ? t[0].symbol.split("/") : [];
      const x = !more && exact.get(top), y = x && exact.get(bottom);
      if (!y || x.kind || y.kind || Math.abs(x.scale / y.scale / t[0].scale - 1) > 1e-9) continue;
      const other = show.find(o => o !== t && o[1] === t[1] && !o[0].kind && same(o[0].d, y.d));
      if (other) return opened(show.map(o => o === t ? [x, t[1]] : o).filter(o => o !== other));
    }
    return show;
  }
  function simplify(show, d) {
    show = show.filter(([u]) => !u.multiplier);
    if (empty(d)) {
      const ratio = show.length === 2 && show[0][1] === -show[1][1] && Math.abs(show[0][1]) === 1 && !empty(show[0][0].d) && same(show[0][0].d, show[1][0].d);
      if (ratio) return show[0][1] > 0 ? show : [show[1], show[0]];
      // 1,200 Wh/day ÷ 60 W is 20 h/day, not the part of a day it comes to.
      const per = show.filter(([u, p]) => p === -1 && same(u.d, dims.Time) && u.scale >= 86400);
      if (per.length === 1 && show.length > 2) {
        const rest = simplify(show.filter(t => t !== per[0]), dims.Time);
        if (rest.length === 1 && rest[0][1] === 1 && rest[0][0].scale < per[0][0].scale) return [rest[0], per[0]];
      }
      return show.every(([u]) => empty(u.d)) ? show.filter(([, p]) => p === 1).slice(0, 1) : [];
    }
    if (show.some(([, p]) => !Number.isInteger(p))) {
      const u = named(d, 1);
      return u ? [[u, 1]] : base(d);
    }
    if (show.length > 1) show = opened(show);
    if (show.length > 1) {
      const whole = named(d, scaleOf(show), true);
      if (whole) return [[whole, 1]];
      // Wh ÷ W is exactly h and mi ÷ mpg exactly US gal. Anything else, like
      // kcal/lb, mg/L or L/day, stays as written.
      if (show.some(([u, p]) => p < 0 && !u.custom && !same(u.d, dims.Time))) {
        const exactly = named(d, scaleOf(show));
        if (exactly) return [[exactly, 1]];
      }
      for (const sign of [1, -1]) {
        const part = show.filter(([, p]) => p * sign > 0);
        if (part.length < 2) continue;
        const pd = part.reduce((acc, [u, p]) => combine(acc, u.d, p * sign), {});
        const u = named(pd, scaleOf(part.map(([x, p]) => [x, p * sign])), true);
        if (u) show = [[u, sign], ...show.filter(t => !part.includes(t))];
      }
    }
    return show;
  }
  const isDate = q => q.kind === "date", isTemp = q => q.kind === "temp";
  const isList = q => Array.isArray(q.list);

  function describe(q) {
    if (isDate(q)) return "a date";
    if (isTemp(q)) return "a temperature reading";
    if (timeRate(q)) return `a rate (${unitText(q.u)})`;
    if (empty(q.d)) return "a plain number";
    const g = Object.keys(dims).find(g => g !== "Temperature" && same(dims[g], q.d));
    if (g) return g === "Difference" ? "a temperature difference" : g.toLowerCase();
    if (q.u?.length) return unitText(q.u);
    const parts = Object.entries(q.d).map(([k, p]) => {
      const w = k.startsWith("#") ? k.slice(1) : baseWords[k] || k;
      return [w + (Math.abs(p) > 1 ? "^" + Math.abs(p) : ""), p];
    });
    const top = parts.filter(([, p]) => p > 0).map(([w]) => w).join(" × ") || "1";
    const bottom = parts.filter(([, p]) => p < 0).map(([w]) => w);
    return top + bottom.map(w => " per " + w).join("");
  }
  const label = q => q.u?.length ? unitText(q.u) : describe(q);
  // Time out of a longer time, like 2 h/day.
  const timeRate = q => empty(q.d) && !q.pct && q.u?.length === 2 && q.u[0][1] === 1 && q.u[1][1] === -1 && q.u.every(([u]) => same(u.d, dims.Time));
  function compatible(a, b) {
    if (same(a.d, b.d)) return;
    const is = (q, g) => same(q.d, dims[g]);
    const pair = (x, y) => (is(a, x) && is(b, y)) || (is(a, y) && is(b, x));
    if (pair("Charge", "Energy")) throw Error("Supply voltage to relate charge and energy. Try 12 V × 100 Ah to Wh.");
    if (pair("Mass", "Volume")) throw Error("You need the ingredient’s density to relate volume and mass. Try 2 cups × 120 g/cup, or define unit cup_flour = 120 g.");
    // 3,000 BTU/day − 340 BTU: the second is nearly always meant per day too.
    for (const [x, y] of [[a, b], [b, a]]) {
      const t = x.u?.length && y.u?.length && same(combine(y.d, x.d, -1), dims.Time) && x.u.find(([u, p]) => p === -1 && same(u.d, dims.Time));
      if (t && !y.kind && !isList(y)) throw Error(`One of these is per ${t[0].symbol} and the other is not (${label(a)} and ${label(b)}). An amount used every ${t[0].symbol} needs /${t[0].symbol} as well, like ${display(y)}/${t[0].symbol}.`);
    }
    if (pair("Power", "Energy")) throw Error(`Power and energy need a duration to relate them (${label(a)} and ${label(b)}). Multiply W by hours to get Wh, or give both per day.`);
    // A counted thing on one side only is the usual slip: 4 lights × 8 W added to a plain W.
    const counts = q => Object.keys(q.d).filter(k => k.startsWith("#"));
    const odd = [...counts(a).filter(k => !(k in b.d)), ...counts(b).filter(k => !(k in a.d))];
    if (odd.length && b.u) {
      const name = k => (counted.get(k.slice(1)) || { symbol: k.slice(1) }).symbol;
      throw Error(`“${odd.map(name).join("”, “")}” is counted on one side only (${label(a)} and ${label(b)}). Leave it out, or divide by it.`);
    }
    throw Error(`The dimensions differ: ${describe(a)} and ${describe(b)}. Combine or convert like quantities.`);
  }

  function display(q, sig = 6) {
    if (isList(q)) {
      const simple = q.list.every(x => !isList(x) && !isDate(x) && !x.pct && !x.mixed);
      const split = simple && q.list.map(x => parts(x));
      const label = split && split.length && unitText(q.list[0].as ? q.list[0].as.show : q.list[0].u, 2);
      if (split && q.list.every(x => (x.as ? x.as.text || unitText(x.as.show, 2) : unitText(x.u, 2)) === label)) {
        return `[${split.map(([n]) => format(n, sig)).join(", ")}]${label ? " " + label : ""}`;
      }
      return `[${q.list.map(x => display(x, sig)).join(", ")}]`;
    }
    if (isDate(q)) return dateText(q.v);
    if (q.pct) return format(q.v * 100, sig) + "%";
    if (q.mixed) return mixedText(q, q.mixed, sig);
    const [n, label] = parts(q);
    return format(n, sig) + (label ? (label === "°" || label[0] === "/" ? "" : " ") + label : "");
  }
  function parts(q) {
    if (q.as) {
      const n = finite(q.v / q.as.scale);
      return [n, q.as.text || unitText(q.as.show, n)];
    }
    if (isTemp(q)) {
      const u = q.u[0][0];
      return [finite((q.v - u.offset) / u.scale), u.symbol];
    }
    const n = finite(q.v / scaleOf(q.u));
    return [n, unitText(q.u, n)];
  }
  const sup = p => p === 1 ? "" : p === 2 ? "²" : p === 3 ? "³" : "^" + p;
  function unitText(show, n = 2) {
    const top = show.filter(([, p]) => p > 0), bottom = show.filter(([, p]) => p < 0);
    let s = top.map(([u, p], i) => unitName(u, i === 0 && p === 1 ? n : 1) + sup(p)).join("·");
    if (!top.length && bottom.length) s = "";
    return s + bottom.map(([u, p]) => "/" + unitName(u) + sup(-p)).join("");
  }
  function mixedText(q, list, sig) {
    let rest = Math.abs(q.v);
    const out = [];
    list.forEach((u, i) => {
      if (i === list.length - 1) {
        const n = rest / u.scale;
        if (n > 1e-9 || !out.length) out.push(format(n, sig) + " " + unitName(u, n));
        return;
      }
      const n = Math.floor(rest / u.scale + 1e-9);
      rest = Math.max(0, rest - n * u.scale);
      if (n) out.push(format(n, 15) + " " + unitName(u, n));
    });
    return (q.v < 0 ? "−" : "") + out.join(" ");
  }

  // ---------- Dates ----------
  // A date is seconds since 1970 on the wall clock, kept in UTC so a day is always 86,400 s.
  function dateText(v) {
    const d = new Date(v * 1000), time = v % 86400 !== 0;
    return d.toLocaleDateString("en-US", { weekday: "short", year: "numeric", month: "short", day: "numeric", timeZone: "UTC" }) +
      (time ? " " + d.toLocaleTimeString("en-US", { hour: "numeric", minute: "2-digit", timeZone: "UTC" }) : "");
  }
  const dateOf = v => ({ v: finite(v), d: dims.Time, u: [], kind: "date" });
  function parseDate(s) {
    const [, y, m, d, hh, mm] = /^(\d{4})-(\d{2})-(\d{2})(?:[T ](\d{1,2}):(\d{2}))?$/.exec(s).map(x => +(x || 0));
    const t = Date.UTC(y, m - 1, d, hh, mm);
    const back = new Date(t);
    if (back.getUTCMonth() !== m - 1 || back.getUTCDate() !== d || hh > 23 || mm > 59) throw Error(`“${s}” isn’t a real date.`);
    return dateOf(t / 1000);
  }
  function addDate(date, dur, sign) {
    const [u, p] = dur.u.length === 1 ? dur.u[0] : [];
    if (u && p === 1 && (u.symbol === "month" || u.symbol === "year")) {
      const n = Math.round(dur.v / u.scale);
      if (Math.abs(n - dur.v / u.scale) < 1e-9) {
        const d = new Date(date.v * 1000), months = sign * n * (u.symbol === "year" ? 12 : 1);
        const y = d.getUTCFullYear(), m = d.getUTCMonth() + months;
        const last = new Date(Date.UTC(y, m + 1, 0)).getUTCDate();
        return dateOf(Date.UTC(y, m, Math.min(d.getUTCDate(), last), d.getUTCHours(), d.getUTCMinutes()) / 1000);
      }
    }
    return dateOf(date.v + sign * dur.v);
  }

  // ---------- Arithmetic ----------
  function lift(a, b, f) {
    if (isList(a) && isList(b)) {
      if (a.list.length !== b.list.length) throw Error("Lists must be the same length to combine.");
      return { list: a.list.map((x, i) => f(x, b.list[i])) };
    }
    if (isList(a)) return { list: a.list.map(x => f(x, b)) };
    if (isList(b)) return { list: b.list.map(x => f(a, x)) };
    return null;
  }
  const isZero = q => !q.kind && !isList(q) && q.v === 0 && empty(q.d);
  function add(a, b, sign) {
    const l = lift(a, b, (x, y) => add(x, y, sign));
    if (l) return l;
    if (isDate(a) || isDate(b)) {
      if (isDate(a) && isDate(b)) {
        if (sign > 0) throw Error("Two dates can only be subtracted.");
        return { v: a.v - b.v, d: dims.Time, u: [[exact.get("day"), 1]] };
      }
      const [date, dur] = isDate(a) ? [a, b] : [b, a];
      if (isDate(b) && sign < 0) throw Error("Subtract a duration from a date, or subtract two dates.");
      if (!same(dur.d, dims.Time) || isTemp(dur)) {
        if (empty(dur.d) && !isTemp(dur)) throw Error("That adds a plain number to a date. Give it a time unit, such as today + 30 days, or put a time in what it comes from, such as 2 per day.");
        throw Error("Add a duration to a date, such as today + 30 days.");
      }
      return addDate(date, dur, sign);
    }
    if (b.pct && !a.pct) return { ...mul(a, plain(1 + sign * b.v), 1), pct: false };
    if (isZero(b)) return a;
    if (isZero(a)) return sign > 0 ? b : negate(b);
    compatible(a, b);
    if (isTemp(a) && isTemp(b)) {
      if (sign > 0) throw Error("Add a difference such as 2 Δ°C to a reading. Two readings can only be subtracted.");
      return { v: difference(a.v, b.v), d: a.d, u: [[exact.get("Δ" + a.u[0][0].symbol), 1]] };
    }
    if (isTemp(b)) {
      if (sign < 0) throw Error("Subtract a difference from a reading, or subtract two readings.");
      return measuredTemp(a.v + b.v, b.u);
    }
    if (isTemp(a)) return measuredTemp(sign > 0 ? a.v + b.v : difference(a.v, b.v), a.u);
    const u = a.u.length || !b.u.length ? a.u : b.u;
    return { v: sign > 0 ? finite(a.v + b.v) : difference(a.v, b.v), d: a.d, u, pct: a.pct && b.pct };
  }
  function measuredTemp(v, u) {
    if (v < 0 && difference(v, 0)) throw Error("A temperature cannot be below absolute zero.");
    return { v: Math.max(0, v), d: dims.Temperature, u, kind: "temp" };
  }
  function negate(q) {
    if (isList(q)) return { list: q.list.map(negate) };
    if (q.kind) throw Error(isDate(q) ? "A date cannot be negative." : "Use a temperature difference (Δ°C) for a negative change.");
    return { ...q, v: -q.v };
  }
  function mul(a, b, sign, keep) {
    const l = lift(a, b, (x, y) => mul(x, y, sign, keep));
    if (l) return l;
    if (isTemp(a) || isTemp(b)) throw Error("Use temperature differences for multiplication or division.");
    if (isDate(a) || isDate(b)) throw Error("Dates can only be added to or subtracted from.");
    if (sign < 0 && b.v === 0) throw Error("Cannot divide by zero.");
    const d = combine(a.d, b.d, sign);
    const v = finite(sign > 0 ? a.v * b.v : a.v / b.v);
    const pct = (a.pct && !b.pct && empty(b.d) && !b.u.length) || (sign > 0 && b.pct && !a.pct && empty(a.d) && !a.u.length);
    return { v, d, u: simplify(mergeShow(a.u, b.u, sign, keep), d), pct };
  }
  function pow(a, b) {
    if (isList(b) || !empty(b.d) || b.kind) throw Error("Use a plain number as the power.");
    if (isList(a)) return { list: a.list.map(x => pow(x, b)) };
    if (a.kind) throw Error("Dates and temperature readings can’t be raised to a power.");
    const v = finite(a.v ** b.v);
    if (Number.isNaN(v)) throw Error("That power has no real answer.");
    const d = power(a.d, b.v);
    return { v, d, u: simplify(a.u.map(([u, p]) => [u, p * b.v]), d) };
  }
  // “(use / burner) × 60 to min” converts twice: once by hand and once by “to”. Says so, or nothing.
  const sayOp = by => (by.op === "*" ? "× " : "÷ ") + format(by.n);
  function handConversion(q, r) {
    if (q.kind || !q.u.length || !r.u?.length) return "";
    const f = scaleOf(q.u) / (r.as ? r.as.scale : scaleOf(r.u));
    if (!(f > 0) || Math.abs(f - 1) < 1e-9) return "";
    const near = (x, y) => Math.abs(x / y - 1) < 0.01;
    const by = q.by.find(b => near(b.n, f) || near(b.n, 1 / f));
    return by ? `This line has ${sayOp(by)} in it and then converts ${unitText(q.u)} to ${label(r)}, so the conversion is done twice. Leave out the ${sayOp(by)}: “to” does all of it.` : "";
  }
  // A time × 60 with no “to” is a conversion by hand too: Ark still counts the result in the old unit.
  const handFactors = new Set([60, 3600, 24, 1440, 7]);
  function handTime(q, by) {
    if (isList(q) || q.kind || !(same(q.d, dims.Time) || timeRate(q))) return "";
    const b = by.find(b => handFactors.has(b.n));
    return b ? `This line has ${sayOp(b)} in it, but the result is still counted in ${unitText(q.u)}, so it is ${format(b.n)} times off. To change the unit, leave out the ${sayOp(b)} and end the line with “to min” or the unit you want. If ${format(b.n)} counts something, give it a unit, like ${format(b.n)} days.` : "";
  }
  function convert(q, t) {
    if (isList(q)) return { list: q.list.map(x => convert(x, t)) };
    if (t.pct) {
      const r = t.of ? mul(q, t.of, -1) : q;
      if (!empty(r.d) || r.kind) throw Error(t.of ? "Compare like quantities: x as % of y." : "Only plain numbers can be shown as a percentage.");
      return { ...r, pct: true };
    }
    if (isDate(q)) throw Error("This works out a date, which can’t be shown in other units. Leave out the “to …” part, or subtract two dates to get a duration.");
    if (t.si) return { ...q, u: base(q.d), as: undefined, mixed: undefined, pct: false };
    if (t.mixed) {
      for (const u of t.mixed) compatible(q, { d: u.d });
      if (isTemp(q)) throw Error("Temperature readings can’t be split into parts.");
      return { ...q, mixed: [...t.mixed].sort((x, y) => y.scale - x.scale), pct: false };
    }
    const target = t.unit;
    const fuel = dims["Fuel economy"];
    if (!isTemp(q) && (same(q.d, fuel) || same(target.d, fuel)) && same(combine(q.d, target.d), {})) {
      // L/100 km and mpg measure the same thing upside down.
      const factor = Math.abs(target.v / scaleOf(target.u) - 1) > 1e-12;
      return { v: 1 / q.v, d: target.d, u: target.u, as: factor ? { scale: target.v, show: target.u, text: t.text } : undefined };
    }
    const tu = target.u.length === 1 ? target.u[0][0] : null;
    // 0.5 h/day to min is 30 min/day: the rate keeps its period.
    if (timeRate(q) && tu && target.u[0][1] === 1 && same(tu.d, dims.Time) && tu.scale < q.u[1][0].scale) return { v: q.v, d: q.d, u: [[tu, 1], q.u[1]] };
    compatible(q, target);
    if (isTemp(q) || isTemp(target)) {
      if (!isTemp(q) || !isTemp(target)) throw Error("Use °C or °F for readings and Δ°C or Δ°F for differences.");
      return { ...q, u: [[tu, 1]] };
    }
    const factor = Math.abs(target.v / scaleOf(target.u) - 1) > 1e-12;
    return { v: q.v, d: q.d, u: target.u, as: factor ? { scale: target.v, show: target.u, text: t.text } : undefined };
  }

  // ---------- Reading text ----------
  const keywords = new Set(["to", "as", "in", "per", "of", "unit"]);
  const opAlias = { "×": "*", "·": "*", "÷": "/", "\u2212": "-", "**": "^", "\u2192": "to", "->": "to" };
  const fractions = { "½": 0.5, "¼": 0.25, "¾": 0.75, "⅓": 1 / 3, "⅔": 2 / 3, "⅛": 0.125 };
  function tokenize(src) {
    if (src.length > 1000) throw Error("Use at most 1,000 characters on a line.");
    const out = [];
    let i = 0;
    while (i < src.length) {
      const rest = src.slice(i);
      if (/^\s/.test(rest)) { i++; continue; }
      if (out.length >= 256) throw Error("Use at most 256 numbers, names and operators on a line.");
      let m, tok;
      const prevNum = out.at(-1)?.t === "num";
      if ((m = /^\d{4}-\d{2}-\d{2}(?:[T ]\d{1,2}:\d{2})?(?![\d:])/.exec(rest))) tok = { t: "date", s: m[0] };
      else if ((m = /^(\d+)\/(\d+)(?![\d.])/.exec(rest)) && +m[2]) tok = { t: "num", v: +m[1] / +m[2], s: m[0] };
      else if ((m = /^(?:\d+(?:\.\d*)?|\.\d+)(?:[eE][+-]?\d+)?/.exec(rest))) tok = { t: "num", v: finite(+m[0]), s: m[0] };
      else if ((m = /^[½¼¾⅓⅔⅛]/.exec(rest))) tok = { t: "num", v: fractions[m[0]], s: m[0], frac: true };
      else if (prevNum && (m = /^['\u2032]/.exec(rest))) tok = { t: "word", s: "ft" };
      else if (prevNum && (m = /^["\u2033]/.exec(rest))) tok = { t: "word", s: "in" };
      else if ((m = /^(->|\*\*|[-+*/^()[\],=%×·÷\u2212\u2192])/.exec(rest))) {
        const s = opAlias[m[0]] || m[0];
        tok = s === "to" ? { t: "word", s } : { t: "op", s };
      } else {
        const multi = spaced.find(n => rest.startsWith(n) && !/[\p{L}\p{N}_]/u.test(rest[n.length] || ""));
        m = multi ? [multi] : /^[\p{L}_°][\p{L}\p{N}_°²³]*/u.exec(rest);
        if (!m) throw Error(`Unexpected “${rest[0]}”.`);
        tok = { t: "word", s: m[0] };
      }
      // A whole number followed by a fraction is a mixed number: 1 ½ cups.
      if (tok.frac && prevNum && Number.isInteger(out.at(-1).v)) out.at(-1).v += tok.v;
      else out.push(tok);
      i += m[0].length;
    }
    return out;
  }

  const constants = {
    pi: () => plain(Math.PI), "π": () => plain(Math.PI), e: () => plain(Math.E),
    gravity: () => ({ v: 9.80665, d: dims.Acceleration, u: [[exact.get("m"), 1], [exact.get("s"), -2]] }),
  };
  const numeric = (name, f) => (args, ctx) => {
    const [x] = args;
    if (args.length !== 1) throw Error(`${name}() takes one value.`);
    if (isList(x)) return { list: x.list.map(y => numeric(name, f)([y], ctx)) };
    if (!empty(x.d) || x.kind) throw Error(`${name}() needs a plain number or an angle.`);
    return plain(f(x.v));
  };
  const flat = args => args.flatMap(a => isList(a) ? a.list : [a]);
  function rounding(f) {
    return args => {
      const [x, step] = args;
      if (!x || args.length > 2) throw Error("Round one value, optionally to a step: round(x, 0.5).");
      if (isList(x)) return { list: x.list.map(y => rounding(f)([y, step])) };
      if (isDate(x)) return dateOf(f(x.v / 86400) * 86400);
      if (step && (step.kind || isList(step))) throw Error("Round to a plain number or a quantity.");
      if (step && !empty(step.d)) {
        compatible(x, step);
        if (!step.v) throw Error("Round to a step above zero.");
        return { ...x, v: f(x.v / step.v) * step.v };
      }
      const [n] = parts(x), s = step ? step.v : 1;
      if (!s) throw Error("Round to a step above zero.");
      const r = f(n / s) * s;
      return { ...x, v: x.v * (n ? r / n : 0), ...(isTemp(x) ? { v: r * x.u[0][0].scale + x.u[0][0].offset } : {}) };
    };
  }
  function sameAll(list, what) {
    if (!list.length) throw Error(`${what}() needs at least one value.`);
    for (const q of list) {
      if (isDate(q) !== isDate(list[0])) throw Error(`${what}() can’t mix dates with other values.`);
      compatible(list[0], q);
    }
    return list;
  }
  const pick = (what, f) => args => {
    const list = sameAll(flat(args), what);
    return list.reduce((a, b) => f(a.v, b.v) ? a : b);
  };
  function total(list, what) {
    sameAll(list, what);
    return list.slice(1).reduce((a, b) => add(a, b, 1), list[0]);
  }
  const functions = {
    sqrt: ([x]) => pow(x, plain(0.5)), cbrt: ([x]) => pow(x, plain(1 / 3)),
    abs: ([x]) => isList(x) ? { list: x.list.map(y => ({ ...y, v: Math.abs(y.v) })) } : { ...x, v: Math.abs(x.v) },
    round: rounding(Math.round), floor: rounding(Math.floor), ceil: rounding(Math.ceil),
    exp: numeric("exp", Math.exp), ln: numeric("ln", Math.log), log2: numeric("log2", Math.log2),
    log: (args, ctx) => args.length === 2 ? plain(numeric("log", Math.log)([args[0]], ctx).v / numeric("log", Math.log)([args[1]], ctx).v) : numeric("log", Math.log10)(args, ctx),
    sin: numeric("sin", Math.sin), cos: numeric("cos", Math.cos), tan: numeric("tan", Math.tan),
    asin: angle(Math.asin), acos: angle(Math.acos), atan: angle(Math.atan),
    min: pick("min", (a, b) => a <= b), max: pick("max", (a, b) => a >= b),
    sum: args => { const l = flat(args); return l.length ? total(l, "sum") : plain(0); },
    mean: args => { const l = flat(args); sameAll(l, "mean"); return mul(total(l, "mean"), plain(l.length), -1); },
    median: args => {
      const l = sameAll(flat(args), "median").slice().sort((a, b) => a.v - b.v), mid = l.length >> 1;
      return l.length % 2 ? l[mid] : mul(add(l[mid - 1], l[mid], 1), plain(2), -1);
    },
    stdev: args => {
      const l = sameAll(flat(args), "stdev");
      if (l.length < 2) throw Error("stdev() needs at least two values.");
      const m = l.reduce((s, q) => s + q.v, 0) / l.length;
      const v = Math.sqrt(l.reduce((s, q) => s + (q.v - m) ** 2, 0) / (l.length - 1));
      return isTemp(l[0]) ? { v, d: l[0].d, u: [[exact.get("Δ" + l[0].u[0][0].symbol), 1]] } : { ...l[0], v };
    },
    count: args => plain(flat(args).length),
    range: args => { const l = sameAll(flat(args), "range"); return add(pick("max", (a, b) => a >= b)(l), pick("min", (a, b) => a <= b)(l), -1); },
    mod: ([a, b]) => {
      if (!b || isList(a) || isList(b) || a.kind || b.kind) throw Error("Use mod(a, b) with two quantities.");
      compatible(a, b);
      if (!b.v) throw Error("Cannot divide by zero.");
      return { ...a, v: a.v - Math.floor(a.v / b.v) * b.v };
    },
  };
  functions.avg = functions.average = functions.mean;
  functions.len = functions.count;
  functions.sd = functions.stdev;
  function angle(f) {
    return (args, ctx) => {
      const q = numeric("inverse trig", f)(args, ctx);
      if (Number.isNaN(q.v)) throw Error("That value is outside the function’s range.");
      return { ...q, u: [[exact.get("°"), 1]] };
    };
  }
  const reserved = new Set([...keywords, ...Object.keys(functions), "today", "now", "tomorrow", "yesterday", "ans", "total", "SI"]);

  function parser(tokens, ctx) {
    let i = 0;
    const peek = (k = 0) => tokens[i + k];
    const isOp = (s, k = 0) => peek(k)?.t === "op" && peek(k).s === s;
    const isWord = (s, k = 0) => peek(k)?.t === "word" && (s === undefined || peek(k).s === s);
    const take = s => (isOp(s) || isWord(s)) ? tokens[i++] : null;
    let depth = 0, parens = 0;
    const step = (a, op, b, r) => ctx.steps.length < 40 && ctx.steps.push(`${display(a)} ${op} ${display(b)} = ${display(r)}`);

    function line() {
      const v = conversion();
      return v;
    }
    function conversion() {
      const q = sum();
      if (!(isWord("to") || isWord("as") || (isWord("in") && peek(1)))) return q;
      i++;
      const list = [target()];
      while (!depth && take(",")) list.push(target());
      const out = list.map(t => {
        const r = convert(q, t);
        if (isList(r) || !q.by) return r;
        const twice = t.unit && handConversion(q, r);
        if (twice) ctx.note = twice;
        const { by, ...rest } = r;
        return rest;
      });
      ctx.converted = true;
      if (!depth) ctx.outputs = out;
      for (const r of out) if (ctx.steps.length < 40) ctx.steps.push(`${display(q)} = ${display(r)}`);
      return out[0];
    }
    function target() {
      if (take("%")) return take("of") ? { pct: true, of: sum() } : { pct: true };
      if (take("SI")) return { si: true };
      const start = i;
      const first = unitExpr();
      const more = [];
      while (isWord() && !isWord("to")) {
        const s = i, e = unitExpr();
        if (e.u.length !== 1) { i = s; break; }
        more.push(e);
      }
      if (more.length) {
        const list = [first, ...more].map(e => {
          if (e.u.length !== 1 || e.u[0][1] !== 1) throw Error("Split a quantity into simple units, like ft in or h min.");
          return e.u[0][0];
        });
        return { mixed: list };
      }
      const text = tokens.slice(start, i).map((t, k, a) => (k && a[k - 1].t === "num" && t.t === "word" ? " " : "") + (t.s ?? t.v)).join("");
      return { unit: first, text };
    }
    function unitExpr() {
      let q = unitFactor();
      while (isOp("*") || isOp("/") || isWord("per")) {
        const op = tokens[i++].s;
        q = mul(q, perDegree(unitFactor()), op === "*" ? 1 : -1, true);
      }
      return q;
    }
    // W/°C and kg/m³ per °C are per degree of difference, not per reading.
    const perDegree = q => isTemp(q) && q.u.length === 1 ? measured(1, exact.get("Δ" + q.u[0][0].symbol)) : q;
    function unitFactor() {
      if (take("(")) {
        const q = unitExpr();
        if (!take(")")) throw Error("Missing closing parenthesis.");
        return q;
      }
      if (peek()?.t === "num") {
        const n = tokens[i++].v;
        return isWord() ? mul(plain(n), unitFactor(), 1) : plain(n);
      }
      const t = peek();
      if (t?.t !== "word" || reserved.has(t.s) && t.s !== "in" && !builtin(t.s)) throw Error(t ? `Expected a unit, not “${t.s}”.` : "Choose a target unit after “to”.");
      i++;
      let q = measured(1, findUnit(t.s, true));
      if (isOp("^")) { i++; q = pow(q, plain(signedNumber())); }
      return q;
    }
    function signedNumber() {
      const neg = take("-");
      if (peek()?.t !== "num") throw Error("Use a number as the power.");
      return (neg ? -1 : 1) * tokens[i++].v;
    }
    function sum() {
      let a = product();
      while (isOp("+") || isOp("-")) {
        const op = tokens[i++].s, b = product();
        const r = add(a, b, op === "+" ? 1 : -1);
        step(a, op === "-" ? "−" : "+", b, r);
        a = r;
      }
      return a;
    }
    function product() {
      let a = unary();
      for (;;) {
        let op;
        if (isOp("*")) op = "*";
        else if (isOp("/") || isWord("per")) op = "/";
        else if (isOp("(") && !isList(a)) op = "(";
        else return a;
        if (op !== "(") i++;
        // "per day" or "/day": a bare unit word makes a rate, like 5 h/day.
        const bare = op === "/" && isWord() && !isOp("(", 1) && !isOp("^", 1) && !ctx.vars.has(peek().s) && !!findUnit(peek().s, false);
        const at = i;
        let b = op === "/" ? unary("denominator") : unary();
        if (bare && i === at + 1) b = perDegree(b);
        const r = mul(a, b, op === "/" ? -1 : 1, bare);
        step(a, op === "/" ? "÷" : "×", b, r);
        // A quantity times or over a number written alone, like h × 60: remembered in case it is a conversion
        // done by hand (see handConversion).
        const alone = i === at + 1 && tokens[at].t === "num" && !isList(r) && !isList(a) && a.u.length;
        if (alone) { r.by = [...(a.by || []), { n: b.v, op }]; ctx.by.push(r.by[r.by.length - 1]); }
        else if (a.by && !isList(r)) r.by = a.by;
        a = r;
      }
    }
    function unary(mode) {
      // -40 °C is a reading below zero, not the negative of a reading.
      if (isOp("-") && peek(1)?.t === "num" && isWord(undefined, 2)) {
        const u = findUnit(peek(2).s, false);
        if (u?.kind === "temp") {
          i++;
          tokens[i] = { ...tokens[i], v: -tokens[i].v };
          return power(mode);
        }
      }
      if (take("-")) return negate(unary(mode));
      if (take("+")) return unary(mode);
      return power(mode);
    }
    function power(mode) {
      const a = postfix(mode);
      if (take("^")) {
        const b = unary();
        const r = pow(a, b);
        step(a, "^", b, r);
        return r;
      }
      return a;
    }
    function postfix(mode) {
      let q = primary(mode);
      if (isOp("%")) {
        i++;
        if (q.kind || !empty(q.d)) throw Error("Use % after a plain number, like 15%.");
        q = { ...mul(q, plain(0.01), 1), pct: true };
        if (take("of")) {
          const b = unary(), r = mul(b, { ...q, pct: false }, 1);
          step(q, "of", b, r);
          return r;
        }
      }
      return q;
    }
    function primary(mode) {
      const t = peek();
      if (!t) throw Error("The line ends early. Finish the expression.");
      if (t.t === "num") { i++; return withUnits(plain(t.v)); }
      if (t.t === "date") { i++; return parseDate(t.s); }
      if (isOp("(")) {
        i++;
        if (++parens > 16) throw Error("Use at most 16 levels of parentheses.");
        depth++;
        const q = conversion();
        depth--;
        parens--;
        if (!take(")")) throw Error("Missing closing parenthesis.");
        return q;
      }
      if (isOp("[")) {
        i++;
        const list = [];
        depth++;
        if (!isOp("]")) do {
          const x = conversion();
          if (isList(x)) throw Error("Lists can’t contain lists.");
          list.push(x);
        } while (take(","));
        depth--;
        if (!take("]")) throw Error("Missing closing bracket.");
        if (list.length > 1000) throw Error("Use at most 1,000 values in a list.");
        return withUnits({ list });
      }
      if (t.t === "word") {
        i++;
        return word(t.s, mode);
      }
      throw Error(t.s === ")" ? "There’s an extra closing parenthesis." : `Unexpected “${t.s}”.`);
    }
    // Numbers take the units written after them: 5 ft 6 in, 2 L/person, 3 kW h.
    function withUnits(q) {
      let first = true, counting = false;
      while (isWord()) {
        const w = peek().s;
        if (keywords.has(w) && !(first && w === "in")) break;
        if (!first && (w === "in" || ctx.vars.has(w))) break;
        if (isOp("(", 1)) break;
        let f = null;
        const known = findUnit(w, false);
        if (known) f = measured(1, known);
        else if (first && (ctx.vars.has(w) || constants[w])) f = value(w);
        else if ((first || counting) && !ctx.strict && !constants[w]) f = measured(1, autoUnit(w));
        if (!f) break;
        i++;
        if (isOp("^") && (peek(1)?.t === "num" || (isOp("-", 1) && peek(2)?.t === "num"))) {
          i++;
          f = pow(f, plain(signedNumber()));
        }
        if (f.kind === "temp" && !isList(q)) {
          if (!first) throw Error("A temperature reading takes no other units.");
          return measured(q.v, known);
        }
        q = isList(q) && f.kind === "temp" ? { list: q.list.map(x => measured(x.v, known)) } : mul(q, f, 1);
        counting = (first || counting) && !!known?.multiplier;
        first = false;
        // 5 ft 6 in and 1 h 30 min are one measurement.
        while (!isList(q) && peek()?.t === "num" && isWord(undefined, 1)) {
          const u = findUnit(peek(1).s, false);
          if (!u || u.kind || !same(u.d, q.d)) break;
          const part = measured(tokens[i].v, u);
          i += 2;
          q = add(q, part, 1);
        }
      }
      return q;
    }
    function value(name) {
      if (ctx.vars.has(name)) return ctx.vars.get(name);
      return constants[name]();
    }
    function word(name, mode) {
      if (functions[name] && isOp("(")) {
        i++;
        const args = [];
        depth++;
        if (!isOp(")")) do args.push(conversion()); while (take(","));
        depth--;
        if (!take(")")) throw Error(`Missing closing parenthesis after ${name}(.`);
        const r = functions[name](args, ctx);
        if (ctx.steps.length < 40) ctx.steps.push(`${name}(${args.map(a => display(a)).join(", ")}) = ${display(r)}`);
        return r;
      }
      if (name === "today" || name === "tomorrow" || name === "yesterday") {
        const now = ctx.now();
        const day = Date.UTC(now.getFullYear(), now.getMonth(), now.getDate()) / 1000;
        return dateOf(day + 86400 * { today: 0, tomorrow: 1, yesterday: -1 }[name]);
      }
      if (name === "now") {
        const n = ctx.now();
        return dateOf(Date.UTC(n.getFullYear(), n.getMonth(), n.getDate(), n.getHours(), n.getMinutes()) / 1000);
      }
      if (name === "ans") {
        if (!ctx.ans) throw Error("There’s no answer above to use.");
        return ctx.ans;
      }
      if (name === "total") {
        if (!ctx.block.length) throw Error("total adds up the lines above it, back to a blank line or heading.");
        return total(ctx.block, "total");
      }
      if (ctx.vars.has(name) || constants[name]) return value(name);
      const u = findUnit(name, false);
      if (u) return measured(1, u);
      // A name whose own line failed is not a new thing to count by: fuel / use says where use went wrong.
      if (ctx.failed.has(name)) throw Error(`“${name}” has a problem on line ${ctx.failed.get(name)}.`);
      if (mode === "denominator" && !ctx.strict && !reserved.has(name)) return measured(1, autoUnit(name));
      if (functions[name]) throw Error(`Use ${name}( ) with parentheses.`);
      throw Error(`Unknown name “${name}”. Define it first, like ${name} = 5 kg.`);
    }
    function findUnit(name, create) {
      const own = ctx.units.get(name) || ctx.units.get(singular(name));
      if (own) {
        own.forms.add(name);
        return own;
      }
      const u = builtin(name);
      if (u) return u;
      if (create && !ctx.strict && !reserved.has(name)) return autoUnit(name);
      if (create) throw Error(`Unknown unit “${name}”. Check spelling and case in the glossary.`);
      return null;
    }
    function autoUnit(name) {
      if (!/^[\p{L}_][\p{L}\p{N}_]+$/u.test(name)) throw Error(`Unknown name “${name}”. Define it first, like ${name} = 5 kg.`);
      const u = countUnit(name);
      u.auto = true;
      ctx.units.set(u.base, u);
      ctx.newUnits.push(u);
      return u;
    }
    return { line, at: () => i, tokens, findUnit };
  }

  // Pick display units for ordinary answers. Keep the original quantity for
  // arithmetic (including ans), assignments, and explicit conversion targets.
  const displayTargets = new Map();
  function pair(key, metric, imperial, ...aliases) {
    for (const symbol of [metric, imperial, ...aliases]) {
      if (!displayTargets.has(symbol)) displayTargets.set(symbol, [key, metric, imperial]);
    }
  }
  pair("temperature", "°C", "°F", "K");
  pair("temperature", "Δ°C", "Δ°F", "ΔK");
  pair("distance", "km", "mi");
  pair("distance", "m", "ft");
  pair("distance", "cm", "in");
  pair("distance", "mm", "in");
  pair("distance", "m", "yd");
  pair("distance", "km/h", "mph");
  pair("distance", "m/s", "mph");
  pair("other", "kg", "lb");
  pair("other", "g", "oz");
  pair("other", "L", "imp gal");
  pair("other", "mL", "imp fl oz");
  pair("other", "m³", "ft³");
  pair("other", "kPa", "psi");
  pair("other", "ha", "acre");
  pair("other", "km²", "mi²");
  pair("other", "m²", "ft²");
  pair("other", "cm²", "in²");
  pair("other", "m²", "yd²");
  pair("other", "N", "lbf");
  for (const u of ["US gal", "US qt", "US pt"]) pair("other", "L", u);
  for (const u of ["US cup", "US fl oz", "tbsp", "tsp"]) pair("other", "mL", u);

  function preferredQuantity(q, imperial) {
    if (!imperial || q.as || q.mixed || isDate(q) || q.pct) return q;
    if (isList(q)) return { list: q.list.map(x => preferredQuantity(x, imperial)) };
    if (q.u.some(([u]) => u.custom)) return q;
    let pair;
    if (q.u.length === 1 && q.u[0][1] === 1) pair = displayTargets.get(q.u[0][0].symbol);
    else if (same(q.d, dims.Area)) pair = displayTargets.get("m²");
    else if (same(q.d, dims.Volume)) pair = displayTargets.get("m³");
    else if (same(q.d, dims.Speed)) pair = displayTargets.get("km/h");
    if (!pair) return q;
    const [key, metric, customary] = pair;
    return { ...q, u: [[exact.get(imperial[key] ? customary : metric), 1]] };
  }

  // ---------- Sheets ----------
  const nameRE = /^[\p{L}_][\p{L}\p{N}_]*$/u;
  function context(opts = {}) {
    counted.clear();
    return { vars: new Map(), units: new Map(), failed: new Map(), block: [], ans: null, strict: !!opts.strict, imperial: opts.imperial,
      now: opts.now ? () => new Date(opts.now) : () => new Date(), steps: [], newUnits: [], outputs: null, by: [], note: "", converted: false };
  }
  function evalLine(src, ctx, n) {
    const trimmed = src.trim();
    if (!trimmed) { ctx.block = []; return { kind: "blank" }; }
    if (/^(#|\/\/)/.test(trimmed)) {
      ctx.block = [];
      return { kind: "comment", text: trimmed.replace(/^(#+|\/\/)\s*/, ""), heading: /^#(?!#)/.test(trimmed) };
    }
    let code = src.replace(/\s(#|\/\/).*$/, "");
    let label = "";
    const lm = /^\s*([^=:#[]*\p{L}[^=:#[]*?)\s*:(.*)$/u.exec(code);
    if (lm && !/\d:\d/.test(code)) {
      label = lm[1].trim();
      code = lm[2];
      if (!code.trim()) { ctx.block = []; return { kind: "comment", text: label, heading: true }; }
    }
    ctx.steps = [];
    ctx.newUnits = [];
    ctx.outputs = null;
    ctx.by = [];
    ctx.note = "";
    ctx.converted = false;
    let name = "";
    try {
      const tokens = tokenize(code);
      if (tokens[0]?.t === "word" && tokens[0].s === "unit" && tokens[1]?.t === "word") {
        name = tokens[1].s;
        if (!nameRE.test(name) || reserved.has(name)) throw Error(`“${name}” can’t be a unit name. Use letters, digits and _.`);
        if (builtin(name)) throw Error(`“${name}” is already a unit. Choose another name.`);
        let u;
        if (tokens.length === 2) u = countUnit(name);
        else {
          if (!(tokens[2]?.t === "op" && tokens[2].s === "=")) throw Error("Write unit name, or unit name = amount, like unit cup_rice = 185 g.");
          const p = parser(tokens.slice(3), ctx), q = p.line();
          if (p.at() !== tokens.length - 3) throw Error(`Check the operators near “${tokens[3 + p.at()].s}”.`);
          if (isList(q) || q.kind) throw Error("Define a unit as a plain amount, like unit cup_rice = 185 g.");
          if (!q.v) throw Error("A unit can’t be zero.");
          u = countUnit(name, q.v, q.d);
          u.def = display(q);
          u.group = describe(q);
        }
        ctx.units.set(u.base, u);
        const q = measured(1, u);
        return { kind: "unit", label, name, value: q, values: [q], unit: u, steps: [], newUnits: [] };
      }
      if (tokens[0]?.t === "word" && tokens[1]?.t === "op" && tokens[1].s === "=") {
        name = tokens[0].s;
        if (!nameRE.test(name) || reserved.has(name) || constants[name] && name !== "e") {
          throw Error(`“${name}” is a built-in name. Choose another variable name.`);
        }
        if (tokens.length === 2) throw Error(`Give ${name} a value, like ${name} = 5 kg.`);
      }
      const body = name ? tokens.slice(2) : tokens;
      const p = parser(body, ctx), q = p.line();
      if (p.at() !== body.length) {
        const bad = body[p.at()];
        throw Error(bad.s === ")" ? "There’s an extra closing parenthesis." : `Check the operators near “${bad.s ?? bad.v}”.`);
      }
      const values = ctx.outputs || [name ? q : preferredQuantity(q, ctx.imperial)];
      if (name) { ctx.vars.set(name, q); ctx.failed.delete(name); }
      ctx.ans = q;
      ctx.block.push(q);
      // note: something that worked out but is probably not what was meant.
      const note = ctx.note || (!ctx.converted && handTime(q, ctx.by)) || undefined;
      return { kind: name ? "assign" : "value", label, name, value: values[0], values, steps: ctx.steps, newUnits: ctx.newUnits, note };
    } catch (e) {
      if (name) { ctx.failed.set(name, n + 1); ctx.vars.delete(name); }
      return { kind: "error", label, name, error: e.message };
    }
  }
  function evaluateSheet(text, opts = {}) {
    const ctx = context(opts);
    const lines = String(text).split("\n");
    if (lines.length > 5000) throw Error("Use at most 5,000 lines in a calculation.");
    return { lines: lines.map((l, n) => evalLine(l, ctx, n)), vars: ctx.vars, units: [...ctx.units.values()] };
  }

  // ---------- Colouring a sheet ----------
  // Splits each line into [kind, text] pieces, reading it the way evalLine does,
  // so the colours say how Ark understood it. sheet is evaluateSheet(text).
  // Kinds: head, note, label, num, op, kw, var, unit, own (the sheet's units),
  // fn, const, and "" for spaces and anything else.
  const builtinNames = new Set(["today", "now", "tomorrow", "yesterday", "ans", "total"]);
  function highlight(text, sheet) {
    const vars = new Set(), own = new Set();
    for (const l of sheet?.lines || []) if (l.name && l.kind !== "unit") vars.add(l.name);
    for (const u of sheet?.units || []) if (u.custom) own.add(u.base);
    // Where a unit is expected (after a number, or after "to"), a unit wins over
    // a name, as it does when the line is worked out. "in" is inches only there.
    const word = (w, next, unitish, afterNum) => unitish && own.has(singular(w)) ? "own"
      : w === "in" ? (afterNum ? "unit" : "kw")
      : unitish && builtin(w) ? "unit"
      : vars.has(w) ? "var"
      : own.has(singular(w)) ? "own"
      : functions[w] && next === "(" ? "fn"
      : keywords.has(w) || w === "SI" ? "kw"
      : constants[w] || builtinNames.has(w) ? "const"
      : builtin(w) ? "unit" : "";
    return String(text).split("\n").map(src => {
      const out = [];
      const push = (k, t) => {
        if (!t) return;
        const last = out.at(-1);
        if (last && last[0] === k) last[1] += t;
        else out.push([k, t]);
      };
      const trimmed = src.trim();
      if (/^(#|\/\/)/.test(trimmed)) { push(/^#(?!#)/.test(trimmed) ? "head" : "note", src); return out; }
      const cm = /\s(#|\/\/)/.exec(src);
      let code = cm ? src.slice(0, cm.index) : src;
      const lm = /^(\s*)([^=:#[]*\p{L}[^=:#[]*?\s*:)/u.exec(code);
      if (lm && !/\d:\d/.test(code)) {
        push("", lm[1]);
        push("label", lm[2]);
        code = code.slice(lm[0].length);
      }
      let i = 0, afterNum = false, run = false, target = false;
      while (i < code.length) {
        const rest = code.slice(i);
        let m, k = "";
        if ((m = /^\s+/.exec(rest))) k = "";
        else if ((m = /^\d{4}-\d{2}-\d{2}(?:[T ]\d{1,2}:\d{2})?(?![\d:])/.exec(rest) || /^(?:\d+(?:\.\d*)?|\.\d+)(?:[eE][+-]?\d+)?|^[½¼¾⅓⅔⅛]/.exec(rest))) k = "num";
        else if (afterNum && (m = /^['"\u2032\u2033]/.exec(rest))) k = "unit";
        else if ((m = /^(->|\*\*|[-+*/^()[\],=%×·÷\u2212\u2192])/.exec(rest))) k = m[0] === "->" || m[0] === "\u2192" ? "kw" : "op";
        else {
          const multi = spaced.find(n => rest.startsWith(n) && !/[\p{L}\p{N}_]/u.test(rest[n.length] || ""));
          m = multi ? [multi] : /^[\p{L}_°][\p{L}\p{N}_°²³]*/u.exec(rest) || [rest[0]];
          k = multi ? "unit" : /^[\p{L}_°]/u.test(m[0]) ? word(m[0], rest.slice(m[0].length).trimStart()[0], run || target, afterNum || target) : "";
        }
        push(k, m[0]);
        if (!/^\s/.test(m[0])) {
          run = k === "num" || run && (k === "unit" || k === "own"); // 3 dozen eggs
          afterNum = k === "num";
          target ||= k === "kw" && /^(to|as|in|->|\u2192)$/.test(m[0]);
        }
        i += m[0].length;
      }
      if (cm) push("note", src.slice(cm.index));
      return out;
    });
  }

  // One expression, as typed into search or the old scratchpad.
  function evaluate(input, opts = {}) {
    const ctx = context(opts);
    const r = evalLine(String(input), ctx, 0);
    if (r.kind === "error") throw Error(r.error);
    if (!r.value) throw Error("Enter a calculation.");
    const q = r.value;
    const [value, unit] = isList(q) || isDate(q) || q.pct || q.mixed ? [q.v, ""] : parts(q);
    return { value, unit, text: display(q), steps: r.steps, quantity: q };
  }
  function convertNumber(n, from, to) {
    const ctx = context({ strict: true }), p = parser([], ctx);
    const u = p.findUnit(from, true), t = p.findUnit(to, true);
    const q = convert(measured(n, u), { unit: measured(1, t) });
    return parts(q)[0];
  }

  // ---------- Other ways to show a result ----------
  const nice = n => { const a = Math.abs(n); return a === 0 ? 0 : a >= 0.1 && a < 1e5 ? 0 : a < 0.1 ? Math.log10(0.1 / a) : Math.log10(a / 1e5); };
  const familiar = units.filter(u => !u.kind && !u.multiplier && !["imp fl oz", "metric cup", "nmi", "st", "in³", "mWh", "MWh", "MW", "mW", "kgf", "inHg", "cal", "bbl", "rev"].includes(u.symbol));
  function equivalents(q, sheetUnits = [], max = 6) {
    if (!q || isList(q)) return [];
    if (isDate(q)) {
      const iso = new Date(q.v * 1000).toISOString().slice(0, q.v % 86400 ? 16 : 10).replace("T", " ");
      const today = new Date(), t0 = Date.UTC(today.getFullYear(), today.getMonth(), today.getDate()) / 1000;
      const days = Math.round((q.v - t0) / 86400);
      return [{ text: iso }, { text: days === 0 ? "today" : days > 0 ? `in ${format(days, 15)} day${days === 1 ? "" : "s"}` : `${format(-days, 15)} day${days === -1 ? "" : "s"} ago` }];
    }
    if (q.pct) return [{ text: format(q.v, 8) }];
    const current = display(q);
    const seen = new Set([current]), out = [];
    const offer = (r, targetText) => {
      const text = display(r);
      if (seen.has(text)) return;
      seen.add(text);
      out.push({ text, target: targetText, score: nice(parts(r)[0]) });
    };
    if (isTemp(q)) {
      for (const u of units.filter(u => u.kind === "temp")) offer({ ...q, u: [[u, 1]] }, u.symbol);
      return out.slice(0, max);
    }
    if (empty(q.d)) {
      if (q.u.length === 1 && q.u[0][0].group === "Angle") for (const u of units.filter(u => u.group === "Angle")) offer({ ...q, u: [[u, 1]], as: undefined }, u.symbol);
      else if (q.u.length) out.push({ text: format(q.v * 100) + "%", target: "%" });
      else if (q.v !== 0 && Math.abs(q.v) <= 1) out.push({ text: format(q.v * 100) + "%", target: "%" });
      return out.slice(0, max);
    }
    const pool = [...familiar, ...sheetUnits.filter(u => u.custom)];
    const show = q.mixed || q.as ? simplify(q.u, q.d) : q.u;
    if (q.mixed || q.as) offer({ ...q, u: show, mixed: undefined, as: undefined }, unitText(show));
    const swaps = [];
    // Hz and rpm share a dimension with any rate per time, but 2/day is not a frequency.
    const freq = show.some(([u]) => u.group === "Frequency");
    for (const u of pool) if (same(u.d, q.d) && !(show.length === 1 && show[0][0] === u) && (freq || u.group !== "Frequency")) swaps.push([[u, 1]]);
    show.forEach(([u, p], j) => {
      for (const alt of pool) {
        if (alt === u || !same(alt.d, u.d) || alt.kind) continue;
        const s = show.map((t, k) => k === j ? [alt, p] : t);
        swaps.push(s);
      }
    });
    for (const s of swaps) offer({ ...q, u: s, mixed: undefined, as: undefined }, unitText(s));
    out.sort((a, b) => a.score - b.score);
    const mixedFor = [["s", ["year", "day", "h", "min"], 3600], ["m", ["mi", "ft", "in"], 0.3], ["kg", ["lb", "oz"], 0.5]];
    const result = out.filter(o => o.score < 2).slice(0, max);
    for (const [k, list, min] of mixedFor) {
      if (same(q.d, { [k]: 1 }) && Math.abs(q.v) >= min) {
        const us = list.map(s => exact.get(s)).filter(u => u.scale <= Math.abs(q.v) * 1.0000001).slice(0, 3);
        if (us.length > 1) {
          const text = mixedText(q, us, 3);
          if (!seen.has(text)) result.push({ text, target: us.map(u => u.symbol).join(" ") });
        }
      }
    }
    return result;
  }

  return { units, evaluate, evaluateSheet, highlight, equivalents, display, format, difference, describe, convert: convertNumber,
    functions: Object.keys(functions), constants: Object.keys(constants) };
})();
if (typeof module !== "undefined") module.exports = arkUnits;
