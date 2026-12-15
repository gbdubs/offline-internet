"use strict";

// Keep edits in the controls. The only thing in a calculator URL is its ID.
const calculatorView = (() => {
  const { tools, calculate, defaults, initial } = arkCalculators;
  const { format, convert, units } = arkUnits;
  const glossary = { id: "glossary", title: "Unit glossary", icon: "book", category: "Units",
    terms: "print measures equivalence tables symbols aliases", purpose: "Look up symbols, examples and printable equivalents." };
  const all = [...tools, glossary];
  const unitTerms = units.flatMap(u => [u.group, u.symbol, ...u.aliases]).join(" ");
  const category = t => t.category || "Planning";
  const href = t => "#/calculators?tool=" + t.id;
  const link = t => `<a class="backlink" href="${esc(href(t))}">${ic(t.icon, "sm")}${esc(t.title)}</a>`;
  function matches(t, query, library = false) {
    const terms = ["calc calculator calculators", category(t), t.title, t.terms];
    if (t.category === "Units") terms.push(unitTerms);
    if (!library) {
      const fields = [...(t.fields || []), ...(t.rows?.fields || [])];
      terms.push(t.purpose, ...fields.map(f => f.label));
    }
    const words = terms.join(" ").toLowerCase().split(/\s+/);
    return query.toLowerCase().trim().split(/\s+/).every(q => library ? words.includes(q) : words.some(w => w.startsWith(q)));
  }
  function suggestions(q) {
    if (q.trim().length < 3) return "";
    const found = all.filter(t => matches(t, q, true));
    if (!found.length) return "";
    return `<div class="row wrap notice"><a href="#/calculators"><b>Calculators</b></a>${found.length <= 4 ? found.map(link).join("") : ""}</div>`;
  }
  function directory() {
    main.innerHTML = `<div class="calc-head row wrap"><h1 class="ttl">${ic("sliders","lg")}Calculators</h1>
      <input type="search" id="calc-search" aria-label="Search calculators" placeholder="Search calculators" autocomplete="off"></div>
      <p class="muted">Works offline on this device. Entries clear when you leave a calculator.</p>
      <div id="calc-list"></div>`;
    const search = $("#calc-search");
    search.oninput = () => {
      const found = all.filter(t => matches(t, search.value));
      $("#calc-list").innerHTML = ["Planning", "Health", "Units"].map(group => {
        const cards = found.filter(t => category(t) === group);
        return cards.length ? `<h2>${esc(group)}</h2><div class="calc-grid">${cards.map(t => `
          <a class="card tile" href="${esc(href(t))}"><h3 class="ttl">${ic(t.icon)}${esc(t.title)}</h3>
          <div class="muted small">${esc(t.purpose)}</div></a>`).join("")}</div>` : "";
      }).join("") || '<p role="status">No matching calculator. Try “solar” or “health”.</p>';
    };
    search.oninput();
    search.onkeydown = e => { if (e.key === "Enter") $("#calc-list a")?.click(); };
  }

  function glossaryView(box) {
    box.classList.add("print-units");
    box.innerHTML = `<div class="row wrap calc-head"><input type="search" id="unit-search" aria-label="Search units" placeholder="Search units, symbols or uses" autocomplete="off">
      <button class="btn" id="unit-print">Print tables</button></div><div id="unit-tables"></div>`;
    const search = $("#unit-search");
    const groups = [...new Set(units.map(u => u.group))];
    const practical = { "US cup": "mL", "metric cup": "mL", "US fl oz": "mL", "imp fl oz": "mL",
      tbsp: "mL", tsp: "mL", oz: "g", mg: "g", in: "cm", ft: "in", mi: "km", min: "s", s: "ms", ms: "s", kcal: "kJ" };
    const print = $("#unit-print");
    print.onclick = () => {
      const bridge = window.webkit?.messageHandlers?.ark;
      if (bridge) bridge.postMessage("printUnits");
      else window.print();
    };
    search.oninput = () => {
      const q = search.value.trim(), lower = q.toLowerCase();
      const exact = units.find(u => u.symbol === q);
      const tables = groups.map(group => {
        const list = units.filter(u => u.group === group);
        const rows = list.filter(u => exact ? u === exact :
          [u.symbol, ...u.aliases, u.group, u.example].some(s => s.toLowerCase().includes(lower)));
        if (!rows.length) return "";
        return `<table class="simple"><caption>${esc(group)}</caption>
          <thead><tr><th>Unit and aliases</th><th>Equivalent</th><th>Example</th></tr></thead>
          <tbody>${rows.map(u => {
            const to = practical[u.symbol] || (list.find(other => other !== u) || u).symbol;
            const n = u.symbol === "°F" ? 32 : u.absolute ? 0 : 1;
            return `<tr><th scope="row">${esc(n)} ${esc(u.symbol)}<span>${esc(u.aliases.join(", "))}</span></th>
              <td>≈ ${esc(format(convert(n, u.symbol, to)))} ${esc(to)}</td><td>${esc(u.example)}</td></tr>`;
          }).join("")}</tbody></table>`;
      }).join("");
      print.disabled = !tables;
      $("#unit-tables").innerHTML = tables ? `<h2>Unit equivalents</h2>
        <p class="small">Symbols are case-sensitive. Δ means a difference. Cups and spoons default to US customary. Values are rounded for display.</p>
        ${tables}<p class="small muted">${esc(tools.find(t => t.id === "convert").sources[0])}</p>`
        : '<p role="status">No matches. Try “volume” or “Wh”.</p>';
    };
    search.oninput();
  }
  function fieldsHTML(fields, data) {
    return fields.map(f => {
      const attrs = `name="${esc(f.key)}" autocomplete="off" ${f.optional ? "" : "required"}`;
      const value = data[f.key];
      let field;
      if (f.options) {
        field = `<select ${attrs}>${f.options.map(s => `<option ${s === value ? "selected" : ""}>${esc(s)}</option>`).join("")}</select>`;
      } else if (f.type === "textarea") {
        field = `<textarea ${attrs} rows="3" spellcheck="false" autocapitalize="off" placeholder="${esc(f.placeholder)}">${esc(value)}</textarea>`;
      } else {
        const limits = f.type === "number" ? `step="${f.integer ? "1" : "any"}" ${Number.isFinite(f.min) ? `min="${esc(f.min)}"` : ""} ${f.max != null ? `max="${esc(f.max)}"` : ""}` : "";
        field = `<input type="${esc(f.type)}" ${attrs} ${limits} value="${esc(value)}">`;
      }
      return `<label>${esc(f.label)}${field}</label>`;
    }).join("");
  }
  function editor(tool) {
    const { rows } = tool;
    $("#calc-editor").innerHTML = `<h1 class="ttl">${ic(tool.icon,"lg")}${esc(tool.title)}</h1>
      <p class="muted">${esc(tool.purpose)}</p>
      ${tool.category === "Health" ? '<p class="small">Private to this page. Ark clears these entries when you leave.</p>' : ""}
      ${tool.caution ? `<div class="notice warn small">${esc(tool.caution)}</div>` : ""}
      <details class="calc-help"><summary>How to use</summary><p>${esc(tool.how)}</p>
        <p>${esc(tool.limits)}</p><h3>Sources</h3>${tool.sources.map(s => `<p class="small muted">${esc(s)}</p>`).join("")}</details>
      <div class="calc-layout">
        <form class="card" id="calc-form" autocomplete="off" novalidate>
          <div class="row wrap"><h2 class="spacer">Inputs</h2><button type="button" class="btn small" id="calc-example">Load example</button>
          <button type="button" class="btn small" id="calc-reset">${ic("refresh","sm")}Reset</button></div>
          <div id="calc-fields" class="plan-form"></div><div id="calc-rows"></div>
          <div class="row wrap">${rows ? `<button type="button" class="btn" id="calc-add">${ic("plus","sm")}Add ${esc(rows.label.toLowerCase())}</button>` : ""}
            <button class="btn primary">Calculate</button></div>
          <span id="calc-error" role="alert" tabindex="-1"></span>
        </form>
        <section class="card" id="calc-answer" aria-live="polite" tabindex="-1"></section>
      </div>
      ${tool.guide ? `<p>Related guide · <a href="#/learn?g=${esc(tool.guide)}">${esc(tool.guideTitle)}</a></p>` : ""}
      ${tool.category === "Units" ? '<details class="calc-help"><summary>Unit glossary and printable tables</summary><div id="calc-units"></div></details>' : ""}`;
    const form = $("#calc-form"), answer = $("#calc-answer"), error = $("#calc-error"), list = $("#calc-rows");
    function appendRow(data) {
      list.insertAdjacentHTML("beforeend", `<fieldset><legend></legend><div class="plan-form">${fieldsHTML(rows.fields, data)}</div>
        <button type="button" class="btn small" data-remove>Remove</button></fieldset>`);
    }
    function renumber() {
      [...list.children].forEach((el, i) => {
        const label = rows.label + " " + (i + 1);
        $("legend", el).textContent = label;
        $("button", el).setAttribute("aria-label", "Remove " + label);
        $("button", el).hidden = list.children.length === 1;
      });
    }
    function update(submitted = false) {
      const previous = $("[aria-invalid]", form);
      previous?.removeAttribute("aria-invalid");
      previous?.removeAttribute("aria-describedby");
      error.textContent = "";
      form.append(error);
      answer.innerHTML = `<h2>Result</h2><p class="muted">Fill in the inputs or load the example.</p><p class="small">${esc(tool.formula)}</p>`;
      const controls = [...form.elements];
      if (!submitted && controls.some(el => el.validity.valueMissing) && !controls.some(el => el.validity.badInput)) return;
      const values = (fields, box) => Object.fromEntries(fields.map(f => {
        const el = $(`[name="${f.key}"]`, box);
        return [f.key, el.validity.badInput ? NaN : el.value];
      }));
      try {
        const raw = values(tool.fields, form);
        if (rows) raw.rows = [...list.children].map(el => values(rows.fields, el));
        const { results, steps } = calculate(tool, raw);
        const digits = tool.category === "Units" ? 9 : tool.category === "Health" ? 16 : 5;
        answer.innerHTML = `<h2>Result</h2><dl>${results.map(r => `<div><dt>${esc(r.label)}</dt><dd>${esc(typeof r.value === "number" ? format(r.value, digits) : r.value)} ${esc(r.unit)}</dd></div>`).join("")}</dl>
          <p>${esc(tool.interpretation)}</p><h3>Calculation</h3><p class="small muted">${esc(tool.formula)}</p>
          ${steps.map(s => `<p class="small">${esc(s)}</p>`).join("")}`;
        if (submitted) answer.focus();
      } catch (e) {
        const box = e.row == null ? form : list.children[e.row];
        const field = e.key ? $(`[name="${e.key}"]`, box) : $("textarea", form);
        if (field) {
          field.setAttribute("aria-invalid", "true");
          field.setAttribute("aria-describedby", error.id);
          field.after(error);
        }
        error.textContent = e.message;
        if (submitted) (field || error).focus();
      }
    }
    function load(example) {
      const data = initial(tool, example);
      $("#calc-fields").innerHTML = fieldsHTML(tool.fields, data);
      list.replaceChildren();
      data.rows?.forEach(appendRow);
      renumber();
      update();
    }
    form.onsubmit = e => { e.preventDefault(); update(true); };
    form.oninput = () => update();
    $("#calc-example").onclick = () => load(true);
    $("#calc-reset").onclick = () => load(false);
    if (rows) {
      $("#calc-add").onclick = () => {
        appendRow(defaults(rows.fields));
        renumber();
        $("input", list.lastElementChild).focus();
        update();
      };
      list.onclick = e => {
        const button = e.target.closest("[data-remove]");
        if (!button) return;
        button.closest("fieldset").remove();
        renumber();
        $("#calc-add").focus();
        update();
      };
    }
    load(false);
    const box = $("#calc-units");
    if (box) box.parentElement.ontoggle = () => {
      box.classList.toggle("print-units", box.parentElement.open);
      if (box.parentElement.open && !box.children.length) glossaryView(box);
    };
  }
  function open(params) {
    const tool = all.find(t => t.id === params.get("tool"));
    if (!tool) return directory();
    main.innerHTML = `<nav class="row wrap calc-nav" aria-label="Related calculators">
      <a href="#/calculators" class="backlink">${ic("arrow-left","sm")}Calculators</a>
      ${all.filter(t => category(t) === category(tool) && t !== tool).map(link).join("")}</nav>
      <div id="calc-editor"></div>`;
    if (tool === glossary) {
      $("#calc-editor").innerHTML = '<h1>Unit glossary</h1><div id="calc-units"></div>';
      glossaryView($("#calc-units"));
    } else editor(tool);
  }
  return { open, suggestions };
})();
