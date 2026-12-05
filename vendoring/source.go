package vendoring

import (
	"fmt"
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

// Open opens from, a folder. cache is unused for now.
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
	return Source{}, fmt.Errorf("%s is not a folder", from)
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
