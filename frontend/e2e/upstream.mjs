import { readFileSync } from 'node:fs';
import { createServer } from 'node:http';

/*
 * Plays the hosts of the planet archives (Protomaps, Mapterhorn) for the
 * backend's extracts: byte ranges with an ETag. The archives are small
 * real extracts around 7.30,46.10 (Valais): base map z13-15, terrain z12.
 */
const archives = {
  '/osm.pmtiles': '../backend/pmtiles/testdata/protomaps-z13-15.pmtiles',
  '/dem.pmtiles': 'e2e/fixtures/dem.pmtiles',
};

createServer((req, res) => {
  const file = archives[req.url];
  if (!file) {
    res.writeHead(404).end();
    return;
  }
  const data = readFileSync(file);
  const range = /^bytes=(\d+)-(\d+)$/.exec(req.headers.range ?? '');
  if (!range) {
    res.writeHead(200, { ETag: '"fixture"' }).end(data);
    return;
  }
  const start = Number(range[1]);
  const end = Math.min(Number(range[2]), data.length - 1);
  res
    .writeHead(206, { ETag: '"fixture"', 'Content-Range': `bytes ${start}-${end}/${data.length}` })
    .end(data.subarray(start, end + 1));
}).listen(18091, '127.0.0.1');
