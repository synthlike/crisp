package vendoring

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Source is where puzzles are copied from.
type Source struct {
	// Dir is the folder holding its files.
	Dir string
	// Name is what the record calls it: the folder's absolute path, or
	// the repository's URL.
	Name string
	// Commit is the commit Dir is at, if it is in a git repository.
	Commit string
}

// Open opens from: a folder, or a git URL, optionally followed by
// @commit (a commit, tag or branch). A URL is cloned into cache once,
// and fetched again only when it has no commit, or a commit the clone
// doesn't have; with no commit, the remote's default branch is used.
func Open(from, cache string) (Source, error) {
	if info, err := os.Stat(from); err == nil && info.IsDir() {
		dir, err := filepath.Abs(from)
		if err != nil {
			return Source{}, err
		}
		s := Source{Dir: dir, Name: dir}
		if out, err := git(dir, "rev-parse", "HEAD"); err == nil {
			s.Commit = out
		}
		return s, nil
	}
	if !isURL(from) {
		return Source{}, fmt.Errorf("%s is neither a folder nor a git URL", from)
	}
	url, rev := splitRev(from)
	dir := filepath.Join(cache, cacheName(url))
	fetched := false
	if _, err := os.Stat(filepath.Join(dir, ".git")); errors.Is(err, fs.ErrNotExist) {
		if err := os.MkdirAll(cache, 0o755); err != nil {
			return Source{}, err
		}
		// clone beside it and rename, so an interrupted clone isn't used
		tmp, err := os.MkdirTemp(cache, ".clone-")
		if err != nil {
			return Source{}, err
		}
		defer os.RemoveAll(tmp)
		if _, err := git(cache, "clone", "--quiet", "--no-checkout", url, tmp); err != nil {
			return Source{}, err
		}
		if err := os.Rename(tmp, dir); err != nil {
			return Source{}, err
		}
		fetched = true
	} else if err != nil {
		return Source{}, err
	}
	commit, err := resolve(dir, rev)
	if err != nil && !fetched {
		if _, ferr := git(dir, "fetch", "--quiet", "--tags", "origin"); ferr != nil {
			return Source{}, ferr
		}
		fetched = true
		commit, err = resolve(dir, rev)
	}
	if rev == "" && !fetched {
		// the default branch may have moved since the clone
		if _, err := git(dir, "fetch", "--quiet", "--tags", "origin"); err != nil {
			return Source{}, err
		}
		commit, err = resolve(dir, rev)
	}
	if err != nil {
		if rev == "" {
			return Source{}, fmt.Errorf("%s: can't find its default branch: %w", url, err)
		}
		return Source{}, fmt.Errorf("%s has no commit, tag or branch %s", url, rev)
	}
	if _, err := git(dir, "checkout", "--quiet", "--detach", commit); err != nil {
		return Source{}, err
	}
	return Source{Dir: dir, Name: url, Commit: commit}, nil
}

// resolve is the commit rev names in the clone at dir: the remote's
// branch of that name, or else a commit or tag; or the remote's default
// branch if rev is empty.
func resolve(dir, rev string) (string, error) {
	if rev == "" {
		return git(dir, "rev-parse", "--verify", "--quiet", "refs/remotes/origin/HEAD^{commit}")
	}
	if c, err := git(dir, "rev-parse", "--verify", "--quiet", "refs/remotes/origin/"+rev+"^{commit}"); err == nil {
		return c, nil
	}
	return git(dir, "rev-parse", "--verify", "--quiet", rev+"^{commit}")
}

// isURL says whether from looks like a git URL: scheme://..., or
// git@host:path.
func isURL(from string) bool {
	return strings.Contains(from, "://") || strings.HasPrefix(from, "git@")
}

// splitRev splits a URL's @rev from it: an @ after the URL's last slash,
// and not git@'s.
func splitRev(from string) (url, rev string) {
	skip := 0
	if strings.HasPrefix(from, "git@") {
		skip = len("git@")
	}
	i := strings.LastIndex(from[skip:], "@")
	if i < 0 || i+skip < strings.LastIndex(from, "/") {
		return from, ""
	}
	i += skip
	return from[:i], from[i+1:]
}

// cacheName is a folder name for url's clone: readable, with a hash so
// that URLs differing only in punctuation don't share one.
func cacheName(url string) string {
	name := url
	if i := strings.Index(name, "://"); i >= 0 {
		name = name[i+3:]
	}
	name = strings.TrimSuffix(strings.TrimSuffix(name, "/"), ".git")
	name = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, name)
	sum := sha256.Sum256([]byte(url))
	return fmt.Sprintf("%s-%x", strings.Trim(name, "_."), sum[:4])
}

// modified are the paths, relative to s.Dir, that differ from s.Commit
// or aren't in it.
func (s Source) modified(paths []string) (map[string]bool, error) {
	mod := map[string]bool{}
	if s.Commit == "" {
		return mod, nil
	}
	// both list paths relative to s.Dir
	changed, err := git(s.Dir, append([]string{"diff", "--name-only", "--relative", "HEAD", "--"}, paths...)...)
	if err != nil {
		return nil, err
	}
	untracked, err := git(s.Dir, append([]string{"ls-files", "--others", "--"}, paths...)...)
	if err != nil {
		return nil, err
	}
	for _, p := range strings.Fields(changed + "\n" + untracked) {
		mod[p] = true
	}
	return mod, nil
}

// git runs git in dir, returning its output trimmed.
func git(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok && len(ee.Stderr) > 0 {
			return "", fmt.Errorf("git %s: %s", strings.Join(args, " "), strings.TrimSpace(string(ee.Stderr)))
		}
		return "", fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return strings.TrimSpace(string(out)), nil
}

// defaultCache is where git URLs are cloned: crisp/sources in the user's
// cache directory.
func defaultCache() (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "crisp", "sources"), nil
}
