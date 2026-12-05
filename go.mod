module github.com/synthlike/crisp

go 1.27.0

require (
	github.com/synthlike/go-chia v0.0.0
	github.com/synthlike/go-clsp v0.0.0
	github.com/synthlike/go-clvm v0.0.0
)

// go-clvm, go-clsp and go-chia are not published yet; build against the
// sibling checkouts.
replace (
	github.com/synthlike/go-chia => ../go-chia
	github.com/synthlike/go-clsp => ../go-clsp
	github.com/synthlike/go-clvm => ../go-clvm
)
