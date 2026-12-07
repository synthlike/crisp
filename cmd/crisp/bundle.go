package main

import (
	"errors"
	"fmt"
	"io"

	"github.com/synthlike/go-chia/bls"
	"github.com/synthlike/go-chia/keys"
	"github.com/synthlike/go-chia/network"
	"github.com/synthlike/go-chia/sign"
	"github.com/synthlike/go-chia/sim"

	"github.com/synthlike/crisp/lang"
	"github.com/synthlike/crisp/lib"
)

// bundleNetwork is the network a bundle file is for: the one -network
// names, which must agree with the file's own, or the file's.
func bundleNetwork(f *lib.BundleFile, flag string) (network.Network, error) {
	name := flag
	switch {
	case flag != "" && f.Network != "" && flag != f.Network:
		return network.Network{}, fmt.Errorf("the bundle is for %s, not %s", f.Network, flag)
	case name == "":
		name = f.Network
	}
	if name == "" {
		return network.Network{}, usageErr("the file doesn't say which network it is for: give -network testnet11 or mainnet")
	}
	nw, ok := lib.Networks[name]
	if !ok {
		return network.Network{}, usageErr(fmt.Sprintf("unknown network %q: use testnet11 or mainnet", name))
	}
	return nw, nil
}

func signCmd(args []string, stdout, stderr io.Writer) int {
	fs := flags("sign", stderr)
	netName := fs.String("network", "", "the network the bundle is for, if the file doesn't say")
	count := fs.Uint("keys", 100, "how many of the wallet's keys to try, from index 0")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprint(stderr, "usage: crisp sign [-network testnet11|mainnet] [-keys n] <bundle.json>\n")
		return 2
	}
	path := fs.Arg(0)
	code, err := signFile(path, *netName, *count, stdout, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "crisp: %v\n", err)
	}
	return code
}

func signFile(path, netName string, count uint, stdout, stderr io.Writer) (int, error) {
	f, err := lib.ReadBundleFile(path)
	if err != nil {
		return 1, err
	}
	nw, err := bundleNetwork(f, netName)
	if err != nil {
		return exitCode(err), err
	}
	conds, err := lib.Check(f.SpendBundle, nw)
	if err != nil {
		return 1, fmt.Errorf("the bundle doesn't validate, so crisp won't sign it: %s", reason(err))
	}
	lib.Describe(stdout, nw, f.SpendBundle, conds, "to sign")
	missing, err := f.Missing(nw)
	if err != nil {
		return 1, err
	}
	if len(missing) == 0 {
		fmt.Fprintln(stdout, "\nIt has every signature it needs.")
		return 0, nil
	}
	master, err := walletMaster(false, stderr)
	if err != nil {
		return 1, err
	}
	var ks []bls.SecretKey
	for i := range uint32(count) {
		ks = append(ks, keys.WalletUnhardened(master, i), keys.Wallet(master, i))
	}
	added, err := f.Sign(ks, nw)
	if err != nil {
		return 1, err
	}
	if added == 0 {
		return 1, fmt.Errorf("none of the first %d keys of this wallet signs for this bundle: it needs %s", count, publicKeys(missing))
	}
	f.Network = nw.Name
	if err := f.Write(path); err != nil {
		return 1, err
	}
	if missing, err = f.Missing(nw); err != nil {
		return 1, err
	}
	fmt.Fprintf(stdout, "\nAdded %d %s to %s.\n", added, plural(added, "signature", "signatures"), path)
	if len(missing) > 0 {
		fmt.Fprintf(stdout, "It still needs %d: %s\n", len(missing), publicKeys(missing))
	} else {
		fmt.Fprintf(stdout, "It has every signature it needs: send it with crisp push %s\n", path)
	}
	return 0, nil
}

// publicKeys says whose signatures reqs are: each key, and the coin
// whose spend asks for it.
func publicKeys(reqs []sign.Required) string {
	s := ""
	for i, r := range reqs {
		if i > 0 {
			s += ", "
		}
		s += fmt.Sprintf("0x%s (for coin %s)", r.PublicKey.String(), r.Coin.ID())
	}
	return s
}

// reason is a validation error's code, or its message.
func reason(err error) string {
	if c := sim.ErrorCode(err); c != 0 {
		return c.String()
	}
	return err.Error()
}

func pushCmd(args []string, stdout, stderr io.Writer) int {
	fs := flags("push", stderr)
	nf := addNetFlags(fs, true)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprint(stderr, "usage: crisp push [-network testnet11|mainnet] [-rpc url] [-broadcast [-mainnet]] <bundle.json>\n")
		return 2
	}
	code, err := pushFile(fs.Arg(0), nf, stdout)
	if err != nil {
		fmt.Fprintf(stderr, "crisp: %v\n", err)
	}
	return code
}

func pushFile(path string, nf netFlags, stdout io.Writer) (int, error) {
	f, err := lib.ReadBundleFile(path)
	if err != nil {
		return 1, err
	}
	nw, err := bundleNetwork(f, *nf.name)
	if err != nil {
		return exitCode(err), err
	}
	*nf.name = nw.Name
	n, err := nf.net(stdout)
	if err != nil {
		return exitCode(err), err
	}
	if len(f.Signatures) == 0 && f.SpendBundle.AggregatedSignature.Bytes() != bls.Aggregate().Bytes() {
		// a bundle signed elsewhere: its signature must cover it all
		if err := sign.Verify(f.SpendBundle, nw); err != nil {
			return 1, fmt.Errorf("its signature doesn't verify: %v", err)
		}
	} else {
		missing, err := f.Missing(nw)
		if err != nil {
			return 1, err
		}
		if len(missing) > 0 {
			return 1, fmt.Errorf("it still needs %d %s, from %s: add them with crisp sign %s",
				len(missing), plural(len(missing), "signature", "signatures"), publicKeys(missing), path)
		}
	}
	v, err := n.Push(f.SpendBundle)
	if err != nil {
		return 1, err
	}
	if !v.Ok {
		return 1, errors.New("the bundle was turned down: " + lang.Format(v.Value))
	}
	if !n.Broadcast {
		fmt.Fprintf(stdout, "\nDry run: the bundle validated against %s; nothing was sent. Add -broadcast to send it.\n", nw.Name)
	}
	return 0, nil
}
