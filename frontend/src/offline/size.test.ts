import { describe, expect, it } from 'vitest';
import { estimate } from './size';

describe('estimate', () => {
  // Guarantees the picker refuses exactly what the server refuses: tile
  // counts equal the backend's (pmtiles tileRange) for the same bbox.
  it('counts the tiles the server counts', () => {
    const valais = estimate('6.9,45.9,7.6,46.3');
    expect(valais.osmTiles).toBe(4585);
    expect(valais.demTiles).toBe(105);
    expect(valais.tooLarge).toBe(false);
  });

  // Guarantees a too large view is refused before asking the server.
  it('refuses an area past the server limits', () => {
    expect(estimate('5,45,11,48').tooLarge).toBe(true);
  });
});
