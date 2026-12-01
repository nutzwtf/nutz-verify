package epoch_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/nutzwtf/nutz-verify/chain"
	"github.com/nutzwtf/nutz-verify/epoch"
	"github.com/nutzwtf/nutz-verify/internal/fakenode"
)

// engineAt is newEngine with the Cache directory and the Options chosen by the test.
func engineAt(t *testing.T, node *fakenode.Node, dep epoch.Deployment, dir string, opts epoch.Options) *epoch.Engine {
	t.Helper()

	reader, err := chain.New(chain.Config{
		Endpoints:      []string{node.Serve(t)},
		Token:          dep.Token,
		Distributor:    dep.Distributor,
		PonsFactory:    dep.PonsFactory,
		CallsPerSecond: 1_000_000,
	})
	if err != nil {
		t.Fatalf("chain.New: %v", err)
	}
	tip, err := reader.Head(context.Background(), chain.Safe)
	if err != nil {
		t.Fatalf("Head: %v", err)
	}
	eng, err := epoch.New(reader, tip, dir, dep, opts)
	if err != nil {
		t.Fatalf("epoch.New: %v", err)
	}

	return eng
}

// extend adds n blocks an hour apart and moves every tip to the last.
func extend(node *fakenode.Node, n int) uint64 {
	last := node.Timestamps[len(node.Timestamps)-1]
	for i := 1; i <= n; i++ {
		node.Timestamps = append(node.Timestamps, last+int64(i)*3600)
	}
	tip := uint64(len(node.Timestamps) - 1)
	setTips(node, tip)

	return tip
}

func setTips(node *fakenode.Node, tip uint64) {
	for k := range node.Tips {
		node.Tips[k] = tip
	}
}

// distributorReads is every eth_getLogs over the Distributor since the query count mark.
func distributorReads(node *fakenode.Node, dep epoch.Deployment, since int) []fakenode.LogQuery {
	var out []fakenode.LogQuery
	for _, q := range node.LogQueries()[since:] {
		if q.Address == dep.Distributor {
			out = append(out, q)
		}
	}

	return out
}

func computeAt(t *testing.T, node *fakenode.Node, dep epoch.Deployment, dir string, opts epoch.Options, id uint64) (epoch.Result, []fakenode.LogQuery) {
	t.Helper()

	since := len(node.LogQueries())
	result, err := engineAt(t, node, dep, dir, opts).Compute(context.Background(), id)
	if err != nil {
		t.Fatalf("Compute(%d): %v", id, err)
	}

	return result, distributorReads(node, dep, since)
}

func readsFromDeploy(reads []fakenode.LogQuery, dep epoch.Deployment) bool {
	for _, q := range reads {
		if q.From == dep.DistributorBlock {
			return true
		}
	}

	return false
}

func sameResult(t *testing.T, got, want epoch.Result) {
	t.Helper()

	if got.HasRoot != want.HasRoot || got.Root != want.Root || len(got.Allocations) != len(want.Allocations) {
		t.Errorf("Result HasRoot=%v Root=%s holders=%d, want HasRoot=%v Root=%s holders=%d",
			got.HasRoot, got.Root, len(got.Allocations), want.HasRoot, want.Root, len(want.Allocations))
	}
}

// ADR-0009: the Distributor's two streams are read from its deploy block once per Cache, and
// after that only from the block the last run read through.
func TestCompute_ASecondRunReadsOnlyTheDistributorBlocksSinceTheFirst(t *testing.T) {
	t.Parallel()

	c := loadCase(t, filepath.Join(caseDir, "funding-plus-carry.json"))
	node, dep, _ := chainOf(t, c)
	dir := t.TempDir()

	first, reads := computeAt(t, node, dep, dir, epoch.Options{}, c.EpochID)
	if !readsFromDeploy(reads, dep) {
		t.Fatalf("a cold Cache's run did not read the Distributor from its deploy block: %+v", reads)
	}

	before := uint64(len(node.Timestamps) - 1)
	extend(node, 3)

	second, reads := computeAt(t, node, dep, dir, epoch.Options{}, c.EpochID)
	if len(reads) == 0 {
		t.Fatal("the second run read nothing of the Distributor's three new blocks")
	}
	for _, q := range reads {
		if q.From <= before {
			t.Errorf("the second run read Distributor blocks %d..%d, which the first already had (through %d)", q.From, q.To, before)
		}
	}
	sameResult(t, second, first)

	fresh, _ := computeAt(t, node, dep, t.TempDir(), epoch.Options{}, c.EpochID)
	sameResult(t, second, fresh)
}

// A Root posted after the held stream ends is in the stream the next run uses: the ledger
// holds the new Root, and an Engine that kept only the held logs would find the old one.
func TestCompute_ARootPostedAfterTheMarkIsFound(t *testing.T) {
	t.Parallel()

	c := loadCase(t, filepath.Join(caseDir, "funding-plus-carry.json"))
	node, dep, _ := chainOf(t, c)
	dir := t.TempDir()
	computeAt(t, node, dep, dir, epoch.Options{}, c.EpochID)

	tip := extend(node, 2)
	reposted := chain.Hash{0x02}
	ledger := node.Ledgers[c.EpochID]
	node.RootPosted(tip, dep.Distributor, c.EpochID, reposted, fakenode.Amounts(), mustCarryIn(t, c))
	ledger.Root = reposted
	node.Ledgers[c.EpochID] = ledger

	result, _ := computeAt(t, node, dep, dir, epoch.Options{}, c.EpochID)
	fresh, _ := computeAt(t, node, dep, t.TempDir(), epoch.Options{}, c.EpochID)
	sameResult(t, result, fresh)
}

// The held stream is trusted only while the chain still has the block it was read through.
func TestCompute_AMarkTheChainNoLongerHasIsReadFromDeploy(t *testing.T) {
	t.Parallel()

	c := loadCase(t, filepath.Join(caseDir, "funding-plus-carry.json"))
	node, dep, _ := chainOf(t, c)
	dir := t.TempDir()
	first, _ := computeAt(t, node, dep, dir, epoch.Options{}, c.EpochID)

	node.HashSalt = 7 // every block, the mark's among them, has a new hash
	second, reads := computeAt(t, node, dep, dir, epoch.Options{}, c.EpochID)
	if !readsFromDeploy(reads, dep) {
		t.Errorf("after the mark's block changed, the run did not read from the deploy block: %+v", reads)
	}
	sameResult(t, second, first)
}

func TestCompute_ATipBehindTheMarkIsReadFromDeploy(t *testing.T) {
	t.Parallel()

	c := loadCase(t, filepath.Join(caseDir, "funding-plus-carry.json"))
	node, dep, _ := chainOf(t, c)
	before := uint64(len(node.Timestamps) - 1)
	extend(node, 3)
	dir := t.TempDir()
	computeAt(t, node, dep, dir, epoch.Options{}, c.EpochID)

	// A stricter finality than the last run's: this tip cannot vouch for the mark.
	setTips(node, before)
	result, reads := computeAt(t, node, dep, dir, epoch.Options{}, c.EpochID)
	if !readsFromDeploy(reads, dep) {
		t.Errorf("a tip behind the mark did not read from the deploy block: %+v", reads)
	}
	for _, q := range reads {
		if q.To > before {
			t.Errorf("a run at tip %d read Distributor blocks up to %d", before, q.To)
		}
	}
	fresh, _ := computeAt(t, node, dep, t.TempDir(), epoch.Options{}, c.EpochID)
	sameResult(t, result, fresh)
}

func TestCompute_FreshReadsTheDistributorFromDeploy(t *testing.T) {
	t.Parallel()

	c := loadCase(t, filepath.Join(caseDir, "funding-plus-carry.json"))
	node, dep, _ := chainOf(t, c)
	dir := t.TempDir()
	computeAt(t, node, dep, dir, epoch.Options{}, c.EpochID)

	_, reads := computeAt(t, node, dep, dir, epoch.Options{Fresh: true}, c.EpochID)
	if !readsFromDeploy(reads, dep) {
		t.Errorf("--fresh did not read the Distributor from its deploy block: %+v", reads)
	}
}

func TestCompute_ADamagedDistributorFileIsReadFromDeploy(t *testing.T) {
	t.Parallel()

	c := loadCase(t, filepath.Join(caseDir, "funding-plus-carry.json"))
	node, dep, _ := chainOf(t, c)
	dir := t.TempDir()
	first, _ := computeAt(t, node, dep, dir, epoch.Options{}, c.EpochID)

	path := filepath.Join(dir, epoch.DistributorFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("no %s after a run: %v", epoch.DistributorFileName, err)
	}
	data[len(data)/2] ^= 0x01
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}

	second, reads := computeAt(t, node, dep, dir, epoch.Options{}, c.EpochID)
	if !readsFromDeploy(reads, dep) {
		t.Errorf("a damaged file was trusted: %+v", reads)
	}
	sameResult(t, second, first)
}

func mustCarryIn(t *testing.T, c testCase) chain.Amounts {
	t.Helper()

	return parseVector(t, "carryIn", c.CarryIn)
}
