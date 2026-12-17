# Parts & materials

Download **Parts & materials** from **Get Content → Repair, Home & Energy**. Then open it from the same category in Library or search Ark for a marking. The shelter and home repair path also links here once it is installed. This edition has **990 part entries and 121 material examples in 77 families**, with 86 part comparisons and 64 material comparisons. A size entry describes a particular series, marking or product. A missing match means no example is listed.

| Browse by | Entries | Scope |
| --- | ---: | --- |
| Screw, bit or rivet | 289 | Metric and inch machine threads, common heads and drives, wood and tapping screws, blind rivets, metric, fractional, numbered and letter drills |
| Nut | 67 | Hex, jam, cap and nylon insert |
| Ring or disc | 265 | Plain washers, AS568 seals, deep groove, needle and thrust bearings, coin and button cells |
| Pipe fitting | 103 | Selected US pressure and drain fittings, belled pipe and CTS couplings |
| Tube or hose | 96 | Copper, PEX-b, clear tubing, braided hose and compression parts |
| Wire or plug | 121 | Solid wire, headers, crimp housings, DC plugs, USB shells and blade tabs |
| Cell or fuse | 9 | Cylindrical primary cells and two glass fuse formats |
| Tire or tube | 40 | 21 ISO tire markings and 19 seat-specific entries from eight tube packets |
| Materials | 121 | 20 families including lumber, panels, sheet alloys, tile, glass, polymers, cloth, rope, adhesives, sealants and finishes |

The examples do not establish ratings, certified material grades or interchangeability. Check the equipment manual and exact product markings. Keep conductive tools away from batteries and disconnect electrical parts before inspection.

## Check it offline

Start a private library with `go run ./cmd/ark --root "$PWD/.context/tmp/parts-demo" --port 0 --no-browser`. Open the printed loopback URL and download Parts & materials in Get Content. Then go offline. Allow loopback when blocking external requests. The source links are optional.

* In Machine screws, enter outside diameter **6.15 ± 0.20 mm**. M6 × 1, M6 × 0.75, 1/4-20 and 1/4-28 all qualify. Compare M6 × 1 and 1/4-20. Their basic diameters are 6 and 6.35 mm. Measure from crest one to crest eleven. Ten gaps span **10 mm** on M6 × 1 and **12.7 mm** on the 1/4-20. The fine M6 spans 7.5 mm and 1/4-28 spans about 9.07 mm. Under Ten thread gaps try each span with ±0.2 mm. Worn or undersize threads need further checks.
* Search for **37-622**. The ISO / ETRTO marking gives 37 mm nominal width and a 622 mm bead seat diameter. Filter Inner tubes and type the same marking, or enter the two measurements separately. The seat must match exactly. Only the No. 17 example includes that width. At 28 mm, tubes 15 and 17 qualify. At 50 mm only tube 19 qualifies. For 47-559, tube 12 lists just 47 at this seat and tube 13 lists 40–62. For 40-559 only tube 13 remains. Tube 12 also covers 47-571 and 32-597. Verify the valve separately.
* For PVC couplings, enter **0.840 in** as outside diameter with zero tolerance. This measures the straight mating pipe for a nominal 1/2 inch coupling. The size name identifies a series. The bore changes with wall thickness and the socket mouth is wider to receive the pipe. Try **0.848 in** for Socket opening. It is inside a listed range. A 1/2 inch outside diameter cannot identify this part. Choose **Pipe fitting → Choose by job → Tell two half-inch pipe fittings apart** to see why CTS CPVC uses 0.625 in for the same trade size.
* Select **Ring or disc** and look for a soft round strand. Open **O-rings** and enter an inside diameter of **6 ± 0.1 mm**. Three candidates remain. A cord of **2.62 ± 0.2 mm** isolates AS568-108. Measure an undamaged area and verify the original groove before selecting a seal.
* Search Ark for **outdoor cabinet** or open **Materials → Choose by job** and expand the wood section. Compare the plywood layers and OSB strands. Check the different exposure classifications before deciding. Try **chipped ornament** for a comparison of joint fit and time to align the pieces.
* In Drawn cup needle bearings try an outside diameter of **14 mm** and width **12 mm**. Compare the open back of HK1012 to the closed back of BK1012. The roller envelope describes the fitted cup. A loose thin shell can distort during measurement.
* In Twist drills, search for **W** to find the letter drill. Clear the search and choose **Show more** twice to see all 102 examples. Use Space to select entries 48 and 49. Press Enter to compare, then use Back to check the selection. In Wire or plug, try **USB-C** and confirm that shell width and height are offered in the USB family.
* Compare a **1/4-20 screw** and a **1/4-28 hex nut** to see the pitch mismatch. In Machine screws, **M10x1.0** should select the 1 mm pitch. **M10x1.2** should give no results. Search Ark for **1/16 oring** to check the 1/16 series.
* A bearing has no thread pitch field. A pitch query must exclude it even with a wide tolerance. Try an invalid fraction, clear it, change units twice, then use Back from a comparison to check the retained inputs and selections.
* Print the sheet at 100% with scaling off. The line spans 100 of 104 drawing units. Browser print uses 104 mm overall. On this Mac the native WebKit print operation maps CSS pixels to 0.8 points at 100%. The native print rule compensates by a factor of 0.9375 to obtain the same physical length. In dark mode check for black ink on white and one page on Letter and A4. Check the actual paper with a ruler before relying on calibration.

## Data and review

The catalog pins a published revision of `parts.json` by URL, size and SHA-256. When the file is installed, Go indexes its titles, aliases, family names and jobs in memory. A separate in-memory shard preserves fractions and metric thread markings during parts searches. The browser requests the installed data on opening the reference. When publishing a new edition, update the catalog URL, size and SHA-256 to match the new revision.

Each record inherits family identification, measurement, uses, lookalikes, limits and sources. Record fields can override the inherited descriptions. Record citations supplement the family list. Each job has a title, two distinct record IDs in display order and advice tied to those examples. Either order of the pair displays the same advice. For a tire and tube link, require the same seat and a marked width covered by the packet, without applying search tolerance. Keep IDs stable for search and shared links. Each part has one source unit and positive lengths or inclusive low/high pairs. Measurement tolerance expands each interval at both ends except for bead seat codes, which must match exactly. Both measurements must pass. “Exact value” means equality to a single listed number within floating point precision. List approximate dimension keys under the family’s `approximate` field, as for the PEX-b bore. Their labels retain ≈ even when the conversion needs no rounding. A tolerance is a search allowance, never a manufacturing specification. Lengths use NIST's exact 25.4 mm per inch. Round only for display. Materials omit size and add properties, exposure, joining and tradeoffs.

The source dictionary contains 179 citations to 162 distinct URLs. It gives the publisher, document or product and URL. For editorial checks use these fields in the original publications.

| Subject | Verification |
| --- | --- |
| Threads and drills | NASA RP-1228 for terminology, materials and corrosion. BelMetric socket head variants for metric pitches including M3 × 0.5 and M6 × 0.75. Lincoln Machine for drill markings. LittleMachineShop for inch major diameters, thread counts, numbered and letter drill diameters, the 19-piece metric set and the 29-piece fractional set. Milwaukee 48-89-4631 for common fractional bits. Calculate fractions directly and pitch as one inch divided by TPI. No tap recommendations are inferred. |
| Washers | BelMetric A2 square-edge product variants give the inner and outer diameters per bolt size. Thickness is unspecified here. |
| Nuts and screw profiles | PENCOM Screw Book rev. 004 PDF pp. 90–95 and 166–172 for flats and heights, p. 101 for washer limits, pp. 22, 25, 106, 107 and 142 for head dimensions. Unbrako Engineering Guide PDF pp. 8–21 and 40–48 for drives, shoulders and head maxima. A maximum is a comparison value and can exceed the measured head. Westfield table 1 for slotted wood screws and POP p. 14 for grip range, body limits and under-head length. |
| Plumbing | Charlotte Plastics Technical Manual p. 21 gives average pipe OD. Use the Schedule 40 submittal p. 1 for bell entrances. Follow the populated Schedule 40 depth column, D 2672 through 1½ inches and F 480 from 2 inches for these selections. The 2 inch bell spans 2.380–2.392 in. Independently check fitting entrances and their tolerances on p. 6 of the Pressure Dimensional Catalog, elbow H on p. 36 and coupling L on p. 42. For FlowGuard Gold check average straight pipe OD on p. 55, average socket entrance A on p. 56 and CTS 2100 overall length L on p. 57. |
| Other fittings | Charlotte DC-PR p. 6 for NPT pitch and smooth socket entrances. Use straight length L on p. 31, pp. 45–46, 48, 50 and 52 for the indicated product series. For DWV use pp. 7 and 10 of DC-DWV and the **internal stops** on pp. 29, 36 and 51. |
| Tube and hose | Copper Tube Handbook A4015 pp. 84–86. Subtract twice the wall from OD for bore. Omit the inconsistent 3 inch DWV row. SharkBite PEX-b p. 1 gives approximate ID directly. Kuriyama K010 pp. 10–11 and K3150 p. 28 use the native units of each series. For Midland MAF pp. 81–83 distinguish ferrule OD from the size of tube it takes. |
| Seals and bearings | Marco AS568 decimal inside diameter and cord section in the 000 through 400 series. Calculate outside diameter as the first plus twice the second. Schaeffler HR 1 pp. 236–254 give bore, outside diameter and width for the indicated 2Z suffixes. Check roller envelope, OD and width on pp. 910–912 for HK and BK. Use p. 1062 for shaft washer bore, OD and stack height for 511 and 512. |
| Bicycle markings | Interpret example width and seat pairs with Schwalbe's sizing FAQ and cross-check available markings against Marathon Plus variants. Use the explicit size lists, valve and stem fields on products 10462500, 10462530, 10462060, 10462110, 10462140, 10465144, 10464994 and 10462280. Keep a separate record per seat. Combining a packet’s smallest and largest printed numbers would produce false matches. |
| Connectors | Adafruit 2788 for barrel pairs and Same Sky PP3-002A/B product descriptions for nominal center sizes. Spring contacts complicate direct measurements. JST PH for pitch and Adafruit 4872 for the XH-compatible lead. |
| Wire and contacts | NBS Handbook 100 §2.2. Calculate bare solid diameter in mm as `0.127 × 92^((36 − AWG) / 39)` and round to 0.001 mm. For Samtec TSW and TMM and JST SH, GH, ZH, PH and XH use (populated positions per row − 1) × center spacing for the span. USB-IF appendix B and Type-C table B-1 give shell dimensions. TE 82004 pp. 33–34 give blade width and thickness. |
| Cells and fuses | Energizer p. 1 dimension drawings include ranges. Maxell lists bare CR, SR and LR case sizes. Use the exact type and follow CPSC button-cell safety advice. Eaton GMA and AGC p. 1 give nominal cartridge sizes. |
| Materials | Review the specific grade or product in the linked maker notes. The Wood Database explains grain and shrinkage. APA covers panel grades. Check the specified Gorilla and DAP products for exclusions and cure times, Palram and King Plastic for sheet grades, Marco for rubber exposure and Ripstop by the Roll for coating differences. Joining suggestions are general workshop guidance. |
| Boards, metals and surfaces | Use AHEC species profiles for wood movement and workability, CPA and EPF for panel cores and joints, CDA and Rolled Metal Products for alloy behavior. See Daltile Stone Usage Guide pp. 29–32 for backing and staining, Canadian Conservation Institute 11/3 and 11/9 for framing glass. |
| Flexible materials | Check Erin Rope pp. 7–10, 21 and 33 for construction and water exposure, Marco for individual compounds, King for sheet grades, foam maker notes for cell structure, CBSE/NIFT Woven Textiles pp. 75–76 and 80 for cloth, and Hobbs for batting blends and care. |
| Bonds and finishes | Check the named Titebond products for substrate and application limits. Use FrogTape and Duck for adhesive and removal guidance, B’laster 2021 pp. 5, 7, 9, 10 and 20 for the named formulations and USDA Wood Handbook FPL-GTR-190 chapter 16 for coatings. Products can change. Confirm the current label. |

**Access and reuse.** The explanations and SVG geometry are original. There is no photographic or generated target. No source images, downloaded documents, standard text or publisher tables ship with this feature. NASA's manual includes credited third-party material. Schaeffler reserves reproduction rights. The [Schwalbe legal notice](https://www.schwalbe.com/en/legal-notice/) restricts copying, including data, and [LittleMachineShop's terms](https://littlemachineshop.com/policies/terms-of-service) restrict reuse of site content. The site terms for [APA](https://www.apawood.org/terms-of-use), [Gorilla](https://gorillatough.com/terms-of-use), [Palram](https://www.palram.com/us/terms-of-use/) and [Same Sky](https://www.sameskydevices.com/home/terms) also restrict reproduction. Treat source prose, artwork and database compilations as reserved unless separately cleared. Entries use individual factual dimensions and markings, independently selected and organized for comparison, with derived quantities calculated locally. No permission to republish vendor databases or proprietary standards is assumed. Recheck rights before expanding coverage or importing data in bulk.

The same distinction between factual measurements and published material applies to [PENCOM](https://www.pencomsf.com/en/about/terms-of-use/), [Charlotte](https://www.charlottepipe.com/terms-of-use), [Midland](https://www.midlandindustries.com/terms-and-conditions), [CDA](https://copper.org/privacy-policy/#Disclaimer), USB-IF, JST, Energizer, Maxell, CBSE and the product catalogs. Treat third-party illustrations in federal publications separately. The [Franklin terms](https://www.titebond.com/legal-disclaimer) condition external linking on permission. Records flagged `citationOnly` show plain product titles, retaining URLs in the source dictionary for review. The TE and two Eaton PDFs were available during research but returned HTTP 403 to an automated link check. No online fetch is part of identification or comparison.

## Example of a new family

The equal tee family demonstrates the steps. This abbreviated example is already represented in the catalog. For a new shape, choose unique IDs and verify both the numeric fields and the measurement landmarks. Here Charlotte's Pressure Dimensional Catalog pp. 6 and 31 give the socket entrance and straight length.

```json
{
  "id": "pvc-tee", "kind": "part", "name": "PVC tees",
  "aliases": "plumbing branch socket",
  "features": "Three smooth mouths with a branch at right angles.",
  "measure": "Measure each socket inside at the lip and check the mating pipe outside.",
  "uses": "Adding a branch to a pipe run.",
  "lookalikes": "A reducing tee has unequal openings.",
  "limits": "Charlotte Schedule 40 examples only. Check the system and ratings separately.",
  "sources": ["water-pvc", "pipe-manual"],
  "records": [
    {"id": "pvc-tee-1-2", "name": "1/2 in PVC tee", "aliases": "401-005", "unit": "in", "dims": {"lip": [0.844, 0.852], "bodyLength": 2.5, "od": 0.84}}
  ]
}
```

Add a matching branch inside the diagram switch in `parts.js`. For example, draw a front view with the existing helpers.

```js
case "pvc-tee":
  art = path("M24 38H216V74H138V110H102V74H24ZM46 38V74M194 38V74M102 88H138") +
    dim(24,26,192,"Straight run · "+val("bodyLength"));
  break;
```

Register the family ID in the relevant shape group, here `shapes.sockets.families`. Add labels for any new dimensions. Choose the first two keys in `dims` in the preferred measurement order or override them in `measurementKeys`. Add a known measurement to `scripts/parts.test.js`. Run `sh scripts/check.sh` and review the drawing and search link in the temporary library. The checks include the focused suite with Node 18 or later.
