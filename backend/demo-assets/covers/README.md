# Demo book covers (drop-in)

The demo-data seed tries to give its two books real covers
in this order:

1. **This folder** — drop a file named `<isbn13>.jpg`, `<isbn13>.jpeg`, or
   `<isbn13>.png` here. The next [Add demo data] installs it into the cover
   cache as a user upload, and the spine colour is derived from it.
2. The cover cache (a cover already uploaded/cached for that ISBN).
3. A live OpenLibrary fetch (`?default=false`, so "no cover" is a clean 404).
4. A neutral gray spine (no cover) — the books always appear.

The cover cache must be enabled (`COVER_CACHE_ENABLED=true`) for steps
1–3 to apply; with it disabled the books simply get the neutral spine.

## The two demo ISBNs

OpenLibrary has **no covers** for either (both return the blank
placeholder), so this folder is the practical way to give them artwork:

| File name                      | Book                                                            |
|--------------------------------|-----------------------------------------------------------------|
| `9781538152546.jpg`            | Records and Information Management — William Saffady (2021)     |
| `9781538127209.jpg`            | Practical Guide to Dewey Decimal Classification — Karen Snow    |

Notes:

- The file is decoded and re-encoded as JPEG into the cover cache's
  `user-uploads/` directory (the same path as your manual cover uploads), so
  PNG input is fine.
- If you already uploaded a cover for one of these ISBNs through the UI,
  the drop-in is **not** installed over it (your upload wins).
- Paths are resolved relative to the app working directory (`backend/`
  locally, `/app` in Docker).
