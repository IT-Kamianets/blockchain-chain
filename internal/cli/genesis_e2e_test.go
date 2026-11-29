package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// E2EBinaryEnv names the chain binary the end-to-end test starts networks
// with, such as the demod of blockchain-constructor-chain (make build). The
// test is skipped when it is not set.
const E2EBinaryEnv = "BLOCKCHAIN_CHAIN_E2E_BINARY"

type e2e struct {
	t   *testing.T
	bin string
	dir string
}

func (e *e2e) run(args ...string) string {
	e.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, e.bin, args...).CombinedOutput()
	if err != nil {
		e.t.Fatalf("%s %s: %v\n%s", filepath.Base(e.bin), strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func (e *e2e) cli(args ...string) string {
	e.t.Helper()
	code, out, errOut := run(e.t, args...)
	if code != ExitOK {
		e.t.Fatalf("blockchain-chain %s: exit %d\n%s%s", strings.Join(args, " "), code, out, errOut)
	}
	return out
}

// node makes a home with an operator key and returns the home and the
// key's address.
func (e *e2e) node(name, chainID string) (home, addr string) {
	e.t.Helper()
	home = filepath.Join(e.dir, name)
	e.run("init", name, "--chain-id", chainID, "--default-denom", "udemo", "--home", home)
	e.run("keys", "add", "operator", "--keyring-backend", "test", "--home", home)
	addr = e.run("keys", "show", "operator", "-a", "--keyring-backend", "test", "--home", home)
	return home, addr
}

func (e *e2e) copy(from, to string) {
	e.t.Helper()
	bz, err := os.ReadFile(from)
	if err != nil {
		e.t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(to, bz, 0o644); err != nil {
		e.t.Fatal(err)
	}
}

func (e *e2e) write(path, content string) {
	e.t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		e.t.Fatal(err)
	}
}

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// start runs the node of a home on free ports until it has made a few
// blocks, and returns its RPC address. The node stops when the test ends.
func (e *e2e) start(home string) string {
	e.t.Helper()
	cfg := filepath.Join(home, "config", "config.toml")
	bz, err := os.ReadFile(cfg)
	if err != nil {
		e.t.Fatal(err)
	}
	bz = regexp.MustCompile(`(?m)^pprof_laddr = .*$`).ReplaceAll(bz, []byte(`pprof_laddr = ""`))
	if err := os.WriteFile(cfg, bz, 0o644); err != nil {
		e.t.Fatal(err)
	}
	rpc := fmt.Sprintf("tcp://127.0.0.1:%d", freePort(e.t))
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, e.bin, "start", "--home", home, "--minimum-gas-prices", "0udemo",
		"--rpc.laddr", rpc, "--p2p.laddr", fmt.Sprintf("tcp://127.0.0.1:%d", freePort(e.t)), "--grpc.enable=false")
	logFile, err := os.Create(filepath.Join(home, "node.log"))
	if err != nil {
		e.t.Fatal(err)
	}
	cmd.Stdout, cmd.Stderr = logFile, logFile
	if err := cmd.Start(); err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() {
		cancel()
		_ = cmd.Wait()
		logFile.Close()
	})
	url := strings.Replace(rpc, "tcp://", "http://", 1) + "/status"
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		if height(url) >= 3 {
			return rpc
		}
		time.Sleep(time.Second)
	}
	log, _ := os.ReadFile(filepath.Join(home, "node.log"))
	if len(log) > 4000 {
		log = log[len(log)-4000:]
	}
	e.t.Fatalf("the node made no blocks from the generated genesis:\n%s", log)
	return ""
}

func height(url string) int {
	resp, err := http.Get(url) // a local test node
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	var st struct {
		Result struct {
			SyncInfo struct {
				Height string `json:"latest_block_height"`
			} `json:"sync_info"`
		} `json:"result"`
	}
	if json.NewDecoder(resp.Body).Decode(&st) != nil {
		return 0
	}
	var h int
	_, _ = fmt.Sscan(st.Result.SyncInfo.Height, &h)
	return h
}

// TestGenesisStartsAChain builds a testnet genesis from gentxs and a mainnet
// genesis from consensus pubkeys with a real chain binary, then starts a node
// from each and waits for blocks.
func TestGenesisStartsAChain(t *testing.T) {
	bin := os.Getenv(E2EBinaryEnv)
	if bin == "" {
		t.Skipf("set %s to a chain binary (such as the demod of blockchain-constructor-chain) to run", E2EBinaryEnv)
	}
	e := &e2e{t: t, bin: bin, dir: t.TempDir()}

	// Testnet: the coordinator's pre-launch genesis, the validator's gentx,
	// then the final genesis.
	home, founderAddr := e.node("founder", "demo-test-1")
	_, treasuryAddr := e.node("treasury", "demo-test-1")
	specFile := filepath.Join(e.dir, "chain.yaml")
	e.write(specFile, goodSpec+`modules:
  gov: {voting_period: 120s, expedited_voting_period: 60s}
networks:
  testnet:
    chain_id: demo-test-1
    genesis_time: "2026-01-01T00:00:00Z"
    total_supply: "15000000"
    accounts:
      - {name: founder, address: `+founderAddr+`, balance: "10000000"}
      - {name: treasury, address: `+treasuryAddr+`, balance: "5000000"}
    validators:
      - {name: founder, bonded: "1000000", gentx: gentx/founder.json}
    modules:
      gov: {voting_period: 300s}
      staking: {max_validators: 42}
      token: {creator_role: issuer}
`)
	pre := filepath.Join(e.dir, "pre.json")
	if out := e.cli("genesis", "-f", specFile, "-network", "testnet", "-binary", e.bin, "-prelaunch", "-o", pre); !strings.Contains(out, "pre-launch") {
		t.Errorf("prelaunch output: %s", out)
	}
	e.copy(pre, filepath.Join(home, "config", "genesis.json"))
	e.run("genesis", "gentx", "operator", "1000000000000udemo", "--chain-id", "demo-test-1",
		"--keyring-backend", "test", "--home", home)
	gentxs, _ := filepath.Glob(filepath.Join(home, "config", "gentx", "*.json"))
	if len(gentxs) != 1 {
		t.Fatalf("gentx files: %v", gentxs)
	}
	e.copy(gentxs[0], filepath.Join(e.dir, "gentx", "founder.json"))
	final := filepath.Join(e.dir, "genesis.testnet.json")
	if out := e.cli("genesis", "-f", specFile, "-network", "testnet", "-binary", e.bin, "-o", final); !strings.Contains(out, "validators 1 (gentx)") {
		t.Errorf("output: %s", out)
	}
	e.cli("genesis", "-f", specFile, "-network", "testnet", "-binary", e.bin, "-o", final, "-check")
	e.copy(final, filepath.Join(home, "config", "genesis.json"))
	rpc := e.start(home)
	if params := e.run("query", "staking", "params", "--node", rpc, "--output", "json"); !regexp.MustCompile(`"max_validators":\s*42`).MatchString(params) {
		t.Errorf("staking params from chain.yaml not applied: %s", params)
	}
	if gov := e.run("query", "gov", "params", "--node", rpc, "--output", "json"); !regexp.MustCompile(`"voting_period":\s*"(300s|5m0s)"`).MatchString(gov) {
		t.Errorf("gov voting period from chain.yaml not applied: %s", gov)
	}

	// Mainnet: the validator only hands in its consensus pubkey.
	home2, opAddr := e.node("operator", "demo-main-1")
	var key struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal([]byte(e.run("comet", "show-validator", "--home", home2)), &key); err != nil || key.Key == "" {
		t.Fatalf("show-validator: %v", err)
	}
	spec2 := filepath.Join(e.dir, "chain2.yaml")
	e.write(spec2, goodSpec+`networks:
  mainnet:
    chain_id: demo-main-1
    genesis_time: "2026-01-01T00:00:00Z"
    accounts:
      - {name: operator, address: `+opAddr+`, balance: "10000000"}
      - {name: treasury, address: `+treasuryAddr+`, balance: "5000000"}
    validators:
      - {name: operator, bonded: "1000000", pubkey: "`+key.Key+`", moniker: Operator}
`)
	final2 := filepath.Join(e.dir, "genesis.mainnet.json")
	if out := e.cli("genesis", "-f", spec2, "-network", "mainnet", "-binary", e.bin, "-o", final2); !strings.Contains(out, "validators 1 (pubkey)") {
		t.Errorf("output: %s", out)
	}
	e.copy(final2, filepath.Join(home2, "config", "genesis.json"))
	rpc2 := e.start(home2)
	if vals := e.run("query", "staking", "validators", "--node", rpc2, "--output", "json"); !strings.Contains(vals, "BOND_STATUS_BONDED") || !strings.Contains(vals, "Operator") {
		t.Errorf("the pubkey validator is not bonded: %s", vals)
	}
	if infos := e.run("query", "slashing", "signing-infos", "--node", rpc2, "--output", "json"); !strings.Contains(infos, "valcons") {
		t.Errorf("the pubkey validator has no signing info: %s", infos)
	}
}
