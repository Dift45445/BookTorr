package api

import (
	"context"
	"sync"
	"time"

	"booktorr/internal/db"
	"booktorr/internal/events"
	"booktorr/internal/extractor"
)

const fetchJobTimeout = 2 * time.Hour

type fetchStatus struct {
	BookID int64  `json:"book_id"`
	Status string `json:"status"`
	Done   int64  `json:"done"`
	Total  int64  `json:"total"`
	Error  string `json:"error,omitempty"`
}

type fetchJob struct {
	bookID int64
	broker *events.Broker
	done   chan struct{}

	mu          sync.RWMutex
	status      string
	doneBytes   int64
	totalBytes  int64
	item        *db.ShelfItem
	err         error
	lastPublish time.Time
	lastStatus  string
}

func (j *fetchJob) snapshot() fetchStatus {
	j.mu.RLock()
	defer j.mu.RUnlock()
	out := fetchStatus{
		BookID: j.bookID,
		Status: j.status,
		Done:   j.doneBytes,
		Total:  j.totalBytes,
	}
	if j.err != nil {
		out.Error = j.err.Error()
	}
	return out
}

func (j *fetchJob) progress(done, total int64) {
	j.mu.Lock()
	j.doneBytes = done
	j.totalBytes = total
	if total > 0 && done >= total {
		j.status = "extracting"
	} else {
		j.status = "downloading"
	}
	now := time.Now()
	publish := j.lastStatus != j.status ||
		done >= total ||
		now.Sub(j.lastPublish) >= time.Second
	if publish {
		j.lastPublish = now
		j.lastStatus = j.status
	}
	out := fetchStatus{
		BookID: j.bookID,
		Status: j.status,
		Done:   j.doneBytes,
		Total:  j.totalBytes,
	}
	j.mu.Unlock()
	if publish && j.broker != nil {
		j.broker.Publish("fetch", out)
	}
}

func (j *fetchJob) finish(item *db.ShelfItem, err error) {
	j.mu.Lock()
	j.item = item
	j.err = err
	if err != nil {
		j.status = "error"
	} else {
		j.status = "done"
	}
	out := fetchStatus{
		BookID: j.bookID,
		Status: j.status,
		Done:   j.doneBytes,
		Total:  j.totalBytes,
	}
	if err != nil {
		out.Error = err.Error()
	}
	j.mu.Unlock()
	if j.broker != nil {
		j.broker.Publish("fetch", out)
		// A successful fetch adds the book to the shelf. Announce it here, not
		// after the HTTP handler returns: an OPDS reader may close the
		// connection early and the Web UI still has to refresh.
		if err == nil {
			j.broker.Publish("catalog", map[string]any{"reason": "shelf", "book_id": j.bookID})
		}
	}
	close(j.done)
}

func (j *fetchJob) result() (*db.ShelfItem, error) {
	j.mu.RLock()
	defer j.mu.RUnlock()
	if j.err != nil {
		return nil, j.err
	}
	return j.item, nil
}

type shelfFetcher interface {
	FetchWithProgress(context.Context, int64, extractor.ProgressFunc) (*db.ShelfItem, error)
}

type fetchCoordinator struct {
	shelf  shelfFetcher
	broker *events.Broker
	mu     sync.Mutex
	jobs   map[int64]*fetchJob
}

func newFetchCoordinator(shelf shelfFetcher, broker *events.Broker) *fetchCoordinator {
	return &fetchCoordinator{
		shelf:  shelf,
		broker: broker,
		jobs:   make(map[int64]*fetchJob),
	}
}

func (c *fetchCoordinator) start(bookID int64) *fetchJob {
	c.mu.Lock()
	if job := c.jobs[bookID]; job != nil {
		c.mu.Unlock()
		return job
	}
	job := &fetchJob{
		bookID: bookID,
		broker: c.broker,
		done:   make(chan struct{}),
		status: "queued",
	}
	c.jobs[bookID] = job
	c.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), fetchJobTimeout)
		defer cancel()
		item, err := c.shelf.FetchWithProgress(ctx, bookID, job.progress)
		job.finish(item, err)
		c.mu.Lock()
		if c.jobs[bookID] == job {
			delete(c.jobs, bookID)
		}
		c.mu.Unlock()
	}()
	return job
}

func (c *fetchCoordinator) hasActive() bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.jobs) > 0
}

func (c *fetchCoordinator) wait(ctx context.Context, bookID int64) (*db.ShelfItem, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	job := c.start(bookID)
	select {
	case <-job.done:
		return job.result()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
