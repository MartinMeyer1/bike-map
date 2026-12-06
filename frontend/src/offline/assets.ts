/*
 * Fonts and sprites of the offline style, from Protomaps, where it publishes
 * them for its styles: nothing of them is kept in this repository. They are
 * stored with an area, in a cache the service worker answers from (src/sw.ts
 * repeats both names).
 */
export const ASSETS = 'https://protomaps.github.io/basemaps-assets';
export const ASSETS_CACHE = 'basemaps-assets';

/** What @protomaps/basemaps asks for: its sprite, its three font stacks. */
const SPRITES = ['light.json', 'light.png', 'light@2x.json', 'light@2x.png'].map(
  (file) => `${ASSETS}/sprites/v4/${file}`,
);
const FONTS = ['Noto Sans Regular', 'Noto Sans Medium', 'Noto Sans Italic'];
/** Latin, its accents and punctuation: labels are asked for in English. */
const RANGES = ['0-255', '256-511', '512-767', '768-1023', '7680-7935', '8192-8447'];

export async function storeAssets(): Promise<void> {
  const fonts = FONTS.flatMap((font) =>
    RANGES.map((range) => `${ASSETS}/fonts/${encodeURIComponent(font)}/${range}.pbf`),
  );
  await (await caches.open(ASSETS_CACHE)).addAll([...SPRITES, ...fonts]);
}

export async function removeAssets(): Promise<void> {
  await caches.delete(ASSETS_CACHE);
}
