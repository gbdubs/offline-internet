const assert = require("node:assert/strict");
const fs = require("node:fs");
const test = require("node:test");
const vm = require("node:vm");

// Use the browser's route table without starting any screens.
const app = fs.readFileSync("web/app.js", "utf8");
const table = app.match(/^const routes = (\{.*?\});/ms)[1];
const stubs = Object.fromEntries(table.match(/\w+/g).map(name => [name, {}]));
const routes = vm.runInNewContext("(" + table + ")", stubs);
const context = vm.createContext({ URL, URLSearchParams, routes, location: { origin: "http://127.0.0.1:1234" } });
vm.runInContext(fs.readFileSync("web/address.js", "utf8"), context);
const { format, hash, archive } = vm.runInContext("arkAddress", context);
const address = (route, fields = {}) => format({ route, params: new URLSearchParams(fields) });

test("every screen can be opened from its Ark address", () => {
  const examples = {
    search: { q: "water" }, read: { u: "/kiwix/content/garden/pear" },
    related: { u: "/kiwix/content/garden/pear", t: "Pear" },
  };
  for (const route of Object.keys(routes)) {
    const uri = address(route, examples[route]);
    const expected = route === "manuals" ? "documents" : route;
    assert.equal(hash(uri)?.split("?")[0], "#/" + expected, route);
  }
  assert.equal(address("settings"), "ark://settings");
  assert.equal(hash(" ARK://Settings/ "), "#/settings");
  assert.equal(address(""), "ark://home");
  assert.equal(address("", { q: "tea" }), "ark://search?q=tea");
  assert.equal(address("saved", { tab: "bookmarks", f: "all" }), "ark://saved");
});

test("searches and selected screens preserve their parameters in canonical order", () => {
  const q = "¿C++ & café? #1";
  const uri = address("search", { type: "article", q, in: "garden,books", lang: "all" });
  assert.equal(uri, "ark://search?q=%C2%BFC%2B%2B+%26+caf%C3%A9%3F+%231&in=garden%2Cbooks&type=article&lang=all");
  assert.equal(new URLSearchParams(hash(uri).split("?")[1]).get("q"), q);
  for (const dest of [
    "help?p=addresses", "ask?c=c1", "parts?family=tire&q=road", "calculators?sheet=abc",
    "help?q=back+and+forward", "music?c=one&q=bach", "storage?m=index&sort=title",
    "manage?tab=coverage&coverage=us&lat=40&lon=-105", "documents?file=abc",
    "saved?tab=history&q=water&offset=300", "maps?book=maps_us&lat=40&lon=-105&view=one",
    "browse?book=books&at=C%2B%2B", "radio?q=WX&kind=weather&same=1",
  ]) {
    assert.equal(hash("ark://" + dest), "#/" + dest);
    const [route, query] = dest.split("?");
    assert.equal(address(route, query), "ark://" + dest);
  }
});

test("articles keep case, punctuation, encoded paths, queries and anchors across releases", () => {
  const link = "/kiwix/content/books_2025-09a/A/C%2B%2B%20Manual?lang=en&v=%23a#Part_2";
  const uri = address("read", { u: link, t: "Display name", at: "0.25" });
  assert.equal(uri, "ark://read/books/A/C%2B%2B%20Manual?at=0.25&query=lang%3Den%26v%3D%2523a#Part_2");
  const params = new URLSearchParams(hash(uri).split("?")[1]);
  assert.equal(params.get("u"), link.replace("_2025-09a", ""));
  assert.equal(format({ route: "read", params }), uri);
  assert.equal(address("browse", { book: "books_2025-09a" }), "ark://browse?book=books");
  assert.equal(address("maps", { book: "maps_us_2025-09" }), "ark://maps?book=maps_us");
  const books = [{ name: "books_2026-10" }, { name: "books_2024-01" }];
  assert.equal(archive(books, "books"), books[0]);
  assert.equal(archive(books, "books_2024-01"), books[1]);
  assert.equal(archive(books, "unknown"), undefined);
});

test("file addresses keep the PDF page and resolve only within the local library", () => {
  const uri = address("read", { u: "/files/docs/First Aid.pdf", page: 7 });
  assert.equal(uri, "ark://file/docs/First%20Aid.pdf?page=7");
  assert.equal(hash(uri), "#/read?page=7&u=%2Ffiles%2Fdocs%2FFirst%2520Aid.pdf");
  assert.equal(hash("ark://file/web/games/"), "#/read?u=%2Ffiles%2Fweb%2Fgames%2F");
});

test("addresses carry destinations only and reject unknown or ambiguous inputs", () => {
  assert.equal(address("ask", { q: "send", ctx: "draft", profile: "a" }), "ark://ask");
  assert.equal(address("music", { play: "one" }), "ark://music");
  assert.equal(address("settings", { incognito: 1, profile: "b" }), "ark://settings");
  for (const invalid of [
    "https://example.com", "ark:settings", "ark:///home", "ark://settings:80",
    "ark://name@settings", "ark://settings/x", "ark://constructor", "ark://open?uri=ark://home",
    "ark://settings#fragment", "ark://ask?q=send", "ark://music?play=x", "ark://home?profile=x",
    "ark://search?q=x&q=y", "ark://search?q=%zz", "ark://read", "ark://read//host/path",
    "ark://file/state.json", "ark://file/docs/%2E%2E/x", "ark://file/docs/x?page=0",
    "ark://read/books/a%2F..%2F..%2Fsecret", "ark://read/books/%5C", "ark://read/books/x?at=2",
  ]) assert.equal(hash(invalid), null, invalid);
});

test("Markdown recognizes pasted and labeled Ark links and escapes their text", () => {
  vm.runInContext(fs.readFileSync("web/markdown.js", "utf8"), context);
  const html = context.renderMarkdown("Open [Settings](ark://settings) or ark://search?q=wood&type=article.");
  assert.ok(html.includes('<a href="ark://settings">Settings</a>'));
  assert.ok(html.includes('<a href="ark://search?q=wood&amp;type=article">ark://search?q=wood&amp;type=article</a>.'));
});

test("trip addresses preserve named stops and mode across map editions", () => {
  const stops = JSON.stringify([[39.75, -105, "Station & 1st"], [40, -105, "Cafe #2"]]);
  const uri = address("maps", { book: "maps_us_2025-09", mode: "walk", stops });
  const p = new URLSearchParams(hash(uri).split("?")[1]);
  assert.equal(p.get("book"), "maps_us");
  assert.equal(p.get("mode"), "walk");
  assert.equal(p.get("stops"), stops);
});
