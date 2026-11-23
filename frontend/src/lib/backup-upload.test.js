import { describe, it, expect } from 'vitest';
import { createHash } from 'node:crypto';
import { Upload as RealUpload } from 'tus-js-client';
import { hashFile, uploadBackupFile, UPLOAD_CHUNK_SIZE } from './backup-upload.js';

// A minimal file-like object with the two members hashFile uses (size +
// slice().arrayBuffer()). Keeps the chunking logic testable without
// depending on jsdom's Blob implementation.
function fakeFile(text) {
  const bytes = new TextEncoder().encode(text);
  return {
    name: 'backup.zip',
    size: bytes.byteLength,
    slice(start, end) {
      const view = bytes.slice(start, end);
      return { arrayBuffer: async () => view.buffer };
    },
  };
}

describe('hashFile', () => {
  it('computes the SHA-256 of a file in windows (matches node crypto)', async () => {
    const content = 'a'.repeat(3 * 1024 * 1024) + 'tail'; // > 3 windows at the default size
    const file = fakeFile(content);

    const progress = [];
    const hex = await hashFile(file, { onProgress: (s, t) => progress.push([s, t]) });

    const want = createHash('sha256').update(content).digest('hex');
    expect(hex).toBe(want);
    expect(hex).toHaveLength(64);
    // Progress ran to the end, monotonically.
    expect(progress.length).toBeGreaterThan(1);
    expect(progress[progress.length - 1][0]).toBe(file.size);
    expect(progress[progress.length - 1][1]).toBe(file.size);
  });

  it('reports the window size through onProgress', async () => {
    const content = 'x'.repeat(2 * 1024 * 1024);
    const file = fakeFile(content);
    const progress = [];
    await hashFile(file, { onProgress: (s, t) => progress.push([s, t]) });
    // Two full 1 MiB windows.
    expect(progress).toEqual([
      [1024 * 1024, 2 * 1024 * 1024],
      [2 * 1024 * 1024, 2 * 1024 * 1024],
    ]);
  });

  it('handles an empty file', async () => {
    const file = fakeFile('');
    const progress = [];
    const hex = await hashFile(file, { onProgress: (s, t) => progress.push([s, t]) });
    expect(hex).toBe(createHash('sha256').update('').digest('hex'));
    expect(progress).toEqual([[0, 0]]);
  });

  it('respects a custom chunk size', async () => {
    const content = 'abcdef';
    const file = fakeFile(content);
    const progress = [];
    const hex = await hashFile(file, { chunkSize: 4, onProgress: (s, t) => progress.push(s) });
    expect(hex).toBe(createHash('sha256').update(content).digest('hex'));
    expect(progress).toEqual([4, 6]);
  });

  it('uses the default 1 MiB window', () => {
    expect(UPLOAD_CHUNK_SIZE).toBe(1024 * 1024);
  });
});

// A stand-in for tus-js-client's Upload (v3+ API: start()): records the
// options, then walks the lifecycle callbacks synchronously.
class FakeUpload {
  constructor(file, options) {
    this.file = file;
    this.options = options;
    this.url = null;
  }

  async start() {
    this.url = 'http://sl.test/api/backup/upload/cafebabe01';
    this.options.onUploadUrlAvailable?.();
    this.options.onProgress?.(4, 8);
    this.options.onSuccess?.();
  }
}

class FailingUpload extends FakeUpload {
  async start() {
    this.options.onError?.(new Error('network died'));
  }
}

describe('uploadBackupFile', () => {
  it('resolves with the upload id (last path segment of the upload URL)', async () => {
    const file = { name: 'backup.zip', size: 8 };
    const id = await uploadBackupFile(file, { endpoint: '/api/backup/upload/', UploadCtor: FakeUpload });
    expect(id).toBe('cafebabe01');
  });

  it('passes the chunk size + filename metadata to the client', async () => {
    const file = { name: 'my-library.tar.gz', size: 8 };
    let captured;
    class Capturing extends FakeUpload {
      constructor(file, options) {
        super(file, options);
        captured = options;
      }
    }
    await uploadBackupFile(file, { endpoint: '/api/backup/upload/', UploadCtor: Capturing });
    expect(captured.metadata).toEqual({ filename: 'my-library.tar.gz' });
    expect(captured.chunkSize).toBe(1024 * 1024);
    expect(captured.endpoint).toBe('/api/backup/upload/');
  });

  it('rejects when the upload errors', async () => {
    const file = { name: 'backup.zip', size: 8 };
    await expect(
      uploadBackupFile(file, { endpoint: '/api/backup/upload/', UploadCtor: FailingUpload }),
    ).rejects.toThrow('network died');
  });

  it('rejects when the upload succeeds without a URL', async () => {
    const file = { name: 'backup.zip', size: 8 };
    class Urlless extends FakeUpload {
      async start() {
        this.url = null;
        this.options.onSuccess?.();
      }
    }
    await expect(
      uploadBackupFile(file, { endpoint: '/api/backup/upload/', UploadCtor: Urlless }),
    ).rejects.toThrow(/no upload location/);
  });

  it('reports progress through onProgress', async () => {
    const file = { name: 'backup.zip', size: 8 };
    const progress = [];
    await uploadBackupFile(file, {
      endpoint: '/api/backup/upload/',
      UploadCtor: FakeUpload,
      onProgress: (s, t) => progress.push([s, t]),
    });
    expect(progress).toEqual([[4, 8]]);
  });

  it('rejects a client that lacks the v3+ start() method', async () => {
    const file = { name: 'backup.zip', size: 8 };
    // Standalone (not extending FakeUpload, which HAS start()): the v1/v2
    // client shape — only the legacy upload() method.
    class LegacyUpload {
      constructor(file, options) {
        this.file = file;
        this.options = options;
        this.url = null;
      }
      async upload() {
        this.url = 'http://sl.test/api/backup/upload/deadbeef01';
        this.options.onSuccess?.();
      }
    }
    await expect(
      uploadBackupFile(file, { endpoint: '/api/backup/upload/', UploadCtor: LegacyUpload }),
    ).rejects.toThrow(/no start\(\) method/);
  });
});

// The fakes above can only prove OUR calling conventions. This one exercises
// the REAL dependency to pin its public API: tus-js-client v3+ starts an
// upload with start() — the v1/v2 upload() name is gone. A version that
// regressed the API previously surfaced as "upload is not a function" only
// in a real browser (the fakes had masked it), so the real client's shape
// gets a test of its own.
describe('tus-js-client contract (real dependency)', () => {
  it('the resolved Upload exposes start() and no legacy upload()', () => {
    const file = new File(['x'], 'backup.zip');
    const client = new RealUpload(file, {
      endpoint: '/api/backup/upload/',
      onSuccess: () => {},
      onError: () => {},
    });
    expect(typeof client.start).toBe('function');
    expect(typeof client.upload).toBe('undefined');
  });
});
