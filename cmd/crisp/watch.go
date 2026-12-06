package main

import (
	"io/fs"
	"maps"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// stamp is what watching notices of a file: its size and when it was
// last written.
type stamp struct {
	size int64
	mod  time.Time
}

// watched are the files of a project whose changes rerun the tests:
// puzzles, include files, crisp files and crisp.toml, outside out/ and
// hidden folders.
func watched(root string) map[string]stamp {
	files := map[string]stamp{}
	filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if path != root && (strings.HasPrefix(name, ".") || name == "out" || name == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		switch filepath.Ext(name) {
		case ".clsp", ".clib", ".clvm", ".crisp", ".toml":
		default:
			return nil
		}
		if info, err := d.Info(); err == nil {
			files[path] = stamp{info.Size(), info.ModTime()}
		}
		return nil
	})
	return files
}

// changes are the files of now that differ from before, or that one of
// them lacks, relative to root and sorted.
func changes(root string, before, now map[string]stamp) []string {
	var out []string
	for path, s := range now {
		if b, ok := before[path]; !ok || b != s {
			out = append(out, path)
		}
	}
	for path := range before {
		if _, ok := now[path]; !ok {
			out = append(out, path)
		}
	}
	for i, p := range out {
		if rel, err := filepath.Rel(root, p); err == nil {
			out[i] = rel
		}
	}
	slices.Sort(out)
	return out
}

// watch calls run once, then again each time the project's files change,
// checking every interval, until stop is closed. A change is run once
// the files stop changing, so that an editor's several writes count as
// one.
func watch(root string, every time.Duration, stop <-chan struct{}, run func(changed []string)) {
	run(nil)
	last := watched(root)
	for {
		select {
		case <-stop:
			return
		case <-time.After(every):
		}
		now := watched(root)
		if maps.Equal(now, last) {
			continue
		}
		// wait for the writes to settle
		for {
			select {
			case <-stop:
				return
			case <-time.After(every):
			}
			next := watched(root)
			if maps.Equal(next, now) {
				break
			}
			now = next
		}
		changed := changes(root, last, now)
		last = now
		run(changed)
	}
}

// interrupted is closed on an interrupt.
func interrupted() <-chan struct{} {
	stop := make(chan struct{})
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	go func() {
		<-sig
		close(stop)
	}()
	return stop
}
