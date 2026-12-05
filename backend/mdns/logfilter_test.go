package mdns

import (
	"bytes"
	"log"
	"strings"
	"testing"
)

// TestMDNSLogFilter_DropsNoisyLines verifies the expected
// hashicorp/mdns LAN-noise lines are dropped (server query-handler and
// client read-loop varieties, timestamp prefix included — the
// real-world shapes).
func TestMDNSLogFilter_DropsNoisyLines(t *testing.T) {
	var captured bytes.Buffer
	f := &mdnsLogFilter{delegate: &captured}

	lines := []string{
		"2026-12-04T12:00:00Z[ERR] mdns: Failed to handle query: dns: empty NSEC block\n",
		"2026-12-04T12:00:01Z[ERR] mdns: Failed to read packet: short buffer\n",
		"2026-12-04T12:00:02Z[ERR] mdns: Failed to unpack packet: dns: domain name does not fit\n",
		"2026-12-04T12:00:03Z[ERR] mdns: Failed to query instance foo.local: dns: bad domain\n",
	}
	for _, line := range lines {
		if _, err := f.Write([]byte(line)); err != nil {
			t.Fatalf("Write returned error: %v", err)
		}
	}
	if captured.Len() != 0 {
		t.Errorf("expected all noisy lines to be dropped, got %q", captured.String())
	}
}

// TestMDNSLogFilter_KeepsBindErrors verifies the one class of library
// error that is real — our own socket failing to bind — still reaches
// the console.
func TestMDNSLogFilter_KeepsBindErrors(t *testing.T) {
	var captured bytes.Buffer
	f := &mdnsLogFilter{delegate: &captured}

	line := "2026-12-04T12:00:04Z[ERR] mdns: Failed to bind to udp4 port: address already in use\n"
	if _, err := f.Write([]byte(line)); err != nil {
		t.Fatalf("Write returned error: %v", err)
	}
	if !strings.Contains(captured.String(), "Failed to bind to udp4") {
		t.Errorf("bind error should pass through, got %q", captured.String())
	}
}

// TestMDNSLogFilter_PassesOtherLinesThrough verifies everything that
// is not the query-error spam reaches the original writer untouched —
// the backend's other std-log output must survive the filter.
func TestMDNSLogFilter_PassesOtherLinesThrough(t *testing.T) {
	var captured bytes.Buffer
	f := &mdnsLogFilter{delegate: &captured}

	lines := []string{
		"mDNS discovery is disabled.\n",
		"2026-12-04T12:00:01ZmDNS publishing SimpleLibrary service as my-library.local\n",
		"2026-12-04T12:00:02ZWarning: something else entirely\n",
	}
	for _, line := range lines {
		if _, err := f.Write([]byte(line)); err != nil {
			t.Fatalf("Write returned error: %v", err)
		}
	}
	if got := captured.String(); got != strings.Join(lines, "") {
		t.Errorf("passthrough mismatch:\n got %q\nwant %q", got, strings.Join(lines, ""))
	}
}

// TestInstallMDNSLogFilter_Idempotent verifies the install is
// once-only and that a marker-carrying line is actually gone once it
// is in place, with the original destination restored afterwards.
func TestInstallMDNSLogFilter_Idempotent(t *testing.T) {
	original := log.Writer()
	defer log.SetOutput(original)

	installMDNSLogFilter()
	first, ok := log.Writer().(*mdnsLogFilter)
	if !ok {
		t.Fatal("log.Writer() is not the mdns log filter after install")
	}
	installMDNSLogFilter()
	if second, ok := log.Writer().(*mdnsLogFilter); !ok || second != first {
		t.Fatal("second install replaced the filter; expected the same instance")
	}

	// Route the filter's delegate to a capture buffer and drive the std log.
	delegate := &bytes.Buffer{}
	first.delegate = delegate
	log.Printf("[ERR] mdns: Failed to handle query: dns: empty NSEC block")
	log.Println("an ordinary line")

	got := delegate.String()
	if strings.Contains(got, errMarker) {
		t.Errorf("noisy mdns line survived the installed filter: %q", got)
	}
	if !strings.Contains(got, "an ordinary line") {
		t.Errorf("ordinary line did not pass through: %q", got)
	}
}
