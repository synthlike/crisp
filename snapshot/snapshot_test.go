package snapshot

import (
	"reflect"
	"strings"
	"testing"

	"github.com/synthlike/crisp/lang"
	"github.com/synthlike/crisp/runner"
)

func TestEntriesFormatParse(t *testing.T) {
	results := []runner.Result{
		{File: "test/a.crisp", Test: "plain", Passed: true, Cost: 100},
		{File: "test/a.crisp", Test: "measured", Passed: true, Cost: 300,
			Measures: []lang.Measure{{Label: "trade", Cost: 120}, {Label: "refund", Cost: 80}}},
		{File: "test/b.crisp", Test: "any amount: (x)", Passed: true, Property: true, Costs: []uint64{10, 30, 20}},
	}
	es, err := Entries(results)
	if err != nil {
		t.Fatal(err)
	}
	text := Format(es)
	want := `test/a.crisp:plain (cost: 100)
test/a.crisp:measured (cost: 300)
test/a.crisp:measured::trade (cost: 120)
test/a.crisp:measured::refund (cost: 80)
test/b.crisp:any amount: (x) (runs: 3, μ: 20, ~: 20)
`
	if text != want {
		t.Errorf("format:\n%s\nwant:\n%s", text, want)
	}
	back, err := Parse(text)
	if err != nil || !reflect.DeepEqual(back, es) {
		t.Errorf("parse: %v\n%+v\nwant %+v", err, back, es)
	}
	if _, err := Parse("test/a.crisp:plain cost 100\n"); err == nil || !strings.Contains(err.Error(), "line 1") {
		t.Errorf("parse of a bad line: %v", err)
	}

	results[1].Passed = false
	if _, err := Entries(results); err == nil || !strings.Contains(err.Error(), "test/a.crisp:measured") {
		t.Errorf("a failed test: %v", err)
	}
}

func TestCompare(t *testing.T) {
	old := []Entry{{Key: "f:a", Cost: 1000}, {Key: "f:a::x", Cost: 400}, {Key: "f:b", Cost: 50},
		{Key: "f:gone", Cost: 7}, {Key: "f:p", Cost: 100, Runs: 10, Median: 90}}
	new := []Entry{{Key: "f:a", Cost: 1005}, {Key: "f:a::x", Cost: 500}, {Key: "f:b", Cost: 50},
		{Key: "f:new", Cost: 9}, {Key: "f:p", Cost: 90, Runs: 10, Median: 90}}
	got := func(cs []Change) string {
		var s []string
		for _, c := range cs {
			s = append(s, c.String())
		}
		return strings.Join(s, "\n")
	}
	want := `f:a (cost: 1000 → 1005, +5, +0.500%)
f:a::x (cost: 400 → 500, +100, +25.000%)
f:new (cost: 9, new)
f:p (μ: 100 → 90, -10, -10.000%)
f:gone (cost: 7, gone)`
	if g := got(Compare(old, new, 0, false)); g != want {
		t.Errorf("compare:\n%s\nwant:\n%s", g, want)
	}
	// within 1%, f:a doesn't count
	if g := got(Compare(old, new, 1, false)); strings.Contains(g, "f:a (") {
		t.Errorf("tolerance 1:\n%s", g)
	}
	// a run of some tests doesn't report the others as gone
	if g := got(Compare(old, []Entry{{Key: "f:b", Cost: 50}}, 0, true)); g != "" {
		t.Errorf("some tests:\n%s", g)
	}
	// a test that ran without its old measure: gone
	if g := got(Compare(old, []Entry{{Key: "f:a", Cost: 1000}}, 0, true)); g != "f:a::x (cost: 400, gone)" {
		t.Errorf("a measure gone:\n%s", g)
	}
}

func TestMerge(t *testing.T) {
	old := []Entry{{Key: "f:a", Cost: 1}, {Key: "f:a::x", Cost: 2}, {Key: "f:b", Cost: 3}, {Key: "f:c", Cost: 4}}
	new := []Entry{{Key: "f:a", Cost: 10}, {Key: "f:d", Cost: 40}}
	var keys []string
	for _, e := range Merge(old, new) {
		keys = append(keys, e.String())
	}
	want := "f:a (cost: 10), f:b (cost: 3), f:c (cost: 4), f:d (cost: 40)"
	if got := strings.Join(keys, ", "); got != want {
		t.Errorf("merge: %s\nwant %s", got, want)
	}
}
