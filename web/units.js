// Shared by the converter, scratchpad and planners. Store magnitudes in SI
// until the last conversion. Temperature readings use a separate Celsius origin.
"use strict";
const arkUnits = (() => {
  // Exponents of metres, kilograms, seconds, amperes and temperature intervals.
  const dimensions = {
    Number: [0,0,0,0,0], Length: [1,0,0,0,0], Area: [2,0,0,0,0],
    Volume: [3,0,0,0,0], Mass: [0,1,0,0,0], Time: [0,0,1,0,0],
    Current: [0,0,0,1,0], Charge: [0,0,1,1,0], Voltage: [2,1,-3,-1,0],
    Power: [2,1,-3,0,0], Energy: [2,1,-2,0,0], Difference: [0,0,0,0,1],
    Temperature: [0,0,0,0,1],
  };
  const units = [], names = new Map();
  function unit(group, symbol, scale, aliases, example, offset = 0) {
    const u = { group, symbol, scale, aliases: aliases.split("|"), example, offset,
      dim: dimensions[group], absolute: group === "Temperature" };
    units.push(u);
    for (const name of [symbol, ...u.aliases]) names.set(name, u);
  }
  const gallon = 0.003785411784; // 231 cubic inches
  unit("Volume", "L", 0.001, "l|liter|liters|litre|litres", "A water bottle");
  unit("Volume", "mL", 1e-6, "ml|milliliter|milliliters|millilitres", "A measuring jug mark");
  unit("Volume", "m³", 1, "m3|cubic meter", "A storage tank");
  unit("Volume", "US gal", gallon, "US gallon|US gallons|gal US|us gal", "A US water jug");
  unit("Volume", "imp gal", 0.00454609, "imperial gallon|imperial gallons|imperial gal|UK gal|Imp gal", "An imperial fuel measure");
  unit("Volume", "US qt", gallon / 4, "qt|quart|quarts", "A soup container");
  unit("Volume", "US pt", gallon / 8, "pt|pint|pints", "A US pint jar");
  unit("Volume", "US cup", gallon / 16, "cup|cups|US cups", "A US recipe cup");
  unit("Volume", "metric cup", 0.00025, "metric cups", "A 250 mL recipe cup");
  unit("Volume", "US fl oz", gallon / 128, "fl oz|fluid ounce|fluid ounces", "A US drink label");
  unit("Volume", "imp fl oz", 0.00454609 / 160, "imperial fl oz|UK fl oz", "An imperial jug mark");
  unit("Volume", "tbsp", gallon / 256, "tablespoon|tablespoons", "A US tablespoon of oil");
  unit("Volume", "tsp", gallon / 768, "teaspoon|teaspoons", "A US teaspoon of salt");
  unit("Mass", "kg", 1, "kilogram|kilograms", "A bag of rice");
  unit("Mass", "g", 0.001, "gram|grams", "A serving of oats");
  unit("Mass", "mg", 1e-6, "milligram|milligrams", "Sodium on a food label");
  unit("Mass", "lb", 0.45359237, "lbs|pound|pounds", "A flour sack");
  unit("Mass", "oz", 0.45359237 / 16, "ounce|ounces", "A dry weight");
  unit("Length", "m", 1, "meter|meters|metre|metres", "A garden row");
  unit("Length", "cm", 0.01, "centimeter|centimeters", "Seedling spacing");
  unit("Length", "mm", 0.001, "millimeter|millimeters", "Rainfall depth");
  unit("Length", "km", 1000, "kilometer|kilometers", "A walking route");
  unit("Length", "in", 0.0254, "inch|inches", "A ruler mark");
  unit("Length", "ft", 0.3048, "foot|feet", "A board length");
  unit("Length", "mi", 1609.344, "mile|miles", "A road distance");
  unit("Area", "m²", 1, "m2|square meters", "A planting bed");
  unit("Area", "ft²", 0.3048 ** 2, "ft2|sq ft", "A floor area");
  unit("Time", "h", 3600, "hr|hrs|hour|hours", "Lamp runtime");
  unit("Time", "min", 60, "minute|minutes", "A cooking timer");
  unit("Time", "s", 1, "sec|second|seconds", "A short interval");
  unit("Time", "ms", 0.001, "millisecond|milliseconds", "A timer setting");
  unit("Time", "day", 86400, "d|days", "A 24-hour period");
  unit("Voltage", "V", 1, "volt|volts", "Nominal battery voltage");
  unit("Voltage", "mV", 0.001, "millivolt|millivolts", "A meter reading");
  unit("Current", "A", 1, "amp|amps|ampere|amperes", "Charger current");
  unit("Current", "mA", 0.001, "milliamp|milliamps", "Standby current");
  unit("Charge", "Ah", 3600, "amp hour|amp hours", "Battery capacity");
  unit("Charge", "mAh", 3.6, "milliamp hours", "Phone battery capacity");
  unit("Power", "W", 1, "watt|watts", "A lamp rating");
  unit("Power", "mW", 0.001, "milliwatt|milliwatts", "Sensor power");
  unit("Power", "kW", 1e3, "kilowatt|kilowatts", "Appliance power");
  unit("Power", "MW", 1e6, "megawatt|megawatts", "Power station output");
  unit("Energy", "Wh", 3600, "watt hour|watt hours", "Portable battery energy");
  unit("Energy", "mWh", 3.6, "milliwatt hours", "Small cell energy");
  unit("Energy", "kWh", 3.6e6, "kilowatt hour|kilowatt hours", "An electricity bill");
  unit("Energy", "MWh", 3.6e9, "megawatt hours", "Grid storage");
  unit("Energy", "J", 1, "joule|joules", "Work done");
  unit("Energy", "kJ", 1000, "kilojoule|kilojoules", "Food energy");
  unit("Energy", "kcal", 4184, "kilocalorie|kilocalories", "Food label Calories");
  unit("Temperature", "°C", 1, "C|degC|Celsius", "A thermometer reading");
  unit("Temperature", "°F", 5/9, "F|degF|Fahrenheit", "A thermometer reading", 32);
  unit("Temperature", "K", 1, "kelvin", "An absolute scale", 273.15);
  unit("Difference", "Δ°C", 1, "dC|delta C|ΔC", "A change in Celsius");
  unit("Difference", "Δ°F", 5/9, "dF|delta F|ΔF", "A change in Fahrenheit");
  unit("Difference", "ΔK", 1, "dK|delta K", "A change in kelvin");

  const scalar = { dim: dimensions.Number, scale: 1, offset: 0, symbol: "" };
  const same = (a, b) => a.dim.every((x, i) => x === b.dim[i]);
  function finite(n) {
    if (!Number.isFinite(n)) throw Error("The result is too large. Use smaller numbers.");
    return n;
  }
  function lookup(name) {
    if (names.has(name)) return names.get(name);
    throw Error(unknownUnit(name));
  }
  function unknownUnit(name) {
    if (/^gal(lons?)?$/i.test(name)) return "Specify US gal or imp gal.";
    return `Unknown unit “${name}”. Check spelling and case in the glossary.`;
  }
  function compatible(a, b) {
    if (same(a, b)) return;
    const pair = (x, y) => (same(a, x) && same(b, y)) || (same(b, x) && same(a, y));
    if (pair(lookup("Ah"), lookup("Wh"))) throw Error("Supply voltage to relate charge and energy. Try 12 V × 100 Ah to Wh.");
    if (pair(lookup("g"), lookup("L"))) throw Error("You need the ingredient’s density to relate volume and mass. Multiply cups by the measured grams per cup.");
    if (pair(lookup("W"), lookup("Wh"))) throw Error("Power and energy need a duration to relate them. Multiply W by hours to get Wh.");
    throw Error("The dimensions differ. Combine or convert like quantities.");
  }
  // Unit conversions can leave a few bits of roundoff at an exact boundary.
  function difference(a, b) {
    const delta = finite(a - b);
    return Math.abs(delta) <= 4 * Number.EPSILON * Math.max(Math.abs(a), Math.abs(b)) ? 0 : delta;
  }
  function measured(value, u) {
    finite(value);
    if (u.absolute && value < -273.15) {
      if (difference(value, -273.15)) throw Error("A temperature cannot be below absolute zero.");
      value = -273.15;
    }
    return { ...u, value };
  }
  function quantity(n, u) {
    return measured((n - u.offset) * u.scale, u);
  }
  function as(q, u) {
    compatible(q, u);
    if (!!q.absolute !== !!u.absolute) throw Error("Use °C or °F for readings and Δ°C or Δ°F for differences.");
    return finite(q.value / u.scale + u.offset);
  }
  function convert(n, from, to) {
    return as(quantity(n, lookup(from)), lookup(to));
  }
  function format(n, digits = 9) {
    finite(n);
    if (Math.abs(n) >= 1e12 || (n && Math.abs(n) < 1e-6)) return n.toExponential(digits - 1);
    return n.toLocaleString("en-US", { maximumSignificantDigits: digits });
  }
  function sum(a, b, sign) {
    compatible(a, b);
    let u = a;
    if (a.absolute && b.absolute) {
      if (sign > 0) throw Error("Add a difference such as 2 Δ°C to a reading. Two readings can only be subtracted.");
      u = lookup("Δ" + a.symbol);
    } else if (b.absolute) {
      if (sign < 0) throw Error("Subtract a difference from a reading, or subtract two readings.");
      u = b;
    }
    return measured(a.symbol === b.symbol ? a.value + sign * b.value : difference(a.value, -sign * b.value), u);
  }
  function product(a, b, sign) {
    if (a.absolute || b.absolute) throw Error("Use temperature differences for multiplication or division.");
    if (sign < 0 && b.value === 0) throw Error("Cannot divide by zero.");
    const dim = a.dim.map((x, i) => x + sign * b.dim[i]);
    const value = finite(sign > 0 ? a.value * b.value : a.value / b.value);
    let u = [a, b, scalar, ...units].find(x => !x.absolute && same(x, { dim }));
    if (!u) {
      const symbol = ["m","kg","s","A","ΔK"].map((s,i) => dim[i] === 1 ? s : dim[i] ? s + "^" + dim[i] : "").filter(Boolean).join("·");
      u = { ...scalar, dim, symbol };
    }
    return { ...u, value };
  }

  // Only table names are units. Longest first so "US fl oz" stays one token.
  const sorted = [...names.keys()].sort((a,b) => b.length - a.length);
  function tokenize(input) {
    if (input.length > 512) throw Error("Use at most 512 characters.");
    let rest = input.trim().replace(/\s+/g, " ").replace(/[×·]/g, "*").replace(/÷/g, "/").replace(/−/g, "-").replace(/->/g, " to ");
    const tokens = [];
    while (rest) {
      if (tokens.length >= 128) throw Error("Use at most 128 numbers, units and operators.");
      const match = /^(?:\d+\.?\d*|\.\d+)(?:[eE][+-]?\d+)?|^[()+*/-]|^to\b/.exec(rest);
      const name = match?.[0] || sorted.find(s => rest.startsWith(s) && !/[a-zA-Z°Δ²³]/.test(rest[s.length] || ""));
      if (!name) throw Error(unknownUnit(rest.split(/[ ()+*/-]/)[0]));
      tokens.push(match ? (Number.isNaN(+name) ? name : finite(+name)) : lookup(name));
      rest = rest.slice(name.length).trimStart();
    }
    return tokens;
  }
  function evaluate(input) {
    const tokens = tokenize(input), steps = [];
    let i = 0;
    const peek = () => tokens[i];
    function take(s) {
      if (peek() !== s) return false;
      i++;
      return true;
    }
    const isUnit = () => typeof peek() === "object";
    const show = q => (format(as(q, q)) + " " + q.symbol).trim();
    function combine(a, op, b) {
      const q = op === "+" || op === "-" ? sum(a, b, op === "+" ? 1 : -1) : product(a, b, op === "*" ? 1 : -1);
      steps.push(`${show(a)} ${op === "*" ? "×" : op === "/" ? "÷" : op} ${show(b)} = ${show(q)}`);
      return q;
    }
    function atom(depth) {
      if (depth > 16) throw Error("Use at most 16 levels of parentheses.");
      const negative = take("-");
      if (!negative) take("+");
      if (take("(")) {
        const q = expression(depth + 1);
        if (!take(")")) throw Error("Missing closing parenthesis.");
        return negative ? product(quantity(-1, scalar), q, 1) : q;
      }
      if (typeof peek() !== "number") throw Error("Enter a number or a parenthesized expression.");
      const n = tokens[i++];
      const u = isUnit() ? tokens[i++] : scalar;
      if (u.absolute) return quantity(negative ? -n : n, u);
      let q = quantity(n, u);
      // Adjacent quantities, such as 5 ft 6 in, bind as a single measure.
      while (q.symbol && typeof peek() === "number" && typeof tokens[i+1] === "object") {
        q = combine(q, "+", quantity(tokens[i++], tokens[i++]));
      }
      return negative ? { ...q, value: -q.value } : q;
    }
    function term(depth) {
      let q = atom(depth);
      while (peek() === "*" || peek() === "/") {
        const op = tokens[i++];
        q = combine(q, op, isUnit() ? quantity(1, tokens[i++]) : atom(depth));
      }
      return q;
    }
    function expression(depth) {
      let q = term(depth);
      while (peek() === "+" || peek() === "-") q = combine(q, tokens[i++], term(depth));
      return q;
    }
    const q = expression(0);
    let target = q;
    if (take("to")) {
      if (!isUnit()) throw Error("Choose a target unit after “to”.");
      target = tokens[i++];
      while (peek() === "*" || peek() === "/") {
        const sign = tokens[i++] === "*" ? 1 : -1;
        if (!isUnit()) throw Error("Expected a target unit.");
        const u = tokens[i++];
        if (u.absolute || target.absolute) throw Error("Use differences in compound units.");
        target = { ...scalar, dim: target.dim.map((x,j) => x + sign * u.dim[j]),
          scale: target.scale * u.scale ** sign, symbol: target.symbol + (sign > 0 ? "·" : "/") + u.symbol };
      }
    }
    if (i !== tokens.length) throw Error("Check the operators, parentheses and target unit.");
    const value = as(q, target);
    if (target.symbol !== q.symbol) steps.push(`${show(q)} ≈ ${format(value)} ${target.symbol}`);
    return { value, unit: target.symbol, steps };
  }
  return { units, convert, evaluate, format, difference };
})();
if (typeof module !== "undefined") module.exports = arkUnits;
