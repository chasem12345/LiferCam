# About the birds: the species page's text, photos and facts

A species page (`/species?id=`) says something about the bird itself above your
own visits:

| Part | Where it comes from | Needs the network | Licence |
|---|---|---|---|
| Up to 3 reference photos | iNaturalist | once, then kept | each photo's own: CC0, CC BY or CC BY-SA |
| A short text | Wikipedia, the opening of the article | once, then kept | CC BY-SA 4.0 |
| Folded sections | Wikipedia, the first sentences of the article's own sections | once, then kept | CC BY-SA 4.0 |
| Diet, habitat, migration | AVONET, packed inside the program | never | CC BY 4.0 |
| Months chart for your state, and the line saying when the bird is around | the place pack (`places.pack`) | never | CC BY 4.0 and CC0 sources, as on Settings |

The months chart also shows this feeder's visits and times heard as dots, on a
scale of their own, and shades the present month. A month counts as one the bird
is around in when its share is at least 4% of the busiest month's: eleven or
twelve such months read "Here all year", one run of them "Summer visitor" (it has
June or July), "Winter visitor" (December or January) or "Passes through" (neither;
"Here most of the year" with both), and two runs "Passes through". With under 30
records in the state over the year the page says the bird is too rare to tell.

Under the name, from 10 visits on, a line says when the bird typically comes:
the busiest hour of all visits and the hours next to it with at least half as
many, placed against today's sunrise and sunset (see summaries.md for the
location used).

## What is sent, and to whom

This is the one place LiferCam talks to the internet about birds. It asks only
when a species page is opened and something is missing or more than 90 days old.

- **Sent:** the species' scientific name (its common name too, to Wikipedia,
  when the scientific one finds no article), and the User-Agent
  `LiferCam/<version> (bird feeder camera program; species pages; lifercam@lifer-list.com)`.
  The address is the project's contact, the same for every box; Wikipedia asks
  programs to give one.
- **Seen by the other side:** that, and this box's internet address.
- **Never sent:** anything about your feeder, pictures, visits or settings. No
  cookie, account or key.
- **Who:** `en.wikipedia.org`, `api.inaturalist.org`, and for the photo files
  `inaturalist-open-data.s3.amazonaws.com` (or `static.inaturalist.org`), which
  is iNaturalist's store on Amazon's servers. No other host is asked, redirects
  included.

The browser asks none of them: photos are served from the box. Following a
credit link ("Read the article", "via iNaturalist") does open that site.

## Turning it off

**Settings, About the birds**, or `"speciesInfo": false` in `lifercam.json`
(on unless set to false). Off means no request leaves. Pages still show what is
packed inside and what was fetched before.

A replay run never asks, whatever the setting says. `-serve-only` goes by the
setting in the file.

## How it asks

- One request at a time, at least 1 second apart, and at least 3 seconds apart
  for Wikipedia (its limit for a program that gives a contact address is 200 a
  minute; LiferCam asks at most 20).
- 10 seconds at most for a request. Caps: 256 KB for a summary, 1 MB for an
  article's sections, 1 MB for a
  search, 4 MB for a species, 8 MB for observations, 2 MB for a photo.
- A failure is remembered for a day. There are no retries in a loop. A site
  that answers "too many requests" or "unavailable" is left alone for as long
  as it says, or 5 minutes.
- What was fetched is asked again after 90 days at the earliest, and only when
  the page is opened. Wikipedia is asked "only if changed" (ETag). A failed
  refresh keeps what was held.
- One exception: when the program learns a better way to look for photos, a
  species with fewer than three is asked about once more without waiting.
- The page never waits. It shows what it has and reloads every 20 seconds while
  a fetch is under way.

## What is taken

- **Wikipedia:** the page summary
  (`/api/rest_v1/page/summary/{title}`), only when it is a normal article whose
  text or title names the species. Markup is removed and the text is shown as
  plain text.
- **Wikipedia's sections:** the whole article as plain text from the Action
  API (`/w/api.php?action=query&prop=extracts&explaintext=1`, the
  [TextExtracts](https://www.mediawiki.org/wiki/Extension:TextExtracts)
  extension), once for each article taken, and again after 90 days at the
  earliest. Of Description, Voice, Distribution and habitat, Diet, Behaviour,
  Breeding and Migration, those the article has are kept, each cut to its first
  4 sentences (700 characters at most). A species fetched before sections were
  taken gets them the next time its page is opened.
- **iNaturalist:** the species whose scientific name is exactly this one, at
  species rank, a bird. A near name takes nothing, so a species that
  iNaturalist names differently has no photos. Of its photos, in iNaturalist's
  order, the first three under CC0, CC BY or CC BY-SA, in the medium size (500
  pixels on the long side). Non-commercial, no-derivatives and all-rights-
  reserved photos are never downloaded.
- **iNaturalist observations**, only when the species' own photos give fewer
  than three: one more request (`/v1/observations`) for the 20 most voted-for
  research-grade observations of the species (its subspecies included) that are
  not of captive birds, nor marked there as of a dead bird or of a nest,
  feather or other sign. The photo's own licence counts, not the observation's.
  At most one photo from an observation and from an observer, photos in the
  open-data store first. Flagged ones are passed over. If this request fails,
  the species' own photos are kept and the rest is asked for a day later.

Under each photo: the credit exactly as iNaturalist words it, the licence and a
link to the photo there. Under the text: Wikipedia, the licence, that it is cut short, and a link
to the article. The files are not changed; the page only scales them.

## Where it is kept, and clearing it

`<data>/about/<species id>/`: `about.json` (addresses, licence codes, credits,
dates, and a count of the photos passed over) and the `photo-<number>.jpg`
files. Delete a species' folder, or the whole `about` folder, to forget it; it
is fetched again the next time the page is opened with the setting on. A
failure is forgotten the same way.

## The packed table

`internal/about/traits.tsv`, made by `tools/avonet` from AVONET's supplementary
dataset 1 for the species of the names file (v2026: 10,839 of 11,172). The
download itself is not kept in the repo. To make it again, for a new names
file:

```sh
go run ./tools/avonet -avonet "AVONET Supplementary dataset 1.xlsx" \
    -names ~/lifercam/config/bird_names_v2026.json -out internal/about/traits.tsv
```

How a species is matched is written at the top of `tools/avonet/main.go`. The
figures are for a species as a whole: a bird that AVONET calls resident may
still come and go where you live, and the months chart is the better guide to
that.

## Notices

`internal/notices/texts/avonet-NOTICE.txt` and
`internal/notices/texts/species-info-NOTICE.txt`. All of them, with every other
part, are on the program's **Open-source notices** page; see
[licences.md](licences.md).
