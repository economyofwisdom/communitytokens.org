# CivicBrief fixture

`city-votes.json` holds 319 rows of the City of Vancouver's council voting records: 29 roll
calls under 15 agenda items in 6 meetings. `test/integration/civic_brief_test.go` runs
`examples/civic-brief.py` on them.

## Source and licence

- Dataset: Council voting records, City of Vancouver Open Data Portal,
  <https://opendata.vancouver.ca/explore/dataset/council-voting-records/>
- Licence: Open Government Licence - Vancouver, version 1.0,
  <https://opendata.vancouver.ca/pages/licence/>. It allows copying, changing and publishing the
  data, commercial use included, with this attribution: "Contains information licensed under the
  Open Government Licence - Vancouver."
- The licence grants no right to use the City's names, crests or logos, or to suggest that the
  City endorses a use. The data comes as is.
- The dataset page says the meeting minutes hold the official vote records.
- The `council_member` field gives each member's name and title as the data held them on the
  day of the export, so 22 of the 29 roll calls list two members titled Mayor: `Mayor K Sim`
  and `Mayor P Fry`. The page says names and titles are as the City's data gives them.

## How the rows were cut

1. The export saved on 18 December 2026 from the query in issue #235 (`vote_date` from
   2026-01-01 to 2026-12-15, the fields `vote_date`, `meeting_id`, `vote_number`,
   `agenda_description`, `vote_start_date_time`, `vote`, `decision` and `vote_detail_id`):
   6,061 rows.
2. The rows of these votes were kept: the six items issue #235 names, the item that holds the
   Joe Fortes motion as amended, the Lobbyist Registry item and four items with one vote.
3. The same votes were fetched again on 18 December 2026 with `council_member` and
   `meeting_type` added, by a plain GET of
   `https://opendata.vancouver.ca/api/explore/v2.1/catalog/datasets/council-voting-records/exports/json`
   with `where=vote_number in (...)` and the ten fields in `select`. All 275 rows match the saved
   export on every field the two share.
4. Four more votes were added the same day, after review: 11387, 11611, 11612 and 11892. Their
   44 rows came from the same plain GET with these four vote numbers, and match the saved export
   on every field the two share.

`minutes-map.json` gives the minutes of two meetings, as issue #235 links them: the public hearing
of 3 February (meeting 18874) and the public hearing of 23 July (meeting 18922).

`minutes.json` is the `--minutes` file for the tests. It gives the minutes of the five meetings
issue #235 links, and a reading for each of its six items: the deciding vote and the page of the
minutes from the issue's table, a one-sentence outcome, and what each vote was. The words that
describe each vote stay as general as the issue's table ("an amendment to the motion").
`examples/civic-brief-minutes.json`, the file the showcase run passes to `--minutes`, holds the
same five meetings and six readings. A reading of another item goes there once someone has read
its minutes.

## The items

| Meeting | Item | Votes | Why it is here |
|---|---|---|---|
| 18874 | 1405 Main Street and 1510 Quebec Street | 11381, 11382 Lost; 11383 Carried | #235: two amendments lost, the motion carried |
| 18821 | Hastings Park skateboard facility | 11600 Lost; 11601, 11614 Carried Unanimously | #235: the highest number is an amendment |
| 18821 | Robotic food delivery pilot | 11602, 11603 Lost; 11604 Carried | #235 |
| 18828 | Joe Fortes motion, Amendment | 11644, 11646 Lost; 11647 Carried Unanimously | #235 |
| 18828 | Joe Fortes motion, Motion as amended | 11648 Carried Unanimously | a separate item with one vote |
| 18922 | 500 Dunsmuir Street | 11878 Lost; 11879 Carried | #235: a referral lost, the motion carried |
| 18824 | Empty Homes Tax | 12049 Lost; 12050 Carried | #235: a referral carried, the tax undecided |
| 18824 | Lobbyist Registry | 12041 to 12044, each Carried Unanimously 9-0 | several votes with the same result |
| 18821 | Small rapid shelter systems | 11599 Lost | one vote |
| 18821 | Waste collection system | 11607 Lost | one vote, a 4-4 tie, mojibake in the heading; the same motion as 11611 and 11612 |
| 18821 | Waste collection system, second heading | 11611, 11612 Carried Unanimously | the City files Motion 9 under two headings that differ in mojibake and one capital: both items read "Several votes: check the minutes" and link each other |
| 18828 | Community centres after a disaster | 11660 Carried | one vote |
| 18824 | Active transportation network | 12057 Carried Unanimously | one vote |
| 18874 | 15-27 West Hastings Street and 8-36 West Cordova Street | 11387 Carried Unanimously | one vote; address ranges in the heading read like tallies |
| 18793 | Villages Planning Program, Motion as Approved (Clauses A to J) | 11892 Lost | one vote that lost, under a heading that reads "Approved" |
