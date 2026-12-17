# Ark Documents

A project folder should make sense in Finder even when Ark is closed. For example, a family planning a camping trip can put a water calculation, a map, two pages of a guide and a packing list together. Someone can take the PDF to a printer, edit the list in TextEdit or inspect the route in a mapping app. Ark can reopen the calculation and map from that same folder.

## Bring in a folder from another tool

In **Documents → Files**, open the destination and choose **Open in Finder**. Copy a project folder there, including its subfolders. Return to Ark to see the files. Refresh if the copy finished after you switched back. You can also drag a selection onto the file list, use **Add files** or **choose a folder**. These in-app copies get numbered names on collision. Dropping the same folder twice creates two independent trees.

A folder can come from another Mac, a GPS device or a script. No registration or index file is needed. A script can write the following files under a new folder and Ark will discover them on the next scan.

| Example file | Contents | Where it appears |
| --- | --- | --- |
| `Water.calc.txt` | `4 * 3 L` | Calculator recalculates the expressions. For existing plain text, use **Make a calculation copy** on a UTF-8 `.txt` file of up to 200,000 bytes. |
| `Spring.geojson` | `{"type":"Point","coordinates":[-105,40]}` | Your maps shows external GeoJSON and GPX as read-only layers. Choose **Make an editable copy** to save supported features beside the original. A street map must be installed to display them. |
| `Reading.bookmark.json` | `{"link":"/files/docs/guide.pdf","page":2}` | Saved → Bookmarks uses the filename as the title when omitted. Replace the example link with a matching Ark library path beginning with `/files/` or `/kiwix/content/`. |
| `Inventory.csv` | `item,quantity` | Documents opens the file as an editable spreadsheet. |

Use Finder for large sets, Mac file metadata and full directory copies. In-app selection copies visible file contents and relative folders, up to 1,000 items, 128 MB per file and 512 MB total. The folder picker supplies files, so empty directories may be omitted. A failed write leaves earlier successful copies in place. Ark recognizes upper- and lowercase extensions and Finder duplicates such as `Water.calc copy.txt`. New copies have separate identities and start without stars or linked chats.

## What each action means

| Action | Result | Use it when |
| --- | --- | --- |
| Save or autosave | Update the open file in place. Use Save plan before leaving a planner. | The next app to open this file should see the changes. |
| Save pages as PDF | Create a PDF containing the requested pages in order, including repeats. | You need a standalone document for Preview or printing. |
| Save as or export | Write an independent snapshot in a chosen format and location. | You want to take work into another app or share a specific version. |
| Save a copy | Create a second file. The plan editors switch to the saved copy. Local copies of chats, documents and views adjust relative references to the new folder. | You want to keep the original and control the destination. |
| Duplicate or Make a copy | Quickly create an independent sibling in the same folder. A copied calculation starts without the original chat. A map duplicated in Your maps gets new feature IDs. | You want to try another version. |
| Copy text, Copy with results or Copy conversation | Put text on the clipboard. | You want to paste into another tool. |
| Bookmark | Save the library link, place and note as a small JSON file. | You want to return to the source. Save an excerpt or PDF as well if you might remove the source. |
| Star | Include an existing file or folder in the profile’s Starred view. | You want a shortcut without another copy. |

A map feature belongs to its map. Duplicating a point or copying a track into another map changes the destination map. A map view stores visibility and styling preferences. Copying a view leaves the underlying files shared. **Copy maps and folders** copies only the map tree. Use Finder to duplicate a project with every file in it.

## What lives where

Each Ark profile has an **Ark Documents** directory alongside its other saved data. Default uses `ark/user/Ark Documents`. Other profiles use `ark/user/profiles/<id>/Ark Documents`. This keeps the work with a portable Ark drive and keeps it out of Copy to Drive. Profiles organize a household’s work. Anyone with access to the Mac can switch profiles.

Documents shows that directory. Calculator, Your maps, Ask and Saved → Bookmarks show the same folders filtered by file type. Moving a folder moves all its contents. Removing a folder through those panels moves its children up a level. Name collisions or hidden entries can block that operation. Use Finder for Trash, bulk changes, opening in another app, or moving files between drives.

The save dialog defaults to Ark Documents or the current folder. **Choose another location on this Mac** opens the system save panel. An external save is a standalone copy. Ark does not keep a link to it or continue autosaving there. Move or copy it into Ark Documents to bring it back. Files outside the folder have the privacy and backup arrangements of their destination.

| File | How to work with it outside Ark |
| --- | --- |
| `.calc.txt` | Edit the UTF-8 source in a text editor. Ark recalculates on open. Save with results writes a separate plain-text snapshot, useful for values that depend on the date. |
| `.ark.geojson` | A GeoJSON FeatureCollection in longitude, latitude order. Ark edits points, lines and single-ring polygons. Keep the `ark:*` properties for track waypoints, closures, visibility, identity and styling. Use a copy for tools that simplify geometry or drop custom fields. GPX export represents areas as closed tracks. |
| `.bookmark.json` | Read or edit the note and library reference. An Ark library with the corresponding source resolves the link. A bookmark contains no copy of the article. |
| `.pdf` | Preview opens the extracted pages. PDFKit copies pages into a new document and records available source credit in the subject. A scan stays a scan. |
| `.md` and `.markdown` | Edit UTF-8 Markdown visually or as source. Reader and guide excerpts include available source information. |
| `.txt` | Edit and print ordinary UTF-8 text. Calculator files ending in `.calc.txt` open in Calculator. |
| `.csv` and `.tsv` | Edit UTF-8 comma- or tab-separated data in a grid. Formulas are text in the file. Spreadsheet apps may evaluate them when opened. |
| `.xlsx` | Edit values and formulas in visible worksheets. Save a copy keeps the entire workbook. Export the active sheet as CSV for a single table. |
| `.document.json` and `.equipment.json` | Editable sections include Markdown, tables, page references, images, credits and print settings. Equipment adds model and spare parts. Attachments are named files alongside the document. Export text and cells as Markdown or print to one PDF for sharing. |
| `.chat.json` | Continue a conversation in Ask, or read a text preview without a model. Each file holds a `chat` array of messages with `role` (user or assistant) and `text`. It may include citations, reasoning, saved photos, extracted attachment text and calculator drafts. Keep the original files separately. Markdown exports are transcripts. |
| `.coverage.json` and `.planting.json` | The coverage planner saves zones, budget and preset. Combined plans reopen in Get Content and also store each layer’s coverage, both radii and selected map collections. Installed tiles stay with the library. The agriculture guide saves growing conditions and crop preferences. The date resets on open. |
| `.view.json` | A view lists the maps or folders to show and their styling. It references maps by relative path. The active view selection is local. |
| Other files | Store them alongside the project. Ark reveals unfamiliar types in Finder. Renaming a file extension does not convert its contents. |

## Edit notes and spreadsheets

In **Documents → New**, choose **Markdown note**, **CSV spreadsheet** or **Excel workbook (.xlsx)**. Files copied in from Finder open in the same editors. Edits autosave to the file. Wait for **Saved** before opening it in another app.

**Full screen and shortcuts.** Click **Full screen** on the file or a writing or table section to fill the tab. Command-Shift-Enter toggles this view. Escape closes a dialog, cancels a cell edit or clears a range first, then exits full screen. **File** keeps save, export and print actions available. Choose **Shortcuts** or press Command-/ for the keyboard guide. Use Ctrl for Command on Windows and Linux.

Command-S saves immediately. Command-Shift-S saves a copy or exports text from a sectioned document. Command-P opens printing. Command-F searches editor text or the current sheet’s values and formulas across all its pages. With Find open, Command-G and Command-Shift-G cycle through matches. Escape returns to the match.

**Markdown.** Select text and use the toolbar for headings, emphasis, lists, quotes or links. Press Command-B for bold, Command-I for italic or Command-K for a link. Use Command-Shift-M to switch between **Markdown** and **Visual** to see the underlying file or edit its formatted text. Visual editing covers a subset of Markdown. Fenced code, front matter and some other syntax stay literal. Use source mode for complex markup. Plain text stays plain in preview and print.

**Spreadsheets.** Select a cell to edit its value or formula. Press Tab to move across or Enter to move down. Use Shift with arrows or a click to select a range. Command-A selects the used area. Cut, copy and paste ranges as tab-separated rows with Command-X, Command-C and Command-V. Command-D fills down and Command-R fills right, adjusting relative references in basic formulas. Double-click or press F2 to edit within a cell. Undo and Redo apply to the current grid until you leave it. Ark calculates arithmetic, cell references and `SUM` within the current sheet. Try `=B2*C2` or `=SUM(D2:D8)`. Other formulas may appear as source or errors. XLSX dates and formatted numbers show their stored values. Use a full spreadsheet app for formatting, advanced calculations and recalculation of cached results.

The spreadsheet editor accepts files up to 16 MiB, 32 visible worksheets, 2,000 rows and 128 columns per sheet, 50,000 cells per sheet and 100,000 cells across the workbook, counting gaps in the used rectangle. Cell text is limited to 32,767 bytes per cell and 8 MiB total. Protected or merged sheets, shared or array formulas and some other workbook features require another app. Use **Show in Finder** from the read-only preview.

In a document with sections, **From spreadsheet** inserts an independent snapshot up to 200 rows by 26 columns. You can also export an embedded table as CSV or XLSX. For a table you update from multiple apps, work directly in the standalone spreadsheet.

## Search and Ask

Documents matches paths and extracts text on demand. Main search includes personal files in its text results on the Mac. Filter with `in:documents` or **Only this source**. Ask can search by keyword, quote a matching passage and open the file by citation. It skips the chat currently being answered. Check past answers against original sources.

Each profile caches up to 64 MiB of extracted text in memory. Nothing is published to the shared search or passage indexes. A search checks modification times and sizes. Supported files up to 64 MiB contribute up to 1 MiB of text each. Text PDFs, Word files, spreadsheets, slides, HTML, Markdown, plain text, CSV, JSON and map files are supported. Images and scans need a text layer or transcript. Large trees can take several searches to warm the cache. Global text search has a 20-second time limit.

## Boundaries and recovery

- **Moving a project.** Copy the whole folder, preserving relative locations for attachments, maps and cited documents. A reference to a file outside that folder needs the corresponding file at the destination. After rearranging files separately in Finder, reopen and save the referring file in Ark before transferring the project. Wait for an answer to finish before copying its chat. A pending answer opens as interrupted on another Mac.
- **Local state.** Reading history, running tasks, the selected map view, text print defaults, stars, browser recovery drafts and window preferences stay local. File copies can contain personal information, including chat attachment text. Inspect files before sharing.
- **Workbook recovery.** When a conflict prevents saving, the recovery copy reconstructs the values and formulas of visible sheets. Formatting, charts and hidden sheets stay in the original file. Check references to hidden sheets before using a recovered workbook.
- **External edits.** Documents checks for changes when its window regains focus. Use Refresh to check again. Reopen editors to load changed content. Ark checks the filename and bytes against the editor’s last revision when saving. If they changed, save a copy before reopening. These checks do not lock files or sync changes live. Avoid editing one file in two apps at once.
- **Identity.** A private `documents.json` records IDs, file numbers, stars, calculation chat links and exceptional display titles. The file itself holds the work. Ark recognizes same-path replacements and uses file numbers to follow ordinary moves within the folder. Moving a file out and back, changing drives, or replacing it under a new name can give it a new ID. A backup of the entire profile preserves these associations.
- **Upgrade.** On first access Ark copies previous calculations, bookmarks, maps, views, manuals, referenced attachments, conversations and their folders into the filesystem, preserving IDs and disambiguating collisions with numbered names. Simple notes become Markdown and standalone PDFs keep their original bytes. Structured records become individual JSON documents. The previous collections remain as snapshots. On first use in a browser, Ark copies that profile’s old coverage and planting settings into files. Open the original browser and profile to migrate its saved plans. Ark records completion so a file removed later stays removed. The earlier single-list map migration continues to retain its original as `maps-before-files.json`. Back up the complete profile before switching versions. Older builds read their own collections and will miss later document edits.
- **Scope.** Personal file operations are local to the Mac. The browser sends profile-scoped IDs, file names and relative paths within a dropped selection. Hidden entries, symbolic links and paths deeper than 64 nested levels are omitted. In-app copies and PDF inputs are limited to 128 MB. PDF extraction accepts up to 5,000 pages. The listing scans the directory on demand, so very large trees merit testing on the intended drive.

## Next decisions

A configurable home folder would let people keep their working files in a synced folder or a separate backup location. That requires handling a missing drive, persistent Mac folder permissions and the distinction between an empty directory and an unavailable one. The current default is deterministic and moves with the Ark drive.
