package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/synthlike/go-chia/bls"
	"github.com/synthlike/go-chia/keys"
	"github.com/synthlike/go-chia/network"
	"github.com/synthlike/go-chia/rpc"
	"github.com/synthlike/go-chia/sim"

	"github.com/synthlike/crisp/lang"
	"github.com/synthlike/crisp/lib"
	"github.com/synthlike/crisp/project"
)

// mnemonicVar is the environment variable crisp run reads a wallet's
// mnemonic from. It never reads keys from a file.
const mnemonicVar = "CRISP_MNEMONIC"

// netPoll is how often crisp run asks a node whether a block has come;
// tests shorten it.
var netPoll time.Duration

func runCmd(args []string, stdout, stderr io.Writer) int {
	fs := flags("run", stderr)
	netName := fs.String("network", "", "run on a Chia network, testnet11 or mainnet, instead of in a new sim")
	rpcURL := fs.String("rpc", "", "the full node RPC endpoint to use with -network; coinset.org's by default")
	broadcast := fs.Bool("broadcast", false, "send the bundles that validate to the network; without it, a network run sends nothing")
	allowMainnet := fs.Bool("mainnet", false, "allow -broadcast on mainnet")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() < 1 {
		fmt.Fprint(stderr, "usage: crisp run [-network testnet11|mainnet [-rpc url] [-broadcast [-mainnet]]] <script> [arg...]\n")
		return 2
	}

	var c lang.Value
	var n *lib.Net
	if *netName == "" {
		if *broadcast || *rpcURL != "" {
			fmt.Fprint(stderr, "crisp: -broadcast and -rpc need -network: without it, crisp run uses a new sim\n")
			return 2
		}
		c = lib.Sim{S: sim.New()}
	} else {
		var nw network.Network
		var url string
		switch *netName {
		case "testnet11":
			nw, url = network.Testnet11, rpc.Testnet11URL
		case "mainnet":
			nw, url = network.Mainnet, rpc.MainnetURL
			if *broadcast && !*allowMainnet {
				fmt.Fprint(stderr, "crisp: -broadcast on mainnet spends real XCH: add -mainnet to allow it\n")
				return 2
			}
		default:
			fmt.Fprintf(stderr, "crisp: unknown network %q: use testnet11 or mainnet\n", *netName)
			return 2
		}
		if *rpcURL != "" {
			url = *rpcURL
		}
		client := rpc.New(url, rpc.WithHTTPClient(&http.Client{Timeout: 30 * time.Second}),
			rpc.WithHeader("User-Agent", "crisp"))
		n = &lib.Net{Client: client, Network: nw, Broadcast: *broadcast, Report: stdout, Poll: netPoll}
		c = n
	}

	path := fs.Arg(0)
	src, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintf(stderr, "crisp: %v\n", err)
		return 1
	}
	in := lang.New()
	in.Out = stdout
	in.Dir = "."
	if root, err := project.FindRoot(filepath.Dir(path)); err == nil {
		in.Dir = root
	}
	lib.Install(in)
	lib.InstallWallet(in, func() (bls.SecretKey, error) { return walletMaster(n == nil) })
	in.Define("chain", c)
	scriptArgs := make([]lang.Value, fs.NArg()-1)
	for i, a := range fs.Args()[1:] {
		scriptArgs[i] = lang.String(a)
	}
	in.Define("args", lang.List(scriptArgs...))

	if _, err := in.Load(path, string(src)); err != nil {
		fmt.Fprintf(stderr, "crisp: %v\n", err)
		return 1
	}
	if n != nil && !n.Broadcast && n.Pushed > 0 {
		fmt.Fprintf(stdout, "\nDry run: %d %s validated against %s; nothing was sent. Add -broadcast to send %s.\n",
			n.Pushed, plural(n.Pushed, "bundle", "bundles"), n.Network.Name, plural(n.Pushed, "it", "them"))
	}
	return 0
}

// walletMaster is the master key of the wallet whose mnemonic is in
// CRISP_MNEMONIC. Without one, a sim run uses a test wallet, and a
// network run fails.
func walletMaster(inSim bool) (bls.SecretKey, error) {
	words := strings.Join(strings.Fields(os.Getenv(mnemonicVar)), " ")
	switch {
	case words != "":
		sk, err := keys.MasterFromMnemonic(words)
		if err != nil {
			// the error could quote a word; say only where it came from
			return bls.SecretKey{}, fmt.Errorf("wallet/key: %s is not a valid mnemonic", mnemonicVar)
		}
		return sk, nil
	case inSim:
		return lib.TestWalletKey()
	}
	return bls.SecretKey{}, errors.New("wallet/key: set " + mnemonicVar + " to your wallet's mnemonic (crisp never reads keys from a file)")
}
