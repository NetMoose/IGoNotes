package main

import (
	"context"
	"database/sql"
	"os"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"
)

func environment(ctx context.Context, db *sql.DB) Environment {
	e := Environment{OS: runtime.GOOS, Arch: runtime.GOARCH, CPU: "unavailable", CPUs: runtime.NumCPU(), Go: runtime.Version(), SQLiteDriver: "modernc.org/sqlite (version unavailable)"}
	_ = db.QueryRowContext(ctx, "SELECT sqlite_version()").Scan(&e.SQLite)
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, dep := range info.Deps {
			if dep.Path == "modernc.org/sqlite" {
				e.SQLiteDriver = dep.Path + " " + dep.Version
			}
		}
	}
	if data, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(line, "model name") {
				_, value, _ := strings.Cut(line, ":")
				e.CPU = strings.TrimSpace(value)
				break
			}
		}
	}
	if data, err := os.ReadFile("/proc/meminfo"); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			fields := strings.Fields(line)
			if len(fields) >= 2 && fields[0] == "MemTotal:" {
				kb, _ := strconv.ParseUint(fields[1], 10, 64)
				e.RAMBytes = kb * 1024
				break
			}
		}
	}
	return e
}

func disk(ctx context.Context, db *sql.DB, path string) Disk {
	d := Disk{Btrees: map[string]int64{}}
	size := func(path string) int64 {
		st, err := os.Stat(path)
		if err != nil {
			return 0
		}
		return st.Size()
	}
	d.DatabaseBytes, d.WALBytes, d.SHMBytes = size(path), size(path+"-wal"), size(path+"-shm")
	// SQLite dbstat documentation: https://www.sqlite.org/dbstat.html
	rows, err := db.QueryContext(ctx, "SELECT name, sum(pgsize) FROM dbstat GROUP BY name")
	if err != nil {
		d.DBStatError = err.Error()
		return d
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var bytes int64
		if err := rows.Scan(&name, &bytes); err != nil {
			d.DBStatError = err.Error()
			return d
		}
		d.Btrees[name] = bytes
		switch {
		case name == "search_documents":
			d.ContentBytes += bytes
		case strings.HasPrefix(name, "search_words_"):
			d.WordBytes += bytes
		case strings.HasPrefix(name, "search_trigrams_"):
			d.TrigramBytes += bytes
		}
	}
	if err := rows.Err(); err != nil {
		d.DBStatError = err.Error()
		return d
	}
	d.DBStatAvailable = true
	return d
}

type memorySampler struct {
	stopCh, done chan struct{}
	once         sync.Once
	report       Memory
}

func memoryRead(rss bool) uint64 {
	if rss {
		if data, err := os.ReadFile("/proc/self/statm"); err == nil {
			fields := strings.Fields(string(data))
			if len(fields) > 1 {
				pages, err := strconv.ParseUint(fields[1], 10, 64)
				if err == nil {
					return pages * uint64(os.Getpagesize())
				}
			}
		}
	}
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}
func startMemorySampler() *memorySampler {
	_, err := os.Stat("/proc/self/statm")
	rss := runtime.GOOS == "linux" && err == nil
	s := &memorySampler{stopCh: make(chan struct{}), done: make(chan struct{}), report: Memory{Source: "Go HeapAlloc fallback (not RSS)", Method: "5ms samples plus final sample; baseline after tree/SQLite initialization, before SearchService"}}
	if rss {
		s.report.Source = "Linux /proc/self/statm resident pages"
	}
	s.report.BaselineBytes = memoryRead(rss)
	s.report.PeakBytes = s.report.BaselineBytes
	go func() {
		defer close(s.done)
		ticker := time.NewTicker(5 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				s.report.PeakBytes = max(s.report.PeakBytes, memoryRead(rss))
			case <-s.stopCh:
				s.report.PeakBytes = max(s.report.PeakBytes, memoryRead(rss))
				s.report.DeltaBytes = s.report.PeakBytes - s.report.BaselineBytes
				return
			}
		}
	}()
	return s
}
func (s *memorySampler) stop() Memory {
	s.once.Do(func() { close(s.stopCh) })
	<-s.done
	return s.report
}
