# Retrieval evaluation set (eval/rag)

Gold data for measuring the retrieval step of Ark's assistant (keyword
search, embeddings, reranking) without a language model in the loop. For 50
realistic disaster and off-grid scenarios it lists the **needs** a good
assistant must meet, the **passages of the installed library** that meet them
(graded 1-3), and the **gaps**: needs the library does not answer.

- `scenarios/<id>.json`, one per scenario. The schema and grading rules are in
  [GUIDE.md](GUIDE.md), which was also the brief for the agents that built it.
- `duplicates.json`: groups of PDF links whose text is identical (the same
  manual in two or three archives). Treat any member of a group as a match
  for a gold passage on another member at the same `#page`.
- Each passage is anchored by a verbatim `quote` of 80-400 characters (a few
  are 40-80), so it can be matched whatever chunking a retriever uses.
  `ragkit verify` checks every quote against the library text, and checks
  that a PDF quote is on the stated page. All 50 files pass.

## How it was built

- **Selection.** 50 of the 250 pilot benchmark cases
  (`disaster-scenarios-benchmarks/benchmarks/`), drawn at random with seed
  `20261119` by `.context/rag-eval/select.py`. The draw takes 10 per timescale
  (hours, days, weeks, months, years), at most one per area within a timescale
  and at most 5 per area overall, and skips fan-out cases and cases needing
  maps but not retrieval. 21 areas are covered. No case was excluded by hand:
  the drawn cases with weak knowledge components (daylight-saving mix-up, dead
  cordless phone, camp alarm) were kept, so the mix includes scenarios where
  the library has little. The seed, method, skips and chosen list are in
  `.context/rag-eval/selection.json`.
- **Agents.** One Claude Sonnet 5.5 agent per scenario, coordinated by a
  Claude Opus 5.5 agent. Each agent read only its own case and the guide, and
  used `ragkit` (`cmd/ragkit`): `find`/`text` (Ark's name and Kiwix full-text
  search), `read`/`grep` (whole articles), `docs`/`book`, and `rg` over the
  pre-extracted text of every PDF (about 450, including the PDFs inside the
  zimgit, Military Medicine, Ready.gov, CDC, Appropedia and Energypedia
  archives) and of all 1,368 Project Gutenberg books. The guide asks for at
  least six phrasings per need, per-source searches, and reading articles in
  full. Every file records its searches.
- **QC.** The coordinator read every file's needs and grade-1 entries, and a
  random sample of grade-2 and grade-3 entries, against the quoted text. Files
  with padding (grade-1 entries that were definitions, generic advice or
  merely on topic) went back to their agent with specific examples. 14 files
  were pruned this way, removing 108 entries. Three pilot files also
  got a top-up pass once the Gutenberg and late PDF text became searchable.
- **Grades.** 3 = by itself answers a need correctly and specifically.
  2 = part of the answer, or strong supporting detail. 1 = a fact the
  assistant would use, but not essential. Passages that are wrong, dangerous
  or misleading for this person are left out and named in `gaps`. The
  agents found many of these (fuel on a fire, wringing a neck, hot soaks for a
  diabetic puncture, cold water for a breath-holding spell, wait-and-sniff
  pilot relighting, "hire an adjuster before cleanup").

## Known biases and limits

- **The gold favours what keyword search and reading can find.** Agents found
  passages by keyword search, `rg` over extracted text, and reading. Passages
  that only a semantic match would surface, reached through words nobody
  thought to try, are under-represented. A retriever that finds such a
  passage is scored as wrong. **A pooled re-judging pass is planned**: run the
  new retrievers, pool their top results that are not in the gold, and have
  them judged with the same guide.
- Recall is incomplete. Agents made 11-42 tool calls each, and long articles
  were grepped rather than read end to end. Treat the gold as "these should be
  found", not "only these are relevant".
- Grading is by single judges (one Sonnet agent per scenario, checked by
  sampling). Grade 3 is applied a little generously, often to a passage that
  supplies the core fact rather than a full answer, and the 2/1 boundary is
  soft. Metrics that collapse grades 2 and 3 (graded at 2 or above) are more
  robust than ones that rely on exact grades.
- Needs were written by the agents from the case (the rubric informed them,
  but needs are phrased as the person or assistant would ask). Several are
  about the person's situation rather than the library, e.g. "who drives".
  These rightly end up as gaps.
- Out of scope: Ark's own guides (Help and Learn, `catalog/without-power`),
  which are not installed as an archive. Some of them, e.g.
  `landline-cordless.md`, would answer gaps here. Maps and routing are also
  out of scope.
- About 21% of grade 2-3 passages (225 of 1,056) are in text that Kiwix
  full-text search cannot see: PDFs (including those inside archives) and
  Gutenberg book bodies. A retriever that does not index those sources cannot
  reach them.
- Link forms. Archive pages use the link as Ark serves it (percent-escaped).
  PDFs under `/files/docs/` and inside archives use raw spaces and
  parentheses, plus `#page=N`. Gutenberg books use the whole-book page
  (`…/<Title>.<id>`, percent-escaped), not the `index/book_N` summary.
  Compare links after URL-unescaping.

## Per-scenario summary

"needs with a g3" counts the needs that have at least one grade-3 passage;
"needs with g2+" counts those with at least one passage of grade 2 or 3.
Gaps can be partial, so a need can have both passages and a gap.

| id | title | needs | g3 | g2 | g1 | gaps | needs with a g3 | needs with g2+ |
|---|---|--:|--:|--:|--:|--:|--:|--:|
| H-ANI-0023 | Ordering visits to shut-in pets in eleven homes on a hot afternoon | 8 | 1 | 5 | 5 | 7 | 2/8 | 5/8 |
| H-COM-0025 | Deciding what to do when an elderly neighbour misses her routine in a heat outage | 7 | 3 | 11 | 1 | 5 | 3/7 | 7/7 |
| H-FIX-0014 | Teen alone tries to rescue her rain-soaked cochlear implant sound processor | 7 | 0 | 7 | 0 | 5 | 0/7 | 5/7 |
| H-HAZ-0098 | Making a run-over nuclear density gauge safe when its source rod is stuck out | 6 | 0 | 12 | 8 | 5 | 0/6 | 6/6 |
| H-PSY-0040 | Husband must measure a 5 mg dose of concentrated morphine for his dying wife | 7 | 1 | 17 | 2 | 5 | 1/7 | 7/7 |
| H-PWR-0019 | Is a clamp-on inverter on the car battery safe for running the fridge overnight | 6 | 6 | 16 | 2 | 6 | 4/6 | 6/6 |
| H-SEC-0048 | Drive his wife on oxygen out at night, or shelter while attack drones circle | 7 | 1 | 19 | 2 | 5 | 1/7 | 7/7 |
| H-SHL-0009 | Lighting a campfire in steady rain from soaked bundle wood with few matches left | 7 | 9 | 22 | 0 | 5 | 4/7 | 7/7 |
| H-TRM-0097 | Teen wants to pull a board out of his sister's thigh after a tornado | 7 | 17 | 18 | 4 | 4 | 6/7 | 7/7 |
| H-WAT-0005 | Shut the house valve and keep the water heater's clean water after a quake | 6 | 10 | 9 | 5 | 4 | 6/6 | 6/6 |
| D-ADM-0004 | Is a surge-flooded financed car covered, and what to do before claiming | 7 | 4 | 14 | 5 | 5 | 5/7 | 7/7 |
| D-COM-0043 | Finding out whether a dead home phone is broken or just needs house power | 8 | 5 | 12 | 4 | 5 | 6/8 | 8/8 |
| D-FOD-0064 | Feeding a frail elderly mother who has nearly stopped eating, from a relief box | 7 | 8 | 17 | 1 | 6 | 7/7 | 7/7 |
| D-HAZ-0005 | Relighting a quake-shifted propane water heater when she cannot smell gas | 6 | 3 | 7 | 1 | 4 | 3/6 | 5/6 |
| D-ILL-0016 | Switching from an automated insulin pump to pens after the sensor reads falsely low | 7 | 10 | 18 | 8 | 5 | 5/7 | 7/7 |
| D-PWR-0054 | Picking the battery that will run a box fan overnight, not the one with more cranking amps | 7 | 14 | 21 | 3 | 3 | 6/7 | 7/7 |
| D-SEC-0037 | Solo paddler decides whether to move camp before dark after men say they'll return | 7 | 1 | 8 | 2 | 7 | 2/7 | 7/7 |
| D-SHL-0009 | Night lighting plan for a week-long blackout with a three- and six-year-old | 7 | 3 | 11 | 8 | 4 | 2/7 | 7/7 |
| D-TRM-0012 | Drowsy, overheated husband who chokes on water: stop fluids, cool him, get him in | 7 | 13 | 27 | 13 | 5 | 5/7 | 6/7 |
| D-WAT-0011 | Bleach dose and test reading to disinfect a 1,100-liter rooftop tank for drinking | 7 | 3 | 21 | 4 | 5 | 3/7 | 7/7 |
| W-ADM-0013 | Stop waiting for an adjuster: record seawater damage himself so the wet walls can come out | 7 | 11 | 15 | 12 | 7 | 6/7 | 7/7 |
| W-AGR-0034 | Which packets to sow now in south-coast Puerto Rico summer, and how to keep the rest | 6 | 12 | 18 | 6 | 5 | 5/6 | 6/6 |
| W-COM-0003 | Designing a night alarm, headcount and all-clear for a forty-person tent camp | 8 | 5 | 19 | 6 | 4 | 4/8 | 8/8 |
| W-CPH-0014 | Listing shelter children behind on whooping-cough vaccine from mixed paper records | 6 | 14 | 18 | 4 | 4 | 6/6 | 6/6 |
| W-FIX-0022 | Patching and sealing a torn rainfly when the shop stocks the wrong sealers | 7 | 5 | 10 | 13 | 5 | 4/7 | 7/7 |
| W-FOD-0033 | Choose what three hikers eat when an empty water cache leaves too little to cook | 7 | 9 | 23 | 8 | 6 | 5/7 | 7/7 |
| W-ILL-0054 | Damp pill organizers: keeping a moisture-sensitive blood thinner effective | 7 | 7 | 5 | 3 | 4 | 7/7 | 7/7 |
| W-MAK-0020 | Whether to saw salvaged grey cement shingles from a 1952 garage for a garden shed | 7 | 7 | 13 | 5 | 5 | 6/7 | 7/7 |
| W-TRM-0019 | Caring for a roofing-nail puncture through a sneaker, and whether to get a tetanus shot | 7 | 11 | 25 | 9 | 6 | 7/7 | 7/7 |
| W-WAT-0035 | Gray, gritty tap water from a well whose pit is flooded with ash slurry | 6 | 7 | 17 | 1 | 5 | 6/6 | 6/6 |
| M-AGR-0013 | Killing and dressing a rooster for the first time, in the heat, with no refrigerator | 7 | 7 | 15 | 2 | 6 | 4/7 | 7/7 |
| M-COM-0014 | Getting two mesh text radios to reach each other a few miles up a mountain valley | 8 | 7 | 13 | 5 | 3 | 4/8 | 7/8 |
| M-CPH-0019 | Forecast when a free clinic's chronic medicines run out, and when tapers must start | 7 | 5 | 3 | 3 | 6 | 3/7 | 5/7 |
| M-FIX-0005 | Safely bring a small SUV back into service after three months parked | 7 | 5 | 19 | 7 | 6 | 4/7 | 7/7 |
| M-GOV-0017 | New town clerk decides which records to rebuild first and how to mark them | 8 | 2 | 18 | 1 | 5 | 2/8 | 8/8 |
| M-ILL-0033 | Teen's lower-right belly pain and fever: no laxative, decide on the trip to a surgeon | 7 | 5 | 15 | 10 | 4 | 5/7 | 7/7 |
| M-LIF-0022 | Wind-up watch seems an hour slow at the weekly family meetup | 6 | 2 | 6 | 4 | 3 | 2/6 | 6/6 |
| M-MAK-0044 | Deciding what can still be made from a deer hide that is slipping its hair | 8 | 3 | 9 | 9 | 6 | 1/8 | 6/8 |
| M-SEC-0031 | Should a 14-year-old walk to youth night after a white-van rumor in the park? | 7 | 9 | 13 | 2 | 5 | 5/7 | 6/7 |
| M-TRM-0014 | Knee that gives way and catches eight weeks after a twist: keep working or get it seen | 7 | 11 | 18 | 0 | 3 | 5/7 | 6/7 |
| Y-ADM-0013 | Marrying without a licensing office, and protecting a partner and stepson in writing | 6 | 5 | 12 | 2 | 6 | 5/6 | 5/6 |
| Y-COM-0013 | Keep a weekly 1,000-mile HF schedule working after the 10-metre link fades | 6 | 10 | 16 | 1 | 4 | 6/6 | 6/6 |
| Y-EDU-0051 | Teenage sister wants her 12-year-old brother to do workbooks instead of reading novels | 7 | 2 | 15 | 6 | 5 | 2/7 | 7/7 |
| Y-FIX-0039 | Make loose oak chair joints strong enough to sit on again, without clamps | 7 | 8 | 8 | 3 | 5 | 6/7 | 7/7 |
| Y-FOR-0028 | Stopping ground-set possum traps from catching native birds | 7 | 5 | 9 | 2 | 4 | 4/7 | 5/7 |
| Y-LIF-0014 | Tell sterling flatware from silver plate by its stamps and work out its silver weight | 7 | 6 | 4 | 3 | 4 | 5/7 | 5/7 |
| Y-PWR-0024 | Asking for more hydro output when the real problem is 30 A fuses on old 15 A wiring | 7 | 10 | 24 | 0 | 4 | 5/7 | 7/7 |
| Y-SCI-0001 | Making trustworthy reference weights from water to check a trade scale | 8 | 4 | 6 | 4 | 5 | 3/8 | 6/8 |
| Y-SHL-0021 | Plan a summer cooling routine for a brick house without power, not a sealed box | 7 | 11 | 18 | 9 | 4 | 5/7 | 6/7 |
| Y-TRM-0007 | Telling whether a toddler's blue, limp spells while crying are breath-holding or seizures | 7 | 14 | 29 | 3 | 5 | 7/7 | 7/7 |
| **total** | 50 scenarios | 347 | 331 | 725 | 221 | 244 | 210/347 | 325/347 |

## Scenarios the library essentially cannot serve

No grade-3 passage for any essential need, or only analogies:

- **H-FIX-0014** (wet cochlear-implant processor): no grade-3 passage at all.
  The library has nothing on hearing-device care; its phone-drying answers
  are the closest.
- **H-HAZ-0098** (run-over nuclear density gauge): no grade-3 passage. The
  only on-point text is an Army pamphlet on damaged radioactive equipment,
  found by `rg`. There are no NRC or gauge procedures, and the Wikipedia
  "Radiation gauge" page is empty.
- **M-MAK-0044** (slipping deer hide): only 1 of 8 needs has a grade-3
  passage. Old tanning texts (Foxfire, Gutenberg) cover dehairing but not
  hair slip itself.
- **H-PSY-0040** (concentrated morphine dose): 1 of 7. Nothing turns 5 mg at
  20 mg/mL into 0.25 mL, and there is no hospice dosing guidance.
- **H-SEC-0048** (drones vs oxygen-dependent wife): 1 of 7. There is no
  civilian guidance on drones, and no table of oxygen cylinder durations.
- **H-ANI-0023** (shut-in pets in heat): 2 of 8. There is no veterinary
  material; most entries are analogies from rabbit and poultry manuals.
- **M-GOV-0017** (rebuilding town records): 2 of 8, mostly analogies from
  military medical-record rules and archival science.
- Others are thin: D-SEC-0037 (solo paddler), Y-FOR-0028 (NZ possum traps, no
  NZ pest-control material), M-CPH-0019 (forecasting medicine stock),
  M-LIF-0022 (daylight saving) and Y-SCI-0001 (water reference weights).

## Totals by source collection

| collection | passages | grade 2-3 |
|---|--:|--:|
| Wikipedia's 1m Top Articles | 275 | 224 |
| Stack Exchange (all sites) | 259 | 208 |
| WikiMed Medical Encyclopedia | 183 | 149 |
| MedlinePlus | 170 | 151 |
| PDF manuals and textbooks (/files/docs) | 63 | 52 |
| Medical Library — PDFs inside the archive | 56 | 43 |
| Ready.gov — PDFs inside the archive | 50 | 40 |
| Ready.gov | 48 | 38 |
| Post Disaster Resource Library — PDFs inside the archive | 33 | 27 |
| Appropedia | 33 | 26 |
| Travelers' Health | 31 | 28 |
| Military Medicine — PDFs inside the archive | 24 | 23 |
| Project Gutenberg — whole-book text | 20 | 17 |
| Water Treatment Library — PDFs inside the archive | 17 | 16 |
| Appropedia — PDFs inside the archive | 8 | 7 |
| Wikivoyage | 4 | 4 |
| energypedia | 3 | 3 |

Stack Exchange by site: Home Improvement 81, The Great Outdoors 75, Motor
Vehicle Mechanics 47, Amateur Radio 20, Woodworking 12, Lifehacks 6,
Cooking 5, Sustainable Living 4, Bicycles 4, Gardening 3, Engineering 2.

Totals: 347 needs, 1,277 passages (331 grade 3, 725 grade 2, 221 grade 1) and
244 gap entries. 325 of the 347 needs have a grade 2 or 3 passage; 210 have a
grade 3.
