"use strict";

// Use a reversible subset for direct editing. Keep other Markdown literal
// (including fences, tables, images and front matter) instead of converting
// arbitrary rendered HTML back to Markdown.
function writingHTML(text) {
  function inline(line, depth = 0) {
    if (depth > 6 || line.length > 8192) return esc(line);
    const token = /\\.|`[^`]+`|(?<!!)\[[^\]\n]+\]\((?:https?:\/\/|#\/|\/files\/|\/kiwix\/)[^()\s]+\)|\*\*\S(?:.*?\S)?\*\*|__\S(?:.*?\S)?__|~~\S(?:.*?\S)?~~|\*[^*\s](?:[^*]*\S)?\*|(?<!\w)_[^_\s](?:[^_]*\S)?_(?!\w)/g;
    let html = "", pos = 0;
    for (const m of line.matchAll(token)) {
      html += esc(line.slice(pos,m.index));
      const s = m[0];
      pos = m.index + s.length;
      if (s[0] === "\\") html += esc(s);
      else if (s[0] === "[") {
        const end = s.indexOf("]("), url = s.slice(end+2,-1);
        html += '<a href="' + esc(url) + '" title="' + esc(url) + '">' + inline(s.slice(1,end),depth+1) + "</a>";
      } else {
        const mark = s[0] === s[1] ? s.slice(0,2) : s[0];
        const tag = mark === "\x60" ? "code" : mark === "~~" ? "s" : mark.length === 2 ? "b" : "i";
        const content = s.slice(mark.length,-mark.length);
        html += "<" + tag + ' data-mark="' + esc(mark) + '">' + (tag === "code" ? esc(content) : inline(content,depth+1)) + "</" + tag + ">";
      }
    }
    return html + esc(line.slice(pos));
  }
  let fence = "", list = "", html = "", n = 1;
  const lines = text.split("\n");
  for (const [i,line] of lines.entries()) {
    const delim = line.match(/^ *(`{3,}|~{3,})/)?.[1];
    const raw = fence || delim || (i === 0 && line === "---") || /^(?: {4}|\t|\s*\||\s*!\[)/.test(line);
    if (fence) {
      if (line.trim() === fence) fence = "";
    } else if (delim || i === 0 && line === "---") fence = delim || "---";
    const item = !raw && line.match(/^([-*+]|\d{1,8}\.) (.*)$/);
    const type = item ? item[1].endsWith(".") ? "ol" : "ul" : "";
    if (list && (type !== list || list === "ol" && parseInt(item[1],10) !== n)) {
      html += "</" + list + ">";
      list = "";
    }
    if (item) {
      if (!list) {
        list = type;
        n = parseInt(item[1],10) || 1;
        html += list === "ol" ? '<ol start="' + n + '">' : "<ul>";
      }
      html += '<li data-bullet="' + esc(item[1]) + '">' + (inline(item[2]) || "<br>") + "</li>";
      n++;
      continue;
    }
    const block = !raw && line.match(/^(#{1,6}|>) (.*)$/);
    const tag = !block ? "div" : block[1] === ">" ? "blockquote" : "h" + block[1].length;
    const content = raw ? esc(line) : inline(block ? block[2] : line);
    html += "<" + tag + (raw ? ' class="md-literal"' : "") + ">" + (content || "<br>") + "</" + tag + ">";
  }
  return html + (list ? "</" + list + ">" : "");
}

function writingSource(root) {
  const marks = { B:"**",STRONG:"**",I:"*",EM:"*",S:"~~",STRIKE:"~~",CODE:"\x60" };
  function read(node) {
    if (node.nodeType === 3) return node.data;
    const tag = node.tagName;
    if (tag === "BR") return node.nextSibling ? "\n" : "";
    if (tag === "UL" || tag === "OL") {
      let i = node.start || 1;
      return Array.from(node.children,li => {
        const bullet = tag === "OL" ? i++ + "." : /^[+*-]$/.test(li.dataset.bullet) ? li.dataset.bullet : "-";
        return bullet + " " + children(li).replace(/\n/g,"\n  ");
      }).join("\n");
    }
    const s = children(node);
    if (/^H[1-6]$/.test(tag)) return "#".repeat(+tag[1]) + " " + s;
    if (tag === "BLOCKQUOTE") return "> " + s.replace(/\n/g,"\n> ");
    if (tag === "A") return "[" + s + "](" + node.getAttribute("href") + ")";
    const mark = node.dataset?.mark || marks[tag];
    if (mark && s.trim()) return s.replace(/^(\s*)([\s\S]*?\S)(\s*)$/,(_,a,b,c) => a + mark + b + mark + c);
    return s;
  }
  function children(el) {
    let output = "", prev = false;
    for (const child of el.childNodes) {
      const block = /^(DIV|P|H[1-6]|UL|OL|BLOCKQUOTE)$/.test(child.tagName);
      if (child.previousSibling && (block || prev)) output += "\n";
      output += read(child);
      prev = block;
    }
    return output;
  }
  return children(root);
}

// Chromium can redo a replacement ending in a newline as an empty textarea.
// Keep bounded snapshots for source and plain text, including the selection.
function writingHistory(area, save) {
  const undo = [], redo = [];
  const snapshot = () => ({value:area.value, start:area.selectionStart, end:area.selectionEnd});
  let prior = snapshot(), group = "", time = 0;
  function move(from,to) {
    if (!from.length) return;
    to.push(snapshot());
    prior = from.pop();
    area.value = prior.value;
    area.setSelectionRange(prior.start,prior.end);
    group = "";
    save(area.value);
  }
  function insert(value) {
    prior = snapshot();
    area.setRangeText(value,prior.start,prior.end,"end");
    record("",0);
  }
  const history = {undo:() => move(undo,redo), redo:() => move(redo,undo), insert};
  area.onbeforeinput = e => {
    if (e.inputType === "historyUndo" || e.inputType === "historyRedo") {
      e.preventDefault();
      return e.inputType === "historyUndo" ? history.undo() : history.redo();
    }
    if (area.selectionStart !== prior.end || area.selectionStart !== area.selectionEnd) group = "";
    prior = snapshot();
  };
  function record(type,stamp) {
    if (!group || type !== group || stamp - time > 1000) {
      undo.push(prior);
      let size = 0;
      for (let i=undo.length-1; i>=0; i--) {
        size += undo[i].value.length;
        if (i < undo.length-1 && (undo.length-i > 100 || size > 4000000)) {
          undo.splice(0,i+1);
          break;
        }
      }
    }
    redo.length = 0;
    group = ["insertText","deleteContentBackward","deleteContentForward"].includes(type) ? type : "";
    time = stamp;
    prior = snapshot();
    save(area.value);
  }
  area.oninput = e => record(e.inputType,e.timeStamp);
  return history;
}

function wireWriting(el, block, changed, plainText) {
  const original = block.text || "";
  const bom = original.startsWith("\ufeff") ? "\ufeff" : "";
  const newline = original.includes("\r\n") ? "\r\n" : "\n";
  const text = () => (block.text || "").slice(bom.length).replace(/\r\n?/g,"\n");
  function save(s) {
    block.text = bom + s.replace(/\n/g,newline);
    changed();
  }
  let source = plainText || original.length > 250000;
  const tools = [
    ["bold","Bold","Mod+B","<b>Bold</b>"], ["italic","Italic","Mod+I","<i>Italic</i>"],
    ["strikeThrough","Strikethrough","Mod+Shift+X","<s>Strike</s>"], ["link","Link","Mod+K",ic("link","sm")+"Link"],
    ["insertUnorderedList","Bullets","Mod+Shift+8",ic("list","sm")+"Bullets"], ["insertOrderedList","Numbered list","Mod+Shift+7","1. Numbers"],
    ["undo","Undo","Mod+Z",ic("undo","sm")+"Undo"], ["redo","Redo","Mod+Shift+Z",ic("redo","sm")+"Redo"]
  ];
  function draw() {
    el.innerHTML = `<div class="write-tools">
      ${source ? `<b class="small muted">${plainText ? "Plain text" : "Markdown source"}</b>` : `<select aria-label="Paragraph style" title="${editorKeys("Paragraph or heading (Mod+Alt+0–3)")}"><option value="div">Paragraph</option><option value="h1">Heading 1</option><option value="h2">Heading 2</option><option value="h3">Heading 3</option><option value="blockquote">Quote</option></select>`}
      ${tools.slice(source ? -2 : 0).map(([cmd,name,shortcut,label]) => `<button class="btn small" data-command="${cmd}" aria-label="${name}" title="${name} (${editorKeys(shortcut)})">${label}</button>`).join("")}
      <span class="grow"></span>${plainText ? "" : `<div class="write-mode" title="${editorKeys("Switch view (Mod+Shift+M)")}">${["Visual","Markdown"].map((name,i) => `<button class="btn small" data-writing-mode="${i}" aria-pressed="${source === !!i}">${name}</button>`).join("")}</div>`}
      </div>${source ? `<textarea class="writing source" aria-label="${plainText ? "Plain text" : "Markdown source"}"></textarea>` :
        '<div class="writing visual" contenteditable="true" role="textbox" aria-label="Writing" aria-multiline="true"></div>'}`;
    const area = $(".writing",el);
    let history;
    function switchMode() {
      source = !source;
      draw();
      $(".writing",el).focus();
    }
    for (const btn of $$("[data-writing-mode]",el)) btn.onclick = () => {
      if (source !== !!+btn.dataset.writingMode) switchMode();
    };
    el.editorCommand = key => {
      if (key === "shift+m" && !plainText) switchMode();
      else if (["z","shift+z","y"].includes(key)) apply(key === "z" ? "undo" : "redo");
      else if (plainText) return false;
      else if (key === "k") link();
      else {
        const style = {"alt+0":"div","alt+1":"h1","alt+2":"h2","alt+3":"h3","shift+9":"blockquote"}[key];
        const cmd = {b:"bold",i:"italic","shift+x":"strikeThrough","shift+7":"insertOrderedList","shift+8":"insertUnorderedList"}[key];
        if (!style && !cmd) return false;
        if (source) formatSource(cmd,style);
        else apply(cmd || "formatBlock",style);
      }
      return true;
    };
    area.onkeydown = e => {
      if (!(e.metaKey || e.ctrlKey) || e.isComposing) return;
      const k = e.code?.startsWith("Digit") ? e.code.slice(5) : e.key.toLowerCase();
      if (el.editorCommand((e.altKey ? "alt+" : "")+(e.shiftKey ? "shift+" : "")+k)) e.preventDefault();
    };
    const buttons = $$("[data-command]",el);
    for (const btn of buttons) {
      btn.onmousedown = e => e.preventDefault();
      btn.onclick = () => btn.dataset.command === "link" ? link() : apply(btn.dataset.command);
    }
    function formatSource(cmd,style) {
      const start = area.selectionStart, end = area.selectionEnd, value = area.value;
      const mark = {bold:"**",italic:"*",strikeThrough:"~~"}[cmd];
      if (mark) {
        const remove = value.slice(Math.max(0,start-mark.length),start) === mark && value.slice(end,end+mark.length) === mark;
        const offset = remove ? -mark.length : mark.length;
        const wrap = remove ? "" : mark;
        if (remove) area.setSelectionRange(start+offset,end-offset);
        history.insert(wrap + value.slice(start,end) + wrap);
        area.setSelectionRange(start+offset,end+offset);
      } else {
        const left = value.lastIndexOf("\n",start-1)+1;
        const right = value.indexOf("\n",end);
        area.setSelectionRange(left,right < 0 ? value.length : right);
        const lines = value.slice(left,area.selectionEnd).split("\n");
        const prefix = style === "div" ? "" : style === "blockquote" ? "> " : style ? "#".repeat(+style[1])+" " : "- ";
        history.insert(lines.map((line,i) => (cmd === "insertOrderedList" ? (i+1)+". " : prefix) + line.replace(/^(#{1,6}|>|[-*+]|\d+\.) /,"")).join("\n"));
      }
    }
    if (source) {
      area.value = text();
      history = writingHistory(area,save);
      return;
    }
    area.innerHTML = writingHTML(text());
    if (writingSource(area) !== text()) {
      // Preserve unusual syntax exactly when the browser normalizes markup.
      area.innerHTML = text().split("\n").map(line => "<div>" + (esc(line) || "<br>") + "</div>").join("");
    }
    // Browsers insert nonbreaking spaces while typing at the end of a line.
    const preserveSpaces = text().includes("\u00a0");
    area.oninput = () => {
      const s = writingSource(area);
      save(preserveSpaces ? s : s.replace(/\u00a0/g," "));
    };
    area.onpaste = e => {
      e.preventDefault();
      document.execCommand("insertText", false, e.clipboardData.getData("text/plain"));
    };
    area.ondrop = e => e.preventDefault();
    area.onclick = e => e.preventDefault();
    const selection = () => {
      const s = window.getSelection();
      return s.rangeCount && area.contains(s.anchorNode) ? s.getRangeAt(0).cloneRange() : null;
    };
    function apply(command,value) {
      area.focus();
      if (source) return history[command]();
      document.execCommand(command,false,value);
      if (writingSource(area) !== text()) area.oninput();
      reflect();
    }
    async function link() {
      const range = source ? null : selection();
      const start = area.selectionStart, end = area.selectionEnd;
      if (source ? start === end : !range || range.collapsed) return toast("Select the words to link first.");
      let url;
      const ok = modal({title:"Add link",ok:"Apply",body:'<label class="fld">Address<input id="writing-link" placeholder="https://"></label>',onOk:() => {url = $("#writing-link").value.trim();}});
      $("#writing-link").onkeydown = e => { if (e.key === "Enter") { e.preventDefault(); $('#modal-root [data-a="1"]').click(); } };
      $("#writing-link").focus();
      const accepted = await ok;
      if (!area.isConnected) return;
      area.focus();
      if (!accepted) return;
      if (!/^(https?:\/\/|#\/|\/files\/|\/kiwix\/)[^()\s]+$/i.test(url)) return toast("Use a web address or Ark link.");
      if (source) {
        area.setSelectionRange(start,end);
        return history.insert("[" + area.value.slice(start,end) + "](" + url + ")");
      }
      const s = window.getSelection();
      s.removeAllRanges(); s.addRange(range);
      apply("createLink",url);
    }
    const select = $("select",el);
    let saved;
    select.onmousedown = () => { saved = selection(); };
    select.onchange = () => {
      if (saved) { const s = window.getSelection(); s.removeAllRanges(); s.addRange(saved); }
      apply("formatBlock",select.value);
    };
    function reflect() {
      const tag = document.queryCommandValue("formatBlock").toLowerCase();
      select.value = ["h1","h2","h3","blockquote"].includes(tag) ? tag : "div";
      for (const b of buttons) if (!["link","undo","redo"].includes(b.dataset.command)) b.setAttribute("aria-pressed",document.queryCommandState(b.dataset.command));
    }
    area.onkeyup = area.onmouseup = area.onfocus = reflect;
  }
  draw();
}
