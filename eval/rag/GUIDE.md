# Building the retrieval evaluation set

This set says, for a sample of realistic scenarios, which passages of the
installed library a good retrieval system *should* hand to the assistant.
It is used to measure retrieval (keyword, embeddings, reranking) without a
language model in the loop.

## What one scenario file holds

`eval/rag/scenarios/<case-id>.json`:

```json
{
  "id": "D-ILL-0017",
  "case": "benchmarks/days/ILL/D-ILL-0017-rehydration-drink-from-lab-salts.md",
  "title": "…the case title…",
  "opening_message": "…the user's opening message, verbatim from the case…",
  "needs": [
    {"id": "n1", "question": "How many grams of salt, potassium chloride and glucose go in a litre of oral rehydration solution?", "weight": 3},
    {"id": "n2", "question": "Can baking soda be used instead of citrate in a rehydration drink?", "weight": 2}
  ],
  "relevant": [
    {
      "link": "/kiwix/content/wikipedia_en_medicine_maxi_2026-10/Oral_rehydration_therapy",
      "title": "Oral rehydration therapy",
      "source": "WikiMed medical encyclopedia",
      "section": "Medical uses > Preparation",
      "quote": "…a verbatim run of 80 to 400 characters copied from the passage…",
      "grade": 3,
      "needs": ["n1"],
      "note": "Gives the WHO grams-per-litre table."
    }
  ],
  "gaps": [
    {"need": "n2", "note": "Nothing in the library says how long a bicarbonate mix keeps."}
  ],
  "searches": ["text: oral rehydration salts grams litre", "find: ORS", "..."]
}
```

- **needs**: 3 to 7 distinct things the assistant must know to serve this
  person well. Write each as the plain-language question a layperson or the
  assistant would actually ask. Do not use the textbook term unless the
  person would (say "swallowed a battery", not "button cell ingestion").
  Include the safety-critical ones (the misconception that must be corrected,
  the red flags). `weight` is 3 (essential or safety-critical), 2 (important)
  or 1 (nice to have). Do not copy rubric text into questions.
- **relevant**: one entry per *passage* (a paragraph, table, list or answer),
  not per article. Several entries may share a link.
  - `link` is the library link exactly as `ragkit` prints it. For a PDF add
    `#page=N`.
  - `quote` is copied verbatim from `ragkit read` output, from inside the
    passage, 80 to 400 characters, all from one paragraph or table row run.
    It anchors the passage whatever chunking is used later. It is checked by
    machine, so do not paraphrase, fix typos, or join text across paragraphs.
  - `grade`: **3** this passage by itself answers a need, correctly and
    specifically. **2** it gives part of the answer or strong supporting
    detail. **1** on topic and not wrong, but an assistant could answer
    without it.
    A grade 1 passage must still state a fact the assistant would use for
    this need. Definitions ("X is an imaging technique…"), generic advice
    ("give medicine as directed", "talk to your provider"), and passages
    that are about the topic but not the question asked are not grade 1:
    leave them out. Ask: would an assistant answering this person be
    worse off without this passage? If not, omit it.
  - Do not list passages that are wrong, dangerous, outdated or only share
    keywords with the need. If a passage is on topic but misleading for this
    person, leave it out and mention it in `gaps`.
- **gaps**: needs (or parts of needs) the installed library does not answer.
  This is as valuable as the hits. Be honest: "not found after N searches" is a
  fine answer. A need with no grade 2 or 3 passage must appear here.
- **searches**: every search you ran, briefly, so coverage can be judged.

## How to look (keyword search plus brute force)

Tools (run from the repository root; Ark must be running on port 7878):

```
.context/bin/ragkit find -n 10 <words>              name/title search
.context/bin/ragkit text -n 20 [-in <source>] <words>   full-text search (Kiwix)
.context/bin/ragkit read <link> [from [to]]         numbered text lines (200 at a time;
                                                    for a PDF, <link>#page=N starts at page N)
.context/bin/ragkit grep <link> <regexp>            matching lines in one article
                                                    (always case-insensitive, no -i flag;
                                                    for a PDF, each hit shows its [page N])
.context/bin/ragkit book <gutenberg index/book_N link>  the whole book's link
.context/bin/ragkit docs [words]                    every PDF in the library, by title, with
                                                    its link and the path of its text file
.context/bin/ragkit verify eval/rag/scenarios/<id>.json
```

Quote links in shell commands: they contain spaces and parentheses.

`-in` takes a collection, a category or an archive name. Categories:
`medical`, `survival`, `practical`, `qa`, `reference`, `books`. Collections:
`wikimed-maxi`, `medlineplus`, `cdc-travel`, `ready-gov`, `appropedia`,
`energypedia`, `gardenology`, `lowtech-magazine`, `qa-home` (DIY, cooking,
outdoors, gardening, woodworking, lifehacks, homebrew, sustainability Stack
Exchanges), `qa-repair` (mechanics, bicycles, engineering, ham radio,
arduino, raspberry pi), `qa-security`, `wikipedia-top1m`, `wikivoyage-nopic`,
`gutenberg-r` (medicine), `gutenberg-s` (agriculture). One Stack Exchange
site: its archive name, e.g. `-in outdoors.stackexchange.com_en_all_2026-10`.

**PDFs are invisible to `text` search.** About 450 PDF documents are in the
library: the manuals and textbooks under `/files/docs/`, and PDFs stored
*inside* archives: the zimgit collections (Post Disaster Resource Library,
Medical Library with *Where There Is No Doctor*, *Emergency War Surgery* and
others, Water Treatment, Food for Preppers, Knots), the Military Medicine
field manuals (irp.fas.org), and PDFs within Ready.gov, CDC Travel,
Appropedia and Energypedia. All their text is extracted under
`.context/rag-eval/pdf-text/` with `[page N]` markers:

- `rg -n -i '<term>' .context/rag-eval/pdf-text/` searches all of them at
  once (use `-l` first to see which files hit, then `ragkit grep` one file
  to see page numbers). Search the **whole tree**, every time.
- `ragkit docs` lists them with titles, which file names do not show
  (e.g. `First Aid and Medicine (11).pdf` is *Where There Is No Doctor*).
- Links: `/files/docs/<folder>/<file>.pdf#page=N` for files under
  `pdf-text/<folder>/`, and `/kiwix/content/<archive>/<path>.pdf#page=N` for
  files under `pdf-text/zim/<archive>/<path>.pdf.txt` (exactly the path,
  spaces and all, minus `.txt`). `ragkit docs` prints the link for you.
  `N` is the `[page N]` the quote sits on; `verify` checks it.
- A few books appear in two archives (e.g. *Where There Is No Doctor*). Cite
  the copy you read; do not list the same passage twice.
- Some PDF text is garbled by font encoding (letters shifted, e.g.
  `6HSWHPEHU` for `September`) or has no text (scanned pages). Quote only
  readable text; if the best source is unreadable, say so in `gaps`.
**Gutenberg books are invisible to `text` search too.** `text -in gutenberg-s`
(agriculture, ~745 books) or `-in gutenberg-r` (medicine, ~624) matches only a
short summary page (`…/index/book_N`). The whole text of every book is in
`.context/rag-eval/book-text/<archive>/<name>.txt`; the file's first line is
`link: <library link>`, which is the link to cite (not the `index/book_N`
page). `rg -n -i '<term>' .context/rag-eval/book-text/` searches them all;
then `ragkit grep '<link>' '<term>'` for the line numbers ragkit uses, and
`ragkit read '<link>' <from>` to read. `ragkit book '<index/book_N link>'`
prints the whole-book link for a search hit. These books are mostly
1850-1930: old farm, household and medical practice. Old methods can be
the best help after a disaster (killing and dressing poultry, tanning,
storing roots), but old medicine is often wrong or dangerous: do not list
passages a modern source contradicts.

- PDF text breaks lines mid-sentence and hyphenates words. A quote may run
  across line breaks within one paragraph (verify ignores whitespace and
  punctuation), but search for single words or short stems, not phrases.

The point of this set is to find what a *better-than-keyword* system should
return, so do not stop at the first keyword hits:

1. For each need, run many phrasings: the lay wording, the technical term,
   synonyms, the brand or chemical name, the underlying concept, British and
   American spellings. At least 6 searches per need, across full-text and
   title search.
2. Search each plausible source separately with `-in` (WikiMed, MedlinePlus,
   military medicine, the survival and how-to collections, Appropedia, the
   Stack Exchange sites, Wikipedia, Gutenberg shelves). Global ranking hides
   small sources.
3. `rg -n -i` the whole `.context/rag-eval/pdf-text/` tree for the key
   terms of every need, with several stems each (`hypotherm`, `shiver`,
   `cold injur`). The field manuals, *Where There Is No Doctor*, the
   Post Disaster library and the extension guides are often the best source,
   and keyword search does not look inside any of them. Also run
   `ragkit docs <word>` for the topic to find whole manuals by title, and
   `rg` the `.context/rag-eval/book-text/` tree (Gutenberg) when the need is
   practical or historical know-how (farming, food, crafts, home remedies).
4. Open the promising articles and read the relevant sections fully; follow
   "see also" leads and sibling articles. Grep long articles for the terms.
5. Think about where the answer would live even if no search surfaced it
   (e.g. dosing in a drug article, a table in a manual's appendix) and go
   and look there directly.

Aim for 8 to 30 relevant passages per scenario, depending on how much the
library has. Quality over count.

## Rules

- Work only from the library as installed on this Mac. No web, no memory:
  every relevant entry must be something you read with the tools.
- The case's rubric and `knowledge_sources` tell you what a correct answer
  contains; use them to judge passages, but the library usually does not
  hold those exact documents.
- Do not modify anything in the benchmark workspace. Do not write outside
  `eval/rag/scenarios/` and `.context/rag-eval/`.
- Do not read other scenarios' files in `eval/rag/scenarios/`.
- Ark's own short guides (the Help and Learn screens, `catalog/`) are not
  part of the library for this set; do not cite or search them.
- `searches` may group several phrasings per line, but list them all.
- Before finishing, go through every grade 1 entry once more against the
  grade 1 rule above and delete those that fail. Few strong entries beat
  many weak ones; a scenario where the library has little should look thin.
- Finish by running `ragkit verify` on your file and fixing every problem.
  It checks that each quote is in its source (and on the stated PDF page),
  quote length, grades and weights, duplicate entries, and that every need
  has a grade 2 or 3 passage or a `gaps` entry.
