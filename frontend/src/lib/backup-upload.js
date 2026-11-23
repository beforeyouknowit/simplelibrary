// Browser-side universal backup restore transport: the whole-file checksum
// (Scanning) and the resumable tus upload (Uploading) that run before the
// server's restore endpoint is called.
//
// Both functions take their collaborators as options so tests can substitute
// fakes; the defaults are the real tus-js-client Upload and hash-wasm.

import { Upload } from 'tus-js-client';
import { createSHA256 } from 'hash-wasm';

// The upload request chunk size. 1 MiB keeps each request well inside the
// server's per-request read deadline even on a slow uplink (a self-hosted
// user restoring from off-site), and a broken connection resumes from the
// last confirmed offset instead of restarting.
export const UPLOAD_CHUNK_SIZE = 1024 * 1024;

// hashFile computes a File/Blob's SHA-256 incrementally — one 1 MiB window
// at a time, so a 1 GB archive never sits in an ArrayBuffer — and reports
// progress in bytes as it goes. Returns the lowercase hex digest.
export async function hashFile(file, { onProgress, chunkSize = UPLOAD_CHUNK_SIZE, sha256Factory = createSHA256 } = {}) {
  const sha = await sha256Factory();
  const total = file.size ?? 0;
  let offset = 0;
  while (offset < total) {
    const end = Math.min(offset + chunkSize, total);
    const buffer = await file.slice(offset, end).arrayBuffer();
    await sha.update(new Uint8Array(buffer));
    offset += buffer.byteLength;
    onProgress?.(offset, total);
  }
  if (total === 0) {
    onProgress?.(0, 0);
  }
  return sha.digest('hex');
}

// uploadBackupFile streams a File to the tus endpoint (chunked + resumable)
// and resolves with the server-assigned upload id — the last path segment of
// the upload URL the server advertises. Progress callbacks mirror the number
// of bytes sent / total.
export function uploadBackupFile(file, { endpoint, onProgress, onUploadUrl, chunkSize = UPLOAD_CHUNK_SIZE, UploadCtor = Upload } = {}) {
  return new Promise((resolve, reject) => {
    let upload;
    try {
      upload = new UploadCtor(file, {
        endpoint,
        chunkSize,
        metadata: { filename: file.name },
        onProgress: (bytesSent, bytesTotal) => onProgress?.(bytesSent, bytesTotal),
        onUploadUrlAvailable: () => onUploadUrl?.(upload.url),
        onSuccess: () => {
          const id = upload.url ? upload.url.split('/').pop() : '';
          if (id) {
            resolve(id);
          } else {
            reject(new Error('Upload finished but the server gave no upload location'));
          }
        },
        onError: (err) => reject(err),
      });
    } catch (err) {
      reject(err);
      return;
    }
    // tus-js-client v3+ starts with start() (the v1/v2 name was upload());
    // assert the contract so a wrong client version fails with a clear error
    // instead of "upload is not a function" mid-transfer.
    if (typeof upload.start !== 'function') {
      reject(new Error('The upload client has no start() method — incompatible tus-js-client version'));
      return;
    }
    try {
      upload.start();
    } catch (err) {
      reject(err);
    }
  });
}
