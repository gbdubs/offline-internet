---
name: ark-change-the-interface
description: Change Ark's screens, buttons, text or styles. Use for edits to web/app.js, web/style.css or web/index.html.
---

# Change the interface

1. Find the screen: `grep -n "function NAME\|const routes" web/app.js`.
2. Read that function only.
3. HTML is built with template strings assigned to `main.innerHTML`. Attach click
   handlers right after it, usually with `$("#id").onclick`.
4. Use `esc(value)` for all text, `ic("name", "sm")` for icons, `api(path, body)`
   for server calls, and `toast("Done")` for short messages.
5. Colors must use the variables at the top of `style.css`, so dark mode keeps working.
6. A new screen needs a function, an entry in `routes`, and usually a link in
   `web/index.html`.
7. Run `sh scripts/check.sh`. The Workshop's **Preview** shows the result.
