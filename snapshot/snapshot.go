// Package snapshot records what each test costs in a project's
// .crisp-snapshot, and compares a run with it, as crisp snapshot does.
//
// A snapshot has a line per test, in the order the tests run:
//
//	test/swap.crisp:alice buys tokens with XCH (cost: 154382057)
//	test/swap.crisp:alice buys tokens with XCH::trade (cost: 83437157)
//	test/pair.crisp:any trade on any pool ... (runs: 100, μ: 39155, ~: 20380)
//
// A test's line is followed by a line for each part of its cost that
// (measure "label" expr) recorded, keyed test::label. A property test's
// line gives its runs and their mean and median cost; it is compared by
// its mean.
package snapshot

import (
	"bufio"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/synthlike/crisp/runner"
)

// File is the snapshot's name, in the project root.
const File = ".crisp-snapshot"

// Seed is the seed property tests draw from when a snapshot is taken,
// so that their costs are the same from one snapshot to the next.
const Seed = 1

// Entry is a line of a snapshot: a test, or a measured part of one, and
// what it cost.
type Entry struct {
	// Key is file:test, or file:test::label for a measure.
	Key string
	// Cost is the cost, or a property test's mean cost.
	Cost uint64
	// Runs and Median are a property test's; Runs is 0 for any other.
	Runs   int
	Median uint64
}

func (e Entry) String() string {
	if e.Runs > 0 {
		return fmt.Sprintf("%s (runs: %d, μ: %d, ~: %d)", e.Key, e.Runs, e.Cost, e.Median)
	}
	return fmt.Sprintf("%s (cost: %d)", e.Key, e.Cost)
}

// Entries are the entries of a run's results. It is an error if a test
// failed: a failing test's cost says nothing.
func Entries(results []runner.Result) ([]Entry, error) {
	var es []Entry
	var failed []string
	for _, r := range results {
		key := r.File + ":" + r.Test
		if !r.Passed {
			failed = append(failed, key)
			continue
		}
		if r.Property {
			es = append(es, Entry{Key: key, Cost: r.Mean(), Runs: len(r.Costs), Median: r.Median()})
			continue
		}
		es = append(es, Entry{Key: key, Cost: r.Cost})
		for _, m := range r.Measures {
			es = append(es, Entry{Key: key + "::" + m.Label, Cost: m.Cost})
		}
	}
	if len(failed) > 0 {
		return nil, fmt.Errorf("%d %s failed, so there is no snapshot: %s", len(failed), plural(len(failed), "test", "tests"), strings.Join(failed, "; "))
	}
	return es, nil
}

// Format is the text of a snapshot of es.
func Format(es []Entry) string {
	var sb strings.Builder
	for _, e := range es {
		sb.WriteString(e.String() + "\n")
	}
	return sb.String()
}

var line = regexp.MustCompile(`^(.+) \((?:cost: (\d+)|runs: (\d+), μ: (\d+), ~: (\d+))\)$`)

// Parse reads a snapshot's text.
func Parse(text string) ([]Entry, error) {
	var es []Entry
	sc := bufio.NewScanner(strings.NewReader(text))
	sc.Buffer(nil, 1<<20)
	for n := 1; sc.Scan(); n++ {
		l := sc.Text()
		if strings.TrimSpace(l) == "" {
			continue
		}
		m := line.FindStringSubmatch(l)
		if m == nil {
			return nil, fmt.Errorf("line %d: %q is not a test and its cost", n, l)
		}
		e := Entry{Key: m[1]}
		if m[2] != "" {
			e.Cost, _ = strconv.ParseUint(m[2], 10, 64)
		} else {
			e.Runs, _ = strconv.Atoi(m[3])
			e.Cost, _ = strconv.ParseUint(m[4], 10, 64)
			e.Median, _ = strconv.ParseUint(m[5], 10, 64)
		}
		es = append(es, e)
	}
	return es, sc.Err()
}

// Read reads the snapshot in root; none, without an error, if there is
// no snapshot.
func Read(root string) ([]Entry, error) {
	text, err := os.ReadFile(filepath.Join(root, File))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	es, err := Parse(string(text))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", File, err)
	}
	return es, nil
}

// Write writes es as the snapshot in root.
func Write(root string, es []Entry) error {
	return os.WriteFile(filepath.Join(root, File), []byte(Format(es)), 0o644)
}

// Merge is old with the entries of new in place of theirs, for a run of
// some tests only: an entry of new whose test has entries in old
// replaces them where they were, and the rest are added at the end.
func Merge(old, new []Entry) []Entry {
	ran := map[string]bool{}
	for _, e := range new {
		ran[test(e.Key)] = true
	}
	var out []Entry
	added := map[string]bool{}
	for _, e := range old {
		t := test(e.Key)
		if !ran[t] {
			out = append(out, e)
			continue
		}
		if !added[t] {
			added[t] = true
			for _, n := range new {
				if test(n.Key) == t {
					out = append(out, n)
				}
			}
		}
	}
	for _, n := range new {
		if !added[test(n.Key)] {
			out = append(out, n)
		}
	}
	return out
}

// test is the test of an entry's key: the key less a measure's label.
func test(key string) string {
	if i := strings.LastIndex(key, "::"); i >= 0 {
		return key[:i]
	}
	return key
}

// Change is an entry whose cost differs between two snapshots, or which
// one of them lacks.
type Change struct {
	Key      string
	Old, New uint64
	// Added and Removed mark an entry only the new snapshot has, or only
	// the old.
	Added, Removed bool
	// Property marks a property test's mean cost.
	Property bool
}

// Percent is the change as a percentage of the old cost.
func (c Change) Percent() float64 {
	if c.Old == 0 {
		if c.New == 0 {
			return 0
		}
		return math.Inf(1)
	}
	return (float64(c.New) - float64(c.Old)) / float64(c.Old) * 100
}

func (c Change) String() string {
	what := "cost"
	if c.Property {
		what = "μ"
	}
	switch {
	case c.Added:
		return fmt.Sprintf("%s (%s: %d, new)", c.Key, what, c.New)
	case c.Removed:
		return fmt.Sprintf("%s (%s: %d, gone)", c.Key, what, c.Old)
	}
	d := int64(c.New) - int64(c.Old)
	pct := "new cost"
	if c.Old != 0 {
		pct = fmt.Sprintf("%+.3f%%", c.Percent())
	}
	return fmt.Sprintf("%s (%s: %d → %d, %+d, %s)", c.Key, what, c.Old, c.New, d, pct)
}

// Compare lists what changed from old to new: entries whose cost moved
// by more than tolerance percent, and entries only one of them has. With
// only, it compares just the tests new has, as for a run of some tests.
func Compare(old, new []Entry, tolerance float64, only bool) []Change {
	olds := map[string]Entry{}
	for _, e := range old {
		olds[e.Key] = e
	}
	news := map[string]Entry{}
	ran := map[string]bool{}
	var cs []Change
	for _, n := range new {
		news[n.Key] = n
		ran[test(n.Key)] = true
		o, ok := olds[n.Key]
		if !ok {
			cs = append(cs, Change{Key: n.Key, New: n.Cost, Added: true, Property: n.Runs > 0})
			continue
		}
		c := Change{Key: n.Key, Old: o.Cost, New: n.Cost, Property: n.Runs > 0}
		if o.Cost != n.Cost && math.Abs(c.Percent()) > tolerance {
			cs = append(cs, c)
		}
	}
	for _, o := range old {
		if _, ok := news[o.Key]; !ok && (!only || ran[test(o.Key)]) {
			cs = append(cs, Change{Key: o.Key, Old: o.Cost, Removed: true, Property: o.Runs > 0})
		}
	}
	return cs
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
