package goscrape

import (
	"net"
	"runtime"
	"testing"
	"time"
)

// Trackers that never answer or use an unsupported scheme must not leave goroutines
// behind when the caller gives up before every result arrives.
func TestScrapeTrackersDoesNotLeakGoroutines(t *testing.T) {
	silent, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()

	trackers := []string{
		"udp://" + silent.LocalAddr().String(),
		"http://tracker.invalid/announce",
		"wss://tracker.invalid/announce",
	}

	before := runtime.NumGoroutine()
	for i := 0; i < 50; i++ {
		scrapeTrackers("0123456789abcdef0123456789abcdef01234567", trackers)
	}

	// 4 attempts of 500ms each on the silent tracker, plus some slack
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		if runtime.NumGoroutine() <= before+2 {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("goroutines leaked: %d before, %d after", before, runtime.NumGoroutine())
}
