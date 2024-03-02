# SimpleLibrary
#### Your personal librarian software!

#### Top-level idea:
- Do you have a physical book collection that's become large enough that it's hard to find what you're looking for?
- Have you been forced to cram books into available shelf spaces, and can no longer find a book, by a title or author sorting system?

**SimpleLibrary tries to address these frustrations, by empowering you to store your book metadata in software, and making it easy to find your books on your own shelves.**

We've tried to make SimpleLibrary accessible to non-developers. You're welcomed to the web app with onboarding wizard, which guides you through the setup steps.

#### Building your library hardware:

We're assuming that you already have a book collection, placed on bookshelves in your home. To take full advantage of SimpleLibrary, including the LED indication features, you'll need to add some LED strips, wiring, a suitable power supply, and an inexpensive microcontroller (ESP32) to your bookshelves.

Building and installing your own LED system might sound daunting, but we've tried to lower the barrier to entry for you. There are a lot of "maker-friendly" resources on the Web to help you. We've outlined various resources and procedures to help you get started.

You can also employ an inexpensive USB barcode reader to **scan the ISBN13 barcodes from the covers of your books.** This helps you to *scan in* and "teach" SimpleLibrary about the books that you own.

**SimpleLibrary then automatically tries to look up important information about your book.** This includes a cover photo, title, author(s), publisher, print edition, and physical dimensions.

When you first add books to SimpleLibrary, **not all data might be available automatically.** In this case, there's an Inbox feature that holds onto newly scanned books, and lets you the information before committing them into your library database. Once you've saved the books from your Inbox into your database, SimpleLibrary suggests where to store the book on your bookshelves.

#### Using SimpleLibrary in practice:

When you want to locate a book, you only need to 

When you want to find or 'check out' a book from your library, you only need to start typing a search query into the web app, and SimpleLibrary will report where it should be located.

When you want to 'check in' a book to your library, you can use a USB barcode scanner, or click/tap on the *Return Book* button and enter the barcode number manually.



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
- [WebSocket](https://developer.mozilla.org/en-US/docs/Web/API/WebSockets_API) for messaging between a user's web browser and the SimpleLibrary server, and between SimpleLibrary and WLED.
- [WLED](https://github.com/Aircoookie/WLED/) project, as controller for addressable LEDs, eg. popular WS2812B "NeoPixels", etc.

## Feature backlog:
- Becoming an offline-first web app, with PouchDB automatically replicating and syncing to the CouchDB master database.
- Desktop ([Electron](https://github.com/electron/electron)) app.
- [Home Assistant](https://github.com/home-assistant) and [Apple HomeKit](https://developer.apple.com/documentation/homekit) integrations.
- Raspberry Pi pre-built disk images, for burning a SimpleLibrary deployment to an SD card.
- Sync with exisiting popular reading apps (i.e. [Goodreads](https://www.goodreads.com/api)) for importing and syncing personal library metadata.
- Use of a computer vision API, for recognizing and reading book spines on existing shelves, to accelerate the bulk import of library data.
- Webkit browser extension, to connect with popular online bookstores, and warn users if they already have a highly-similar book in their library.
- Webkit browser extension could poll bookstore APIs (wherever possible) and provide near-realtime valuations of book resale values.

## Getting started:
