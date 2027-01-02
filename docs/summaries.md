# Summaries: a day, a week, a month, a year, any dates

**Summary** (its own tab, or `/summary`) says what
happened over some days. It is worked out from the data on the box. Nothing is
asked of the internet.

## Choosing the days

Today, Yesterday, This week, Last week, This month, Last month, This year, or
any two dates.

- Weeks start on Monday.
- "This week", "This month" and "This year" run up to today.
- Days are days in the box's time zone, and so are all times. A box set to the
  wrong time zone (a container left on UTC, say) shows the wrong days and
  times.
- The address can be typed or kept: `/summary?from=2026-12-01&to=2026-12-26`,
  or `/summary?range=lastweek` (`today`, `yesterday`, `week`, `lastweek`,
  `month`, `lastmonth`, `year`).

## What it says

- **Counts:** detections (visits counted and times heard), species (seen or
  heard), visits counted, times heard, days watched. Each is compared with the
  same number of days just before. Nothing is compared when nothing at all was
  recorded then. A day is watched when any visit or any sound was recorded on
  it.
- **Counted** means what it means everywhere else: your marks and answers are
  applied, and replays are left out. The numbers are those of Today and of the
  species pages. A bird heard counts once its species has a yes, as a visit
  does. Visits and sounds still waiting for your yes are only mentioned.
- **New species:** those first seen or first heard (counted) ever in these
  days, each marked "first seen" or "first heard".
- **Busiest hours:** counted visits by the hour they started, and beside them
  (in a second colour, on the same scale) the times heard.
- **Visits per day** when more than one day is shown, per week past two months,
  per month past two years, with times heard beside them. Weeks start on Monday.
- **Species:** times seen and heard, days seen or heard, first and last time.
  A species only heard in these days gets a row too, after those seen.
- **Day strips,** when one day is shown: under each species in that table, a
  strip from midnight to midnight with a mark for every counted visit and, when
  LiferCam was listening, one for every sound of it heard (below, in a second
  colour). Night and the dawn chorus are shaded. Past 150 marks a strip shows
  how thick they were in each quarter of an hour. A species only heard has a
  strip of sounds only.

## The sun on the hour charts

The hour chart on Today ("Seen and heard by hour" while LiferCam listens), the
hour chart of a species and "Busiest hours" of a
one-day summary shade the hours with no sun and draw a dashed line at sunrise
and at sunset. The species chart covers 30 days and shows today's sun.

## On Today

Today tells the story of the day shown, across the live runs (not when one run
is shown).

- **Highlights:** the first counted visit, the busiest hour, and either the
  species new to the feeder that day or else the rarest visitor: the one of the
  day's species seen on the fewest days of the 30 up to then. That line is left
  out while fewer than 7 days are watched, and when even that species comes
  daily.
- **Dawn chorus:** every species seen or heard from 45 minutes before sunrise to
  90 minutes after, in the order they started, at most 8 of them. This is the
  same time as the summary's below, but it counts visits as well as sounds.

## Highlights

Plain rules, in this order. A line is left out when it has nothing to say.

1. The busiest day, when two or more days had visits (of equal days, the
   first).
2. The species with the most visits. Up to 3 equal species are all named.
3. Up to 3 species back after 7 days or more away, longest first.
4. Species seen or heard on one day only, when three or more days had visits.
5. The visit earliest against that day's sunrise.
6. The visit latest against that day's sunset.

"Away" is the time since the species was last seen or heard (counted). A box that was
switched off looks the same as a bird that stayed away.

## Sunrise and sunset

Worked out on the box with the equations of
[NOAA's Solar Calculator](https://gml.noaa.gov/grad/solcalc/)
(`internal/sun`). Times are to about a minute; far north or south, less. Where
the sun does not rise or set, the page says so.

The place used, the first that is there:

1. The exact location, typed on **Settings, Where exactly**.
2. The middle of your state.
3. The middle of your country.

With none of these there is no sunrise, sunset or dawn chorus.

The exact location is optional. It is two settings, `latitude` and `longitude`,
in decimal degrees (south and west have a minus sign). It stays on the box. It
is never sent anywhere or written to the log. Anyone who can open the page can
read it on Settings. Changing the state does not clear it.

The middle of a state is the centre of its largest piece, from Natural Earth
(public domain; [notice](../internal/notices/texts/natural-earth-NOTICE.txt)). It is packed in
`internal/middle`. To make it again, see `tools/middles/main.go`.

## Dawn chorus

The birds heard (see [sound.md](sound.md)) from 45 minutes before sunrise to 90
minutes after.

- For one day: each species, when it was first heard, and how long before or
  after sunrise.
- For more days: the 10 species heard on the most mornings, and when each was
  usually first heard (the middle of its mornings). "12 of 20" counts the
  mornings on which any bird was heard in that time.
- A stretch of sound that began a little before that time and ran into it
  counts, with its own start time.
- With nothing heard at all in the days, the page says LiferCam was not
  listening.
- Only species you said yes to are listed; a species you ruled out at the
  feeder is left out. Heard birds are never added to the visit counts, only to
  the detections.
