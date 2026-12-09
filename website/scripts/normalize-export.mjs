import { rm } from 'node:fs/promises';

// Next 16 also exports its internal error route. Keep the existing public
// /404/ and /404.html pages, without adding /_not-found/ to routes or search.
await rm(new URL('../out/_not-found', import.meta.url), { recursive: true });
