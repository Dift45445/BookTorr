package api

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"booktorr/internal/db"
	"booktorr/internal/events"
	"booktorr/internal/extractor"
)

type fakeShelfFetcher struct {
	calls   int32
	started chan int64
	release chan struct{}
	item    db.ShelfItem
}

func (f *fakeShelfFetcher) FetchWithProgress(ctx context.Context, bookID int64, progress extractor.ProgressFunc) (*db.ShelfItem, error) {
	atomic.AddInt32(&f.calls, 1)
	if progress != nil {
		progress(5, 10)
		progress(10, 10)
	}
	f.started <- bookID
	select {
	case <-f.release:
		item := f.item
		return &item, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestFetchJobPublishesProgress(t *testing.T) {
	broker := events.New()
	eventsCh, cancel := broker.Subscribe()
	defer cancel()
	job := &fetchJob{bookID: 42, broker: broker, done: make(chan struct{}), status: "queued"}

	job.progress(5, 10)
	select {
	case ev := <-eventsCh:
		if ev.Type != "fetch" {
			t.Fatalf("event type = %q", ev.Type)
		}
		status, ok := ev.Data.(fetchStatus)
		if !ok {
			t.Fatalf("event data = %T", ev.Data)
		}
		if status.BookID != 42 || status.Status != "downloading" || status.Done != 5 || status.Total != 10 {
			t.Fatalf("status = %+v", status)
		}
	case <-time.After(time.Second):
		t.Fatal("no progress event")
	}

	job.progress(10, 10)
	select {
	case ev := <-eventsCh:
		status := ev.Data.(fetchStatus)
		if status.Status != "extracting" || status.Done != 10 {
			t.Fatalf("status = %+v", status)
		}
	case <-time.After(time.Second):
		t.Fatal("no completion progress event")
	}
}

func TestFetchCoordinatorDeduplicatesConcurrentRequests(t *testing.T) {
	fake := &fakeShelfFetcher{
		started: make(chan int64, 1),
		release: make(chan struct{}),
		item:    db.ShelfItem{ID: 7, BookID: 42},
	}
	c := newFetchCoordinator(fake, events.New())

	type result struct {
		item *db.ShelfItem
		err  error
	}
	first := make(chan result, 1)
	go func() {
		item, err := c.wait(context.Background(), 42)
		first <- result{item: item, err: err}
	}()

	select {
	case <-fake.started:
	case <-time.After(2 * time.Second):
		t.Fatal("fetch did not start")
	}

	second := make(chan result, 1)
	go func() {
		item, err := c.wait(context.Background(), 42)
		second <- result{item: item, err: err}
	}()

	time.Sleep(100 * time.Millisecond)
	if got := atomic.LoadInt32(&fake.calls); got != 1 {
		t.Fatalf("fetch calls = %d, want 1", got)
	}
	close(fake.release)

	for _, ch := range []chan result{first, second} {
		select {
		case got := <-ch:
			if got.err != nil {
				t.Fatal(got.err)
			}
			if got.item == nil || got.item.ID != 7 || got.item.BookID != 42 {
				t.Fatalf("item = %+v", got.item)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("fetch did not finish")
		}
	}
	if got := atomic.LoadInt32(&fake.calls); got != 1 {
		t.Fatalf("fetch calls after finish = %d, want 1", got)
	}
}
