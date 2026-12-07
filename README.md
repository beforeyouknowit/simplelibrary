# SimpleLibrary

**A super-simple library management system — with addressable LED lighting that guides you to your books.**

SimpleLibrary is a free, open-source, self-hosted web application for helping you organize your physical book collection.

You can scan a book's ISBN-13 barcode with a USB scanner, and it pulls in the title, author(s), and cover image from OpenLibrary. You can easily track where every book is shelved, process check-ins and check-outs, and — if you have an addressable LED strips installed on your shelves — **watch the exact spot light up** when you need to find a book.

> Note: **SimpleLibrary is an early work-in-progress, as of December 2026.** It works, and I use it for my own library, but expect rough edges. I'm happy to accept bug reports, issues, and feature requests; but no pull requests for the time being.

## How it works

The day-to-day loop is deliberately small:

0. **Add a new book** by scanning or entering it's barcode, and confirm it's details.
1. **When a book comes back** → scan its barcode on the Check In page; SimpleLibrary suggests a home for it based on the spine's size.
2. **A book goes out** → scan it on Check Out; it lands in the **Inbox** until someone returns it.
3. **You need to find a book** → search for it (title, author, or ISBN) and press **Locate** — the LED range mapped to that book's container plays a bright highlight animation so you can see exactly where it sits.
4. **Anything that needs attention** (missing books, returns not yet shelved, books whose spot moved) collects in the **Inbox** — a single triage queue.

No databases to learn, no command line required: everything happens in a browser on your own network.

## What you get

- **Finds your gear for you** — automatic discovery of WLED controllers on your network, with a guided adoption wizard.
- **LED strip mapping** (via a WLED controller) — map pixel ranges to containers and shelves, with a guided wizard, live preview animations, and Identify buttons that light the physical strip so you can confirm you've mapped the right one.
- **ISBN-13 barcode scanning** — any HID-compliant USB scanner works out of the box (or type in the barcode if you don't have a scanner.)
- SimpleLibrary retrieves **OpenLibrary metadata + covers** — titles, authors, and cover images get fetched automatically and cached locally.
- **Grid-based shelf layouts** — you get to define your shelves as rows × columns; containers get labels like `A-1`, `D-8`, etc.
- **Locate** — a universal search tool with LED highlighting and a recently-located history.
- **Dashboard** — your at-a-glance stats and the barcode scanner.
- **Inbox** — the catch-all queue for returns, missing books, and relocated books.
- **One-click backups** — **you own all your library data!** Your entire library (books, shelves, LED mappings, settings, covers) archives to a `.zip` or `.tar.gz` file, and restores the same way.
- **CSV import/export** — separate files for your books and your configuration, if you only need to export one layer of your library.
- **Works on any screen** — fully responsive layouts for tablet and phone use, with a collapsible sidebar and dark/light themes.
- **Multi-browser sync** — every browser connected to your library updates in real time.
- **Home Assistant** — library stats and global LED controls on your smart-home dashboard.

## Screenshots

### Dashboard
![SimpleLibrary Dashboard page screenshot](docs/screenshots/sl-dashboard.png)

### LED Strip Configuration
![SimpleLibrary LED Strip Configuration screenshot](docs/screenshots/sl-led-strip-config.png)

### Books
![SimpleLibrary Books page screenshot](docs/screenshots/sl-books.png)

### Shelves & Containers
![SimpleLibrary Shelves screenshot](docs/screenshots/sl-shelves.png)

![SimpleLibrary Book Details screenshot](docs/screenshots/sl-book-details.png)

## What you'll need

**The basics (required):**

- **A computer that stays on** — an old laptop, a Raspberry Pi, a Mac mini, or any always-on machine on your home network. SimpleLibrary is lightweight, so usually nothing else about your hardware matters.
- **A web browser** — that's the whole interface. Pick up whichever device you have available.
- *(Optional but lovely)* **A USB barcode scanner** — any HID-compliant scanner that can scan 1D barcodes and can output ISBN-13 should work. If you don't have one, ISBNs can be typed instead.

**For the shelf lighting (optional — the fun part):**

- **A WLED-capable controller**, commonly available on web retailers — either an ESP32 board you flash with [mainline WLED](https://github.com/Aircoookie/WLED), or any of the ready-made vendor boxes that ship with a WLED build (Gledopto, etc.). Both work as-is; see the [WLED getting-started guide](https://kno.wled.ge/basics/getting-started/) for the physical setup.
- **An addressable LED strip** (anything that [WLED supports](https://kno.wled.ge/basics/compatible-led-strips/), like WS2812, SK6812, or similar) installed on your shelves, plus a power supply with a little headroom — the setup wizard helps you work out the pixel count and a recommended supply.

A fuller hardware buying/sizing guide is on the way; for now the setup wizard and the WLED documentation above carry first-timers through.

## Getting it running

SimpleLibrary has two equally-supported paths — pick whichever feels right:

### Option A — the standalone binary (simplest)

One single file per platform, with the entire web interface built in — no Docker, no dependencies:

| Your machine                | Release asset                        |
|-----------------------------|--------------------------------------|
| Mac, Apple silicon (M1+)    | `simplelibrary_<ver>_darwin_arm64`   |
| Mac, Intel                  | `simplelibrary_<ver>_darwin_amd64`   |
| Linux, Raspberry Pi / ARM   | `simplelibrary_<ver>_linux_arm64`    |
| Linux, x86_64               | `simplelibrary_<ver>_linux_amd64`    |

(Replace `<ver>` with the release tag, e.g. `1.0.2`.)

1. Download the file for your platform from the [Releases](https://github.com/beforeyouknowit/simplelibrary/releases) page.
2. Give it execute permission, and put a small settings file (`.env`) next to it:

   ```bash
   chmod +x simplelibrary
   cat > .env <<EOF
   APP_ENV=production
   SQLITE_PATH=./data/library.db
   COVER_CACHE_PATH=./data/covers
   EOF
   ```

3. Run it: `./simplelibrary` — then open `http://localhost:8080` in a browser (or `http://<that-machine>:8080` from any device on your network).

To have it start automatically when the computer boots, wrap that one command in your platform's usual service tool (a `systemd` unit on Linux, a `launchd` plist on macOS, or an `@reboot` cron line).

### Option B — Docker

```bash
git clone https://github.com/beforeyouknowit/simplelibrary
cd simple-library
docker compose -f docker-compose.prod.yaml up -d
```

That single command is the complete deployment: the app (on `:8080`) plus a reverse proxy (on `:80`). Open `http://<that-machine>` in a browser.

### Security Warning

An important note on security: this version of SimpleLibrary is **not intended to run on the public internet** - there's no user management, and HTTPS via LetsEncrypt is under development. It's only intended to be deployed inside your network, **behind your firewall** only. We aren't responsible for any security issues that you might encounter by using SimpleLibrary.

## Your first run

The first thing you'll see is a short **setup wizard**:

1. **Name your library** and pick your time zone.
2. **Choose where your data lives** — SQLite (a single file; the right answer for most home libraries) or CouchDB, if you want a document database with sync capability.
3. **Connect your WLED controller** — SimpleLibrary scans your network for controllers; pick yours and press **Identify** to light the strip and confirm it's the right box. (You can skip this and do it later in Settings.)
4. **Done** — you're in.

From there, the usual first steps: create your first **shelf** (rows × columns of containers), **map your LED strip** to its containers with the wizard (drag a range, press Identify, save), and **add your first book** — scan it, and it lands in the Inbox ready to be checked in.

## Where to get help

- **If you've found something that's broken, please open an [issue](https://github.com/beforeyouknowit/simplelibrary/issues)** — and please include what you were doing and, for LED problems, which controller and WLED version you're running.
- **Want to customize SimpleLibrary itself?** The developer documentation (architecture, project layout, testing playbook, deployment internals, etc) lives in [`docs/README-extended.md`](docs/README-extended.md), and the testing workflow in [test-guide.md](test-guide.md).
- **A step-by-step hardware & setup self-help guide** is on the way — until then, the wizard above plus the [WLED documentation](https://kno.wled.ge/) carry first-timers through.

## License

Software: [CC BY-NC-SA 4.0](LICENSE)

![Creative Commons BY-NC-SA logo](https://github.com/creativecommons/cc-assets/blob/main/license_badges/small/by_nc_sa.svg)

## Software Libraries Used & Thanks To

SimpleLibrary was built by implementing or interfacing with:

- [Ansible](https://github.com/ansible/ansible)
- [Caddy](https://github.com/caddyserver/caddy)
- [CouchDB](https://github.com/apache/couchdb)
- [Docker Compose](https://github.com/docker/compose)
- [Go](https://github.com/golang/go)
- [mDNS](https://github.com/hashicorp/mdns)
- [Playwright](https://github.com/microsoft/playwright)
- [SQLite](https://pkg.go.dev/modernc.org/sqlite)
- [uuid](https://github.com/google/uuid)
- [Vite / Svelte](https://github.com/sveltejs/vite-plugin-svelte)
- [WLED](https://github.com/wled/WLED)
