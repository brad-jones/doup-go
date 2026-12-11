package src

import (
	"log/slog"
	"time"
)

// progressLogEvery is how often a download's progress is logged.
const progressLogEvery = time.Second

// Progress is how far a download has got, see Options.Progress.
type Progress struct {
	// Package is the package being downloaded, see Package.String.
	Package string
	// Version is the version being downloaded.
	Version string
	// Done is the bytes downloaded so far.
	Done uint64
	// Total is the size of the download in bytes, 0 when it's unknown.
	Total uint64
	// Finished is true once the download is over, whether it succeeded or not.
	Finished bool
}

// progressTracker reports the progress of one download: as Progress & as log events, throttled.
type progressTracker struct {
	logger   *slog.Logger
	callback func(Progress)
	progress Progress
	started  time.Time
	logged   time.Time
}

func startProgress(logger *slog.Logger, callback func(Progress), pkg, version string, total uint64) *progressTracker {
	now := time.Now()
	t := &progressTracker{
		logger:   logger.With("package", pkg, "version", version),
		callback: callback,
		progress: Progress{Package: pkg, Version: version, Total: total},
		started:  now,
		logged:   now,
	}
	if total > 0 {
		t.logger.Info("downloading", "size", total)
	} else {
		t.logger.Info("downloading")
	}
	t.report()
	return t
}

// advance records n more bytes downloaded.
func (t *progressTracker) advance(n uint64) {
	t.progress.Done += n
	t.report()
	if time.Since(t.logged) < progressLogEvery {
		return
	}
	t.logged = time.Now()
	if total := t.progress.Total; total > 0 {
		t.logger.Debug("downloading", "done", t.progress.Done, "total", total, "percent", t.progress.Done*100/total)
	} else {
		t.logger.Debug("downloading", "done", t.progress.Done)
	}
}

// finish records that the download is over, err being why it failed.
func (t *progressTracker) finish(err error) {
	t.progress.Finished = true
	t.report()
	if err == nil {
		t.logger.Info("downloaded", "size", t.progress.Done, "elapsed", time.Since(t.started))
	}
}

func (t *progressTracker) report() {
	if t.callback != nil {
		t.callback(t.progress)
	}
}
