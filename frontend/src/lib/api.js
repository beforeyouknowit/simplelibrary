// API client for SimpleLibrary REST endpoints

const BASE_URL = '/api';

export async function getStats() {
  const res = await fetch(`${BASE_URL}/stats`);
  return res.json();
}

export async function listBooks() {
  const res = await fetch(`${BASE_URL}/books`);
  return res.json();
}

// Universal book search: every whitespace token in `query` must match at
// least one of title, authors, publisher, release year, ISBN, container
// label, or shelf letter/description (the server applies the exact rules).
// `limit` is an optional response cap (the server defaults + hard-caps it).
export async function searchBooks(query, { limit } = {}) {
  // encodeURIComponent (not URLSearchParams): a literal "+" in the query
  // survives the round-trip (%2B) instead of being decoded as a space.
  const params = `q=${encodeURIComponent(query)}`;
  const suffix = limit ? `&limit=${limit}` : '';
  const res = await fetch(`${BASE_URL}/books/search?${params}${suffix}`);
  return res.json();
}

// Create a book directly in the library (the add-book modal's save target).
export async function createBook(book, signal) {
  const res = await fetch(`${BASE_URL}/books`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(book),
    signal,
  });
  const json = await res.json().catch(() => null);
  return { ...json, status: res.status };
}

// Books awaiting the user's attention: no container location, or missing.
// (The Inbox page — a Books-style table — lists these.)
export async function listInboxAwaiting() {
  const res = await fetch(`${BASE_URL}/inbox/awaiting`);
  return res.json();
}

// Resolve a missing book from the Inbox: "return" (it's back; keeps its
// location) or "decide-later" (clears the location; Store This Book applies).
export async function resolveMissing(bookUUID, resolution) {
  const res = await fetch(`${BASE_URL}/books/resolve-missing`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ book_uuid: bookUUID, resolution }),
  });
  const json = await res.json().catch(() => null);
  return { ...json, status: res.status };
}

export async function searchOpenLibrary(isbn) {
  const res = await fetch(`${BASE_URL}/books/ol-search?isbn=${encodeURIComponent(isbn)}`);
  return res.json();
}

export async function listShelves() {
  const res = await fetch(`${BASE_URL}/shelves`);
  return res.json();
}

export async function deleteShelf(shelfUUID) {
  const res = await fetch(`${BASE_URL}/shelves/${shelfUUID}`, {
    method: 'DELETE',
  });
  const json = await res.json().catch(() => null);
  // `data.inbox_books` = the residents the server re-homed to the Inbox.
  return { ...(json || { success: false, error: `HTTP ${res.status}` }), status: res.status };
}

// Save the aggregate canvas layout ("Save Layout"): bulk-persists
// shelf canvas positions (mm; (0,0) clears a shelf's saved position back to
// the computed reflow). `status` is always included so callers can react to
// the partial-failure 500 specifically.
export async function saveShelfLayout(positions) {
  const res = await fetch(`${BASE_URL}/shelves/save-layout`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ positions }),
  });
  if (!res.ok) {
    const ct = res.headers.get('content-type') || '';
    if (ct.includes('application/json')) {
      const json = await res.json().catch(() => null);
      return { ...json, status: res.status };
    }
    const text = await res.text();
    console.error('saveShelfLayout error:', res.status, text);
    return { success: false, error: `HTTP ${res.status}: ${text}`, status: res.status };
  }
  const json = await res.json().catch(() => null);
  return { ...json, status: res.status };
}

export async function listContainers() {
  const res = await fetch(`${BASE_URL}/containers`);
  return res.json();
}

export async function listLEDControllers() {
  const res = await fetch(`${BASE_URL}/led-controllers`);
  return res.json();
}

// WLED controllers the scan has verified that the user has NOT adopted yet
// (the settings panel's "available" list; in-memory on the server).
export async function listDiscoveredWLEDs() {
  const res = await fetch(`${BASE_URL}/led-controllers/discovered`);
  return res.json();
}

// The adopt-configuration modal's "poll the controller" call: identity +
// declared LED outputs. Address-based, so it works on un-adopted boxes.
// controllerUUID is passed for adopted boxes: the backend then compares
// this fresh read against the saved configuration and returns `changes`
// (a strip swapped on the device) for the modal's warning panel.
// Includes the HTTP status (400 = not a WLED / bad URL, 502 = unreachable).
export async function inspectWLEDController(lanUrl, controllerUuid = '') {
  const uuid = controllerUuid ? `&controller_uuid=${encodeURIComponent(controllerUuid)}` : '';
  const res = await fetch(`${BASE_URL}/led-controllers/inspect?lan_url=${encodeURIComponent(lanUrl)}${uuid}`);
  const json = await res.json().catch(() => null);
  return { ...json, status: res.status };
}

// Explicitly adopt a controller (create row + dial + optional output
// confirmation in one round-trip). Includes status (409 = duplicate, 400 =
// not a WLED).
export async function adoptWLEDController(data) {
  const res = await fetch(`${BASE_URL}/led-controllers/adopt`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(data),
  });
  const json = await res.json().catch(() => null);
  return { ...json, status: res.status };
}

// Abandon a controller: its mappings + row are deleted and the box is
// remembered as declined. Includes status (404 = unknown, 400 = bad request).
export async function abandonWLEDController(controllerUUID) {
  const res = await fetch(`${BASE_URL}/led-controllers/abandon`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ controller_uuid: controllerUUID }),
  });
  const json = await res.json().catch(() => null);
  return { ...json, status: res.status };
}

// The user-initiated identify animation: a single-hue pulse on a temporary
// segment (whole device, one declared output, or a pixel range within it).
// output -1 (or omitted) = the whole device; >= 0 = one declared output.
// c1 carries the identify hue; duration_secs 0 = hold (persists until the
// stop endpoint). Returns immediately with the run mode the UI displays.
export async function identifyWLEDController(data) {
  const res = await fetch(`${BASE_URL}/led-controllers/identify`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(data),
  });
  const json = await res.json().catch(() => null);
  return { ...json, status: res.status };
}

// Re-read the device's /json/effects and re-persist it on the controller
// row (firmware updates silently change the table, and effect selection
// resolves BY NAME against the stored copy). One small GET per wizard open.
export async function refreshLEDEffectTable(data) {
  const res = await fetch(`${BASE_URL}/led-controllers/effect-table/refresh`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(data),
  });
  const json = await res.json().catch(() => null);
  return { ...json, status: res.status };
}

// Stop the in-flight identify run for a controller (the identify button's
// re-press toggle; the wizard's unmount path). The run's stop sequence —
// fade, neutral takeover, temp-segment removal — completes server-side after
// the 200 returns. Includes status.
export async function stopIdentifyLEDController(data) {
  const res = await fetch(`${BASE_URL}/led-controllers/identify/stop`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(data),
  });
  const json = await res.json().catch(() => null);
  return { ...json, status: res.status };
}

// Save the user-confirmed output ranges for an adopted controller (the
// "configured" flag + the pixel-range constraints the mapping wizard uses).
// The guided "LED outputs" wizard's apply step: write the wizard's fields
// (type / start / length / mA-per-LED) to one of the controller's outputs
// via a full cfg round-trip on the device. URL-based on purpose — the adopt
// flow uses it before the controller's row is persisted. Returns the fresh
// output report (the device re-inits on a cfg save).
export async function applyLEDOutput(data) {
  const res = await fetch(`${BASE_URL}/led-controllers/apply-output`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(data),
  });
  const json = await res.json().catch(() => null);
  return { ...json, status: res.status };
}

export async function configureWLEDController(data) {
  const res = await fetch(`${BASE_URL}/led-controllers/configure`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(data),
  });
  const json = await res.json().catch(() => null);
  return { ...json, status: res.status };
}

export async function getLEDMappingsByContainer(containerUUID) {
  const res = await fetch(`${BASE_URL}/led-mappings/container?container_uuid=${encodeURIComponent(containerUUID)}`);
  return res.json();
}

// Every LED mapping in the library, one fetch — the Shelves page's all-shelves
// canvas renders a summary strip per container from this (vs one request per
// container).
export async function listLEDMappings() {
  const res = await fetch(`${BASE_URL}/led-mappings/all`);
  return res.json();
}

// The controller's declared LED outputs, live from the device. The server
// falls back to the saved confirmed-outputs snapshot (source = "snapshot")
// when the box is unreachable, and 502s when it is unreachable AND has no
// snapshot. Includes the HTTP status (the settings panel's error line
// builds from it).
export async function getLEDControllerOutputs(controllerUUID) {
  const res = await fetch(`${BASE_URL}/led-controllers/outputs?controller_uuid=${encodeURIComponent(controllerUUID)}`);
  const json = await res.json().catch(() => null);
  return { ...json, status: res.status };
}

// The same endpoint's URL form (the setup wizard's pre-adopt path): the box
// has no database row yet, so the read is live-only and 400s/502s when the
// address is not a reachable WLED controller.
export async function getLEDControllerOutputsByURL(lanUrl) {
  const res = await fetch(`${BASE_URL}/led-controllers/outputs?url=${encodeURIComponent(lanUrl)}`);
  return res.json();
}

// Persist the user-confirmed physical-emitter:virtual-pixel ratio for one of
// a controller's confirmed outputs (the LED wizard's Strip Ratio step). The
// ratio lives on the confirmed-output binding — 0 clears it (the step asks
// again next time). 409s when the controller's outputs are unconfigured.
export async function saveOutputRatio(controllerUUID, outputIndex, ratio) {
  const res = await fetch(`${BASE_URL}/led-controllers/output-ratio`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ controller_uuid: controllerUUID, output_index: outputIndex, ratio }),
  });
  const json = await res.json().catch(() => null);
  return { ...json, status: res.status };
}

export async function stopAllAnimations(controllerUUID) {
  const res = await fetch(`${BASE_URL}/wled/stop-animations`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ controller_uuid: controllerUUID }),
  });
  return res.json();
}

export async function locateContainer(containerUUID, colorHex, durationSecs) {
  const res = await fetch(`${BASE_URL}/wled/locate-container`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ container_uuid: containerUUID, color_hex: colorHex, duration_secs: durationSecs }),
  });
  return res.json();
}

export async function scanNetworkDevices() {
  // Trigger a network scan for WLED controllers
  const res = await fetch(`${BASE_URL}/wled/scan`, {
    method: 'POST',
  });
  return res.json();
}

export async function getWLEDStatus() {
  const res = await fetch(`${BASE_URL}/wled/status`);
  return res.json();
}

export async function getWLEDLocateState() {
  // Locate/highlight animations currently in flight (server-authoritative).
  // Canvases fetch this on mount so a locate begun while their canvas was
  // unmounted still lights up when they appear.
  const res = await fetch(`${BASE_URL}/wled/locate-state`);
  return res.json();
}

export async function startHeldHighlights(containerUUIDs, kind) {
  // Light the given containers' LED strips with a held 5 Hz pulse.
  // `kind` selects the persisted pulse colour: "suggestion" →
  // colour_suggested_return (fit-suggestion candidates), "return" (or
  // omitted) → color_return (the pre-split default). The server replaces any
  // previously-held set and returns { lit } — the subset that actually has a
  // strip on a registered controller.
  const body = { container_uuids: containerUUIDs };
  if (kind) body.kind = kind;
  const res = await fetch(`${BASE_URL}/wled/highlight-held`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  });
  return res.json();
}

export async function releaseHeldHighlights(containerUUIDs) {
  // Switch held highlights off. Omit the list (or pass an empty one) to
  // release ALL held highlights (the modal closed / the placement resolved).
  const res = await fetch(`${BASE_URL}/wled/highlight-held/release`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(containerUUIDs ? { container_uuids: containerUUIDs } : {}),
  });
  return res.json();
}

export async function updateContainerDimensions(data) {
  const res = await fetch(`${BASE_URL}/containers/dimensions`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(data),
  });
  // Handle non-JSON responses gracefully. `status` is always included so
  // callers can react to the 409 shrink-overflow block specifically.
  if (!res.ok) {
    const ct = res.headers.get('content-type') || '';
    if (ct.includes('application/json')) {
      const json = await res.json().catch(() => null);
      return { ...json, status: res.status };
    }
    const text = await res.text();
    console.error('updateContainerDimensions error:', res.status, text);
    return { success: false, error: `HTTP ${res.status}: ${text}`, status: res.status };
  }
  const json = await res.json().catch(() => null);
  return { ...json, status: res.status };
}

// Configure a container's lifecycle fields: the grid span
// (span_rows/span_cols), a free display label, and the ignored on/off switch.
// Partial by design: omit a field to leave it unchanged (the backend treats a
// nil pointer as "absent"); a label of "" deliberately clears it. The backend
// reports a busy label WITHOUT writing (label_busy in the data) and an
// ignore-with-residents with the flagged books; the HTTP status is included so
// callers can react to 409/500.
export async function configureContainer(data) {
  const res = await fetch(`${BASE_URL}/containers/config`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(data),
  });
  const json = await res.json().catch(() => null);
  return { ...json, status: res.status };
}

export async function saveLEDMapping(data) {
  const res = await fetch(`${BASE_URL}/led-mappings/save`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(data),
  });
  return res.json();
}

export async function updateLEDMapping(data) {
  const res = await fetch(`${BASE_URL}/led-mappings/update`, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(data),
  });
  return res.json();
}

export async function deleteLEDMapping(mappingUUID) {
  const res = await fetch(`${BASE_URL}/led-mappings/${mappingUUID}`, {
    method: 'DELETE',
  });
  return res.json();
}

export async function getConfig() {
  const res = await fetch(`${BASE_URL}/config`);
  return res.json();
}

export async function saveConfig(config) {
  const res = await fetch(`${BASE_URL}/config`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(config),
  });
  return res.json();
}

export async function scanISBN(isbn13) {
  const res = await fetch(`${BASE_URL}/books/scan`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ isbn13 }),
  });
  return res.json();
}

export async function checkOutBook(bookUUID) {
  const res = await fetch(`${BASE_URL}/books/checkout`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ book_uuid: bookUUID }),
  });
  return res.json();
}

export async function checkInBook(bookUUID, location, fitOverride = false, clearLocation = false) {
  const body = { book_uuid: bookUUID, location };
  if (fitOverride) {
    body.fit_override = true;
  }
  if (clearLocation) {
    // Check in but drop the location pointer (the fit-blocked fallback: the
    // book is present, its home no longer holds it, the Inbox takes over).
    body.clear_location = true;
  }
  const res = await fetch(`${BASE_URL}/books/checkin`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  });
  const json = await res.json().catch(() => null);
  // Include the HTTP status so callers can react to the 409 fit-block specifically.
  return { ...json, status: res.status };
}

export async function suggestLocation(spineLength, spineWidth, spineDepth, { bookUUID, lastLocation } = {}) {
  const body = { spine_length: spineLength, spine_width: spineWidth, spine_depth: spineDepth };
  if (bookUUID) body.book_uuid = bookUUID;
  if (lastLocation) body.last_location = lastLocation;
  const res = await fetch(`${BASE_URL}/books/suggest-location`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  });
  return res.json();
}

// Toggle a book's missing flag (lightweight; drives the spine status indicator).
export async function toggleBookMissing(bookUUID, isMissing) {
  const res = await fetch(`${BASE_URL}/books/missing`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ book_uuid: bookUUID, is_missing: isMissing }),
  });
  const json = await res.json().catch(() => null);
  return { ...json, status: res.status };
}

// Clear a container's canvas-adjusted dimensions, returning it to its physical
// size. The backend blocks a reset that would shrink the container below the
// space its residents need (409 with the overflow set); re-send with
// force + resolution ("override" | "inbox") after the user chooses.
export async function updateContainerResetAdjusted(containerUUID, { force = false, resolution = '' } = {}) {
  const res = await fetch(`${BASE_URL}/containers/reset-adjusted`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ container_uuid: containerUUID, force, resolution }),
  });
  const json = await res.json().catch(() => null);
  return { ...json, status: res.status };
}

export async function mapLEDs(data) {
  const res = await fetch(`${BASE_URL}/led-mappings`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(data),
  });
  return res.json();
}

export async function getSettings() {
  const res = await fetch(`${BASE_URL}/settings`);
  return res.json();
}

export async function updateLibrarySettings(data, signal) {
  const res = await fetch(`${BASE_URL}/settings/library`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(data),
    signal,
  });
  return res.json();
}

export async function updateWLEDSettings(data, signal) {
  const res = await fetch(`${BASE_URL}/settings/wled`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(data),
    signal,
  });
  return res.json();
}

export async function updateMDNSSettings(data, signal) {
  const res = await fetch(`${BASE_URL}/settings/mdns`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(data),
    signal,
  });
  return res.json();
}

export async function rerunSetup() {
  const res = await fetch(`${BASE_URL}/setup`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ complete: false }),
  });
  return res.json();
}

export async function destroyAndReset() {
  const res = await fetch(`${BASE_URL}/settings/destroy`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
  });
  return res.json();
}

// The staged flavour: starts the asynchronous per-database destroy (202) and
// returns the started flag; progress is read via destroyStatus.
export async function destroyAndResetStaged() {
  const res = await fetch(`${BASE_URL}/settings/destroy`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ staged: true }),
  });
  return res.json();
}

export async function destroyStatus() {
  const res = await fetch(`${BASE_URL}/settings/destroy/status`);
  return res.json();
}

export async function cacheCover(isbn13) {
  const res = await fetch(`${BASE_URL}/covers/cache`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ isbn13 }),
  });
  return res.json();
}

export async function getCoverStats() {
  const res = await fetch(`${BASE_URL}/covers/stats`);
  return res.json();
}

export async function clearOLCache() {
  const res = await fetch(`${BASE_URL}/covers/clear-ol`, {
    method: 'POST',
  });
  return res.json();
}

export async function clearUserUploads() {
  const res = await fetch(`${BASE_URL}/covers/clear-user`, {
    method: 'POST',
  });
  return res.json();
}

// --- Import/Export ---

export async function exportBooks() {
  // Returns a Blob for CSV download
  const res = await fetch(`${BASE_URL}/export/books`);
  if (!res.ok) {
    throw new Error(`Export failed: ${res.statusText}`);
  }
  return res.blob();
}

export async function exportConfig() {
  // Returns a Blob for CSV download
  const res = await fetch(`${BASE_URL}/export/config`);
  if (!res.ok) {
    throw new Error(`Export failed: ${res.statusText}`);
  }
  return res.blob();
}

export function backupDownloadUrl(format = 'zip') {
  // The universal backup archive streams large (multi-GB image caches), so the
  // browser downloads it natively via an <a download> — no in-memory blob.
  return `${BASE_URL}/backup/export?format=${encodeURIComponent(format)}`;
}

export async function importBooks(file) {
  // Accepts a File object and posts it as CSV
  const reader = new FileReader();
  return new Promise((resolve, reject) => {
    reader.onload = async () => {
      try {
        // We need to send the CSV text as the body
        const res = await fetch(`${BASE_URL}/import/books`, {
          method: 'POST',
          headers: { 'Content-Type': 'text/csv' },
          body: reader.result,
        });
        const data = await res.json();
        resolve(data);
      } catch (err) {
        reject(err);
      }
    };
    reader.onerror = () => reject(reader.error);
    reader.readAsText(file);
  });
}

export async function importConfig(file) {
  // Accepts a File object and posts it as CSV
  const reader = new FileReader();
  return new Promise((resolve, reject) => {
    reader.onload = async () => {
      try {
        const res = await fetch(`${BASE_URL}/import/config`, {
          method: 'POST',
          headers: { 'Content-Type': 'text/csv' },
          body: reader.result,
        });
        const data = await res.json();
        resolve(data);
      } catch (err) {
        reject(err);
      }
    };
    reader.onerror = () => reject(reader.error);
    reader.readAsText(file);
  });
}

export function backupUploadUrl() {
  // The resumable-upload (tus) endpoint for universal backup archives. Chunks
  // land in the server's staging directory; the restore endpoint below then
  // consumes the completed upload by its id.
  return `${BASE_URL}/backup/upload/`;
}

// prepareBackupRestore verifies and unpacks a completed backup upload and
// returns the reconciliation data (session_id + plan + the consolidated
// books-and-covers table + predicted orphaned shelf photos). Nothing is
// written to the library yet — the unpacked archive is held in a
// server-side session until the commit.
export async function prepareBackupRestore({ sha256, uploadId } = {}) {
  const res = await fetch(`${BASE_URL}/backup/restore`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      sha256: sha256 ?? '',
      upload_id: uploadId,
    }),
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok || !data.success) {
    throw new Error(data.error || `Restore prepare failed (HTTP ${res.status})`);
  }
  return data.data;
}

// commitBackupRestore applies the user's reconciliation decisions to a
// prepared restore session and merges the backup into the library: the
// ignored shelves are skipped (the decision cascades to their containers),
// the ignored books are not imported, and the ignored stray image files are
// never copied. It returns the post-flight summary (counts + the final
// orphan review lists). The session is consumed by the commit.
export async function commitBackupRestore({
  sessionId,
  ignoredShelfUuids = [],
  ignoredBookUuids = [],
  ignoredImagePaths = [],
} = {}) {
  const res = await fetch(`${BASE_URL}/backup/restore/commit`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      session_id: sessionId,
      ignored_shelf_uuids: ignoredShelfUuids,
      ignored_book_uuids: ignoredBookUuids,
      ignored_image_paths: ignoredImagePaths,
    }),
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok || !data.success) {
    throw new Error(data.error || `Restore commit failed (HTTP ${res.status})`);
  }
  return data.data;
}

// --- Cover management ---

export async function deleteCover(isbn13) {
  const res = await fetch(`${BASE_URL}/covers/delete`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ isbn13 }),
  });
  return res.json();
}

export async function uploadCover(isbn13, file) {
  const formData = new FormData();
  formData.append('isbn13', isbn13);
  formData.append('cover', file);

  const res = await fetch(`${BASE_URL}/covers/upload`, {
    method: 'POST',
    body: formData,
  });
  return res.json();
}

// --- Library book management ---

export async function updateBook(book, forceFitOverride = false) {
  const payload = { ...book };
  if (forceFitOverride) {
    payload.force_fit_override = true;
  }
  const res = await fetch(`${BASE_URL}/books/update`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  });
  const json = await res.json().catch(() => null);
  // Include the HTTP status so callers can react to the 409 fit-block specifically.
  return { ...json, status: res.status };
}

export async function deleteBook(bookUUID) {
  const res = await fetch(`${BASE_URL}/books/delete`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ book_uuid: bookUUID }),
  });
  return res.json();
}

// Batch-move books to a destination container — the ignore decision modal's
// [Move them…] path. Mirrors the per-book location save (fit check + the
// override flag), so the two paths can never diverge; the response separates
// moved / fit failures / missing skips, and the status is included so callers
// can react to a 409 (an ignored destination).
export async function moveBooks(destinationContainer, bookUUIDs) {
  const res = await fetch(`${BASE_URL}/books/move`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ destination_container: destinationContainer, book_uuids: bookUUIDs }),
  });
  const json = await res.json().catch(() => null);
  return { ...json, status: res.status };
}

// Batch-unshelve books — the ignore decision modal's [Defer to Inbox] path:
// the books stay checked in, lose their location, and surface in the Inbox as
// needing placement. The status is included so callers can surface failures.
export async function unshelveBooks(bookUUIDs) {
  const res = await fetch(`${BASE_URL}/books/unshelve`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ book_uuids: bookUUIDs }),
  });
  const json = await res.json().catch(() => null);
  return { ...json, status: res.status };
}

// --- Demo data ---

// Seeds the fixed demo dataset (idempotent — status "already" when every
// demo object is present) or removes whatever of it still exists.
export async function addDemoData() {
  const res = await fetch(`${BASE_URL}/demo-data/add`, { method: 'POST' });
  return res.json();
}

export async function removeDemoData() {
  const res = await fetch(`${BASE_URL}/demo-data/remove`, { method: 'POST' });
  return res.json();
}

// --- Shelf & Canvas Management ---

export async function suggestShelfLetter() {
  const res = await fetch(`${BASE_URL}/shelves/suggest-letter`);
  return res.json();
}

export async function createShelfGrid(data) {
  const res = await fetch(`${BASE_URL}/shelves/grid`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(data),
  });

  // Handle non-JSON responses gracefully
  if (!res.ok) {
    const ct = res.headers.get('content-type') || '';
    if (ct.includes('application/json')) {
      return res.json();
    }
    const text = await res.text();
    console.error('createShelfGrid error:', res.status, text);
    return { success: false, error: `HTTP ${res.status}: ${text}` };
  }

  return res.json();
}

export async function uploadShelfImage(shelfUUID, file) {
  const formData = new FormData();
  formData.append('shelf_uuid', shelfUUID);
  formData.append('image', file);

  const res = await fetch(`${BASE_URL}/shelves/image`, {
    method: 'POST',
    body: formData,
  });
  // `status` is included on EVERY path (the modal gates its success branch
  // on `res.status === 200` — without it a successful upload would report a
  // spurious failure).
  if (!res.ok) {
    // Handle non-JSON responses gracefully (the status lets callers react to
    // the format/size 400s specifically).
    const ct = res.headers.get('content-type') || '';
    if (ct.includes('application/json')) {
      const json = await res.json();
      return { ...json, status: res.status };
    }
    const text = await res.text();
    return { success: false, error: `HTTP ${res.status}: ${text}`, status: res.status };
  }
  const json = await res.json();
  return { ...json, status: res.status };
}

// Edit Shelf: partial update — only the provided fields change.
// `status` is always included so the modal can react to the 409 letter-
// collision (and the 400/404s) without a separate round trip.
export async function updateShelf(shelfUUID, fields) {
  const res = await fetch(`${BASE_URL}/shelves/${shelfUUID}`, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(fields),
  });
  const json = await res.json().catch(() => null);
  return { ...(json || { success: false, error: `HTTP ${res.status}` }), status: res.status };
}

// Edit Shelf: remove the shelf's reference photo file and clear
// its saved geometry.
export async function deleteShelfPhoto(shelfUUID) {
  const res = await fetch(`${BASE_URL}/shelves/${shelfUUID}/photo`, {
    method: 'DELETE',
  });
  return res.json();
}

// Duplicate a shelf: one-click hardware copy — the next free
// letter, all containers (spans / state / adjustments), but NO books, NO
// LED strip mappings, and NO reference photo. `status` is always included
// so the caller can react to the 400/404/500s without a separate round trip.
export async function duplicateShelf(shelfUUID) {
  const res = await fetch(`${BASE_URL}/shelves/${shelfUUID}/duplicate`, {
    method: 'POST',
  });
  const json = await res.json().catch(() => null);
  return { ...(json || { success: false, error: `HTTP ${res.status}` }), status: res.status };
}

export async function updateCanvasPosition(containerUUID, x, y, w, h, { adjustedWidthMM, adjustedHeightMM, adjustedXMM, adjustedYMM, force = false, resolution = '' } = {}) {
  const body = {
    container_uuid: containerUUID,
    canvas_x: x,
    canvas_y: y,
    canvas_w: w,
    canvas_h: h,
    force,
    resolution,
  };
  // `null` is sent to explicitly clear an axis back to its physical size; only
  // `undefined` (not provided) leaves the stored value untouched.
  if (adjustedWidthMM !== undefined) body.adjusted_width_mm = adjustedWidthMM;
  if (adjustedHeightMM !== undefined) body.adjusted_height_mm = adjustedHeightMM;
  if (adjustedXMM !== undefined) body.adjusted_x_mm = adjustedXMM;
  if (adjustedYMM !== undefined) body.adjusted_y_mm = adjustedYMM;
  const res = await fetch(`${BASE_URL}/shelves/canvas-position`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  });
  // Handle non-JSON responses gracefully. `status` is always included so
  // callers can react to the 409 shrink-overflow block specifically.
  if (!res.ok) {
    const ct = res.headers.get('content-type') || '';
    if (ct.includes('application/json')) {
      const json = await res.json().catch(() => null);
      return { ...json, status: res.status };
    }
    const text = await res.text();
    console.error('updateCanvasPosition error:', res.status, text);
    return { success: false, error: `HTTP ${res.status}: ${text}`, status: res.status };
  }
  const json = await res.json().catch(() => null);
  return { ...json, status: res.status };
}

