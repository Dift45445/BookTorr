package torrent

import "testing"

func TestUploadRateLimiter(t *testing.T) {
	if uploadRateLimiter(0) != nil {
		t.Fatal("zero limit should mean unlimited uploads")
	}
	limiter := uploadRateLimiter(256)
	if limiter == nil {
		t.Fatal("256 KiB/s limiter was not created")
	}
	if got, want := int64(limiter.Limit()), int64(256*1024); got != want {
		t.Fatalf("upload limit = %d B/s, want %d", got, want)
	}
	if limiter.Burst() != 256*1024 {
		t.Fatalf("upload burst = %d, want %d", limiter.Burst(), 256*1024)
	}
	low := uploadRateLimiter(1)
	if low == nil || low.Burst() != 32*1024 {
		t.Fatalf("low limit should use minimum burst, got %+v", low)
	}
}
