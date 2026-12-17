# Bundled radio directory

Home → Radio is available with an empty library. Ark bundles the station snapshot,
the separately licensed amateur repeater extract, broadcast formats, source metadata and the
existing [NOAA directory](../weatherradio/README.md). Only the normalized records
ship with Ark. Every station frequency is an integer in hertz, and coordinates,
where available, are in latitude and longitude order.

The December 16, 2026 build has 30,594 listings, including 1,035 NOAA transmitters
and the original county and SAME records. The complete bundle is 4,879,879 bytes
before executable compression. The U.S. and Canadian AM/FM data covers licensed
or operating facilities in the source snapshots. The 200 Mexican records cover
stations in the FCC's international coordination data, with strongest coverage
near the U.S. border. Scanner entries are U.S. interoperability channels, and the
shortwave, amateur and marine collections cover selected sources. These listings
can include shared frequencies, scheduled broadcasts, or sites with no published
coordinates.

The snapshot has 1,563 community-listed broadcast formats. Ark displays formats
from Radio Browser when there is a match on country, callsign and frequency.
Format labels are searchable alongside station names and places.

## Refresh

Download the following source files to a temporary directory.

- The five table ZIPs `facility`, `application_facility`, `license_filing_version`,
  `app_am_antenna` and `app_location` from the [FCC LMS database
  downloads](https://enterpriseefiling.fcc.gov/dataentry/public/tv/lmsDatabase.html).
  Use every table from the same dated release. The importer uses licensed FCC
  facilities and associates transmitter locations with their licensed filings.
  FCC international records are filtered to records marked active for Mexico.
- The Broadcast Service ZIP from the [ISED Spectrum Management System
  Authorization Data Extract](https://open.canada.ca/data/en/dataset/508040d7-6fa9-46e4-afbc-aa61f3ca317e).
  Ark includes AM and FM rows marked operational. Contains information licensed
  under the [Open Government Licence – Canada](https://open.canada.ca/en/open-government-licence-canada).
- [OpenRepeaterDB repeater JSON](https://repeaters.web.app/repeaters.json).
  `repeaters.json` is an adaptation of the [OpenRepeaterDB contributors'
  data](https://github.com/OpenRepeaterDB/Database) under
  [CC BY-SA 4.0](https://creativecommons.org/licenses/by-sa/4.0/).
  Ark selects North American entries, keeps listening fields and rounds coordinates.
- For a format refresh, download Radio Browser
  [station search results](https://api.radio-browser.info/) for the US, CA and MX
  as JSON using `countrycode` and `hidebroken=true`. Use the API's documented
  pagination when needed and pass the files with `--formats`. The importer
  skips named HD subchannels, normalizes common programming tags and keeps
  up to three for each matching broadcast. Without new input it keeps
  the previous format labels for stations still in the snapshot.
- Verify the facts in `reference.json` against the pages linked in `sources.json`.
  These are selected NIST and WRMI shortwave frequencies, Coast Guard marine
  broadcasts, NWS La Crosse SKYWARN listings, and CISA interoperability receive
  frequencies.

Update snapshot dates in `sources.json` and run:

```sh
go run ./cmd/ark weather-radio
python3 scripts/refresh-radio.py PATH_TO_LMS_TABLE_ZIPS PATH_TO_ISED_ZIP PATH_TO_REPEATER_JSON
sh scripts/check.sh
```

Use `--out DIR` with an existing temporary directory to review the generated
files. The refresh rejects a directory over 20 MB, including the NOAA snapshot,
and the server test guards the bundled data against that same limit.
