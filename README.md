# SimpleLibrary
#### Your personal librarian software!

#### Top-level idea:
- Do you have a physical book collection that's become large enough that it's hard to find what you're looking for?
- Have you been forced to cram books into available shelf spaces, and can no longer find a book, by a title or author sorting system?

**SimpleLibrary tries to address these frustrations, by empowering you to store your book metadata in software, and making it easy to find your books on your own shelves.**

We've tried to make SimpleLibrary accessible to non-developers. You're onboarded with a friendly web interface, with just a few setup steps.

#### Building your library hardware:

You can build your own WLED-controlled LED implementations, and install them in your bookshelves. We've outlined some resources and procedures to help you get started with maker-friendly electronics.

You can employ an inexpensive USB barcode reader to scan the ISBN13s from the covers of your books. This helps "teach" SimpleLibrary what books you own. SimpleLibrary then tries to look up a cover photo and related title, author, and dimensions for you. Then, SimpleLibrary suggests where to store the book.

#### Using SimpleLibrary in practice:

When you want to find or 'check out' a book from your library, you only need to start typing a search query into the web app, and SimpleLibrary will report where it should be located.

SimpleLibrary communicates with your [WLED]((https://github.com/Aircoookie/WLED/)) controller(s) and LEDs, and lights up the corresponding LEDs on your shelf or container.

#### Privacy, portability, and self-hosting:
- We prioritize your privacy. We don't send *any* telemetry to any third parties.
- We've also made it easy to export your database, so that you can either bulk-edit or bulk-import your data to another platform.
- SimpleLibrary is intended to be a self-hosted web app. This project repository comes with an `.env.example` template, Dockerfile, and `docker-compose.yaml` files.

Read more below to get started.

## Open-source projects we're built upon:
- Apache [CouchDB](https://github.com/apache/couchdb) database.
- Espressif ESP32 microcontrollers - as WLED controllers for LEDs.
- [Kivik](https://github.com/go-kivik/kivik) project, for our CouchDB interactions.
- [OpenLibrary](https://github.com/internetarchive/openlibrary) API, for book cover media lookup.
- [PouchDB](https://github.com/pouchdb/pouchdb)
- Raspberry Pi pre-built disk images, for burning a SimpleLibrary deployment to an SD card.
- [WebSocket](https://developer.mozilla.org/en-US/docs/Web/API/WebSockets_API) for messaging between a user's web browser and the SimpleLibrary server, and between SimpleLibrary and WLED.
- [WLED](https://github.com/Aircoookie/WLED/) project, as controller for addressable LEDs, eg. popular WS2812B "NeoPixels", etc.

## Feature backlog:
- Becoming an offline-first web app, with PouchDB automatically replicating and syncing to the CouchDB master database.
- Desktop ([Electron](https://github.com/electron/electron)) app.
- [Home Assistant](https://github.com/home-assistant) integration.
- [Apple HomeKit](https://developer.apple.com/documentation/homekit) integration.
- Sync with exisiting popular reading apps (i.e. [Goodreads](https://www.goodreads.com/api)) for importing and syncing personal library metadata.
- Use of a computer vision API, for recognizing and reading book spines on existing shelves, to accelerate the bulk import of library data.
- Webkit browser extension, to connect with popular online bookstores, and warn users if they already have a highly-similar book in their library. This is to help reduce accidental purchases of multiple copies, i.e. not knowing which books they already have in their physical library. Browser extension could also poll bookstore APIs (wherever possible) and provide near-realtime valuations of book resale values, and an aggregate of total physical library value, etc.