package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/synthlike/go-chia/bls"
	"github.com/synthlike/go-chia/keys"
	"github.com/synthlike/go-chia/rpc"
	"github.com/synthlike/go-chia/sim"
	"golang.org/x/term"

	"github.com/synthlike/crisp/lang"
	"github.com/synthlike/crisp/lib"
	"github.com/synthlike/crisp/project"
)

// mnemonicVar is the environment variable crisp reads a wallet's
// mnemonic from. It never reads keys from a file.
const mnemonicVar = "CRISP_MNEMONIC"

// netPoll is how often crisp asks a node whether a block has come;
// tests shorten it.
var netPoll time.Duration

// netFlags are the flags of the commands that use a network.
type netFlags struct {
	name, rpc        *string
	broadcast, allow *bool
}

func addNetFlags(fs *flag.FlagSet, needNetwork bool) netFlags {
	what := "run on a Chia network, testnet11 or mainnet, instead of in a new sim"
	if needNetwork {
		what = "the network to send to, testnet11 or mainnet; a bundle file's own by default"
	}
	return netFlags{
		name:      fs.String("network", "", what),
		rpc:       fs.String("rpc", "", "the full node RPC endpoint to use; coinset.org's by default"),
		broadcast: fs.Bool("broadcast", false, "send the bundles that validate; without it, nothing is sent"),
		allow:     fs.Bool("mainnet", false, "allow -broadcast on mainnet"),
	}
}

// net is the network the flags name, reporting to stdout, or nil for
// none. A usage error gives exit code 2.
func (f netFlags) net(stdout io.Writer) (*lib.Net, error) {
	if *f.name == "" {
		if *f.broadcast || *f.rpc != "" {
			return nil, usageErr("-broadcast and -rpc need -network: without it, crisp run uses a new sim")
		}
		return nil, nil
	}
	nw, ok := lib.Networks[*f.name]
	if !ok {
		return nil, usageErr(fmt.Sprintf("unknown network %q: use testnet11 or mainnet", *f.name))
	}
	if nw.Name == "mainnet" && *f.broadcast && !*f.allow {
		return nil, usageErr("-broadcast on mainnet spends real XCH: add -mainnet to allow it")
	}
	url := rpc.Testnet11URL
	if nw.Name == "mainnet" {
		url = rpc.MainnetURL
	}
	if *f.rpc != "" {
		url = *f.rpc
	}
	client := rpc.New(url, rpc.WithHTTPClient(&http.Client{Timeout: 30 * time.Second}),
		rpc.WithHeader("User-Agent", "crisp"))
	return &lib.Net{Client: client, Network: nw, Broadcast: *f.broadcast, Report: stdout, Poll: netPoll}, nil
}

type usageErr string

func (e usageErr) Error() string { return string(e) }

// exitCode is 2 for a usage error, and 1 for another.
func exitCode(err error) int {
	var u usageErr
	if errors.As(err, &u) {
		return 2
	}
	return 1
}

func runCmd(args []string, stdout, stderr io.Writer) int {
	fs := flags("run", stderr)
	nf := addNetFlags(fs, false)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() < 1 {
		fmt.Fprint(stderr, "usage: crisp run [-network testnet11|mainnet [-rpc url] [-broadcast [-mainnet]]] <script> [arg...]\n")
		return 2
	}
	n, err := nf.net(stdout)
	if err != nil {
		fmt.Fprintf(stderr, "crisp: %v\n", err)
		return exitCode(err)
	}
	var c lang.Value = lib.Sim{S: sim.New()}
	if n != nil {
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
	lib.InstallBundles(in)
	lib.InstallWallet(in, func() (bls.SecretKey, error) { return walletMaster(n == nil, stderr) })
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

// readMnemonic asks for a mnemonic on the terminal, without showing what
// is typed. Tests replace it.
var readMnemonic = func(prompt io.Writer) (string, error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return "", errors.New("no terminal to ask on")
	}
	fmt.Fprint(prompt, "Your wallet's mnemonic (it won't be shown): ")
	b, err := term.ReadPassword(fd)
	fmt.Fprintln(prompt)
	return string(b), err
}

// walletMaster is the master key of the wallet whose mnemonic is in
// CRISP_MNEMONIC, or, without one, that crisp asks for on the terminal.
// A sim run without one uses a test wallet instead of asking.
func walletMaster(inSim bool, prompt io.Writer) (bls.SecretKey, error) {
	words := strings.Join(strings.Fields(os.Getenv(mnemonicVar)), " ")
	if words == "" && inSim {
		return lib.TestWalletKey()
	}
	if words == "" {
		typed, err := readMnemonic(prompt)
		if err != nil {
			return bls.SecretKey{}, fmt.Errorf("wallet/key: set %s to your wallet's mnemonic, or run crisp on a terminal to type it (%v)", mnemonicVar, err)
		}
		words = strings.Join(strings.Fields(typed), " ")
	}
	sk, err := keys.MasterFromMnemonic(words)
	if err != nil {
		// the error could quote a word; say only that it's wrong
		return bls.SecretKey{}, errors.New("wallet/key: that is not a valid mnemonic")
	}
	return sk, nil
}
