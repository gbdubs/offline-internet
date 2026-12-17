# NOAA Weather Radio directory

Ark bundles `directory.json` in its Go binary. The directory is available immediately
from More → Radio under NOAA weather alerts and SAME codes, including with an empty library.
Lookup and printing use the bundled data through the local Ark server.

## Sources and reuse

- The [NWS county listings](https://www.weather.gov/nwr/counties) lead to state and
  territory pages such as [Colorado](https://www.weather.gov/nwr/county_coverage?State=CO),
  [Alaska](https://www.weather.gov/nwr/county_coverage?State=AK) and
  [Texas](https://www.weather.gov/nwr/county_coverage?State=TX). These use
  [CCL.js](https://www.weather.gov/source/nwr/JS/CCL.js), a set of parallel arrays
  populated with literal assignments.
- [ccl-data.js](https://www.weather.gov/source/nwr/JS/ccl-data.js) supplies the
  station records, including transmitter coordinates: a JSON array in a
  `var cclData = …;` assignment, with nested county coverage per transmitter.
  Its HTTP Last-Modified date supplies the station source date shown in Ark.
- [SameCode.txt](https://www.weather.gov/source/nwr/SameCode.txt) is a CSV of
  code, locality and postal abbreviation. Its source date for this snapshot is
  October 3, 2016. The file cross-checks state assignments and provides alternate
  locality spellings and older codes. The station data takes precedence for
  coverage; historical code-only records are marked as missing coverage data.

Source attribution: NOAA’s National Weather Service. NWS information is public
domain unless specifically noted. The [NWS reuse terms](https://www.weather.gov/disclaimer)
prohibit claiming it as your own, implying NWS endorsement or using altered
content as official NWS material. Ark credits NWS, reformats the data for lookup
and excludes operating status.

## Bundled snapshot

Retrieved December 16, 2026 UTC. The station file was dated December 16, 2026 UTC.
All 6,751 coverage rows agreed with the state
listings after trimming whitespace from the fields used by Ark. The snapshot
has **1,035 transmitters** and **3,304 county or equivalent areas** in 60
jurisdictions. It includes the 50 states, DC, the U.S. territories and outlying
islands, and entries from the Federated States of Micronesia, Marshall Islands and
Palau in the source. Marine zones are handled separately by NWS.

Of these areas, 116 are marked by NWS as having no listed coverage, and seven
are present only in the older SAME text list. The NWS station data has
partial codes for 21 areas, including St. Louis, Minnesota, which has
only partial-area station listings. A zero-leading code identifies the whole
area, but the station’s coverage remarks can still describe limited reception
within it. An NWS listing is not a reception test or an outage report.

Boulder, Colorado has code **008013**, with Franktown WNG550 at 162.450 MHz,
Deer Trail WXJ45 at 162.500 MHz, and Mead/Longmont WXM51 at 162.475 MHz. The last
transmitter also lists four partial-area codes. The bundled JSON is **464,186
bytes** as shipped, before any app packaging or executable compression. Ark
requires no separate dataset installation.

## Refresh

From the repository root with Go and internet access:

```sh
go run ./cmd/ark weather-radio
```

Use `--out FILE` to review a candidate before replacing the committed snapshot.
The command parses literal source data without executing downloaded JavaScript,
validates fields and minimum national coverage, and cross-checks station
coverage, frequencies, names and remarks against the state pages’ data, plus
state assignments against the SAME list. A tempfile and rename preserve the
previous file on errors. If the two station sources disagree during an NWS
update, retry after they agree. Inspect the changes, update the snapshot figures
above, run `sh scripts/check.sh`, and rebuild Ark to ship the updated data.
