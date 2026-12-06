# Protomaps basemap assets

Glyphs and sprites for the offline base map, vendored from
[protomaps/basemaps-assets](https://github.com/protomaps/basemaps-assets) so that a map
drawn from local archives does not reach for a CDN to render its own labels. Without
these the offline map renders roads and terrain correctly and no text at all, which is
the failure mode that looks like a styling bug rather than a missing file.

## What is here, and what is not

`sprites/v4/light` -- the flavour `offlineStyle.ts` builds against, at 1x and 2x.

`fonts/` -- three stacks, because that is what `@protomaps/basemaps` asks for: Noto Sans
Regular, Medium and Italic.

Only six of the 256 Unicode ranges per stack are kept: `0-255`, `256-511`, `512-767`,
`768-1023` (Latin and its diacritics), `7680-7935` (Latin Extended Additional) and
`8192-8447` (punctuation). The full set is ~6 MB per stack, or 18 MB for something an
alpine map will never draw. The style asks for `name:en`, so a label outside these ranges
is rare; when one does appear MapLibre simply leaves those characters blank rather than
failing the tile.

Re-fetch with `curl` from `raw.githubusercontent.com/protomaps/basemaps-assets/main/`
if the basemaps package moves to a new sprite version.
