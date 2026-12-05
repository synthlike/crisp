module github.com/synthlike/crisp

go 1.27.0

require (
	github.com/BurntSushi/toml v1.6.0
	github.com/synthlike/go-chia v0.0.0-00010101000000-000000000000
	github.com/synthlike/go-clsp v0.0.0-00010101000000-000000000000
	github.com/synthlike/go-clvm v0.0.0
)

require (
	github.com/bits-and-blooms/bitset v1.25.0 // indirect
	github.com/consensys/gnark-crypto v0.22.0 // indirect
	github.com/decred/dcrd/dcrec/secp256k1/v4 v4.4.1 // indirect
	golang.org/x/crypto v0.57.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
)

// go-clvm, go-clsp and go-chia are not published yet; build against the
// sibling checkouts.
replace (
	github.com/synthlike/go-chia => ../go-chia
	github.com/synthlike/go-clsp => ../go-clsp
	github.com/synthlike/go-clvm => ../go-clvm
)
