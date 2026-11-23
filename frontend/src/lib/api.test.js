import { describe, it, expect, vi, beforeEach } from 'vitest';
import * as api from '../lib/api.js';

// Helper to mock a successful JSON response
function mockJsonResponse(data, status = 200) {
  return Promise.resolve({
    ok: true,
    status,
    headers: { get: () => 'application/json' },
    json: () => Promise.resolve(data),
    text: () => Promise.resolve(JSON.stringify(data)),
  });
}

// Helper to mock an error response
function mockErrorResponse(status, text = 'error') {
  return Promise.resolve({
    ok: false,
    status,
    headers: { get: () => 'text/plain' },
    json: () => Promise.reject(new Error('Not JSON')),
    text: () => Promise.resolve(text),
  });
}

// Helper to mock a blob response (for exports)
function mockBlobResponse(blob, status = 200) {
  return Promise.resolve({
    ok: true,
    status,
    blob: () => Promise.resolve(blob),
  });
}

describe('API Client', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    global.fetch.mockReset();
  });

  describe('GET endpoints', () => {
    it('getStats returns stats data', async () => {
      const mockData = { success: true, data: { total_books: 42 } };
      global.fetch.mockReturnValue(mockJsonResponse(mockData));

      const result = await api.getStats();
      expect(result).toEqual(mockData);
      expect(global.fetch).toHaveBeenCalledWith('/api/stats');
    });

    it('listBooks returns books array', async () => {
      const mockData = { success: true, data: [{ book_uuid: '1' }] };
      global.fetch.mockReturnValue(mockJsonResponse(mockData));

      const result = await api.listBooks();
      expect(result).toEqual(mockData);
      expect(global.fetch).toHaveBeenCalledWith('/api/books');
    });

    it('searchBooks encodes query parameter', async () => {
      const mockData = { success: true, data: [] };
      global.fetch.mockReturnValue(mockJsonResponse(mockData));

      await api.searchBooks('test query');
      expect(global.fetch).toHaveBeenCalledWith('/api/books/search?q=test%20query');
    });

    it('searchBooks appends the optional limit parameter', async () => {
      const mockData = { success: true, data: [] };
      global.fetch.mockReturnValue(mockJsonResponse(mockData));

      await api.searchBooks('test', { limit: 1000 });
      expect(global.fetch).toHaveBeenCalledWith('/api/books/search?q=test&limit=1000');
    });

    it('searchOpenLibrary encodes ISBN', async () => {
      const mockData = { success: true, data: {} };
      global.fetch.mockReturnValue(mockJsonResponse(mockData));

      await api.searchOpenLibrary('9780307887917');
      expect(global.fetch).toHaveBeenCalledWith('/api/books/ol-search?isbn=9780307887917');
    });

    it('listShelves returns shelves', async () => {
      const mockData = { success: true, data: [] };
      global.fetch.mockReturnValue(mockJsonResponse(mockData));

      await api.listShelves();
      expect(global.fetch).toHaveBeenCalledWith('/api/shelves');
    });

    it('listContainers returns containers', async () => {
      const mockData = { success: true, data: [] };
      global.fetch.mockReturnValue(mockJsonResponse(mockData));

      await api.listContainers();
      expect(global.fetch).toHaveBeenCalledWith('/api/containers');
    });

    it('listLEDControllers returns controllers', async () => {
      const mockData = { success: true, data: [] };
      global.fetch.mockReturnValue(mockJsonResponse(mockData));

      await api.listLEDControllers();
      expect(global.fetch).toHaveBeenCalledWith('/api/led-controllers');
    });

    it('getSettings returns settings', async () => {
      const mockData = { success: true, data: {} };
      global.fetch.mockReturnValue(mockJsonResponse(mockData));

      await api.getSettings();
      expect(global.fetch).toHaveBeenCalledWith('/api/settings');
    });

    it('getCoverStats returns cover stats', async () => {
      const mockData = { success: true, data: { cached_count: 10 } };
      global.fetch.mockReturnValue(mockJsonResponse(mockData));

      await api.getCoverStats();
      expect(global.fetch).toHaveBeenCalledWith('/api/covers/stats');
    });

    it('getConfig returns config', async () => {
      const mockData = { success: true, data: {} };
      global.fetch.mockReturnValue(mockJsonResponse(mockData));

      await api.getConfig();
      expect(global.fetch).toHaveBeenCalledWith('/api/config');
    });

    it('suggestShelfLetter returns suggested letter', async () => {
      const mockData = { success: true, data: { letter: 'B' } };
      global.fetch.mockReturnValue(mockJsonResponse(mockData));

      await api.suggestShelfLetter();
      expect(global.fetch).toHaveBeenCalledWith('/api/shelves/suggest-letter');
    });

    it('getLEDMappingsByContainer queries by container UUID', async () => {
      const mockData = { success: true, data: [] };
      global.fetch.mockReturnValue(mockJsonResponse(mockData));

      await api.getLEDMappingsByContainer('container-uuid-123');
      expect(global.fetch).toHaveBeenCalledWith('/api/led-mappings/container?container_uuid=container-uuid-123');
    });

    it('getLEDControllerOutputs queries by controller UUID', async () => {
      const mockData = { success: true, data: { outputs: { name: 'box', outputs: [] }, source: 'live' } };
      global.fetch.mockReturnValue(mockJsonResponse(mockData));

      await api.getLEDControllerOutputs('controller-uuid-456');
      expect(global.fetch).toHaveBeenCalledWith('/api/led-controllers/outputs?controller_uuid=controller-uuid-456');
    });
  });

  describe('POST endpoints', () => {
    it('createBook sends POST with JSON body and returns the response envelope', async () => {
      const book = { isbn13: '9780307887917', title: 'Test Book' };
      const mockData = { success: true, data: book };
      global.fetch.mockReturnValue(mockJsonResponse(mockData, 201));

      const result = await api.createBook(book);
      expect(result).toEqual({ ...mockData, status: 201 });
      expect(global.fetch).toHaveBeenCalledWith('/api/books', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(book),
        signal: undefined,
      });
    });

    it('updateLibrarySettings sends POST with abort signal', async () => {
      const data = { name: 'My Library' };
      const signal = new AbortController().signal;
      global.fetch.mockReturnValue(mockJsonResponse({ success: true }));

      await api.updateLibrarySettings(data, signal);
      expect(global.fetch).toHaveBeenCalledWith('/api/settings/library', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(data),
        signal,
      });
    });

    it('updateWLEDSettings sends POST with abort signal', async () => {
      const data = { brightness: 200 };
      const signal = new AbortController().signal;
      global.fetch.mockReturnValue(mockJsonResponse({ success: true }));

      await api.updateWLEDSettings(data, signal);
      expect(global.fetch).toHaveBeenCalledWith('/api/settings/wled', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(data),
        signal,
      });
    });

    it('updateMDNSSettings sends POST with abort signal', async () => {
      const data = { enabled: true };
      const signal = new AbortController().signal;
      global.fetch.mockReturnValue(mockJsonResponse({ success: true }));

      await api.updateMDNSSettings(data, signal);
      expect(global.fetch).toHaveBeenCalledWith('/api/settings/mdns', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(data),
        signal,
      });
    });

    it('cacheCover sends ISBN to cache endpoint', async () => {
      global.fetch.mockReturnValue(mockJsonResponse({ success: true }));

      await api.cacheCover('9780307887917');
      expect(global.fetch).toHaveBeenCalledWith('/api/covers/cache', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ isbn13: '9780307887917' }),
      });
    });

    it('deleteCover sends ISBN to delete endpoint', async () => {
      global.fetch.mockReturnValue(mockJsonResponse({ success: true }));

      await api.deleteCover('9780307887917');
      expect(global.fetch).toHaveBeenCalledWith('/api/covers/delete', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ isbn13: '9780307887917' }),
      });
    });

    it('updateBook sends book data', async () => {
      const book = { book_uuid: '1', title: 'Updated Title' };
      global.fetch.mockReturnValue(mockJsonResponse({ success: true, data: book }));

      await api.updateBook(book);
      expect(global.fetch).toHaveBeenCalledWith('/api/books/update', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(book),
      });
    });

    it('deleteBook sends book UUID', async () => {
      global.fetch.mockReturnValue(mockJsonResponse({ success: true }));

      await api.deleteBook('book-uuid-123');
      expect(global.fetch).toHaveBeenCalledWith('/api/books/delete', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ book_uuid: 'book-uuid-123' }),
      });
    });

    it('scanISBN sends ISBN to scan endpoint', async () => {
      global.fetch.mockReturnValue(mockJsonResponse({ success: true }));

      await api.scanISBN('9780307887917');
      expect(global.fetch).toHaveBeenCalledWith('/api/books/scan', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ isbn13: '9780307887917' }),
      });
    });

    it('checkOutBook sends book UUID', async () => {
      global.fetch.mockReturnValue(mockJsonResponse({ success: true }));

      await api.checkOutBook('book-uuid-123');
      expect(global.fetch).toHaveBeenCalledWith('/api/books/checkout', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ book_uuid: 'book-uuid-123' }),
      });
    });

    it('checkInBook sends book UUID and location', async () => {
      global.fetch.mockReturnValue(mockJsonResponse({ success: true }));

      await api.checkInBook('book-uuid-123', 'container-uuid-456');
      expect(global.fetch).toHaveBeenCalledWith('/api/books/checkin', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ book_uuid: 'book-uuid-123', location: 'container-uuid-456' }),
      });
    });

    it('suggestLocation sends book dimensions', async () => {
      global.fetch.mockReturnValue(mockJsonResponse({ success: true, data: [] }));

      await api.suggestLocation(200, 150, 30);
      expect(global.fetch).toHaveBeenCalledWith('/api/books/suggest-location', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ spine_length: 200, spine_width: 150, spine_depth: 30 }),
      });
    });

    it('updateCanvasPosition sends normalized coordinates', async () => {
      global.fetch.mockReturnValue(mockJsonResponse({ success: true }));

      await api.updateCanvasPosition('container-uuid', 10.5, 20.3, 300.0, 200.0);
      expect(global.fetch).toHaveBeenCalledWith('/api/shelves/canvas-position', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          container_uuid: 'container-uuid',
          canvas_x: 10.5,
          canvas_y: 20.3,
          canvas_w: 300.0,
          canvas_h: 200.0,
          force: false,
          resolution: '',
        }),
      });
    });

    it('updateCanvasPosition handles non-JSON error responses gracefully', async () => {
      global.fetch.mockReturnValue(mockErrorResponse(500, 'internal server error'));

      const result = await api.updateCanvasPosition('container-uuid', 10, 20, 300, 200);
      expect(result.success).toBe(false);
      expect(result.error).toContain('HTTP 500');
    });

    it('saveShelfLayout bulk-posts the shelf positions', async () => {
      const data = { success: true, data: [{ shelf_uuid: 'shelf-1' }] };
      global.fetch.mockReturnValue(mockJsonResponse(data));

      const positions = [
        { shelf_uuid: 'shelf-1', canvas_x: 120, canvas_y: -40 },
        { shelf_uuid: 'shelf-2', canvas_x: 0, canvas_y: 0 },
      ];
      const result = await api.saveShelfLayout(positions);

      expect(global.fetch).toHaveBeenCalledWith('/api/shelves/save-layout', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ positions }),
      });
      expect(result.status).toBe(200);
      expect(result.success).toBe(true);
      expect(result.data).toHaveLength(1);
    });

    it('saveShelfLayout surfaces the backend error on a partial failure (500)', async () => {
      global.fetch.mockReturnValue(
        Promise.resolve({
          ok: false,
          status: 500,
          headers: { get: () => 'application/json' },
          json: () =>
            Promise.resolve({
              success: false,
              error: '1 of 2 positions saved: shelf-2: not found',
            }),
          text: () => Promise.resolve(''),
        })
      );

      const result = await api.saveShelfLayout([{ shelf_uuid: 'shelf-2', canvas_x: 1, canvas_y: 2 }]);
      expect(result.status).toBe(500);
      expect(result.success).toBe(false);
      expect(result.error).toContain('1 of 2');
    });

    it('saveShelfLayout handles non-JSON error responses gracefully', async () => {
      global.fetch.mockReturnValue(mockErrorResponse(502, 'upstream exploded'));

      const result = await api.saveShelfLayout([]);
      expect(result.status).toBe(502);
      expect(result.success).toBe(false);
      expect(result.error).toContain('HTTP 502');
    });

    it('updateContainerDimensions sends to correct endpoint', async () => {
      global.fetch.mockReturnValue(mockJsonResponse({ success: true }));

      await api.updateContainerDimensions({
        container_uuid: 'container-uuid',
        width: 400,
        height: 250,
        depth: 300,
      });
      expect(global.fetch).toHaveBeenCalledWith('/api/containers/dimensions', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          container_uuid: 'container-uuid',
          width: 400,
          height: 250,
          depth: 300,
        }),
      });
    });

    it('configureContainer posts to /api/containers/config and includes the status', async () => {
      const mockData = { success: true, data: { container: { container_uuid: 'c1', span_rows: 2, span_cols: 2 }, flagged_books: [] } };
      global.fetch.mockReturnValue(mockJsonResponse(mockData, 200));

      const result = await api.configureContainer({ container_uuid: 'c1', span_rows: 2, span_cols: 2 });
      expect(global.fetch).toHaveBeenCalledWith('/api/containers/config', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ container_uuid: 'c1', span_rows: 2, span_cols: 2 }),
      });
      expect(result.status).toBe(200);
      expect(result.data.flagged_books).toEqual([]);
    });

    it('configureContainer surfaces a 409 (busy label) with the status attached', async () => {
      global.fetch.mockReturnValue(mockJsonResponse({ success: false, error: 'label busy', data: { label_busy: 'A-1' } }, 409));

      const result = await api.configureContainer({ container_uuid: 'c1', display_label: 'a-1' });
      expect(result.status).toBe(409);
      expect(result.data.label_busy).toBe('A-1');
    });

    it('updateLEDMapping sends PUT with updated mapping data', async () => {
      const data = {
        mapping_uuid: 'mapping-uuid',
        pixel_start: 10,
        pixel_end: 60,
        mount_offset_x: 5,
        mount_offset_y: 10,
        position: 'top',
        layout: 'horizontal',
      };
      global.fetch.mockReturnValue(mockJsonResponse({ success: true }));

      await api.updateLEDMapping(data);
      expect(global.fetch).toHaveBeenCalledWith('/api/led-mappings/update', {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(data),
      });
    });

    it('deleteLEDMapping sends DELETE with mapping UUID', async () => {
      global.fetch.mockReturnValue(mockJsonResponse({ success: true }));

      await api.deleteLEDMapping('mapping-uuid-123');
      expect(global.fetch).toHaveBeenCalledWith('/api/led-mappings/mapping-uuid-123', { method: 'DELETE' });
    });

    it('locateContainer sends container UUID, color and duration', async () => {
      global.fetch.mockReturnValue(mockJsonResponse({ success: true }));

      await api.locateContainer('container-uuid-123', '#ff8800', 5);
      expect(global.fetch).toHaveBeenCalledWith('/api/wled/locate-container', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          container_uuid: 'container-uuid-123',
          color_hex: '#ff8800',
          duration_secs: 5,
        }),
      });
    });

    it('saveLEDMapping sends mapping data', async () => {
      global.fetch.mockReturnValue(mockJsonResponse({ success: true }));

      await api.saveLEDMapping({
        container_uuid: 'container-uuid',
        controller_uuid: 'controller-uuid',
        pixel_start: 0,
        pixel_end: 50,
        position: 'top',
      });
      expect(global.fetch).toHaveBeenCalledWith('/api/led-mappings/save', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          container_uuid: 'container-uuid',
          controller_uuid: 'controller-uuid',
          pixel_start: 0,
          pixel_end: 50,
          position: 'top',
        }),
      });
    });

    it('stopAllAnimations sends controller UUID', async () => {
      global.fetch.mockReturnValue(mockJsonResponse({ success: true }));

      await api.stopAllAnimations('ctrl-uuid');
      expect(global.fetch).toHaveBeenCalledWith('/api/wled/stop-animations', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ controller_uuid: 'ctrl-uuid' }),
      });
    });

    it('scanNetworkDevices triggers WLED scan', async () => {
      global.fetch.mockReturnValue(mockJsonResponse({ success: true }));

      await api.scanNetworkDevices();
      expect(global.fetch).toHaveBeenCalledWith('/api/wled/scan', { method: 'POST' });
    });

    it('destroyAndReset sends POST to destroy endpoint with headers', async () => {
      global.fetch.mockReturnValue(mockJsonResponse({ success: true }));

      await api.destroyAndReset();
      expect(global.fetch).toHaveBeenCalledWith('/api/settings/destroy', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
      });
    });

    it('saveConfig sends config data', async () => {
      const config = { library_name: 'Test' };
      global.fetch.mockReturnValue(mockJsonResponse({ success: true }));

      await api.saveConfig(config);
      expect(global.fetch).toHaveBeenCalledWith('/api/config', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(config),
      });
    });

    it('createShelfGrid sends grid data', async () => {
      const data = { shelf_uuid: 'shelf-uuid' };
      global.fetch.mockReturnValue(mockJsonResponse({ success: true }));

      await api.createShelfGrid(data);
      expect(global.fetch).toHaveBeenCalledWith('/api/shelves/grid', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(data),
      });
    });

    it('deleteShelf sends DELETE request', async () => {
      global.fetch.mockReturnValue(mockJsonResponse({ success: true }));

      await api.deleteShelf('shelf-uuid');
      expect(global.fetch).toHaveBeenCalledWith('/api/shelves/shelf-uuid', { method: 'DELETE' });
    });

    it('rerunSetup sends setup data', async () => {
      global.fetch.mockReturnValue(mockJsonResponse({ success: true }));

      await api.rerunSetup();
      expect(global.fetch).toHaveBeenCalledWith('/api/setup', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ complete: false }),
      });
    });

    it('mapLEDs sends mapping data', async () => {
      const data = { container_uuid: 'container-uuid' };
      global.fetch.mockReturnValue(mockJsonResponse({ success: true }));

      await api.mapLEDs(data);
      expect(global.fetch).toHaveBeenCalledWith('/api/led-mappings', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(data),
      });
    });

    it('moveBooks posts the destination + book list with the status included', async () => {
      const mockData = {
        success: true,
        data: { moved: ['1'], fit_failures: [], skipped_missing: [] },
      };
      global.fetch.mockReturnValue(mockJsonResponse(mockData, 200));

      const result = await api.moveBooks('c-1', ['1', '2']);
      expect(result.success).toBe(true);
      expect(result.status).toBe(200);
      expect(global.fetch).toHaveBeenCalledWith('/api/books/move', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ destination_container: 'c-1', book_uuids: ['1', '2'] }),
      });
    });

    it('unshelveBooks posts the book list with the status included', async () => {
      const mockData = {
        success: true,
        data: { unshelved: ['1'], skipped_missing: [], skipped_not_checked_in: [] },
      };
      global.fetch.mockReturnValue(mockJsonResponse(mockData, 200));

      const result = await api.unshelveBooks(['1']);
      expect(result.success).toBe(true);
      expect(result.status).toBe(200);
      expect(global.fetch).toHaveBeenCalledWith('/api/books/unshelve', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ book_uuids: ['1'] }),
      });
    });
  });

  describe('Blob/Export endpoints', () => {
    it('exportBooks returns blob on success', async () => {
      const mockBlob = new Blob(['title,author\nTest,Author'], { type: 'text/csv' });
      global.fetch.mockReturnValue(mockBlobResponse(mockBlob));

      const result = await api.exportBooks();
      expect(result).toBeInstanceOf(Blob);
    });

    it('exportConfig returns blob on success', async () => {
      const mockBlob = new Blob(['key,value'], { type: 'text/csv' });
      global.fetch.mockReturnValue(mockBlobResponse(mockBlob));

      const result = await api.exportConfig();
      expect(result).toBeInstanceOf(Blob);
    });

    it('exportBooks throws on failure', async () => {
      global.fetch.mockReturnValue(Promise.resolve({ ok: false, statusText: 'Not Found' }));

      await expect(api.exportBooks()).rejects.toThrow('Export failed: Not Found');
    });

    it('exportConfig throws on failure', async () => {
      global.fetch.mockReturnValue(Promise.resolve({ ok: false, statusText: 'Server Error' }));

      await expect(api.exportConfig()).rejects.toThrow('Export failed: Server Error');
    });
  });

  describe('File upload endpoints', () => {
    it('importBooks reads file and posts CSV text', async () => {
      const mockFile = new File(['title,author\nTest,Author'], 'books.csv', { type: 'text/csv' });
      global.fetch.mockReturnValue(mockJsonResponse({ success: true }));

      const result = await api.importBooks(mockFile);
      expect(result.success).toBe(true);
    });

    it('importConfig reads file and posts CSV text', async () => {
      const mockFile = new File(['key,value'], 'config.csv', { type: 'text/csv' });
      global.fetch.mockReturnValue(mockJsonResponse({ success: true }));

      const result = await api.importConfig(mockFile);
      expect(result.success).toBe(true);
    });

    it('uploadCover sends FormData with file', async () => {
      const mockFile = new File(['image data'], 'cover.jpg', { type: 'image/jpeg' });
      global.fetch.mockReturnValue(mockJsonResponse({ success: true }));

      await api.uploadCover('9780307887917', mockFile);
      expect(global.fetch).toHaveBeenCalledWith('/api/covers/upload', expect.objectContaining({
        method: 'POST',
      }));
    });

    it('uploadShelfImage sends FormData with file and shelf UUID', async () => {
      const mockFile = new File(['image data'], 'shelf.jpg', { type: 'image/jpeg' });
      global.fetch.mockReturnValue(mockJsonResponse({ success: true }));

      await api.uploadShelfImage('shelf-uuid', mockFile);
      expect(global.fetch).toHaveBeenCalledWith('/api/shelves/image', expect.objectContaining({
        method: 'POST',
      }));
    });

    it('uploadShelfImage includes the status on the success path (modal gate)', async () => {
      // Regression: the Go envelope carries no `status` field; the modal's
      // success branch requires `res.status === 200`, so a successful upload
      // must still expose the fetch status or it reads as a failure.
      const mockFile = new File(['image data'], 'shelf.jpg', { type: 'image/jpeg' });
      global.fetch.mockReturnValue(
        mockJsonResponse({ success: true, data: { image_url: '/shelf-photos/C-Test.png' } })
      );

      const result = await api.uploadShelfImage('shelf-uuid', mockFile);
      expect(result.success).toBe(true);
      expect(result.status).toBe(200);
      expect(result.data.image_url).toBe('/shelf-photos/C-Test.png');
    });
  });
});
