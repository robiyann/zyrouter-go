package authlog

import (
	"sync"
	"time"

	"zyrouter/backend/internal/db"
	"zyrouter/backend/internal/log"
)

type Logger struct {
	repo  *db.Repo
	queue chan db.AuthLogEntry
	stop  chan struct{}
	done  chan struct{}
	once  sync.Once
}

var (
	globalMu sync.RWMutex
	global   *Logger
)

func Init(repo *db.Repo) {
	l := &Logger{
		repo:  repo,
		queue: make(chan db.AuthLogEntry, 4096),
		stop:  make(chan struct{}),
		done:  make(chan struct{}),
	}
	globalMu.Lock()
	prev := global
	global = l
	globalMu.Unlock()
	if prev != nil {
		prev.shutdown()
	}
	go l.run()
}

func Record(entry db.AuthLogEntry) {
	globalMu.RLock()
	l := global
	globalMu.RUnlock()
	if l == nil {
		return
	}
	if entry.Timestamp == "" {
		entry.Timestamp = time.Now().UTC().Format(time.RFC3339Nano)
	}
	select {
	case l.queue <- entry:
	case <-l.stop:
	}
}

func Shutdown() {
	globalMu.Lock()
	l := global
	global = nil
	globalMu.Unlock()
	if l != nil {
		l.shutdown()
	}
}

func (l *Logger) shutdown() {
	l.once.Do(func() { close(l.stop) })
	<-l.done
}

func (l *Logger) run() {
	defer close(l.done)
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	batch := make([]db.AuthLogEntry, 0, 100)
	flush := func() {
		if len(batch) == 0 {
			return
		}
		if err := l.repo.InsertAuthLogs(batch); err != nil {
			log.Error("authlog", "flush failed", "error", err)
		}
		batch = batch[:0]
	}
	for {
		select {
		case entry := <-l.queue:
			batch = append(batch, entry)
			if len(batch) >= 100 {
				flush()
			}
		case <-ticker.C:
			flush()
		case <-l.stop:
			for {
				select {
				case entry := <-l.queue:
					batch = append(batch, entry)
				default:
					flush()
					return
				}
			}
		}
	}
}
