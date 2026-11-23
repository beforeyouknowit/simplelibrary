<script>
  import './BarcodeScanner.css';
  import MaskedIcon from './icons/MaskedIcon.svelte';
</script>
<!-- Static barcode scanner prompt.
     All scanner input detection happens app-wide (App.svelte →
     lib/barcode-scanner.js) and scan results are handled by pages and the
     Edit Book modal — this panel deliberately does not react to scans. -->

<div class="barcode-scanner">
  <div class="scanner-prompt">
    <div class="scanner-icon"><MaskedIcon name="book-library" size="56px" colorVar="--color-text-heading" /></div>
    <p class="scanner-label">Scan a barcode to search your library</p>
    <p class="scanner-hint">
      Please connect your USB barcode scanner. With your scanner connected, you can scan a book's ISBN barcode anywhere while SimpleLibrary is open in front of you. If your scanned book is already saved in your Library, it will go straight to the Inbox. If it's not already in your library, the Add Book dialog will open, so you can enter details and save it to your Inbox.
    </p>
  </div>
</div>


